import { mkdir, stat } from "node:fs/promises";
import { resolve, join, isAbsolute } from "node:path";
import { BACKGROUND_CONTEXT, withAbortSignal } from "@earendil-works/chord/context";
import { OutputBuffer } from "@earendil-works/chord/output";
import { Harness, createRegistry, configure as configureAgent, LiveDoc, InboxDoc, ConversationBusy, ConversationIdle, type Conversation, type ConversationWatch, type EntryId } from "@earendil-works/pi-durable";
import type { ModelThinkingLevel } from "@earendil-works/pi-ai";
import { estimateContextTokens } from "@earendil-works/pi-ai/utils/estimate";
import { NodeExecutionEnv } from "@earendil-works/pi-durable/env/node";
import { createReadTool, createBashTool, createEditTool, createWriteTool } from "@earendil-works/pi-durable/tools";
import { openSqliteStorage } from "./sqlite.ts";
import { createWorkerModels, defaultModelConfig, providerId, ProviderConfigurationError } from "./provider.ts";
import { historyPreview } from "./history.ts";
import { snapshot, type RateLimits, type RateLimitWindow, type State } from "./state.ts";

// stdout belongs exclusively to the private protocol, including dependency console calls.
console.log = console.info = console.debug = (...args: unknown[]) => console.error(...args);
const context = BACKGROUND_CONTEXT;
const shellShutdown = new AbortController();
const MAX_FRAME = 8 * 1024 * 1024;
const dataDir = process.env.ENGINE_DATA_DIR ? resolve(process.env.ENGINE_DATA_DIR) : undefined;
const huddles = new Map<string, Huddle>();
const lanes = new Map<string, Promise<unknown>>();
const pending = new Set<Promise<void>>();
let closing = false;
let outputBytes = 0;
let outputTail: Promise<void> = Promise.resolve();
let shutdownPromise: Promise<void> | undefined;

class CommandError extends Error {
  constructor(readonly code: string, message: string) { super(message); }
}

type Config = {
  provider: string;
  model: string;
  base_url: string;
  cwd: string;
  project_name?: string;
  tools: string[];
  skills: string[];
  mode: "mini" | "normal";
  system_prompt: string;
  thinking_level: ModelThinkingLevel;
};
type Command = {
  id: string;
  method: "preview" | "prepare" | "activate" | "release" | "configure" | "submit" | "steer" | "interrupt" | "tool_result" | "history_preview" | "shell";
  private?: boolean;
  huddleId: string;
  cwd?: string;
  config?: Config;
  content?: string;
  requestId?: string;
  entryId?: string;
};
type Huddle = {
  harness: Harness;
  storage: Awaited<ReturnType<typeof openSqliteStorage>>;
  root: Conversation;
  watch: ConversationWatch;
  state: State;
  config: Config;
  catalog: { models: Awaited<ReturnType<typeof createWorkerModels>> };
  contextEstimate?: { tail: EntryId; tokens: Promise<number | undefined> };
  rateLimits?: RateLimits;
};
const thinkingLevels: readonly ModelThinkingLevel[] = ["off", "minimal", "low", "medium", "high", "xhigh", "max"];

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
    const tokens = huddle.root.context(context, { at: tail })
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
  const { provider, model } = huddle.config;
  const contextWindow = huddle.catalog.models.getModel(provider, model)?.contextWindow;
  const usage = contextWindow && tokens !== undefined ? { tokens, contextWindow } : undefined;
  huddle.state = snapshot(view, usage);
  if (huddle.rateLimits?.model === model) huddle.state.rateLimits = huddle.rateLimits;
  if (huddle.state.error) huddle.state.error = safeError(new Error(huddle.state.error));
  await emit({ event: "state", huddleId, state: huddle.state });
}

function observeRateLimits(huddleId: string, huddle: Huddle | undefined, model: string, windows: RateLimitWindow[]): void {
  if (!huddle || huddles.get(huddleId) !== huddle || huddle.config.model !== model) return;
  huddle.rateLimits = { model, windows };
  void publish(huddleId, huddle).catch(() => { void shutdown(1); });
}

