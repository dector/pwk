import type { Context } from "@earendil-works/chord/context";
import { ConversationBusy, LiveDoc, type Conversation } from "@earendil-works/pi-durable";
import type { PromptQueue, QueueSummary } from "./prompt-queue.ts";
import { CommandError, workspaceKey, type Command, type Config } from "./protocol.ts";

// Both workers keep this state on the huddle, not on the shared workspace.
export type PromptQueueHuddle = {
  config: Config;
  workspace: { promptQueue?: PromptQueue };
  conversation: Pick<Conversation, "id" | "submit" | "commit" | "admit">;
  autoSendInterrupted?: boolean;
};

export type PromptQueueReply =
  | { queue: QueueSummary; submissionId?: string }
  | { queuePreviews: Awaited<ReturnType<PromptQueue["previews"]>> }
  | { queueItem: { content: string; version: number } };

type QueueReply = (payload: PromptQueueReply) => Promise<void>;

function queueItemError(code: "not_found" | "queue_conflict" | "busy"): CommandError {
  return new CommandError(code, {
    not_found: "Queued prompt is no longer available",
    queue_conflict: "Queued prompt changed; reopen it to see the latest version",
    busy: "A send is pending for this queued prompt",
  }[code]);
}

async function useQueueItem(command: Command, huddle: PromptQueueHuddle, queue: PromptQueue, id: string, context: Context, reply: QueueReply): Promise<void> {
  const uid = command.huddleId;
  if (command.queueRecall) {
    const result = await queue.recall(uid, id, command.queueVersion!, command.requestId!);
    if (typeof result === "string") throw queueItemError(result);
    await reply({ queue: result });
  } else if (command.queueSend) {
    const item = await queue.reserveSend(uid, id, command.queueVersion!);
    if (typeof item === "string") throw queueItemError(item);
    const submissionId = await submitQueuedPrompt(huddle, queue, uid, id, item, context);
    await reply({ submissionId, queue: await queue.summary(uid) });
  } else if (command.content !== undefined) {
    const failure = await queue.edit(uid, id, command.queueVersion!, command.content);
    if (failure) throw queueItemError(failure);
    await reply({ queue: await queue.summary(uid) });
  } else {
    const item = await queue.item(uid, id);
    if (!item || item.submissionId || item.recallRequestId) throw queueItemError("not_found");
    await reply({ queueItem: { content: item.content, version: item.version } });
  }
}

type PublishQueue = (summary: QueueSummary) => Promise<void>;
type InvalidateCounts = () => void | Promise<void>;

// A command can fail after a queue transaction commits (e.g. append succeeds
// but auto-send throws). Repair from storage, or invalidate if it cannot be read.
export async function refreshQueueAfterError(queue: PromptQueue, uid: string, publish: PublishQueue, invalidate: InvalidateCounts) {
  try { await publish(await queue.summary(uid)); }
  catch { await invalidate(); }
}

export async function executePromptQueue(
  command: Command, huddle: PromptQueueHuddle | undefined, context: Context, reply: QueueReply,
  publish: PublishQueue, invalidate: InvalidateCounts,
): Promise<void> {
  const queue = huddle?.workspace.promptQueue;
  if (!queue || workspaceKey(huddle.config) !== command.workspaceKey) {
    throw new CommandError("not_active", "Activate the project huddle first");
  }
  if (command.queueOffset !== undefined) {
    const previews = await queue.previews(command.huddleId, command.queueOffset);
    await reply({ queuePreviews: previews });
    return;
  }
  const mutating = command.requestId !== undefined || command.queueSend || command.content !== undefined;
  const sendReply: QueueReply = async result => {
    if (mutating && "queue" in result) await publish(result.queue);
    await reply(result);
  };
  try {
    if (command.queueItemId !== undefined) {
      await useQueueItem(command, huddle, queue, command.queueItemId, context, sendReply);
      return;
    }
    if (command.requestId === undefined) {
      await reply({ queue: await queue.summary(command.huddleId) });
      return;
    }
    const appended = await queue.append(command.huddleId, command.requestId, command.content!, command.queueAutoSend);
    if (!appended) throw new CommandError("invalid_request", "Request ID was already used for a different queued prompt");
    const submissionId = command.queueAutoSend && appended.added
      ? await autoSendQueuedPrompt(command.huddleId, huddle, context, true)
      : undefined;
    await sendReply({ queue: submissionId ? await queue.summary(command.huddleId) : appended.summary, submissionId });
  } catch (error) {
    // These known rejections don't change the visible count. An append with
    // immediate auto-send can have changed it even if the send reports busy.
    if (mutating && !(error instanceof CommandError) && !(command.queueSend && error instanceof ConversationBusy)) {
      await refreshQueueAfterError(queue, command.huddleId, publish, invalidate);
    }
    throw error;
  }
}

async function submitQueuedPrompt(
  huddle: PromptQueueHuddle, queue: PromptQueue, uid: string, id: string,
  item: { content: string; submissionId: string | null }, context: Context,
  mode: "manual" | "auto" | "new-auto" = "manual",
): Promise<string | undefined> {
  if (item.submissionId) return item.submissionId;
  const draft = { type: "input", content: item.content, requestId: `pwk:queue:${id}`, whenBusy: "reject" } as const;
  let submissionId: string | null = null;
  try {
    if (mode === "manual") {
      submissionId = String((await huddle.conversation.submit(draft, context)).id);
    } else {
      // Check the durable run state in the same commit as admission. The watch
      // may be behind, and an automatic send must never steer a running agent.
      submissionId = await huddle.conversation.commit(async (tx) => {
        const existing = await tx.submissionByRequest(huddle.conversation.id, draft.requestId);
        if (existing?.type === "input") return String(existing.id);
        const live = await tx.doc(LiveDoc, huddle.conversation.id);
        if (live.run || (mode === "auto" && live.runFailure)) return null;
        return String(await huddle.conversation.admit(tx, draft));
      }, context);
    }
  } catch (error) {
    if (error instanceof ConversationBusy) await queue.finishSend(uid, id, null);
    throw error;
  }
  await queue.finishSend(uid, id, submissionId);
  if (submissionId) huddle.autoSendInterrupted = false;
  return submissionId ?? undefined;
}

// Called on the huddle's command lane, so sends, edits, recalls and interrupts
// cannot race the selection and admission of the next eligible item.
export async function autoSendQueuedPrompt(uid: string, huddle: PromptQueueHuddle, context: Context, newlyQueued = false) {
  const queue = huddle.workspace.promptQueue;
  if (!queue || (!newlyQueued && huddle.autoSendInterrupted)) return;
  const next = await queue.nextAutoSend(uid);
  if (!next) return;
  const item = await queue.reserveSend(uid, next.id, next.version);
  if (typeof item === "string") return;
  return submitQueuedPrompt(huddle, queue, uid, next.id, item, context, newlyQueued ? "new-auto" : "auto");
}
