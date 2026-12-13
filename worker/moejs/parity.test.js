import { afterAll, beforeAll, expect, spyOn, test } from "bun:test";
import { Database } from "bun:sqlite";
import { BACKGROUND_CONTEXT as context } from "@earendil-works/chord/context";
import { createModels } from "@earendil-works/pi-ai/models";
import { AgentDoc, GenerationTask, Harness, InboxDoc, LiveDoc, createRegistry, defineDoc } from "@earendil-works/pi-durable";
import { SqliteStorage } from "@earendil-works/pi-durable/storage/sqlite";
import { dispatch, shutdown } from "./index.js";
import { database, workspaceStore } from "./sqlite.js";

const base = { provider: "pwk", model: "fixture", base_url: "https://provider.invalid/v1",
  cwd: "/fixture", mode: "mini", system_prompt: "fixture instructions", thinking_level: "off", tools: ["read"], skills: [] };
const config = digit => ({ ...base, directory_key: `dir-${digit.repeat(64)}` });
const bindings = defineDoc({ kind: "pwk.huddles", version: 1, scope: "session", initial: () => ({ ids: {} }),
  checkpointWhen: (_value, _ops, info) => info.deltasSinceBase >= 32 });
const stores = new Map(), replies = new Map(), states = new Map(), requests = [], fatals = [];
let sequence = 0, closed, denyDiscovery = false;
const frames = (method, huddleId, fields) => {
  const id = String(++sequence);
  return new Promise(resolve => {
    replies.set(id, resolve);
    dispatch(JSON.stringify({ id, method, huddleId, ...fields }));
  });
};
const command = (method, huddleId, config, fields) => frames(method, huddleId, { config, ...fields });
const globals = {
  // Retain only in-memory stores across guest close/open, as on restart.
  hostSQL(store, op, query, json) {
    try {
      if (op === "open" && !stores.has(store)) stores.set(store, new Database(":memory:", { strict: true }));
      const db = stores.get(store);
      if (["open", "exists", "openExisting", "openReadOnly"].includes(op)) return JSON.stringify({ value: !!db });
      if (op === "close") return "{}";
      const params = JSON.parse(json);
      const value = op === "query" ? db.query(query).all(...params) : db.run(query, ...params).changes;
      return JSON.stringify({ value });
    } catch (error) { return JSON.stringify({ error: error.message }); }
  },
  hostAllowedBaseURL: url => url === base.base_url,
  hostEmit(line) {
    const frame = JSON.parse(line);
    if (frame.event === "state") states.set(frame.huddleId, frame.state);
    replies.get(frame.id)?.(frame);
    replies.delete(frame.id);
  },
  hostFatal: message => fatals.push(message),
  hostClosed: () => closed(),
  fetch: async (url, init) => {
    requests.push([String(url), init?.method ?? "GET"]);
    if (url !== `${base.base_url}/models` || denyDiscovery) throw new Error("unexpected provider call");
    return Response.json({ data: ["fixture", "other"].map(id => ({ id,
      "ext-ruta": { reasoning_efforts: ["off", "low"], supported_endpoints: ["/v1/chat/completions"] } })) });
  },
};
const original = Object.fromEntries(Object.keys(globals).map(key => [key, Object.getOwnPropertyDescriptor(globalThis, key)]));
beforeAll(() => Object.assign(globalThis, globals));
afterAll(async () => {
  await new Promise(resolve => { closed = resolve; shutdown(); });
  for (const [key, descriptor] of Object.entries(original)) {
    if (descriptor) Object.defineProperty(globalThis, key, descriptor);
    else delete globalThis[key];
  }
  for (const db of stores.values()) db.close();
  expect(fatals).toEqual([]);
});

const storeFor = cfg => workspaceStore(cfg.directory_key);
const append = (tx, id, content) => tx.appendEntry(id, { kind: "pi.user", model: [{ role: "user", timestamp: 0, content }] });
async function seed(cfg, name, init) {
  const storage = await SqliteStorage.open(database(storeFor(cfg)));
  const harness = await Harness.open(storage, { models: createModels(), registry: createRegistry() }, context);
  let result;
  try {
    const root = await harness.createConversation({ ownership: { kind: "ownerless" },
      agent: { model: { provider: "offline", modelId: "source" } }, async init(tx, id) {
        (await tx.doc(bindings)).ids[`huddle:${name}`] = id;
        result = await init(tx, id);
      },
    }, context);
    return { root, ...result };
  } finally { await harness.close(context); }
}