async function activate(command: Command): Promise<Huddle> {
  const config = command.config!;
  let huddle: Huddle | undefined;
  const models = await createWorkerModels(config, (windows) => observeRateLimits(command.huddleId, huddle, config.model, windows));
  const existing = huddles.get(command.huddleId);
  if (existing) {
    requireSameConfig(existing, config);
    await publish(command.huddleId, existing);
    return existing;
  }
  if (!dataDir) throw new CommandError("configuration", "ENGINE_DATA_DIR is required");
  const directory = join(dataDir, command.huddleId);
  await mkdir(directory, { recursive: true, mode: 0o700 });
  const storage = await openSqliteStorage(join(directory, "agent.sqlite"));
  let harness: Harness | undefined;
  try {
    const registry = createRegistry();
    const tools = [createReadTool(), createBashTool(), createEditTool(), createWriteTool()];
    const workerTools = { name: "worker-tools", tools };
    registry.install(workerTools);
    const catalog = { models };
    harness = await Harness.open(storage, {
      models: () => catalog.models,
      registry,
      env: ({ cwd }) => new NodeExecutionEnv({ cwd: cwd ?? config.cwd }),
      onReport(report) {
        // Reports can include prompts or credentials in provider errors. Only log fixed categories.
        console.error(`Durable report: ${report.kind}`);
      },
    }, context);
    const agent = {
      model: { provider: config.provider, modelId: config.model },
      thinkingLevel: config.thinking_level,
      extensions: config.tools.length ? [workerTools] : [],
      tools: tools.filter((tool) => config.tools.includes(tool.name)), cwd: config.cwd,
      // pi-durable renders instructions as its tagged system-prompt section.
      // Empty means no custom prompt, not an empty tagged section.
      instructions: config.system_prompt || null,
    };
    const root = await harness.root(context, { agent });
    // The huddle store is authoritative after a crash between worker and store commits.
    // Reconcile before scheduling any recovered work, without replacing conversation history.
    await root.configure(agent, context);
    const watch = await root.watch(context, { min: 200, max: 200 });
    const active: Huddle = { harness, storage, root, watch, state: snapshot(watch.value), config, catalog };
    huddle = active;
    huddles.set(command.huddleId, active);
    // Initial state must be delivered before the activate reply and before resuming lost work.
    await publish(command.huddleId, active);
    watch.start(async (call) => {
      if (call.kind === "value") await publish(command.huddleId, active);
    });
    void watch.closed.then(async (end) => {
      if (!closing && (end.kind === "failed" || end.kind === "listener_error")) {
        active.state = { ...active.state, status: "failed", error: "Durable huddle watch failed" };
        await emit({ event: "state", huddleId: command.huddleId, state: active.state });
        // Go must invalidate its activation cache too. A clean worker restart
        // lets the next activation rebuild every failed watch from storage.
        void shutdown(1);
      }
    }).catch(() => { void shutdown(1); });
    harness.resume();
    return active;
  } catch (error) {
    huddles.delete(command.huddleId);
    if (harness) await harness.close(context).catch(() => {});
    else await storage.close(context).catch(() => {});
    throw error;
  }
}

function parseConfig(input: unknown): Config {
  if (!input || typeof input !== "object" || Array.isArray(input)) throw new CommandError("configuration", "config is required");
  const value = input as Record<string, unknown>;
  const keys = ["provider", "model", "base_url", "cwd", "project_name", "tools", "skills", "mode", "system_prompt", "thinking_level"];
  if (Object.keys(value).some((key) => !keys.includes(key))) throw new CommandError("configuration", "Unknown config field");
  for (const key of ["provider", "model", "base_url", "cwd", "system_prompt", "thinking_level"]) {
    if (typeof value[key] !== "string" || (value[key] as string).includes("\0")) throw new CommandError("configuration", `Invalid ${key}`);
  }
  if (value.provider !== providerId || !thinkingLevels.includes(value.thinking_level as ModelThinkingLevel)) throw new CommandError("configuration", "Unsupported provider or thinking level");
  if (!(value.model as string).trim() || !isAbsolute(value.cwd as string)) throw new CommandError("configuration", "Model and absolute cwd are required");
  const project = value.project_name;
  if (project !== undefined && (typeof project !== "string" || !project.length || project.length > 64 || /[^A-Za-z0-9._-]/.test(project))) {
    throw new CommandError("configuration", "Invalid project_name");
  }
  let url: URL;
  try { url = new URL(value.base_url as string); } catch { throw new CommandError("configuration", "Invalid base_url"); }
  if (!["http:", "https:"].includes(url.protocol) || url.username || url.password || url.search || url.hash) throw new CommandError("configuration", "base_url must be an HTTP(S) URL without credentials, query, or fragment");
  if (!Array.isArray(value.tools) || value.tools.some((tool) => !["read", "bash", "edit", "write"].includes(tool))) {
    throw new CommandError("configuration", "tools must be an array containing only read, bash, edit, write");
  }
  if (new Set(value.tools).size !== value.tools.length) throw new CommandError("configuration", "Duplicate tools are not supported");
  const mode = value.mode === undefined ? "mini" : value.mode;
  if (mode !== "mini" && mode !== "normal") throw new CommandError("configuration", "Invalid mode");
  // The server resolves the skills at start and includes their catalog in system_prompt.
  if (!Array.isArray(value.skills) || value.skills.some((name) => typeof name !== "string" || name.length > 64 || !/^[a-z0-9]+(-[a-z0-9]+)*$/.test(name))) {
    throw new CommandError("configuration", "skills must be an array of valid skill names");
  }
  if (new Set(value.skills).size !== value.skills.length) throw new CommandError("configuration", "Duplicate skills are not supported");
  if (value.skills.length && (mode !== "normal" || !value.tools.includes("read"))) {
    throw new CommandError("configuration", "Skills require normal mode and the read tool");
  }
  return Object.fromEntries(keys.map((key) => [key, key === "mode" ? mode : value[key]])) as Config;
}

