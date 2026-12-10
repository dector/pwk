import { resolve, join } from "node:path";
import { BACKGROUND_CONTEXT, withAbortSignal } from "@earendil-works/chord/context";
import { OutputBuffer } from "@earendil-works/chord/output";
import { configure as configureAgent, LiveDoc, InboxDoc, ConversationBusy, ConversationIdle, type EntryId } from "@earendil-works/pi-durable";
import { estimateContextTokens } from "@earendil-works/pi-ai/utils/estimate";
import { NodeExecutionEnv } from "@earendil-works/pi-durable/env/node";
import { createReadTool, createBashTool, createEditTool, createWriteTool } from "@earendil-works/pi-durable/tools";
import { readQueueCounts, type PromptQueue } from "./prompt-queue.ts";
import { discoverWorkerProvider, defaultModelConfig, ProviderConfigurationError } from "./provider.ts";
import { historyPreviewWithMessagePresence } from "./history.ts";
import { snapshot, type RateLimitWindow } from "./state.ts";
import { DelegationBridge } from "./delegation.ts";
import { CommandError, parse, parseConfig, parseEntryId, type Command, type Config } from "./protocol.ts";
import { createWorkspaces, requireSameConfig, type Huddle, type Workspace, type WorkspaceTools } from "./workspace.ts";

// stdout belongs exclusively to the private protocol, including dependency console calls.
console.log = console.info = console.debug = (...args: unknown[]) => console.error(...args);
const context = BACKGROUND_CONTEXT;
const shellShutdown = new AbortController();
const MAX_FRAME = 8 * 1024 * 1024;
const dataDir = process.env.ENGINE_DATA_DIR ? resolve(process.env.ENGINE_DATA_DIR) : undefined;
const huddles = new Map<string, Huddle>();
const lanes = new Map<string, Promise<unknown>>();
const projectLanes = new Map<string, Promise<unknown>>();
const projects = new Map<string, Workspace>();
const tools: WorkspaceTools = [createReadTool(), createBashTool(), createEditTool(), createWriteTool()];
const delegation = new DelegationBridge(emit);
const { workspaceDirectory, activate, createFork, readConversation } = createWorkspaces({
  context, dataDir, tools, delegation, huddles, projects, observeRateLimits, publish, startWatch,
});
const pending = new Set<Promise<void>>();
let closing = false;
let outputBytes = 0;
let outputTail: Promise<void> = Promise.resolve();
let shutdownPromise: Promise<void> | undefined;

function safeError(error: unknown): string {
  let message = error instanceof Error ? error.message : "Worker operation failed";
  const key = process.env.PWK_PROVIDER_API_KEY;
  if (key) message = message.replaceAll(key, "[redacted]");
  return message.slice(0, 4096);
}

function emit(frame: unknown): Promise<void> {
  const line = JSON.stringify(frame) + "\n";
  const bytes = Buffer.byteLength(line);
  if (bytes > MAX_FRAME || outputBytes + bytes > MAX_FRAME) {
    console.error("Worker protocol output limit exceeded");
    void shutdown(1);
    return Promise.reject(new Error("Worker protocol output limit exceeded"));
  }
  outputBytes += bytes;
  const result = outputTail.then(() => new Promise<void>((done, fail) => {
    process.stdout.write(line, (error) => error ? fail(error) : done());
  }));
  outputTail = result.catch(() => { void shutdown(1); }).finally(() => { outputBytes -= bytes; });
  return result;
}

function contextTokens(huddle: Huddle, tail: EntryId): Promise<number | undefined> {
  if (huddle.contextEstimate?.tail !== tail) {
    // Pin the read to this snapshot's last entry. Streaming-only changes can
    // reuse the estimate, since they don't change the committed model context.
    const tokens = huddle.conversation.context(context, { at: tail })
      .then(({ messages }) => estimateContextTokens(messages).tokens)
      .catch(() => {
        console.error("Could not estimate conversation context usage");
        return undefined;
      });
    huddle.contextEstimate = { tail, tokens };
  }
  return huddle.contextEstimate.tokens;
}

