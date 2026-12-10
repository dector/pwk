import { mkdir, stat } from "node:fs/promises";
import { resolve, join, isAbsolute } from "node:path";
import { BACKGROUND_CONTEXT, withAbortSignal } from "@earendil-works/chord/context";
import { OutputBuffer } from "@earendil-works/chord/output";
import { Harness, createRegistry, configure as configureAgent, defineDoc, LiveDoc, InboxDoc, ROOT_CONVERSATION_ID, ConversationBusy, ConversationIdle, type Conversation, type ConversationCreateOptions, type ConversationId, type ConversationWatch, type EntryId, type Storage } from "@earendil-works/pi-durable";
import type { ModelThinkingLevel } from "@earendil-works/pi-ai";
import { createModels } from "@earendil-works/pi-ai/models";
import { estimateContextTokens } from "@earendil-works/pi-ai/utils/estimate";
import { NodeExecutionEnv } from "@earendil-works/pi-durable/env/node";
import { createReadTool, createBashTool, createEditTool, createWriteTool } from "@earendil-works/pi-durable/tools";
import { openSqliteStorage, openSqliteWorkspace } from "./sqlite.ts";
import { PromptQueue, readQueueCounts } from "./prompt-queue.ts";
import { discoverWorkerProvider, defaultModelConfig, providerId, ProviderConfigurationError, thinkingLevels } from "./provider.ts";
import { historyPreviewWithMessagePresence } from "./history.ts";
import { forkPoint } from "./fork.ts";
import { snapshot, type RateLimits, type RateLimitWindow, type State } from "./state.ts";
import { DelegationBridge } from "./delegation.ts";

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
const tools = [createReadTool(), createBashTool(), createEditTool(), createWriteTool()];
const delegation = new DelegationBridge(emit);
const Bindings = defineDoc<{ ids: Record<string, ConversationId> }>({
  kind: "pwk.huddles", version: 1, scope: "session", initial: () => ({ ids: {} }),
  checkpointWhen: (_value, _ops, info) => info.deltasSinceBase >= 32,
});
const bindingKey = (huddleId: string) => `huddle:${huddleId}`;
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
  project_uuid?: string;
  tools: string[];
  skills: string[];
  mode: "mini" | "normal";
  system_prompt: string;
  thinking_level: ModelThinkingLevel;
};
type Command = {
  id: string;
  method: "preview" | "prepare" | "activate" | "release" | "configure" | "submit" | "steer" | "interrupt" | "tool_result" | "history_preview" | "shell" | "fork" | "prompt_queue" | "queue_counts" | "delegation_result";
  private?: boolean;
  huddleId: string;
  cwd?: string;
  config?: Config;
  content?: string;
  requestId?: string;
  entryId?: string;
  role?: "user" | "assistant";
  destinationId?: string;
  projectUuid?: string;
  queueProjects?: Record<string, string[]>;
  queueOffset?: number;
  queueItemId?: string;
  queueVersion?: number;
  queueSend?: boolean;
  queueRecall?: boolean;
  recoveryConfigs?: Record<string, unknown>;
  delegation?: { output: string; isError: boolean; childUid?: string };
};
type Workspace = {
  harness: Harness;
  storage: Storage;
  promptQueue?: PromptQueue;
  models: ReturnType<typeof createModels>;
  huddleIds: Map<ConversationId, string>;
  workerTools: { name: string; tools: [...typeof tools, ReturnType<DelegationBridge["tool"]>] };
  resumed: boolean;
};
type Huddle = {
  workspace: Workspace;
  conversation: Conversation;
  provider: string;
  watch: ConversationWatch;
  state: State;
  config: Config;
  contextEstimate?: { tail: EntryId; tokens: Promise<number | undefined> };
  rateLimits?: RateLimits;
  advertisedThinkingLevels: ModelThinkingLevel[];
};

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

function workspaceDirectory(huddleId: string, projectUuid?: string): string {
  if (!dataDir) throw new CommandError("configuration", "ENGINE_DATA_DIR is required");
  return projectUuid ? join(dataDir, "projects", projectUuid) : join(dataDir, huddleId);
}

