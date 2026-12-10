import type { Context } from "@earendil-works/chord/context";
import { ConversationBusy } from "@earendil-works/pi-durable";
import type { PromptQueue } from "./prompt-queue.ts";
import { CommandError, type Command } from "./protocol.ts";
import type { Huddle } from "./workspace.ts";

type QueueReply = (payload:
  | { queue: Awaited<ReturnType<PromptQueue["summary"]>>; submissionId?: string }
  | { queuePreviews: Awaited<ReturnType<PromptQueue["previews"]>> }
  | { queueItem: { content: string; version: number } }
) => Promise<void>;

function queueItemError(code: "not_found" | "queue_conflict" | "busy"): CommandError {
  return new CommandError(code, {
    not_found: "Queued prompt is no longer available",
    queue_conflict: "Queued prompt changed; reopen it to see the latest version",
    busy: "A send is pending for this queued prompt",
  }[code]);
}

async function useQueueItem(command: Command, huddle: Huddle, queue: PromptQueue, id: string, context: Context, reply: QueueReply): Promise<void> {
  const uid = command.huddleId;
  if (command.queueRecall) {
    const result = await queue.recall(uid, id, command.queueVersion!, command.requestId!);
    if (typeof result === "string") throw queueItemError(result);
    await reply({ queue: result });
  } else if (command.queueSend) {
    const item = await queue.reserveSend(uid, id, command.queueVersion!);
    if (typeof item === "string") throw queueItemError(item);
    let submissionId = item.submissionId;
    if (!submissionId) {
      try {
        const submission = await huddle.conversation.submit({
          type: "input", content: item.content, requestId: `pwk:queue:${id}`, whenBusy: "reject",
        }, context);
        submissionId = String(submission.id);
      } catch (error) {
        if (error instanceof ConversationBusy) await queue.finishSend(uid, id, null);
        throw error;
      }
      await queue.finishSend(uid, id, submissionId);
    }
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

export async function executePromptQueue(command: Command, huddle: Huddle | undefined, context: Context, reply: QueueReply): Promise<void> {
  const queue = huddle?.workspace.promptQueue;
  if (!queue || huddle.config.project_uuid !== command.projectUuid) {
    throw new CommandError("not_active", "Activate the project huddle first");
  }
  if (command.queueOffset !== undefined) {
    const previews = await queue.previews(command.huddleId, command.queueOffset);
    await reply({ queuePreviews: previews });
    return;
  }
  if (command.queueItemId !== undefined) {
    await useQueueItem(command, huddle, queue, command.queueItemId, context, reply);
    return;
  }
  const summary = command.requestId === undefined
    ? await queue.summary(command.huddleId)
    : await queue.append(command.huddleId, command.requestId, command.content!);
  if (!summary) throw new CommandError("invalid_request", "Request ID was already used for a different queued prompt");
  await reply({ queue: summary });
}