async function publish(huddleId: string, huddle: Huddle): Promise<void> {
  const view = huddle.watch.value;
  const tail = view.entries[view.entries.length - 1]?.id;
  const tokens = tail === undefined ? 0 : await contextTokens(huddle, tail);
  // A command-triggered publish can overlap the watch. Never emit an older
  // transcript after the watch has advanced.
  if (view !== huddle.watch.value) return;
  const { model } = huddle.config;
  const contextWindow = huddle.workspace.models.getModel(huddle.provider, model)?.contextWindow;
  const usage = contextWindow && tokens !== undefined ? { tokens, contextWindow } : undefined;
  huddle.state = snapshot(view, usage, Boolean(huddle.config.project_uuid));
  if (huddle.rateLimits?.model === model) huddle.state.rateLimits = huddle.rateLimits;
  if (huddle.advertisedThinkingLevels.length) {
    huddle.state.thinkingLevels = { model, levels: huddle.advertisedThinkingLevels };
  }
  if (huddle.state.error) huddle.state.error = safeError(new Error(huddle.state.error));
  await emit({ event: "state", huddleId, projectUuid: huddle.config.project_uuid, state: huddle.state });
}

function observeRateLimits(huddleId: string, huddle: Huddle | undefined, config: Config, windows: RateLimitWindow[]): void {
  if (!huddle || huddles.get(huddleId) !== huddle || huddle.config !== config) return;
  huddle.rateLimits = { model: config.model, windows };
  void publish(huddleId, huddle).catch(() => { void shutdown(1); });
}

async function startWatch(id: string, huddle: Huddle): Promise<void> {
  huddles.set(id, huddle);
  await publish(id, huddle);
  const { watch } = huddle;
  watch.start(async (call) => {
    if (call.kind === "value") await publish(id, huddle);
  });
  void watch.closed.then(async (end) => {
    if (!closing && (end.kind === "failed" || end.kind === "listener_error")) {
      huddle.state = { ...huddle.state, status: "failed", error: "Durable huddle watch failed" };
      await emit({ event: "state", huddleId: id, projectUuid: huddle.config.project_uuid, state: huddle.state });
      void shutdown(1);
    }
  }).catch(() => { void shutdown(1); });
}

async function runShell(huddle: Huddle, script: string, isPrivate: boolean): Promise<string> {
  if (!huddle.config.tools.includes("bash")) throw new CommandError("bash_disabled", "Enable the Bash tool to run shell commands");
  await huddle.conversation.commit(async (tx) => {
    const live = await tx.doc(LiveDoc, huddle.conversation.id);
    const inbox = await tx.doc(InboxDoc, huddle.conversation.id);
    if (live.run || inbox.items.length) throw new CommandError("busy", "Huddle is busy");
  }, context);

  const env = new NodeExecutionEnv({ cwd: huddle.config.cwd });
  const output = new OutputBuffer({ maxBytes: 32 * 1024, maxLines: 500, retain: "tail" });
  const result = await env.exec(script, {
    inheritEnv: true, timeout: 45,
    onOutput: (text) => { output.push(text); },
  }, withAbortSignal(shellShutdown.signal, context));
  output.end();
  const retained = output.snapshot();
  const status = result.ok ? `Exit code: ${result.value.exitCode}`
    : result.error.code === "timeout" ? "Timed out after 45 seconds" : `Bash failed: ${safeError(result.error)}`;
  const content = [
    `$ ${script}`, status,
    ...(retained.droppedBytes || retained.droppedLines ? ["[earlier output truncated]"] : []),
    retained.text || "(no output)",
  ].join("\n");
  // Only public results enter the durable conversation. A write adds context
  // without starting a turn; the next user prompt runs against that context.
  if (isPrivate) return content;
  await huddle.conversation.submit({ type: "write", entry: {
    kind: "pwk.shell",
    model: [{ role: "user", content: `User ran this shell command:\n${content}`, timestamp: Date.now() }],
    data: { content },
  } }, context);
  return "";
}