async function openWorkspace(huddleId: string, config: Config): Promise<Workspace> {
  const directory = workspaceDirectory(huddleId, config.project_uuid);
  await mkdir(directory, { recursive: true, mode: 0o700 });
  const { storage, database } = await openSqliteWorkspace(join(directory, "agent.sqlite"));
  const promptQueue = config.project_uuid ? new PromptQueue(database) : undefined;
  const registry = createRegistry();
  const huddleIds = new Map<ConversationId, string>();
  const workerTools: Workspace["workerTools"] = {
    name: "worker-tools", tools: [...tools, delegation.tool((id) => huddleIds.get(id))],
  };
  registry.install(workerTools);
  const models = createModels();
  try {
    await promptQueue?.initialize();
    const harness = await Harness.open(storage, {
      models,
      registry,
      env: ({ cwd }) => cwd !== undefined ? new NodeExecutionEnv({ cwd }) :
        config.project_uuid ? undefined : new NodeExecutionEnv({ cwd: config.cwd }),
      onReport(report) {
        // Reports can include prompts or credentials in provider errors. Only log fixed categories.
        console.error(`Durable report: ${report.kind}`);
      },
    }, context);
    return { harness, storage, promptQueue, models, huddleIds, workerTools, resumed: false };
  } catch (error) {
    await storage.close(context).catch(() => {});
    throw error;
  }
}

// Durable checkpoints reference this stable, per-huddle provider identity.
const providerKey = (id: string, config: Config) => config.project_uuid ? `pwk:${id}` : config.provider;

function agentConfig({ workerTools }: Workspace, config: Config, provider: string) {
  return {
    model: { provider, modelId: config.model },
    thinkingLevel: config.thinking_level,
    extensions: config.tools.length ? [workerTools] : [],
    tools: workerTools.tools.filter((tool) => config.tools.includes(tool.name)), cwd: config.cwd,
    // Empty means no custom prompt, not an empty tagged section.
    instructions: config.system_prompt || null,
  };
}

