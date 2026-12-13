import { resolve, join } from "node:path";
import { BACKGROUND_CONTEXT, withAbortSignal } from "@earendil-works/chord/context";
import { OutputBuffer } from "@earendil-works/chord/output";
import { configure as configureAgent, LiveDoc, InboxDoc, ConversationBusy, ConversationIdle, type EntryId, type LiveState } from "@earendil-works/pi-durable";
import { estimateContextTokens } from "@earendil-works/pi-ai/utils/estimate";
import { NodeExecutionEnv } from "@earendil-works/pi-durable/env/node";
import { createReadTool, createBashTool, createEditTool, createWriteTool } from "@earendil-works/pi-durable/tools";
import { autoSendQueuedPrompt, executePromptQueue, refreshQueueAfterError } from "./prompt-queue-command.ts";
import { readBunQueueCounts } from "./prompt-queue-bun.ts";
import type { QueueSummary } from "./prompt-queue.ts";
import { discoverWorkerProvider, defaultModelConfig, ProviderConfigurationError, type ProviderObservers } from "./provider.ts";
import { historyPreviewWithMessagePresence, sharedTranscript } from "./history.ts";
import { submitWithTone, ToneDoc } from "./tone.ts";
import { runFailureText, snapshot } from "./state.ts";
import { DelegationBridge } from "./delegation.ts";
import { CommandError, parse, parseConfig, parseEntryId, workspaceKey, type Command, type Config } from "./protocol.ts";
import { agentToolConfig, createWorkspaces, requireSameConfig, type Huddle, type Workspace, type WorkspaceTools } from "./workspace.ts";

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
  context, dataDir, tools, delegation, huddles, projects, providerObservers, publish, startWatch,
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

function stateRoute(config: Config) {
  // Preserve the UUID state field for older server processes.
  return config.project_uuid ? { projectUuid: config.project_uuid } : { workspaceKey: config.directory_key };
}

async function publish(huddleId: string, huddle: Huddle): Promise<void> {
  const view = huddle.watch.value;
  const tail = view.entries[view.entries.length - 1]?.id;
  const [tokens, tone] = await Promise.all([
    tail === undefined ? 0 : contextTokens(huddle, tail),
    huddle.workspace.harness.snapshot(ToneDoc, huddle.conversation.id, context),
  ]);
  // A command-triggered publish can overlap the watch. Never emit an older
  // transcript after the watch has advanced.
  if (view !== huddle.watch.value) return;
  const { model } = huddle.config;
  const contextWindow = huddle.workspace.models.getModel(huddle.provider, model)?.contextWindow;
  const usage = contextWindow && tokens !== undefined ? { tokens, contextWindow } : undefined;
  huddle.state = snapshot(view, usage, Boolean(workspaceKey(huddle.config)));
  if (huddle.state.status === "running") huddle.state.retry = huddle.retry;
  huddle.state.queue = huddle.queueState;
  huddle.state.tone = tone?.active ?? "raw";
  if (huddle.rateLimits?.model === model) huddle.state.rateLimits = huddle.rateLimits;
  if (huddle.advertisedThinkingLevels.length) {
    huddle.state.thinkingLevels = { model, levels: huddle.advertisedThinkingLevels };
  }
  if (huddle.state.error) huddle.state.error = safeError(new Error(huddle.state.error));
  await emit({ event: "state", huddleId, ...stateRoute(huddle.config), state: huddle.state });
}

function providerObservers(huddleId: string, getHuddle: () => Huddle | undefined, config: Config): ProviderObservers {
  function update(apply: (huddle: Huddle) => void) {
    const huddle = getHuddle();
    if (!huddle || huddles.get(huddleId) !== huddle || huddle.config.model !== config.model) return;
    apply(huddle);
    void publish(huddleId, huddle).catch(() => { void shutdown(1); });
  }
  return {
    rateLimits: (windows) => update((huddle) => { huddle.rateLimits = { model: config.model, windows }; }),
    retry: (retry) => update((huddle) => { huddle.retry = retry; }),
  };
}

const invalidateCounts = () => emit({ event: "queue_counts_invalidated" });

async function publishQueue(id: string, huddle: Huddle, summary: QueueSummary): Promise<void> {
  huddle.queueState = { ...summary, revision: (huddle.queueState?.revision ?? 0) + 1 };
  // A transcript publication can be skipped if the watch advances during its
  // async reads. Queue counts have their own ordered, lightweight publication.
  await emit({ event: "queue_count", huddleId: id, queueCount: summary.count });
  await publish(id, huddle);
}

