import { CodemodeSandboxBase } from "@earendil-works/pi-codemode/portable";
import { createCodemodeExtension } from "@earendil-works/pi-durable/codemode";
// The pinned package doesn't export the prelude. Keep its helpers and bridge
// semantics instead of duplicating them; review this path on Pi upgrades.
import { PRELUDE_SOURCE } from "../node_modules/@earendil-works/pi-codemode/dist/runtime/prelude-source.js";

// Evaluated inside the isolated runtime, never inside the Durable guest.
const bootstrap = `((emit, input) => {
  const data = JSON.parse(input);
  const stringify = JSON.stringify;
  const deterministic = data.deterministic;
  const NativeDate = Date;
  let now = deterministic?.startedAt ?? NativeDate.now();
  let seed = deterministic?.seed ?? 0;
  let seq = 0;
  let issued = 0;
  function send(message) { emit(stringify(message)); }
  if (deterministic) {
    const VirtualDate = new Proxy(NativeDate, {
      apply: () => new NativeDate(now).toString(),
      construct: (target, args, newTarget) => Reflect.construct(target, args.length ? args : [now], newTarget),
    });
    NativeDate.now = () => now;
    NativeDate.prototype.constructor = VirtualDate;
    globalThis.Date = VirtualDate;
    Math.random = () => {
      seed = (seed + 0x6d2b79f5) >>> 0;
      let value = Math.imul(seed ^ (seed >>> 15), 1 | seed);
      value ^= value + Math.imul(value ^ (value >>> 7), 61 | value);
      return ((value ^ (value >>> 14)) >>> 0) / 4294967296;
    };
    delete globalThis.WeakRef;
    delete globalThis.FinalizationRegistry;
  }
  function bridge(kind, a, b, c) {
    if (kind === "call" || kind === "global") {
      issued++;
      send({ type: "call", id: a, target: kind === "call" ? "tool" : "global", name: b, args: c });
    } else if (kind === "output") {
      send({ type: "output", item: a === "image" ? { type: "image", data: b, mimeType: c } :
        { type: "text", text: b, ...(a === "console" ? { console: true } : {}) } });
    } else if (kind === "done") {
      send({ type: "done", ok: a, ...(a ? { value: b, writes: c } : { error: b }),
        ...(deterministic ? { during: { seq, issued } } : {}) });
    }
  }
  const api = ${PRELUDE_SOURCE}(bridge, stringify(data.tools), stringify(data.globals),
    stringify(data.store), stringify(data.pendingNamespaces));
  return {
    run: api.run,
    deliver(json) {
      const message = JSON.parse(json);
      if (deterministic) {
        seq = message.seq;
        if (Number.isFinite(message.now)) now = Math.max(now, message.now);
      }
      api.settle(message.id, message.ok, message.payload, message.properties);
    },
    idle() {
      api.stalled();
      if (deterministic) send({ type: "idle", seq, issued });
    },
  };
})`;

let nextID = 0;
function launch(data, events) {
  const id = String(++nextID);
  let stopped = false;
  let nextSeq = 1;
  const early = new Map();
  async function exchange(op, input, source = "", prelude = "") {
    const messages = JSON.parse(await hostCodemode(op, id, input, source, prelude));
    for (const message of messages ?? []) {
      if (stopped) break;
      events.message(message);
    }
  }
  function fail(error) {
    if (!stopped) events.failure({ kind: "sandbox", message: String(error.message ?? error) });
  }
  const { code, ...setup } = data;
  let queued = exchange("start", JSON.stringify(setup), code, bootstrap).catch(fail);
  function deliver(message) {
    queued = queued.then(() => {
      if (!stopped) return exchange("deliver", JSON.stringify(message));
    }).catch(fail);
  }
  return {
    post(message) {
      if (stopped) return;
      if (!data.deterministic) { deliver(message); return; }
      const { seq } = message;
      if (!Number.isInteger(seq) || seq < nextSeq || early.has(seq)) {
        fail(new Error("Invalid Codemode result sequence"));
        return;
      }
      early.set(seq, message);
      while (early.has(nextSeq)) {
        const next = early.get(nextSeq);
        early.delete(nextSeq++);
        deliver(next);
      }
    },
    async stop() {
      stopped = true;
      early.clear();
      await hostCodemode("stop", id, "", "", "");
    },
  };
}

const sandbox = new CodemodeSandboxBase({ timeoutMs: 60_000 }, launch);
// Opting in to scripting does not opt in to extra model calls or image generation.
const extension = createCodemodeExtension({ sandbox, models: false });
// Keep Pi's extension identity, grammar, and execution for saved calls. The old
// tool is selected only while an interrupted pre-rename turn is recovering.
export const [legacyCodemodeTool] = extension.tools;
export const codemodeJsTool = { ...legacyCodemodeTool, name: "codemode_js" };
export const codemode = { ...extension, tools: [codemodeJsTool, legacyCodemodeTool] };