function requireSameConfig(huddle: Huddle, config: Config): void {
  if (JSON.stringify(huddle.config) !== JSON.stringify(config)) throw new CommandError("configuration", "Huddle config differs from active config");
}

function parse(input: unknown): Command {
  if (!input || typeof input !== "object") throw new CommandError("invalid_request", "Expected a command object");
  const value = input as Record<string, unknown>;
  if (typeof value.id !== "string" || !value.id || value.id.length > 1024) throw new CommandError("invalid_request", "A bounded string id is required");
  if (value.method !== "preview" && (typeof value.huddleId !== "string" || !/^[A-Za-z0-9][A-Za-z0-9_-]{0,127}$/.test(value.huddleId))) {
    throw new CommandError("invalid_request", "Invalid huddleId");
  }
  if (value.method !== "preview" && value.method !== "prepare" && value.method !== "activate" && value.method !== "release" && value.method !== "configure" && value.method !== "submit" && value.method !== "steer" && value.method !== "interrupt" && value.method !== "tool_result" && value.method !== "history_preview" && value.method !== "shell") throw new CommandError("method_not_found", "Unknown worker method");
  for (const key of ["cwd", "content", "requestId", "entryId"]) {
    if (value[key] !== undefined && typeof value[key] !== "string") throw new CommandError("invalid_request", `${key} must be a string`);
  }
  if (typeof value.cwd === "string" && (!isAbsolute(value.cwd) || value.cwd.includes("\0"))) throw new CommandError("invalid_request", "cwd must be an absolute path");
  if (value.method === "preview") {
    if (typeof value.cwd !== "string") throw new CommandError("invalid_request", "cwd is required");
  } else if (value.method !== "history_preview") {
    value.config = parseConfig(value.config);
  }
  if (value.method === "tool_result" && typeof value.entryId !== "string") throw new CommandError("invalid_request", "entryId is required");
  if ((value.method === "submit" || value.method === "steer" || value.method === "shell") && (typeof value.content !== "string" || !value.content.trim())) throw new CommandError("invalid_request", "Nonempty content is required");
  if (value.method === "shell" && value.private !== undefined && typeof value.private !== "boolean") throw new CommandError("invalid_request", "private must be a boolean");
  if (typeof value.requestId === "string" && (!value.requestId || value.requestId.length > 1024)) throw new CommandError("invalid_request", "Invalid requestId");
  return value as Command;
}