async function sendToolResult(command: Command): Promise<void> {
  const entryId = command.entryId!;
  const numericId = parseEntryId(entryId);
  if (numericId === undefined) {
    throw new CommandError("not_found", "Tool result not found");
  }
  const result = await readConversation(command.huddleId, command.config!.project_uuid, async (storage, id) => {
    const uuid = command.config!.project_uuid;
    const found = uuid ? await storage.entry(id, numericId, context) : await storage.entry(numericId, context);
    const entry = found?.entry;
    if (entry?.kind !== "pi.tool-result" || (!uuid && entry.conversationId !== id) || !Array.isArray(entry.model)) return;
    return entry.model.find((model) => model?.role === "toolResult");
  });
  if (!result || result.role !== "toolResult" || typeof result.toolCallId !== "string" ||
      typeof result.toolName !== "string" || typeof result.isError !== "boolean" || !Array.isArray(result.content) ||
      result.content.some((block: unknown) => !block || typeof block !== "object" || Array.isArray(block) || !("type" in block) || typeof block.type !== "string")) {
    throw new CommandError("not_found", "Tool result not found");
  }
  const toolResult = { entryId, callId: result.toolCallId, name: result.toolName, content: result.content, isError: result.isError };
  const frame = { id: command.id, ok: true, toolResult };
  const bytes = Buffer.byteLength(JSON.stringify(frame)) + 1;
  if (bytes > MAX_FRAME) throw new CommandError("result_too_large", "Tool result exceeds the worker response limit");
  while (outputBytes + bytes > MAX_FRAME) await outputTail;
  await emit(frame);
}

function queueItemError(code: "not_found" | "queue_conflict" | "busy"): CommandError {
  return new CommandError(code, {
    not_found: "Queued prompt is no longer available",
    queue_conflict: "Queued prompt changed; reopen it to see the latest version",
    busy: "A send is pending for this queued prompt",
  }[code]);
}

async function useQueueItem(command: Command, huddle: Huddle, queue: PromptQueue, id: string): Promise<void> {
  const uid = command.huddleId;
  if (command.queueRecall) {
    const result = await queue.recall(uid, id, command.queueVersion!, command.requestId!);
    if (typeof result === "string") throw queueItemError(result);
    await emit({ id: command.id, ok: true, queue: result });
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
    await emit({ id: command.id, ok: true, submissionId, queue: await queue.summary(uid) });
  } else if (command.content !== undefined) {
    const failure = await queue.edit(uid, id, command.queueVersion!, command.content);
    if (failure) throw queueItemError(failure);
    await emit({ id: command.id, ok: true, queue: await queue.summary(uid) });
  } else {
    const item = await queue.item(uid, id);
    if (!item || item.submissionId || item.recallRequestId) throw queueItemError("not_found");
    await emit({ id: command.id, ok: true, queueItem: { content: item.content, version: item.version } });
  }
}

