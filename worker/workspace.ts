import { mkdir, stat } from "node:fs/promises";
import { join } from "node:path";
import type { Context } from "@earendil-works/chord/context";
import { Harness, createRegistry, defineDoc, ROOT_CONVERSATION_ID, type Conversation, type ConversationCreateOptions, type ConversationId, type ConversationWatch, type EntryId, type Storage } from "@earendil-works/pi-durable";
import type { ModelThinkingLevel } from "@earendil-works/pi-ai";
import { createModels } from "@earendil-works/pi-ai/models";
import { NodeExecutionEnv } from "@earendil-works/pi-durable/env/node";
import type { createReadTool, createBashTool, createEditTool, createWriteTool } from "@earendil-works/pi-durable/tools";
import type { DelegationBridge } from "./delegation.ts";
import { forkPoint } from "./fork.ts";
import { PromptQueue } from "./prompt-queue.ts";
import { CommandError, isDirectoryKey, parseConfig, parseEntryId, workspaceKey, type Command, type Config } from "./protocol.ts";
import { discoverWorkerProvider, ProviderConfigurationError, type ProviderObservers } from "./provider.ts";
import { openSqliteStorage, openSqliteWorkspace } from "./sqlite.ts";
import { snapshot, type RateLimits, type State } from "./state.ts";

export type WorkspaceTools = [
  ReturnType<typeof createReadTool>, ReturnType<typeof createBashTool>,
  ReturnType<typeof createEditTool>, ReturnType<typeof createWriteTool>,
];

export type Workspace = {
  harness: Harness;
  storage: Storage;
  promptQueue?: PromptQueue;
  models: ReturnType<typeof createModels>;
  huddleIds: Map<ConversationId, string>;
  workerTools: { name: string; tools: [...WorkspaceTools, ReturnType<DelegationBridge["tool"]>] };
  resumed: boolean;
};
export type Huddle = {
  workspace: Workspace;
  conversation: Conversation;
  provider: string;
  watch: ConversationWatch;
  state: State;
  queueState?: State["queue"];
  autoSendInterrupted?: boolean;
  config: Config;
  contextEstimate?: { tail: EntryId; tokens: Promise<number | undefined> };
  rateLimits?: RateLimits;
  retry?: State["retry"];
  advertisedThinkingLevels: ModelThinkingLevel[];
};

export function agentToolConfig({ workerTools }: Workspace, config: Config) {
  return {
    extensions: config.tools.length ? [workerTools] : [],
    tools: workerTools.tools.filter((tool) => config.tools.includes(tool.name)),
  };
}

export function requireSameConfig(huddle: Huddle, config: Config): void {
  if (JSON.stringify(huddle.config) !== JSON.stringify(config)) throw new CommandError("configuration", "Huddle config differs from active config");
}

type WorkspaceOptions = {
  context: Context;
  dataDir: string | undefined;
  tools: WorkspaceTools;
  delegation: DelegationBridge;
  huddles: Map<string, Huddle>;
  projects: Map<string, Workspace>;
  providerObservers: (id: string, huddle: () => Huddle | undefined, config: Config) => ProviderObservers;
  publish: (id: string, huddle: Huddle) => Promise<void>;
  startWatch: (id: string, huddle: Huddle) => Promise<void>;
};