async function openHuddle(workspace: Workspace, id: string, config: Config): Promise<Huddle> {
  const { harness } = workspace;
  const provider = providerKey(id, config);
  let huddle: Huddle | undefined;
  const discovered = await discoverWorkerProvider(config, (windows) => observeRateLimits(id, huddle, config, windows), provider);
  const agent = agentConfig(workspace, config, provider);
  let conversation: Conversation;
  const boundId = config.project_uuid ? (await harness.snapshot(Bindings, context))?.ids[bindingKey(id)] : ROOT_CONVERSATION_ID;
  if (boundId !== undefined) {
    const stored = await harness.conversation(boundId, context);
    if (!stored && config.project_uuid) throw new CommandError("configuration", "Project conversation binding is missing its conversation");
    conversation = stored ?? await harness.root(context, { agent });
    // Reconcile the authoritative server config before scheduling recovered work.
    if (stored) await conversation.configure(agent, context);
  } else {
    // The project lane serializes lookup and creation. No table reads in init:
    // the session document and independent conversation commit atomically.
    conversation = await harness.createConversation({ ownership: { kind: "ownerless" }, agent, async init(tx, conversationId) {
      const bindings = await tx.doc(Bindings);
      bindings.ids[bindingKey(id)] = conversationId;
    } }, context);
  }
  const watch = await conversation.watch(context, { min: 200, max: 200 });
  workspace.huddleIds.set(conversation.id, id);
  workspace.models.setProvider(discovered.provider);
  huddle = {
    workspace, conversation, provider, watch, state: snapshot(watch.value, undefined, Boolean(config.project_uuid)), config,
    advertisedThinkingLevels: discovered.advertisedThinkingLevels,
  };
  return huddle;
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

async function recoveryIds(workspace: Workspace): Promise<string[]> {
  const { harness } = workspace;
  const { tasks, submissions } = await harness.inspect(context);
  const bindings = await harness.snapshot(Bindings, context);
  const ids = new Map(Object.entries(bindings?.ids ?? {}).map(([key, id]) => [id, key.slice("huddle:".length)]));
  const live = new Set([...tasks.map(({ record }) => record.conversationId), ...submissions.map(({ conversationId }) => conversationId)]);
  return [...live].map((id) => {
    const huddleId = ids.get(id);
    if (!huddleId) throw new CommandError("configuration", "Unbound project conversation has unfinished work");
    return huddleId;
  });
}

async function activate(command: Command): Promise<string[]> {
  const { huddleId, config } = command as Command & { config: Config };
  const existing = huddles.get(huddleId);
  if (existing) {
    requireSameConfig(existing, config);
    await publish(huddleId, existing);
    return [];
  }
  const uuid = config.project_uuid;
  let workspace = uuid ? projects.get(uuid) : undefined;
  if (!workspace) {
    workspace = await openWorkspace(huddleId, config);
    if (uuid) projects.set(uuid, workspace);
  }
  const staged = new Map<string, Huddle>();
  try {
    if (uuid && !workspace.resumed) {
      // resume() is session-wide, including queued submissions. Stage every
      // affected huddle with its own authoritative config before enabling it.
      const others = (await recoveryIds(workspace)).filter((id) => id !== huddleId);
      const missing = others.filter((id) => !Object.hasOwn(command.recoveryConfigs ?? {}, id));
      if (missing.length) return missing;
      for (const id of others) {
        const saved = parseConfig(command.recoveryConfigs![id]);
        if (saved.project_uuid !== uuid) throw new CommandError("configuration", "Invalid project recovery route");
        try { staged.set(id, await openHuddle(workspace, id, saved)); }
        catch (error) {
          if (error instanceof ProviderConfigurationError) {
            throw new ProviderConfigurationError(`Cannot recover huddle ${id}: ${error.message}`);
          }
          throw error;
        }
      }
    }
    staged.set(huddleId, await openHuddle(workspace, huddleId, config));
    for (const [id, huddle] of staged) await startWatch(id, huddle);
    if (!workspace.resumed) {
      workspace.harness.resume();
      workspace.resumed = true;
    }
    return [];
  } catch (error) {
    for (const [id, huddle] of staged) {
      await huddle.watch.stop().catch(() => {});
      huddles.delete(id);
      workspace.huddleIds.delete(huddle.conversation.id);
      workspace.models.deleteProvider(huddle.provider);
    }
    if (!uuid) await workspace.harness.close(context).catch(() => {});
    throw error;
  }
}

function parseConfig(input: unknown): Config {
  if (!input || typeof input !== "object" || Array.isArray(input)) throw new CommandError("configuration", "config is required");
  const value = input as Record<string, unknown>;
  const keys = ["provider", "model", "base_url", "cwd", "project_name", "project_uuid", "tools", "skills", "mode", "system_prompt", "thinking_level"];
  if (Object.keys(value).some((key) => !keys.includes(key))) throw new CommandError("configuration", "Unknown config field");
  for (const key of ["provider", "model", "base_url", "cwd", "system_prompt", "thinking_level"]) {
    if (typeof value[key] !== "string" || (value[key] as string).includes("\0")) throw new CommandError("configuration", `Invalid ${key}`);
  }
  if (value.provider !== providerId || !thinkingLevels.includes(value.thinking_level as ModelThinkingLevel)) throw new CommandError("configuration", "Unsupported provider or thinking level");
  if (!(value.model as string).trim() || !isAbsolute(value.cwd as string)) throw new CommandError("configuration", "Model and absolute cwd are required");
  validateProjectUUID(value.project_uuid);
  const project = value.project_name;
  if (project !== undefined && (typeof project !== "string" || !project.length || project.length > 64 || /[^A-Za-z0-9._-]/.test(project))) {
    throw new CommandError("configuration", "Invalid project_name");
  }
  let url: URL;
  try { url = new URL(value.base_url as string); } catch { throw new CommandError("configuration", "Invalid base_url"); }
  if (!["http:", "https:"].includes(url.protocol) || url.username || url.password || url.search || url.hash) throw new CommandError("configuration", "base_url must be an HTTP(S) URL without credentials, query, or fragment");
  if (!Array.isArray(value.tools) || value.tools.some((tool) => !["read", "bash", "edit", "write", "worker"].includes(tool))) {
    throw new CommandError("configuration", "tools must be an array containing only read, bash, edit, write, worker");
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

function validateProjectUUID(value: unknown): void {
  if (value !== undefined && (typeof value !== "string" || value.length !== 36 || !/^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/.test(value))) {
    throw new CommandError("configuration", "Invalid project UUID; expected a canonical lowercase UUIDv4");
  }
}

function requireSameConfig(huddle: Huddle, config: Config): void {
  if (JSON.stringify(huddle.config) !== JSON.stringify(config)) throw new CommandError("configuration", "Huddle config differs from active config");
}

function validHuddleId(value: unknown): value is string {
  return typeof value === "string" && /^[A-Za-z0-9][A-Za-z0-9_-]{0,127}$/.test(value);
}

function parse(input: unknown): Command {
  if (!input || typeof input !== "object") throw new CommandError("invalid_request", "Expected a command object");
  const value = input as Record<string, unknown>;
  if (typeof value.id !== "string" || !value.id || value.id.length > 1024) throw new CommandError("invalid_request", "A bounded string id is required");
  if (value.method === "queue_counts") {
    const projects = value.queueProjects;
    if (!projects || typeof projects !== "object" || Array.isArray(projects)) throw new CommandError("invalid_request", "Expected queue projects");
    for (const [uuid, ids] of Object.entries(projects)) {
      validateProjectUUID(uuid);
      if (!Array.isArray(ids) || ids.some((id) => !validHuddleId(id))) throw new CommandError("invalid_request", "Invalid queue project huddles");
    }
    return value as Command;
  }
  if (value.method !== "preview" && !validHuddleId(value.huddleId)) {
    throw new CommandError("invalid_request", "Invalid huddleId");
  }
  if (value.method === "delegation_result") {
    const result = value.delegation as Command["delegation"];
    if (typeof value.requestId !== "string" || !result || typeof result.output !== "string" || typeof result.isError !== "boolean" ||
        (result.childUid !== undefined && !validHuddleId(result.childUid))) throw new CommandError("invalid_request", "Invalid delegation result");
    return value as Command;
  }
  if (value.method !== "preview" && value.method !== "prepare" && value.method !== "activate" && value.method !== "release" && value.method !== "configure" && value.method !== "submit" && value.method !== "steer" && value.method !== "interrupt" && value.method !== "tool_result" && value.method !== "history_preview" && value.method !== "shell" && value.method !== "fork" && value.method !== "prompt_queue") throw new CommandError("method_not_found", "Unknown worker method");
  for (const key of ["cwd", "content", "requestId", "entryId"]) {
    if (value[key] !== undefined && typeof value[key] !== "string") throw new CommandError("invalid_request", `${key} must be a string`);
  }
  if (typeof value.cwd === "string" && (!isAbsolute(value.cwd) || value.cwd.includes("\0"))) throw new CommandError("invalid_request", "cwd must be an absolute path");
  if (value.method === "preview") {
    if (typeof value.cwd !== "string") throw new CommandError("invalid_request", "cwd is required");
  } else if (value.method === "history_preview" || value.method === "prompt_queue") {
    validateProjectUUID(value.projectUuid);
  } else {
    value.config = parseConfig(value.config);
  }
  if (value.method === "tool_result" && typeof value.entryId !== "string") throw new CommandError("invalid_request", "entryId is required");
  if (value.method === "fork" && (typeof value.entryId !== "string" || parseEntryId(value.entryId) === undefined ||
      (value.role !== "user" && value.role !== "assistant") || typeof value.destinationId !== "string" ||
      !/^fork-[a-z2-9]{10}$/.test(value.destinationId) || value.destinationId === value.huddleId)) {
    throw new CommandError("invalid_request", "Invalid fork selection or destination");
  }
  if ((value.method === "submit" || value.method === "steer" || value.method === "shell") && (typeof value.content !== "string" || !value.content.trim())) throw new CommandError("invalid_request", "Nonempty content is required");
  if (value.method === "shell" && value.private !== undefined && typeof value.private !== "boolean") throw new CommandError("invalid_request", "private must be a boolean");
  if (typeof value.requestId === "string" && (!value.requestId || value.requestId.length > 1024)) throw new CommandError("invalid_request", "Invalid requestId");
  if (value.method === "prompt_queue") {
    const invalidPrompt = value.content !== undefined && (typeof value.content !== "string" || !value.content.trim() || /^[!/]/.test(value.content.trim()));
    const invalidItem = value.queueItemId !== undefined && (typeof value.queueItemId !== "string" || !value.queueItemId.trim() || value.queueItemId.length > 256);
    const change = value.queueItemId !== undefined && (value.queueSend === true || value.queueRecall === true || value.content !== undefined);
    const invalidVersion = change && (typeof value.queueVersion !== "number" || !Number.isSafeInteger(value.queueVersion) || value.queueVersion < 1);
    if (!value.projectUuid || invalidPrompt || invalidItem || invalidVersion ||
        (value.queueItemId === undefined && ((value.requestId === undefined) !== (value.content === undefined))) ||
        (value.queueSend === true && (value.queueItemId === undefined || value.content !== undefined)) ||
        (value.queueRecall !== undefined && (value.queueRecall !== true || value.queueItemId === undefined ||
          value.queueSend === true || value.content !== undefined || typeof value.requestId !== "string"))) {
      throw new CommandError("invalid_request", "Invalid prompt queue request");
    }
    if (value.queueOffset !== undefined && (typeof value.queueOffset !== "number" || !Number.isSafeInteger(value.queueOffset) ||
        value.queueOffset < 0 || value.requestId !== undefined || value.queueItemId !== undefined)) {
      throw new CommandError("invalid_request", "Invalid queue offset");
    }
  }
  return value as Command;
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

async function readConversation<T>(id: string, uuid: string | undefined, read: (storage: Storage, conversationId: ConversationId) => Promise<T>): Promise<T | undefined> {
  const huddle = huddles.get(id);
  if (huddle) {
    if (huddle.config.project_uuid !== uuid) throw new CommandError("configuration", "Huddle route differs from active route");
    return read(huddle.workspace.storage, huddle.conversation.id);
  }
  async function readExisting(storage: Storage) {
    if (!uuid) return read(storage, ROOT_CONVERSATION_ID);
    const record = await storage.findDocument({ kind: Bindings.definition.kind, scope: { kind: "session" } }, "current", context);
    if (!record) return;
    const binding = await storage.document(record.id, "current", context);
    const ids = binding?.value.ids as Record<string, ConversationId> | undefined;
    const conversationId = ids?.[bindingKey(id)];
    if (conversationId !== undefined) return read(storage, conversationId);
  }
  const project = uuid ? projects.get(uuid) : undefined;
  if (project) return readExisting(project.storage);
  const path = join(workspaceDirectory(id, uuid), "agent.sqlite");
  try { await stat(path); }
  catch (error) {
    if ((error as NodeJS.ErrnoException).code === "ENOENT") return;
    throw error;
  }
  // No Harness: browsing does not load models, create a binding, or resume work.
  const storage = await openSqliteStorage(path, false);
  try { return await readExisting(storage); }
  finally { await storage.close(context); }
}

function parseEntryId(value: string): EntryId | undefined {
  const id = Number(value);
  if (/^[1-9][0-9]*$/.test(value) && Number.isSafeInteger(id)) return id as EntryId;
}

async function createFork(command: Command): Promise<string> {
  const { huddleId, config, destinationId, entryId, role } = command as Command & {
    config: Config; destinationId: string; entryId: string; role: "user" | "assistant";
  };
  const uuid = config.project_uuid;
  if (!uuid) throw new CommandError("fork_unsupported", "This huddle does not support forks");
  let workspace = projects.get(uuid);
  if (!workspace) {
    // Dormant fork: open the existing store, but don't activate the source,
    // reconcile its agent, discover models, or resume any unfinished tasks.
    try { await stat(join(workspaceDirectory(huddleId, uuid), "agent.sqlite")); }
    catch (error) {
      if ((error as NodeJS.ErrnoException).code === "ENOENT") throw new CommandError("fork_ineligible", "Source history is missing");
      throw error;
    }
    workspace = await openWorkspace(huddleId, config);
    projects.set(uuid, workspace);
  }
  const { harness } = workspace;
  const bindings = await harness.snapshot(Bindings, context);
  const sourceId = bindings?.ids[bindingKey(huddleId)];
  const source = sourceId === undefined ? undefined : await harness.conversation(sourceId, context);
  const point = source && await forkPoint(source, parseEntryId(entryId)!, role);
  if (!point) throw new CommandError("fork_ineligible", "Selected message is not a safe committed fork point");

  const key = bindingKey(destinationId);
  // The destination key is reserved for this operation in server SQLite. The
  // project lane protects the lookup; init writes the binding in the same
  // durable commit as conversation creation. A replay only reads history.
  if (bindings?.ids[key] === undefined) {
    const options: ConversationCreateOptions = {
      ownership: { kind: "ownerless" },
      agent: agentConfig(workspace, config, providerKey(destinationId, config)),
      async init(tx, id) {
        (await tx.doc(Bindings)).ids[key] = id;
      },
    };
    if (point.at === undefined) await harness.createConversation(options, context);
    else await source.fork(point.at, options, context);
  }
  return point.draft;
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