async function document(storage, token, scope) {
  const record = await storage.findDocument({ kind: token.definition.kind, scope }, "current", context);
  return (await storage.document(record.id, "current", context)).value;
}

test("worker toggle skips discovery and rejects mismatched mutation configs", async () => {
  const cfg = config("1"), id = "toggle";
  const before = requests.length;
  expect(await command("prepare", id, { ...cfg, base_url: "https://wrong.invalid" })).toMatchObject({ ok: false, code: "configuration" });
  expect(requests.length).toBe(before);
  expect(await command("activate", id, cfg)).toMatchObject({ ok: true });
  const count = requests.length;
  const enabled = { ...cfg, tools: ["read", "worker"] };
  denyDiscovery = true;
  try {
    for (const change of [{ tools: ["edit", "worker"] }, { cwd: "/other" }, { base_url: "https://wrong.invalid" }, { system_prompt: "changed" }]) {
      expect(await command("configure", id, { ...enabled, ...change })).toMatchObject({ ok: false, code: "configuration" });
    }
    for (const toggle of [enabled, cfg, enabled]) {
      expect(await command("configure", id, toggle)).toMatchObject({ ok: true });
    }
    expect(states.get(id).thinkingLevels).toEqual({ model: "fixture", levels: ["off", "low"] });
    const stale = { ...enabled, system_prompt: "mismatch" };
    for (const method of ["submit", "steer", "continue", "interrupt", "shell", "release"]) {
      expect(await command(method, id, stale, { requestId: "stale", ...(method === "continue"
        ? { failureId: "1" } : { content: "not admitted" }) })).toMatchObject({ ok: false, code: "configuration" });
    }
    const db = stores.get(storeFor(cfg));
    expect(db.query("SELECT * FROM submissions").all()).toEqual([]);
    // Queue commands continue using workspace routing, not agent config.
    expect(await frames("prompt_queue", id, { workspaceKey: cfg.directory_key })).toMatchObject({ ok: true });
    expect(await command("release", id, enabled)).toMatchObject({ ok: true });
    const storage = await SqliteStorage.open(database(storeFor(cfg), false));
    try {
      const { ids } = await document(storage, bindings, { kind: "session" });
      expect(await document(storage, AgentDoc, { kind: "conversation", conversationId: ids[`huddle:${id}`] })).toMatchObject({
        model: { provider: `pwk:${id}`, modelId: cfg.model }, thinkingLevel: cfg.thinking_level,
        tools: ["read", "worker"], instructions: cfg.system_prompt, cwd: cfg.cwd,
      });
    } finally { await storage.close(context); }
    expect(requests.length).toBe(count);
  } finally { denyDiscovery = false; }
});

test("watch uses a 200-entry window and estimates once per committed tail", async () => {
  const cfg = config("2"), id = "watched";
  const fixture = await seed(cfg, id, async (tx, id) => ({ tail: (await append(tx, id, "first")).id }));
  const proto = Object.getPrototypeOf(fixture.root);
  const originalWatch = proto.watch;
  let root, failEstimate = false;
  const watch = spyOn(proto, "watch").mockImplementation(function (...args) {
    root = this;
    return originalWatch.apply(this, args);
  });
  const originalContext = proto.context;
  const estimate = spyOn(proto, "context").mockImplementation(function (...args) {
    return failEstimate ? Promise.reject(new Error("fixture estimate failure")) : originalContext.apply(this, args);
  });
  try {
    expect(await command("activate", id, cfg)).toMatchObject({ ok: true });
    expect(watch).toHaveBeenCalledWith(context, { min: 200, max: 200 });
    expect(states.get(id).contextUsage.tokens).toBeGreaterThan(0);
    expect(await command("activate", id, cfg)).toMatchObject({ ok: true });
    expect(estimate.mock.calls.map(([, options]) => options.at)).toEqual([fixture.tail]);

    // Compaction-only live state is busy for configure, even without a run.
    await root.commit(async tx => { (await tx.doc(LiveDoc, root.id)).compactions = [{ taskId: 123, reason: "manual" }]; }, context);
    const enabled = { ...cfg, tools: ["read", "worker"] }, count = requests.length;
    expect(await command("configure", id, enabled)).toMatchObject({ ok: false, code: "busy" });
    expect(requests.length).toBe(count);
    failEstimate = true;
    const next = await root.commit(async tx => {
      delete (await tx.doc(LiveDoc, root.id)).compactions;
      return append(tx, root.id, "second");
    }, context);
    await command("activate", id, cfg);
    expect(states.get(id).messages.at(-1)?.content).toBe("second");
    expect(states.get(id).contextUsage).toBeUndefined();
    expect(await command("configure", id, enabled)).toMatchObject({ ok: true });
    const updated = { ...cfg, model: "other", thinking_level: "low" };
    expect(await command("configure", id, updated)).toMatchObject({ ok: true });
    expect(requests.length).toBe(count + 1);
    expect(estimate.mock.calls.map(([, options]) => options.at)).toEqual([fixture.tail, next.id]);
    expect(await command("release", id, updated)).toMatchObject({ ok: true });
  } finally { estimate.mockRestore(); watch.mockRestore(); }
});