async function execute(command: Command): Promise<void> {
  try {
    if (command.method === "preview") {
      const config = parseConfig({ ...defaultModelConfig(), cwd: command.cwd, tools: [], skills: [], mode: "mini", system_prompt: "", thinking_level: "off" });
      await emit({ id: command.id, ok: true, config });
      return;
    }
    if (command.method === "prepare") {
      // Validate discovery without opening storage, resuming work, or changing an active catalog.
      await discoverWorkerProvider(command.config!);
      await emit({ id: command.id, ok: true });
      return;
    }
    if (command.method === "activate") {
      const recoveryHuddles = await activate(command);
      await emit({ id: command.id, ok: true, ...(recoveryHuddles.length ? { recoveryHuddles } : {}) });
      return;
    }
    if (command.method === "fork") {
      const forkDraft = await createFork(command);
      await emit({ id: command.id, ok: true, forkDraft });
      return;
    }
    if (command.method === "queue_counts") {
      const queueCounts: Record<string, number> = Object.create(null);
      for (const [uuid, ids] of Object.entries(command.queueProjects!)) {
        const path = join(workspaceDirectory("", uuid), "agent.sqlite");
        for (const { uid, count } of await readQueueCounts(path, ids)) queueCounts[uid] = count;
      }
      await emit({ id: command.id, ok: true, queueCounts });
      return;
    }
    const huddle = huddles.get(command.huddleId);
    if (command.method === "history_preview") {
      const preview = await readConversation(command.huddleId, command.projectUuid, historyPreviewWithMessagePresence);
      await emit({ id: command.id, ok: true, historyPreview: preview ?? { hasMessages: false } });
      return;
    }
    if (command.method === "tool_result") {
      await sendToolResult(command);
      return;
    }
    if (command.method === "prompt_queue") {
      const queue = huddle?.workspace.promptQueue;
      if (!queue || huddle.config.project_uuid !== command.projectUuid) {
        throw new CommandError("not_active", "Activate the project huddle first");
      }
      if (command.queueOffset !== undefined) {
        const previews = await queue.previews(command.huddleId, command.queueOffset);
        await emit({ id: command.id, ok: true, queuePreviews: previews });
        return;
      }
      if (command.queueItemId !== undefined) {
        await useQueueItem(command, huddle, queue, command.queueItemId);
        return;
      }
      const summary = command.requestId === undefined
        ? await queue.summary(command.huddleId)
        : await queue.append(command.huddleId, command.requestId, command.content!);
      if (!summary) throw new CommandError("invalid_request", "Request ID was already used for a different queued prompt");
      await emit({ id: command.id, ok: true, queue: summary });
      return;
    }
    if (command.method === "release") {
      if (huddle) {
        requireSameConfig(huddle, command.config!);
        const { harness, models } = huddle.workspace;
        // The command lane excludes new submissions. Check unfinished work
        // before removing the watch and its provider.
        const { tasks, submissions } = await harness.inspect(context);
        const id = huddle.conversation.id;
        if (tasks.some(({ record }) => record.conversationId === id) || submissions.some(({ conversationId }) => conversationId === id)) {
          throw new CommandError("busy", "Huddle is busy");
        }
        await huddle.watch.stop();
        huddle.workspace.huddleIds.delete(id);
        if (huddle.config.project_uuid) models.deleteProvider(huddle.provider);
        else await harness.close(context);
        huddles.delete(command.huddleId);
      }
      await emit({ id: command.id, ok: true });
      return;
    }
    if (!huddle) throw new CommandError("not_active", "Activate the huddle first");
    if (command.method === "configure") {
      const config = command.config!;
      requireSameConfig(huddle, { ...config, model: huddle.config.model, thinking_level: huddle.config.thinking_level });
      const discovered = await discoverWorkerProvider(config, (windows) => observeRateLimits(command.huddleId, huddle, config, windows), huddle.provider);
      await huddle.conversation.commit(async (tx) => {
        const live = await tx.doc(LiveDoc, huddle.conversation.id);
        const inbox = await tx.doc(InboxDoc, huddle.conversation.id);
        if (live.run || live.compactions?.length || inbox.items.length) throw new CommandError("busy", "Huddle is busy");
        await configureAgent(tx, huddle.conversation.id, {
          model: { provider: huddle.provider, modelId: config.model },
          thinkingLevel: config.thinking_level,
        });
      }, context);
      huddle.workspace.models.setProvider(discovered.provider);
      if (config.model !== huddle.config.model) huddle.rateLimits = undefined;
      huddle.config = config;
      huddle.advertisedThinkingLevels = discovered.advertisedThinkingLevels;
      await publish(command.huddleId, huddle);
      await emit({ id: command.id, ok: true });
      return;
    }
    requireSameConfig(huddle, command.config!);
    if (command.method === "shell") {
      const shellResult = await runShell(huddle, command.content!, command.private === true);
      await emit({ id: command.id, ok: true, shellResult });
      return;
    }
    if (command.method === "interrupt") {
      await huddle.conversation.abort(context);
      await emit({ id: command.id, ok: true });
      return;
    }
    // Durable deduplicates before checking whether the conversation is busy or idle.
    // A replay of an admitted steer must still succeed after the run has ended.
    const submission = await huddle.conversation.submit({
      type: "input", content: command.content!, requestId: command.requestId,
      ...(command.method === "steer" ? { whenBusy: "steer", whenIdle: "reject" } : { whenBusy: "reject" }),
    }, context);
    await emit({ id: command.id, ok: true, submissionId: String(submission.id) });
  } catch (error) {
    await emit({
      id: command.id, ok: false,
      code: error instanceof ConversationBusy ? "busy" : error instanceof ConversationIdle ? "idle" : error instanceof ProviderConfigurationError ? "configuration" : error instanceof CommandError ? error.code : "engine_error",
      error: error instanceof ConversationIdle ? "Run ended; input kept." : safeError(error),
    });
  }
}