async function startWatch(id: string, huddle: Huddle): Promise<void> {
  const queue = huddle.workspace.promptQueue;
  if (queue) {
    huddle.queueState = { ...await queue.summary(id), revision: 1 };
    await emit({ event: "queue_count", huddleId: id, queueCount: huddle.queueState.count });
  }
  huddles.set(id, huddle);
  const { watch } = huddle;
  let loggedFailure = "";
  const recordFailure = async (live?: LiveState) => {
    const failure = live?.runFailure;
    if (!failure || failure.reason === "aborted" || failure.reason === "reset") return;
    const failureId = String(failure.taskId);
    if (failureId === loggedFailure) return;
    await emit({ event: "run_error", huddleId: id, failureId, error: safeError(new Error(runFailureText(failure))) });
    loggedFailure = failureId;
  };
  await recordFailure(watch.value.docs[LiveDoc.definition.kind] as LiveState | undefined);
  await publish(id, huddle);
  let wasRunning = huddle.state.status === "running";
  let lastReply = huddle.state.finishedReplyId ?? 0;
  watch.start(async (call) => {
    if (call.kind !== "value") return;
    const live = call.value.docs[LiveDoc.definition.kind] as LiveState | undefined;
    await recordFailure(live);
    await publish(id, huddle);
    const reply = huddle.state.finishedReplyId ?? 0;
    const ended = !live?.run && !live?.runFailure && (wasRunning || reply > lastReply);
    wasRunning = Boolean(live?.run);
    lastReply = reply;
    if (!ended || !queue || closing) return;
    // Do not await the lane from the watch: release stops the watch on that lane.
    track(inLane(lanes, id, async () => {
      if (closing || huddles.get(id) !== huddle || !huddle.queueState?.autoSendCount) return;
      try {
        if (await autoSendQueuedPrompt(id, huddle, context)) {
          await publishQueue(id, huddle, await queue.summary(id));
        }
      } catch (error) {
        console.error("Could not auto-send queued prompt:", safeError(error));
        await refreshQueueAfterError(queue, id, summary => publishQueue(id, huddle, summary), invalidateCounts);
      }
    }));
  });
  void watch.closed.then(async (end) => {
    if (!closing && (end.kind === "failed" || end.kind === "listener_error")) {
      huddle.state = { ...huddle.state, status: "failed", error: "Durable huddle watch failed" };
      await emit({ event: "state", huddleId: id, ...stateRoute(huddle.config), state: huddle.state });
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
  const key = workspaceKey(command.config!);
  const result = await readConversation(command.huddleId, key, async (storage, id) => {
    const found = key ? await storage.entry(id, numericId, context) : await storage.entry(numericId, context);
    const entry = found?.entry;
    if (entry?.kind !== "pi.tool-result" || (!key && entry.conversationId !== id) || !Array.isArray(entry.model)) return;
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
      for (const [key, ids] of Object.entries(command.queueProjects!)) {
        const path = join(workspaceDirectory("", key), "agent.sqlite");
        for (const { uid, count } of await readBunQueueCounts(path, ids)) queueCounts[uid] = count;
      }
      await emit({ id: command.id, ok: true, queueCounts });
      return;
    }
    const huddle = huddles.get(command.huddleId);
    if (command.method === "history_preview") {
      const preview = await readConversation(command.huddleId, command.workspaceKey, historyPreviewWithMessagePresence);
      await emit({ id: command.id, ok: true, historyPreview: preview ?? { hasMessages: false } });
      return;
    }
    if (command.method === "shared_transcript") {
      const transcript = await readConversation(command.huddleId, command.workspaceKey, sharedTranscript) ?? [];
      const frame = { id: command.id, ok: true, transcript };
      const bytes = Buffer.byteLength(JSON.stringify(frame)) + 1;
      if (bytes > MAX_FRAME) throw new CommandError("transcript_too_large", "Shared transcript exceeds the worker response limit");
      while (outputBytes + bytes > MAX_FRAME) await outputTail;
      await emit(frame);
      return;
    }
    if (command.method === "tool_result") {
      await sendToolResult(command);
      return;
    }
    if (command.method === "prompt_queue") {
      await executePromptQueue(command, huddle, context,
        reply => emit({ id: command.id, ok: true, ...reply }),
        summary => publishQueue(command.huddleId, huddle!, summary), invalidateCounts);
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
        if (workspaceKey(huddle.config)) models.deleteProvider(huddle.provider);
        else await harness.close(context);
        huddles.delete(command.huddleId);
      }
      await emit({ id: command.id, ok: true });
      return;
    }
    if (!huddle) throw new CommandError("not_active", "Activate the huddle first");
    if (command.method === "configure") {
      const config = command.config!;
      const old = huddle.config;
      const otherTools = (tools: string[]) => JSON.stringify(tools.filter((tool) => tool !== "worker"));
      if (otherTools(config.tools) !== otherTools(old.tools)) {
        throw new CommandError("configuration", "Only the worker tool can change after start");
      }
      requireSameConfig(huddle, { ...config, model: old.model, thinking_level: old.thinking_level, tools: old.tools });
      const toolsChanged = config.tools.includes("worker") !== old.tools.includes("worker");
      const toolsOnly = toolsChanged && config.model === old.model && config.thinking_level === old.thinking_level;
      const discovered = toolsOnly ? undefined
        : await discoverWorkerProvider(config, providerObservers(command.huddleId, () => huddle, config), huddle.provider);
      await huddle.conversation.commit(async (tx) => {
        const live = await tx.doc(LiveDoc, huddle.conversation.id);
        const inbox = await tx.doc(InboxDoc, huddle.conversation.id);
        if (live.run || live.compactions?.length || inbox.items.length) throw new CommandError("busy", "Huddle is busy");
        await configureAgent(tx, huddle.conversation.id, {
          ...(toolsChanged ? agentToolConfig(huddle.workspace, config) : {}),
          ...(toolsOnly ? {} : { model: { provider: huddle.provider, modelId: config.model }, thinkingLevel: config.thinking_level }),
        });
      }, context);
      if (discovered) {
        huddle.workspace.models.setProvider(discovered.provider);
        huddle.advertisedThinkingLevels = discovered.advertisedThinkingLevels;
      }
      if (config.model !== old.model) huddle.rateLimits = undefined;
      huddle.config = config;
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
      huddle.autoSendInterrupted = true;
      await huddle.conversation.abort(context);
      await emit({ id: command.id, ok: true });
      return;
    }
    if (command.method === "continue") {
      const conversation = huddle.conversation;
      const { submissionId, replay } = await conversation.commit(async (tx) => {
        // A replay must succeed even if that retry has already finished.
        const existing = await tx.submissionByRequest(conversation.id, command.requestId!);
        if (existing?.type === "continue") return { submissionId: existing.id, replay: true };
        if (existing) throw new CommandError("invalid_request", "Request ID already in use");
        const live = await tx.doc(LiveDoc, conversation.id);
        if (live.run) throw new ConversationBusy(conversation.id);
        if (live.runFailure?.reason !== "model_error" || String(live.runFailure.taskId) !== command.failureId) {
          throw new CommandError("stale_failure", "That failed run is no longer available to continue");
        }
        const submissionId = await conversation.admit(tx, { type: "continue", requestId: command.requestId });
        return { submissionId, replay: false };
      }, context);
      if (!replay) huddle.autoSendInterrupted = false;
      await emit({ id: command.id, ok: true, submissionId: String(submissionId) });
      return;
    }
    if (command.tone !== undefined) {
      const { id, tone } = await submitWithTone(huddle.conversation, command.requestId!, command.content!, command.tone);
      huddle.autoSendInterrupted = false;
      await emit({ id: command.id, ok: true, submissionId: String(id), tone });
      return;
    }
    // Durable deduplicates before checking whether the conversation is busy or idle.
    // A replay of an admitted steer must still succeed after the run has ended.
    const submission = await huddle.conversation.submit({
      type: "input", content: command.content!, requestId: command.requestId,
      ...(command.method === "steer" ? { whenBusy: "steer", whenIdle: "reject" } : { whenBusy: "reject" }),
    }, context);
    if (command.method === "submit") huddle.autoSendInterrupted = false;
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
    const readsHistory = command.method === "history_preview" || command.method === "shared_transcript";
    const project = readsHistory ? command.workspaceKey : command.config && workspaceKey(command.config);
    if (project && (command.method === "activate" || command.method === "release" || readsHistory || command.method === "tool_result" || command.method === "fork")) {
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
