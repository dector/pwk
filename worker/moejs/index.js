// Embedded chat worker; local tools and delegation use the Go host.
import { BACKGROUND_CONTEXT as context, withAbortSignal } from "@earendil-works/chord/context";
import { OutputBuffer } from "@earendil-works/chord/output";
import { createModels } from "@earendil-works/pi-ai/models";
import { estimateContextTokens } from "@earendil-works/pi-ai/utils/estimate";
import { AgentDoc, ConversationBusy, ConversationIdle, Harness, InboxDoc, LiveDoc, ProviderDoc, ROOT_CONVERSATION_ID, UsageDoc, createRegistry, createSession, configure } from "@earendil-works/pi-durable";
import { SqliteStorage } from "@earendil-works/pi-durable/storage/sqlite";
import { createBashTool } from "@earendil-works/pi-durable/tools";
import { DelegationBridge } from "../delegation.ts";
import { forkPoint } from "../fork.ts";
import { historyPreviewWithMessagePresence, sharedTranscript } from "../history.ts";
import { executePromptQueue, interruptWithQueuePause, promptQueueWatch, updateQueueAfterAdmission } from "../prompt-queue-command.ts";
import { PromptQueue, readQueueCounts } from "../prompt-queue.ts";
import { defaultModelConfig, discoverWorkerProvider, ModelUnavailableError, ProviderConfigurationError } from "../provider.ts";
import { CommandError, parse, parseConfig, parseEntryId, workspaceKey } from "../protocol.ts";
import { runFailureText, snapshot } from "../state.ts";
import { readTone, submitDirectInput } from "../tone.ts";
import { askUser } from "./ask-user.js";
import { codemode, codemodeJsTool, legacyCodemodeTool } from "./codemode.js";
import { codemodePyTool } from "./codemode-py.js";
import { discoverActivationStages } from "./pwk-recovery.js";
import { bindHuddle, boundConversationId, planPwkActivation, readPwkHistory, readWorkspace, rejectConflict } from "./pwk-storage.js";
import { moeShellExec } from "./shell.js";
import { database, databaseExists, readExisting, readOnlyDatabase, workspaceStore } from "./sqlite.js";
import { createMoeToolEnv, moeFileTools } from "./tools.js";
import { createWebTools, discoverWebTools, isWebTool } from "./web-tools.js";

const MAX_REPLY_BYTES = 8 * 1024 * 1024;
const shellShutdown = new AbortController();
const bashTool = createBashTool();
const huddles = new Map();
const huddleKey = (id, standalone) => standalone ? `conversation:${id}` : id;
const workspaces = new Map();
const lanes = new Map();
const workspaceLanes = new Map();
let closing = false;
let pending = 0;
// Go pins handles to one guest process, so generations only need to be unique here.
let nextActivationGeneration = 0;
const emit = frame => hostEmit(JSON.stringify(frame));
const delegation = new DelegationBridge(async frame => emit(frame));
function validate(config) {
  if (!hostAllowedBaseURL(config.base_url)) {
    throw new CommandError("configuration", "The moejs engine only connects to PWK_PROVIDER_BASE_URL");
  }
}
function safeError(error) {
  const text = error instanceof Error ? error.message : "Embedded engine operation failed";
  const key = process.env.PWK_PROVIDER_API_KEY;
  return (key ? text.replaceAll(key, "[redacted]") : text).slice(0, 4096);
}
function makeWorkerTools(huddleIds) {
  return {
    name: moeFileTools.name,
    tools: [...moeFileTools.tools, bashTool, askUser, codemodePyTool, ...createWebTools(id => huddles.get(huddleIds.get(id))),
      delegation.tool(id => huddleIds.get(id)),
      delegation.handoffTool(id => huddleIds.get(id), id => huddles.get(id)?.handoff)],
  };
}
function agentTools(workerTools, config, webTools, handoff = false) {
  if (!workerTools) return { extensions: [], tools: [] };
  const extensions = [workerTools];
  const tools = workerTools.tools.filter(tool => tool === askUser ||
    (config.tools.includes(tool.name) && (!isWebTool(tool.name) || webTools?.has(tool.name))) ||
    (handoff && tool.name === "handoff"));
  if (config.tools.includes(codemodeJsTool.name)) {
    extensions.push(codemode);
    tools.push(codemodeJsTool);
  }
  return { extensions, tools };
}