export function createWorkspaces({
  context, dataDir, tools, delegation, huddles, projects, providerObservers, publish, startWatch,
}: WorkspaceOptions) {
  const Bindings = defineDoc<{ ids: Record<string, ConversationId> }>({
    kind: "pwk.huddles", version: 1, scope: "session", initial: () => ({ ids: {} }),
    checkpointWhen: (_value, _ops, info) => info.deltasSinceBase >= 32,
  });
  const bindingKey = (huddleId: string) => `huddle:${huddleId}`;

  function workspaceDirectory(huddleId: string, key?: string): string {
    if (!dataDir) throw new CommandError("configuration", "ENGINE_DATA_DIR is required");
    return key ? join(dataDir, isDirectoryKey(key) ? "directories" : "projects", key) : join(dataDir, huddleId);
  }

  async function openWorkspace(huddleId: string, config: Config): Promise<Workspace> {
    const key = workspaceKey(config);
    const directory = workspaceDirectory(huddleId, key);
    await mkdir(directory, { recursive: true, mode: 0o700 });
    const { storage, database } = await openSqliteWorkspace(join(directory, "agent.sqlite"));
    const promptQueue = key ? new PromptQueue(database) : undefined;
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
        settings: {
          compaction: { enabled: false },
          // Retry in the provider instead: Durable's generic error classifier
          // retries ambiguous 429s and cannot honor per-response Retry-After.
          retry: { enabled: false },
        },
        env: ({ cwd }) => cwd !== undefined ? new NodeExecutionEnv({ cwd }) :
          key ? undefined : new NodeExecutionEnv({ cwd: config.cwd }),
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
  const providerKey = (id: string, config: Config) => workspaceKey(config) ? `pwk:${id}` : config.provider;

  function agentConfig(workspace: Workspace, config: Config, provider: string) {
    return {
      model: { provider, modelId: config.model },
      thinkingLevel: config.thinking_level,
      ...agentToolConfig(workspace, config),
      cwd: config.cwd,
      // Empty means no custom prompt, not an empty tagged section.
      instructions: config.system_prompt || null,
    };
  }

  async function openHuddle(workspace: Workspace, id: string, config: Config): Promise<Huddle> {
    const { harness } = workspace;
    const provider = providerKey(id, config);
    let huddle: Huddle | undefined;
    const discovered = await discoverWorkerProvider(config, providerObservers(id, () => huddle, config), provider);
    const agent = agentConfig(workspace, config, provider);
    let conversation: Conversation;
    const v2 = Boolean(workspaceKey(config));
    const boundId = v2 ? (await harness.snapshot(Bindings, context))?.ids[bindingKey(id)] : ROOT_CONVERSATION_ID;
    if (boundId !== undefined) {
      const stored = await harness.conversation(boundId, context);
      if (!stored && v2) throw new CommandError("configuration", "Project conversation binding is missing its conversation");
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
      workspace, conversation, provider, watch, state: snapshot(watch.value, undefined, v2), config,
      advertisedThinkingLevels: discovered.advertisedThinkingLevels,
    };
    return huddle;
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
    const route = workspaceKey(config);
    let workspace = route ? projects.get(route) : undefined;
    if (!workspace) {
      workspace = await openWorkspace(huddleId, config);
      if (route) projects.set(route, workspace);
    }
    const staged = new Map<string, Huddle>();
    try {
      if (route && !workspace.resumed) {
        // resume() is session-wide, including queued submissions. Stage every
        // affected huddle with its own authoritative config before enabling it.
        const others = (await recoveryIds(workspace)).filter((id) => id !== huddleId);
        const missing = others.filter((id) => !Object.hasOwn(command.recoveryConfigs ?? {}, id));
        if (missing.length) return missing;
        for (const id of others) {
          const saved = parseConfig(command.recoveryConfigs![id]);
          if (workspaceKey(saved) !== route) throw new CommandError("configuration", "Invalid project recovery route");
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
      if (!route) await workspace.harness.close(context).catch(() => {});
      throw error;
    }
  }

  async function readConversation<T>(id: string, route: string | undefined, read: (storage: Storage, conversationId: ConversationId) => Promise<T>): Promise<T | undefined> {
    const huddle = huddles.get(id);
    if (huddle) {
      if (workspaceKey(huddle.config) !== route) throw new CommandError("configuration", "Huddle route differs from active route");
      return read(huddle.workspace.storage, huddle.conversation.id);
    }
    async function readExisting(storage: Storage) {
      if (!route) return read(storage, ROOT_CONVERSATION_ID);
      const record = await storage.findDocument({ kind: Bindings.definition.kind, scope: { kind: "session" } }, "current", context);
      if (!record) return;
      const binding = await storage.document(record.id, "current", context);
      const ids = binding?.value.ids as Record<string, ConversationId> | undefined;
      const conversationId = ids?.[bindingKey(id)];
      if (conversationId !== undefined) return read(storage, conversationId);
    }
    const project = route ? projects.get(route) : undefined;
    if (project) return readExisting(project.storage);
    const path = join(workspaceDirectory(id, route), "agent.sqlite");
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

  async function createFork(command: Command): Promise<string> {
    const { huddleId, config, destinationId, entryId, role } = command as Command & {
      config: Config; destinationId: string; entryId: string; role: "user" | "assistant";
    };
    const route = workspaceKey(config);
    if (!route) throw new CommandError("fork_unsupported", "This huddle does not support forks");
    let workspace = projects.get(route);
    if (!workspace) {
      // Dormant fork: open the existing store, but don't activate the source,
      // reconcile its agent, discover models, or resume any unfinished tasks.
      try { await stat(join(workspaceDirectory(huddleId, route), "agent.sqlite")); }
      catch (error) {
        if ((error as NodeJS.ErrnoException).code === "ENOENT") throw new CommandError("fork_ineligible", "Source history is missing");
        throw error;
      }
      workspace = await openWorkspace(huddleId, config);
      projects.set(route, workspace);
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

  return { workspaceDirectory, activate, createFork, readConversation };
}