function dispatch(line: string): void {
  let raw: unknown;
  let command: Command;
  try { raw = JSON.parse(line); command = parse(raw); }
  catch (error) {
    const id = raw && typeof raw === "object" && "id" in raw && typeof raw.id === "string" ? raw.id.slice(0, 1024) : "";
    track(emit({ id, ok: false, code: error instanceof CommandError ? error.code : "invalid_json", error: safeError(error) }));
    return;
  }
  if (pending.size >= 1024) { void shutdown(1); return; }
  // An interrupt can be holding the parent's lane while its tool waits for
  // this result. Never queue the result behind that interrupt.
  if (command.method === "delegation_result") {
    delegation.complete(command.huddleId, command.requestId!, command.delegation!);
    track(emit({ id: command.id, ok: true }));
    return;
  }
  track(inLane(lanes, command.method === "queue_counts" ? ":queue-counts" : command.huddleId, () => {
    const project = command.method === "history_preview" ? command.projectUuid : command.config?.project_uuid;
    if (project && (command.method === "activate" || command.method === "release" || command.method === "history_preview" || command.method === "tool_result" || command.method === "fork")) {
      return inLane(projectLanes, project, () => execute(command));
    }
    return execute(command);
  }));
}

function inLane(lane: Map<string, Promise<unknown>>, id: string, execute: () => Promise<void>): Promise<void> {
  const previous = lane.get(id) ?? Promise.resolve();
  const operation = previous.catch(() => {}).then(execute);
  lane.set(id, operation);
  return operation.finally(() => { if (lane.get(id) === operation) lane.delete(id); });
}

function track(operation: Promise<void>): void {
  const handled = operation.catch(() => { void shutdown(1); });
  pending.add(handled);
  void handled.finally(() => pending.delete(handled));
}

function shutdown(exitCode = 0): Promise<void> {
  if (exitCode) process.exitCode = exitCode;
  if (shutdownPromise) return shutdownPromise;
  closing = true;
  shellShutdown.abort();
  delegation.close();
  process.stdin.pause();
  shutdownPromise = (async () => {
    const deadline = setTimeout(() => { console.error("Worker shutdown timed out"); process.exit(1); }, 15000);
    deadline.unref();
    await Promise.allSettled([...pending]);
    const workspaces = new Set([...projects.values(), ...Array.from(huddles.values(), ({ workspace }) => workspace)]);
    await Promise.allSettled([...workspaces].map(({ harness }) => harness.close(context)));
    await Promise.allSettled([...huddles.values()].map(({ watch }) => watch.stop()));
    await outputTail;
    clearTimeout(deadline);
    process.exit(process.exitCode ?? 0);
  })();
  return shutdownPromise;
}

process.on("SIGINT", () => { void shutdown(); });
process.on("SIGTERM", () => { void shutdown(); });
process.stdout.on("error", () => { void shutdown(1); });

// Do not use readline: a missing newline must not allocate an unbounded input buffer.
try {
  let buffer = Buffer.alloc(0);
  for await (const chunk of process.stdin) {
    if (closing) break;
    let input = Buffer.isBuffer(chunk) ? chunk : Buffer.from(chunk);
    while (input.length) {
      const newline = input.indexOf(10);
      const part = newline < 0 ? input : input.subarray(0, newline);
      if (buffer.length + part.length > MAX_FRAME) throw new Error("Worker command exceeds 8 MiB");
      buffer = Buffer.concat([buffer, part]);
      if (newline < 0) break;
      if (buffer.length) dispatch(buffer.toString("utf8"));
      buffer = Buffer.alloc(0);
      input = input.subarray(newline + 1);
    }
  }
  if (!closing && buffer.length) dispatch(buffer.toString("utf8"));
  await shutdown();
} catch (error) {
  console.error(safeError(error));
  await shutdown(1);
}