async function submitHandoff(huddle, { requestId, content }) {
  const { root, workspace, config } = huddle;
  let grant;
  try {
    return await root.commit(async tx => {
      const existing = await tx.submissionByRequest(root.id, requestId);
      if (existing?.type === "input") return existing.id;
      if (existing) throw new CommandError("invalid_request", "Request ID already in use");
      const live = await tx.doc(LiveDoc, root.id);
      const inbox = await tx.doc(InboxDoc, root.id);
      if (live.run || live.compactions?.length || inbox.items.length) throw new CommandError("busy", "Huddle is busy");
      await configure(tx, root.id, agentTools(workspace.workerTools, config, huddle.webTools, true));
      const submissionId = await root.admit(tx, { type: "input", requestId, content, whenBusy: "reject" });
      // Publish before the commit wakes the model. The tool also checks the
      // committed run's inputs, so this grant cannot outlive its own turn.
      huddle.handoff = grant = { submissionId };
      return submissionId;
    }, context);
  } catch (error) {
    if (grant && huddle.handoff === grant) huddle.handoff = undefined;
    throw error;
  }
}

async function submitWithTools(huddle, { requestId, content, tone, toneInstruction, nextTools, nextSkills }) {
  const { root, config: old, webTools: previousWebTools } = huddle;
  const config = { ...old, tools: nextTools, ...nextSkills };
  const refreshWebTools = nextTools.some(name => isWebTool(name) && !old.tools.includes(name));
  const webTools = refreshWebTools ? await discoverWebTools(config, huddle.toolsURL) : previousWebTools;
  try {
    return await submitDirectInput(root, requestId, content, tone, toneInstruction, async tx => {
      const live = await tx.doc(LiveDoc, root.id);
      const inbox = await tx.doc(InboxDoc, root.id);
      if (live.run || live.compactions?.length || inbox.items.length) throw new CommandError("busy", "Huddle is busy");
      await configure(tx, root.id, {
        ...agentTools(huddle.workspace.workerTools, config, webTools),
        ...(nextSkills ? { instructions: config.system_prompt || null } : {}),
      });
      // Set the matching tool routing before the commit wakes the model.
      huddle.config = config;
      huddle.webTools = webTools;
    });
  } catch (error) {
    huddle.config = old;
    huddle.webTools = previousWebTools;
    throw error;
  }
}