async function runShell(huddle: Huddle, script: string, isPrivate: boolean): Promise<string> {
  if (!huddle.config.tools.includes("bash")) throw new CommandError("bash_disabled", "Enable the Bash tool to run shell commands");
  await huddle.root.commit(async (tx) => {
    const live = await tx.doc(LiveDoc, huddle.root.id);
    const inbox = await tx.doc(InboxDoc, huddle.root.id);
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
  await huddle.root.submit({ type: "write", entry: {
    kind: "pwk.shell",
    model: [{ role: "user", content: `User ran this shell command:\n${content}`, timestamp: Date.now() }],
    data: { content },
  } }, context);
  return "";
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
      await createWorkerModels(command.config!);
      await emit({ id: command.id, ok: true });
      return;
    }
    if (command.method === "activate") {
      await activate(command);
      await emit({ id: command.id, ok: true });
      return;
    }
    const huddle = huddles.get(command.huddleId);
    if (command.method === "history_preview") {
      if (huddle) {
        await emit({ id: command.id, ok: true, historyPreview: await historyPreview(huddle.storage) });
        return;
      }
      if (!dataDir) throw new CommandError("configuration", "ENGINE_DATA_DIR is required");
      const path = join(dataDir, command.huddleId, "agent.sqlite");
      try { await stat(path); }
      catch (error) {
        if ((error as NodeJS.ErrnoException).code !== "ENOENT") throw error;
        await emit({ id: command.id, ok: true, historyPreview: {} });
        return;
      }
      // Open only existing storage. Unlike activation, this does not load
      // providers, configure the conversation, or resume any pending work.
      const storage = await openSqliteStorage(path, false);
      let preview;
      try { preview = await historyPreview(storage); }
      finally { await storage.close(context); }
      await emit({ id: command.id, ok: true, historyPreview: preview });
      return;
    }
    if (command.method === "release") {
      if (huddle) {
        requireSameConfig(huddle, command.config!);
        // Per-huddle command lanes exclude new submissions while this transaction
        // checks durable work, then the watch and harness are closed.
        await huddle.root.commit(async (tx) => {
          const live = await tx.doc(LiveDoc, huddle.root.id);
          const inbox = await tx.doc(InboxDoc, huddle.root.id);
          if (live.run || inbox.items.length) throw new CommandError("busy", "Huddle is busy");
        }, context);
        await huddle.watch.stop();
        await huddle.harness.close(context);
        huddles.delete(command.huddleId);
      }
      await emit({ id: command.id, ok: true });
      return;
    }
    if (!huddle) throw new CommandError("not_active", "Activate the huddle first");
    if (command.method === "configure") {
      const config = command.config!;
      requireSameConfig(huddle, { ...config, model: huddle.config.model, thinking_level: huddle.config.thinking_level });
      const models = await createWorkerModels(config, (windows) => observeRateLimits(command.huddleId, huddle, config.model, windows));
      await huddle.root.commit(async (tx) => {
        const live = await tx.doc(LiveDoc, huddle.root.id);
        const inbox = await tx.doc(InboxDoc, huddle.root.id);
        if (live.run || inbox.items.length) throw new CommandError("busy", "Huddle is busy");
        await configureAgent(tx, huddle.root.id, {
          model: { provider: config.provider, modelId: config.model },
          thinkingLevel: config.thinking_level,
        });
      }, context);
      huddle.catalog.models = models;
      if (config.model !== huddle.config.model) huddle.rateLimits = undefined;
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
    if (command.method === "tool_result") {
      const entryId = command.entryId!;
      const numericId = Number(entryId);
      if (!/^[1-9][0-9]*$/.test(entryId) || !Number.isSafeInteger(numericId)) {
        throw new CommandError("not_found", "Tool result not found");
      }
      const toolResult = await huddle.root.commit(async (tx) => {
        // tx.entry spans the durable store even inside root.commit. Verify visibility
        // explicitly; child/sibling tool output must never leak into the root.
        const entry = await tx.entry(numericId as EntryId);
        if (!entry || entry.kind !== "pi.tool-result" || entry.conversationId !== huddle.root.id) {
          throw new CommandError("not_found", "Tool result not found");
        }
        const result = Array.isArray(entry.model) ? entry.model.find((model) => model && typeof model === "object" && !Array.isArray(model) && model.role === "toolResult") : undefined;
        if (!result || result.role !== "toolResult" || typeof result.toolCallId !== "string" ||
            typeof result.toolName !== "string" || typeof result.isError !== "boolean" || !Array.isArray(result.content) ||
            result.content.some((block: unknown) => !block || typeof block !== "object" || Array.isArray(block) || !("type" in block) || typeof block.type !== "string")) {
          throw new CommandError("not_found", "Tool result not found");
        }
        return { entryId: String(entry.id), callId: result.toolCallId, name: result.toolName, content: result.content, isError: result.isError };
      }, context);
      const frame = { id: command.id, ok: true, toolResult };
      // Reject oversized results before emit's fatal protocol guard. Drain queued
      // output so a valid large reply does not overflow the aggregate queue either.
      const bytes = Buffer.byteLength(JSON.stringify(frame)) + 1;
      if (bytes > MAX_FRAME) {
        throw new CommandError("result_too_large", "Tool result exceeds the worker response limit");
      }
      while (outputBytes + bytes > MAX_FRAME) await outputTail;
      await emit(frame);
      return;
    }
    if (command.method === "interrupt") {
      await huddle.root.abort(context);
      await emit({ id: command.id, ok: true });
      return;
    }
    // Durable deduplicates before checking whether the conversation is busy or idle.
    // A replay of an admitted steer must still succeed after the run has ended.
    const submission = await huddle.root.submit({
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
  const previous = lanes.get(command.huddleId) ?? Promise.resolve();
  const operation = previous.catch(() => {}).then(() => execute(command));
  lanes.set(command.huddleId, operation);
  track(operation.finally(() => { if (lanes.get(command.huddleId) === operation) lanes.delete(command.huddleId); }));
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
  process.stdin.pause();
  shutdownPromise = (async () => {
    const deadline = setTimeout(() => { console.error("Worker shutdown timed out"); process.exit(1); }, 15000);
    deadline.unref();
    await Promise.allSettled([...pending]);
    await Promise.allSettled([...huddles.values()].map(async ({ harness, watch }) => {
      await harness.close(context);
      await watch.stop();
    }));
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