test("cold fork and replay leave running tasks, queued work and recovery untouched", async () => {
  const cfg = config("3"), source = "source", destinationId = "fork-aaaaaaaaaa";
  const { root, selection, task, input } = await seed(cfg, source, async (tx, id) => {
    await append(tx, id, "earlier prompt");
    const { id: selection } = await tx.appendEntry(id, { kind: "pi.assistant", model: [{ role: "assistant",
      timestamp: 0, stopReason: "stop", content: [{ type: "text", text: "completed reply" }] }] });
    const { id: input } = await append(tx, id, "interrupted prompt");
    const placed = await tx.createSubmission({ conversationId: id, type: "input", status: "placed", entry: input, requestId: "placed" });
    const queued = await tx.createSubmission({ conversationId: id, type: "input", status: "queued", requestId: "queued" });
    const task = await tx.createTask(GenerationTask, {}, { conversationId: id, ownership: { kind: "conversation" }, submissionIds: [placed.id] });
    (await tx.doc(LiveDoc, id)).run = { taskId: task, inputs: [placed.id], turns: 0, first: input };
    (await tx.doc(InboxDoc, id)).items.push({ id: queued.id, mode: "followUp", content: "queued prompt" });
    return { selection, task, input };
  });
  const db = stores.get(storeFor(cfg));
  db.run("UPDATE tasks SET status = 'running', record = json_set(record, '$.state', json(?)) WHERE id = ?",
    JSON.stringify({ status: "running", checkpoint: { phase: "request", cutoff: input } }), task);
  const rows = (...tables) => tables.map(table => db.query(`SELECT * FROM ${table} ORDER BY rowid`).all());
  const work = () => [
    ...rows("tasks", "submissions", "entries"),
    db.query(`SELECT d.record, r.* FROM documents d JOIN document_revisions r ON r.document_id = d.id
      WHERE d.scope_kind = 'conversation' AND d.owner_id = ? ORDER BY d.id, r.seq`).all(root.id),
  ];
  const before = work();
  const count = requests.length;
  const fork = () => command("fork", source, cfg, { destinationId, entryId: String(selection), role: "assistant" });
  expect(await fork()).toMatchObject({ ok: true, forkDraft: "" });
  expect(work()).toEqual(before);
  const committed = rows("conversations", "documents", "document_revisions");
  expect(await fork()).toMatchObject({ ok: true, forkDraft: "" });
  expect(rows("conversations", "documents", "document_revisions")).toEqual(committed);
  expect(await command("activate", "trigger", cfg)).toMatchObject({ ok: true, recoveryHuddles: [source] });
  expect(work()).toEqual(before);
  expect(rows("conversations", "documents", "document_revisions")).toEqual(committed);
  expect(requests.length).toBe(count);
  expect(states.has(source)).toBe(false);
  expect(states.has(destinationId)).toBe(false);
  const history = await frames("shared_transcript", destinationId, { workspaceKey: cfg.directory_key });
  expect(history.transcript.map(entry => entry.text)).toEqual(["earlier prompt", "completed reply"]);
  const storage = await SqliteStorage.open(database(storeFor(cfg), false));
  try {
    const { ids } = await document(storage, bindings, { kind: "session" });
    const scope = conversationId => ({ kind: "conversation", conversationId });
    expect(Object.keys(ids).sort()).toEqual([`huddle:${destinationId}`, `huddle:${source}`]);
    expect(await document(storage, AgentDoc, scope(root.id))).toEqual({ model: { provider: "offline", modelId: "source" } });
    const dest = scope(ids[`huddle:${destinationId}`]);
    expect(await document(storage, AgentDoc, dest)).toMatchObject({ model: { provider: `pwk:${destinationId}`, modelId: cfg.model } });
    expect(await document(storage, LiveDoc, dest)).toEqual({});
    expect(await document(storage, InboxDoc, dest)).toEqual({ items: [] });
  } finally { await storage.close(context); }
});