async function retireHandoff(huddle) {
  const grant = huddle.handoff;
  if (!grant) return;
  const { root, workspace, config } = huddle;
  const retired = await root.commit(async tx => {
    const live = await tx.doc(LiveDoc, root.id);
    if (live.run?.inputs.includes(grant.submissionId)) return false;
    await configure(tx, root.id, agentTools(workspace.workerTools, config, huddle.webTools));
    return true;
  }, context);
  if (retired) huddle.handoff = undefined;
}
function agent({ workerTools }, config, provider, webTools) {
  return {
    model: { provider, modelId: config.model },
    cwd: config.cwd,
    ...agentTools(workerTools, config, webTools),
    thinkingLevel: config.thinking_level, instructions: config.system_prompt || null,
  };
}
function contextTokens(huddle, tail) {
  if (huddle.contextEstimate?.tail !== tail) {
    // Streaming and command publishes share the read for this committed tail.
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
async function publish(id, huddle, view = huddle.watch.value) {
  if (view !== huddle.watch.value || huddles.get(huddle.key) !== huddle) return;
  const { models, root, harness } = huddle;
  const tail = view.entries.at(-1)?.id;
  const [tokens, tone] = await Promise.all([
    tail === undefined ? 0 : contextTokens(huddle, tail),
    huddle.standalone ? undefined : readTone(harness, root.id),
  ]);
  if (view !== huddle.watch.value || huddles.get(huddle.key) !== huddle) return;
  const { model } = huddle.config;
  const contextWindow = models.getModel(huddle.provider, model)?.contextWindow;
  const usage = contextWindow && tokens !== undefined ? { tokens, contextWindow } : undefined;
  const state = snapshot(view, usage, Boolean(huddle.sharedRoute));
  if (!huddle.standalone) {
    state.tone = tone;
    state.queue = huddle.queueState;
  }
  if (state.status === "running") state.retry = huddle.retry;
  if (huddle.rateLimits?.model === model) state.rateLimits = huddle.rateLimits;
  if (huddle.levels.length) state.thinkingLevels = { model, levels: huddle.levels };
  if (state.error) state.error = safeError(new Error(state.error));
  const failure = view.docs[LiveDoc.definition.kind]?.runFailure;
  if (failure && !["aborted", "reset"].includes(failure.reason) && huddle.lastFailure !== failure.taskId) {
    emit({ event: "run_error", huddleId: id, failureId: String(failure.taskId), error: safeError(new Error(runFailureText(failure))) });
    huddle.lastFailure = failure.taskId;
  }
  emit({ event: "state", huddleId: id, workspaceKey: huddle.sharedRoute, state });
  return state;
}
const queueOutput = (id, huddle) => ({ emit, publishState: () => publish(id, huddle) });

function workspaceReady(huddle) {
  return !huddle.sharedRoute || workspaces.get(huddle.sharedRoute) === huddle.workspace;
}
async function retireLegacyCodemode(huddle) {
  if (!huddle.legacyCodemode) return;
  const { root } = huddle;
  const retired = await root.commit(async tx => {
    if ((await tx.doc(LiveDoc, root.id)).run) return false;
    const agent = await tx.doc(AgentDoc, root.id);
    if (Array.isArray(agent.tools)) {
      agent.tools = agent.tools.map(name => name === legacyCodemodeTool.name ? codemodeJsTool.name : name);
    }
    return true;
  }, context);
  if (retired) huddle.legacyCodemode = false;
}
async function startWatch(id, huddle) {
  const { watch } = huddle;
  const queueWatch = huddle.standalone ? undefined : promptQueueWatch(id, huddle, context, queueOutput(id, huddle),
    error => console.warn(`Could not auto-send queued prompt: ${safeError(error)}`));
  if (queueWatch) await queueWatch.initialize();
  const initial = await publish(id, huddle);
  const trackQueueRuns = queueWatch?.trackRuns(initial);
  watch.start(async call => {
    if (call.kind !== "value") return;
    const live = call.value.docs[LiveDoc.definition.kind];
    const state = await publish(id, huddle, call.value);
    if (huddle.standalone) return;
    const autoSendAfterRun = trackQueueRuns?.(live, state);
    const handoffEnded = huddle.handoff && !live?.run?.inputs.includes(huddle.handoff.submissionId);
    const legacyEnded = huddle.legacyCodemode && !live?.run;
    if ((!handoffEnded && !legacyEnded && !autoSendAfterRun) || closing || !workspaceReady(huddle)) return;
    // Release stops the watch on this lane, so the watch must not await it.
    inLane(lanes, huddle.key, async () => {
      if (closing || huddles.get(huddle.key) !== huddle) return;
      if (legacyEnded) await retireLegacyCodemode(huddle);
      await retireHandoff(huddle);
      if (autoSendAfterRun) await autoSendAfterRun();
    }).catch(() => hostFatal("could not finish huddle run cleanup"));
  });
  watch.closed.then(end => {
    if (!closing && huddles.get(huddle.key) === huddle && ["failed", "listener_error"].includes(end.kind)) hostFatal("durable watch failed");
  });
}
function discover(id, config, getHuddle, providerId) {
  validate(config);
  function update(fn) {
    const huddle = getHuddle?.();
    if (!huddle || huddles.get(huddle.key) !== huddle || huddle.config.model !== config.model) return;
    fn(huddle);
    publish(id, huddle).catch(() => hostFatal("could not publish provider state"));
  }
  return discoverWorkerProvider(config, {
    rateLimits: windows => update(h => { h.rateLimits = { model: config.model, windows }; }),
    retry: retry => update(h => { h.retry = retry; }),
  }, providerId);
}
function requireRoute(huddle, route) {
  if (workspaceKey(huddle.config) !== route) {
    throw new CommandError("configuration", "Huddle route differs from active route");
  }
}
function requireConfig(huddle, config) {
  requireRoute(huddle, workspaceKey(config));
  if (JSON.stringify(huddle.config) !== JSON.stringify(config)) {
    throw new CommandError("configuration", "Huddle config differs from active config");
  }
}
function staleConversation() {
  return new CommandError("stale_conversation", "Conversation activation is no longer active");
}
function conversationIdentity(huddle) {
  return { conversationId: huddle.root.id, activationGeneration: huddle.activationGeneration };
}
async function openWorkspace(store, create, standalone) {
  const db = database(store, create);
  if (!db) throw new CommandError("configuration", "Huddle database disappeared during activation");
  const storage = await SqliteStorage.open(db);
  const models = createModels();
  try {
    const registry = createRegistry();
    const huddleIds = standalone ? undefined : new Map();
    const workerTools = huddleIds && makeWorkerTools(huddleIds);
    if (workerTools) {
      registry.install(workerTools);
      registry.install(codemode);
    }
    const harness = await Harness.open(storage, {
      models, registry,
      env: standalone ? undefined : ({ cwd }) => cwd === undefined ? undefined : createMoeToolEnv({
        cwd, call: hostToolFS, exec: moeShellExec(cwd, { minimize: true }),
      }),
      settings: { compaction: { enabled: false }, retry: { enabled: false } },
      onReport: report => console.warn(`Durable report: ${report.kind}`),
    }, context);
    return { harness, storage, models, db, huddleIds, workerTools };
  } catch (error) {
    await storage.close(context).catch(() => {});
    throw error;
  }
}
async function stageHuddle(workspace, id, stage, { sharedRoute, standalone }) {
  const { harness, models, storage } = workspace;
  const { config, boundId, providerId, webTools, discovery: { provider, advertisedThinkingLevels: levels, toolsURL } } = stage;
  const settings = agent(workspace, config, providerId, webTools);
  let root, legacyCodemode = false;
  if (!sharedRoute || boundId !== undefined) {
    root = !sharedRoute ? await harness.root(context, { agent: settings }) : await harness.conversation(boundId, context);
    if (!root) throw new CommandError("configuration", "Workspace huddle binding is missing its conversation");
    legacyCodemode = await root.commit(async tx => {
      // Recovered tool tasks resolve by their saved name. Wait for the old
      // turn to finish before changing the offered tool for this huddle.
      const savedTools = (await tx.doc(AgentDoc, root.id)).tools;
      const keepLegacy = settings.tools.includes(codemodeJsTool) && Array.isArray(savedTools) &&
        savedTools.includes(legacyCodemodeTool.name) && (await tx.doc(LiveDoc, root.id)).run !== undefined;
      const tools = keepLegacy ? settings.tools.map(tool => tool === codemodeJsTool ? legacyCodemodeTool : tool) : settings.tools;
      await configure(tx, root.id, { ...settings, tools });
      return keepLegacy;
    }, context);
  } else {
    root = await harness.createConversation({ ownership: { kind: "ownerless" }, agent: settings,
      init: bindHuddle(id),
    }, context);
  }
  const watch = await root.watch(context, { min: 200, max: 200 });
  workspace.huddleIds?.set(root.id, id);
  models.setProvider(provider);
  return { key: huddleKey(id, standalone), config, workspace, models, storage, harness, root, conversation: root, watch,
    levels, provider: providerId, sharedRoute, standalone, toolsURL, webTools, legacyCodemode,
    activationGeneration: ++nextActivationGeneration };
}
async function activate({ huddleId: id, config, recoveryConfigs, standalone }) {
  const key = huddleKey(id, standalone);
  const active = huddles.get(key);
  if (active) {
    requireConfig(active, config);
    await publish(id, active);
    return conversationIdentity(active);
  }
  validate(config);
  const plan = standalone
    ? { store: key, create: true, stages: new Map([[id, { config }]]) }
    : await planPwkActivation(workspaces, id, config, recoveryConfigs);
  if (plan.recoveryHuddles) return plan;
  const { stages, store, create, sharedRoute, existing } = plan;
  // Discover all saved models before opening the scheduler. Failed discovery
  // should not consume a restart or partially reconfigure the workspace.
  await discoverActivationStages(stages, id, sharedRoute, discover);
  await Promise.all([...stages.values()].map(async stage => {
    stage.webTools = await discoverWebTools(stage.config, stage.discovery.toolsURL);
  }));

  const workspace = existing ?? await openWorkspace(store, create, standalone);
  const { harness, models } = workspace;
  try {
    if (sharedRoute && !existing) {
      workspace.promptQueue = new PromptQueue(workspace.db);
      await workspace.promptQueue.initialize();
    }
    for (const [uid, stage] of stages) stage.huddle = await stageHuddle(workspace, uid, stage, { sharedRoute, standalone });
    // Another route may have tried to activate a recovered ID in parallel.
    if ([...stages.values()].some(({ huddle }) => huddles.has(huddle.key))) {
      throw new CommandError("configuration", "Workspace huddle is already active");
    }
    for (const { huddle } of stages.values()) huddles.set(huddle.key, huddle);
    for (const [uid, { huddle }] of stages) await startWatch(uid, huddle);
    if (!existing) {
      // Resume is session-wide: all configs, providers, delegation bindings,
      // and watches must be ready before any recovered conversation can run.
      harness.resume();
      if (sharedRoute) workspaces.set(sharedRoute, workspace);
    }
    return conversationIdentity(stages.get(id).huddle);
  } catch (error) {
    for (const { huddle } of stages.values()) {
      if (!huddle) continue;
      if (huddles.get(huddle.key) === huddle) huddles.delete(huddle.key);
      workspace.huddleIds?.delete(huddle.root.id);
      await huddle.watch.stop().catch(() => {});
      models.deleteProvider(huddle.provider);
    }
    if (!existing) await harness.close(context).catch(() => {});
    throw error;
  }
}
async function release(huddle) {
  if (!huddle) return;
  const { harness, root, watch, sharedRoute, models, provider, workspace } = huddle;
  const { tasks, submissions } = await harness.inspect(context);
  if (tasks.some(({ record }) => record.conversationId === root.id) || submissions.some(item => item.conversationId === root.id)) {
    throw new CommandError("busy", huddle.standalone ? "Conversation is busy" : "Huddle is busy");
  }
  await watch.stop();
  huddles.delete(huddle.key);
  workspace.huddleIds?.delete(root.id);
  if (sharedRoute) {
    models.deleteProvider(provider);
    if ([...huddles.values()].some(other => other.sharedRoute === sharedRoute)) return;
    workspaces.delete(sharedRoute);
  }
  await harness.close(context);
}
async function read({ huddleId: id, workspaceKey: route, standalone }, fn, fallback) {
  const key = huddleKey(id, standalone);
  const active = huddles.get(key);
  if (active) {
    requireRoute(active, route);
    return fn(active.storage, active.root.id);
  }
  if (standalone) return (await readExisting(key, storage => fn(storage, ROOT_CONVERSATION_ID))) ?? fallback;
  return readPwkHistory(workspaces, id, route, fn, fallback);
}
async function readToolResult({ huddleId, config, entryId }) {
  const numericId = parseEntryId(entryId);
  if (numericId === undefined) throw new CommandError("not_found", "Tool result not found");

  const route = workspaceKey(config);
  const result = await read({ huddleId, workspaceKey: route }, async (storage, id) => {
    // Scoped reads include inherited entries only up to the fork point.
    const found = route ? await storage.entry(id, numericId, context) : await storage.entry(numericId, context);
    const entry = found?.entry;
    if (entry?.kind !== "pi.tool-result" || (!route && entry.conversationId !== id) || !Array.isArray(entry.model)) return;
    return entry.model.find(model => model?.role === "toolResult");
  });
  if (!result || typeof result.toolCallId !== "string" || typeof result.toolName !== "string" ||
      typeof result.isError !== "boolean" || !Array.isArray(result.content) ||
      result.content.some(block => !block || typeof block !== "object" || Array.isArray(block) || typeof block.type !== "string")) {
    throw new CommandError("not_found", "Tool result not found");
  }
  return { entryId, callId: result.toolCallId, name: result.toolName, content: result.content, isError: result.isError };
}
async function createFork({ huddleId, destinationId, config, entryId, role }) {
  const route = workspaceKey(config);
  for (const id of [huddleId, destinationId]) {
    const active = huddles.get(id);
    if (active) requireRoute(active, route);
  }
  if (!route) throw new CommandError("fork_unsupported", "This huddle does not support forks");
  const legacySource = databaseExists(huddleId);
  const legacyDestination = databaseExists(destinationId);
  const selection = await readWorkspace(workspaces, route, async storage => {
    const sourceId = await boundConversationId(storage, huddleId);
    rejectConflict(legacySource, sourceId);
    const destination = await boundConversationId(storage, destinationId);
    rejectConflict(legacyDestination, destination);
    if (sourceId === undefined) return;
    // Use committed entries without opening a Harness. A persisted replay
    // must not reconcile work even if the workspace now needs recovery.
    const source = { entries: (query, limit, cursor, ctx) =>
      storage.scanEntries({ ...query, conversationId: sourceId }, limit, cursor, ctx),
    };
    const point = await forkPoint(source, parseEntryId(entryId), role);
    return { sourceId, destination, point };
  });
  if (legacySource) throw new CommandError("fork_ineligible", "Legacy huddle history does not support forks");
  if (legacyDestination) throw new CommandError("configuration", "Fork destination has legacy history");
  if (!selection?.point) throw new CommandError("fork_ineligible", "Selected message is not a safe committed fork point");
  const { sourceId, destination, point } = selection;
  // Go reserves the destination for this exact selection. The workspace
  // lane serializes the lookup and the atomic conversation/binding commit.
  if (destination !== undefined) return point.draft;
  validate(config);
  const active = workspaces.get(route);
  const options = {
    ownership: { kind: "ownerless" },
    agent: agent(active ?? { workerTools: makeWorkerTools(new Map()) }, config, `pwk:${destinationId}`),
    init: bindHuddle(destinationId),
  };
  if (!active) await commitColdFork(route, sourceId, point.at, options);
  else if (point.at === undefined) await active.harness.createConversation(options, context);
  else {
    const source = await active.harness.conversation(sourceId, context);
    if (!source) throw new CommandError("configuration", "Workspace huddle binding is missing its conversation");
    await source.fork(point.at, options, context);
  }
  return point.draft;
}

async function commitColdFork(route, source, at, { ownership, agent, init }) {
  const db = database(workspaceStore(route), false);
  if (!db) throw new CommandError("configuration", "Workspace database disappeared during fork");
  // Harness.open reconciles tasks even before resume(). Use the Session's
  // native fork transaction so recovery remains exclusively an activation step.
  const session = createSession(await SqliteStorage.open(db));
  try {
    await session.commit(async tx => {
      const { id } = at === undefined ? await tx.createConversation({ ownership })
        : await tx.forkConversation(source, at, { ownership });
      // Match Harness's ownerless creation hook. configure() initializes
      // a fresh AgentDoc or updates the native as-of fork copy.
      for (const doc of [LiveDoc, InboxDoc, UsageDoc, ProviderDoc]) await tx.doc(doc, id);
      await configure(tx, id, agent);
      await init(tx, id);
    }, context);
  } finally {
    await session.close(context);
  }
}
async function queueCounts(projects) {
  const counts = Object.create(null);
  for (const [route, ids] of Object.entries(projects)) {
    const rows = await inLane(workspaceLanes, route, async () => {
      // Share the serialized DB adapter while active. Dormant browsing does
      // not open Durable storage or take a writable connection.
      const workspace = workspaces.get(route);
      if (workspace) return readQueueCounts(workspace.db, ids);
      const db = readOnlyDatabase(workspaceStore(route));
      if (!db) return [];
      try { return await readQueueCounts(db, ids); }
      finally { db.close(); }
    });
    for (const { uid, count } of rows) counts[uid] = count;
  }
  return counts;
}
async function runShell(huddle, script, isPrivate) {
  if (!huddle.config.tools.includes("bash")) {
    throw new CommandError("bash_disabled", "Enable the Bash tool to run shell commands");
  }
  const { root, config: { cwd } } = huddle;
  await root.commit(async tx => {
    const live = await tx.doc(LiveDoc, root.id);
    const inbox = await tx.doc(InboxDoc, root.id);
    if (live.run || inbox.items.length) throw new CommandError("busy", "Huddle is busy");
  }, context);

  const output = new OutputBuffer({ maxBytes: 32 * 1024, maxLines: 500, retain: "tail" });
  const result = await moeShellExec(cwd)(script, {
    inheritEnv: true, timeout: 45, onOutput: text => output.push(text),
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
  if (isPrivate) return content;
  // Match Bun: write the public result into context without starting a turn.
  await root.submit({ type: "write", entry: {
    kind: "pwk.shell",
    model: [{ role: "user", content: `User ran this shell command:\n${content}`, timestamp: Date.now() }],
    data: { content },
  } }, context);
  return "";
}

async function execute(command) {
  const { huddleId: id, config, method, requestId, content, tone, toneInstruction, standalone } = command;
  if (method === "preview") return { config: parseConfig({ ...defaultModelConfig(), cwd: command.cwd,
    tools: [], skills: [], system_prompt: "", thinking_level: "off", mode: "mini" }) };
  if (method === "prepare") { await discover(id, config); return {}; }
  if (method === "activate") return activate(command);
  if (method === "queue_counts") return { queueCounts: await queueCounts(command.queueProjects) };
  if (method === "tool_submit_receipt") {
    const submission = await read(command, (storage, cid) => storage.submissionByRequest(cid, requestId, context));
    return { submissionId: submission?.type === "input" ? String(submission.id) : "" };
  }
  if (method === "history_preview") return { historyPreview: await read(command, historyPreviewWithMessagePresence, { hasMessages: false }) };
  const huddle = huddles.get(huddleKey(id, standalone));
  // Check under the command lane, before reading or admitting work. A durable
  // ID can be reused after release, and a scoped read must not fall back.
  const scoped = command.activationGeneration !== undefined;
  if (scoped && (!huddle || huddle.activationGeneration !== command.activationGeneration ||
      huddle.root.id !== command.conversationId || !workspaceReady(huddle))) {
    throw staleConversation();
  }
  if (method === "scan_entries") {
    const { query, limit, cursor } = command.entryScan;
    const entryPage = await read(command, async (storage, conversationId) => {
      if (await storage.conversation(conversationId, context)) {
        return storage.scanEntries({ ...query, conversationId }, limit, cursor, context);
      }
      if (scoped) throw staleConversation();
      return { items: [] };
    });
    return { entryPage: entryPage ?? { items: [] } };
  }
  if (method === "shared_transcript") return { transcript: await read(command, sharedTranscript, []) };
  if (method === "tool_result") return { toolResult: await readToolResult(command) };
  if (method === "fork") return { forkDraft: await createFork(command) };
  // Do not admit work (which implicitly resumes Durable) during staging.
  if (huddle && !workspaceReady(huddle)) {
    throw new CommandError("not_active", "Activate the huddle first");
  }
  if (huddle && config) requireRoute(huddle, workspaceKey(config));
  if (method === "release") {
    if (huddle) requireConfig(huddle, config);
    await release(huddle);
    return {};
  }
  if (huddle?.legacyCodemode) await retireLegacyCodemode(huddle);
  if (huddle?.handoff) await retireHandoff(huddle);
  if (method === "prompt_queue") {
    let result;
    await executePromptQueue(command, huddle, context, async reply => { result = reply; }, queueOutput(id, huddle));
    return result;
  }
  if (!huddle) throw new CommandError("not_active", "Activate the huddle first");
  if (method === "configure") {
    const old = huddle.config;
    requireConfig(huddle, { ...config, model: old.model, thinking_level: old.thinking_level, tools: old.tools });
    const toolsChanged = JSON.stringify(config.tools) !== JSON.stringify(old.tools);
    const toolsOnly = toolsChanged && config.model === old.model && config.thinking_level === old.thinking_level;
    if (toolsOnly) validate(config);
    const discovered = toolsOnly ? undefined : await discover(id, config, () => huddle, huddle.provider);
    const toolsURL = discovered ? discovered.toolsURL : huddle.toolsURL;
    const refreshWebTools = config.tools?.some(name => isWebTool(name) && (discovered !== undefined || !old.tools.includes(name)));
    const webTools = refreshWebTools ? await discoverWebTools(config, toolsURL) : huddle.webTools;
    await huddle.root.commit(async tx => {
      const live = await tx.doc(LiveDoc, huddle.root.id);
      const inbox = await tx.doc(InboxDoc, huddle.root.id);
      if (live.run || live.compactions?.length || inbox.items.length) throw new CommandError("busy", "Huddle is busy");
      await configure(tx, huddle.root.id, {
        ...(toolsChanged || refreshWebTools ? agentTools(huddle.workspace.workerTools, config, webTools) : {}),
        ...(toolsOnly ? {} : { model: { provider: huddle.provider, modelId: config.model }, thinkingLevel: config.thinking_level }),
      });
    }, context);
    if (discovered) {
      huddle.models.setProvider(discovered.provider);
      huddle.levels = discovered.advertisedThinkingLevels;
    }
    if (config.model !== old.model) huddle.rateLimits = undefined;
    huddle.config = config;
    huddle.toolsURL = toolsURL;
    huddle.webTools = webTools;
    await publish(id, huddle);
    return {};
  }
  requireConfig(huddle, config);
  if (method === "shell") return { shellResult: await runShell(huddle, content, command.private === true) };
  if (method === "interrupt") {
    await interruptWithQueuePause(huddle, context);
    return {};
  }
  if (method === "continue") {
    const root = huddle.root;
    const { submissionId, replay } = await root.commit(async tx => {
      const existing = await tx.submissionByRequest(root.id, requestId);
      if (existing?.type === "continue") return { submissionId: existing.id, replay: true };
      if (existing) throw new CommandError("invalid_request", "Request ID already in use");
      const live = await tx.doc(LiveDoc, root.id);
      if (live.run) throw new ConversationBusy(root.id);
      if (live.runFailure?.reason !== "model_error" || String(live.runFailure.taskId) !== command.failureId) {
        throw new CommandError("stale_failure", "That failed run is no longer available to continue");
      }
      const submissionId = await root.admit(tx, { type: "continue", requestId });
      return { submissionId, replay: false };
    }, context);
    updateQueueAfterAdmission(huddle, method, replay);
    return { submissionId: String(submissionId) };
  }
  if (command.nextTools !== undefined) {
    const result = await submitWithTools(huddle, command);
    updateQueueAfterAdmission(huddle, method);
    return result;
  }
  if (tone !== undefined) {
    const result = await submitDirectInput(huddle.root, requestId, content, tone, toneInstruction);
    updateQueueAfterAdmission(huddle, method);
    return result;
  }
  if (method === "submit_input" && command.inputDraft.handoff) {
    const submissionId = await submitHandoff(huddle, command.inputDraft);
    updateQueueAfterAdmission(huddle, method);
    return { submissionId: String(submissionId) };
  }
  const draft = method === "submit_input" ? command.inputDraft : {
    content, requestId,
    ...(method === "steer" ? { whenBusy: "steer", whenIdle: "reject" } : { whenBusy: "reject" }),
  };
  const submission = await huddle.root.submit({ type: "input", ...draft }, context);
  if (!standalone) updateQueueAfterAdmission(huddle, method);
  return { submissionId: String(submission.id) };
}

function inLane(map, key, fn) {
  const result = (map.get(key) ?? Promise.resolve()).catch(() => {}).then(fn);
  map.set(key, result);
  return result.finally(() => { if (map.get(key) === result) map.delete(key); });
}

function errorReply(error) {
  const code = error instanceof ConversationBusy ? "busy" : error instanceof ConversationIdle ? "idle"
    : error instanceof CommandError ? error.code : error instanceof ModelUnavailableError ? "model_unavailable"
    : error instanceof ProviderConfigurationError ? "configuration" : "engine_error";
  return { ok: false, code, error: safeError(error) };
}

export function call(raw, complete) {
  let command;
  try {
    if (closing) throw new CommandError("worker_unavailable", "Engine is closing");
    command = parse(raw, true);
    // Interrupt may hold the parent's lane while the tool waits for this reply.
    if (command.method === "delegation_result") {
      delegation.complete(command.huddleId, command.requestId, command.delegation);
    } else if (pending >= 128) throw new CommandError("busy", "Engine command limit exceeded");
  } catch (error) { complete(errorReply(error)); return; }
  if (command.method === "delegation_result") { complete({ ok: true }); return; }

  pending++;
  const readsHistory = command.method === "tool_submit_receipt" || command.method === "history_preview" || command.method === "scan_entries" || command.method === "shared_transcript";
  const route = command.standalone ? undefined : readsHistory ? command.workspaceKey : command.config && workspaceKey(command.config);
  const sharedLane = route && (readsHistory || command.method === "tool_result" || command.method === "activate" || command.method === "release" || command.method === "fork");
  inLane(lanes, command.method === "queue_counts" ? ":queue-counts" : huddleKey(command.huddleId, command.standalone), () => {
    const run = async () => {
      let reply;
      try {
        reply = { ok: true, ...await execute(command) };
        // Reject oversized results before passing them to the host decoder.
        if (command.method === "tool_result" && Buffer.byteLength(JSON.stringify(reply)) > MAX_REPLY_BYTES) {
          throw new CommandError("result_too_large", "Tool result exceeds the worker response limit");
        }
        if (command.method === "scan_entries" && Buffer.byteLength(JSON.stringify(reply)) > MAX_REPLY_BYTES) {
          throw new CommandError("entry_page_too_large", "Entry page exceeds the worker response limit");
        }
      } catch (error) { reply = errorReply(error); }
      complete(reply);
    };
    return sharedLane ? inLane(workspaceLanes, route, run) : run();
  }).then(() => { pending--; }, () => hostFatal("could not send engine reply"));
}

export function shutdown() {
  if (closing) return;
  closing = true;
  // Direct shell runs occupy command lanes. Model shell runs instead use
  // Durable's task context, which harness.close cancels before joining them.
  shellShutdown.abort();
  delegation.close();
  Promise.allSettled([...lanes.values()]).then(async () => {
    const active = [...huddles.values()];
    await Promise.allSettled(active.map(huddle => huddle.watch.stop()));
    await Promise.allSettled([...new Set(active.map(huddle => huddle.harness))].map(harness => harness.close(context)));
  }).then(() => hostClosed(), () => hostFatal("could not close embedded engine"));
}
