// Exercise the distributed executables, not the source workers. All state is synthetic.
import assert from "node:assert/strict";
import { closeSync, cpSync, mkdirSync, mkdtempSync, openSync, readFileSync, readdirSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { join, resolve } from "node:path";

const headers = { "PWK-Protocol-Version": "1", "Content-Type": "application/json" };
const prompt = "before rollback";
const reply = "reply from the moejs turn";
const nextPrompt = "after rollback";
const nextReply = "reply from the Bun turn";
let providerRequests = 0;
let completions = 0;
let providerEnabled = true;
const provider = Bun.serve({
  hostname: "127.0.0.1",
  port: 0,
  async fetch(req) {
    providerRequests++;
    if (!providerEnabled) return new Response("provider disabled", { status: 503 });
    const path = new URL(req.url).pathname;
    if (req.method === "GET" && path === "/v1/models") {
      return Response.json({ data: [{ id: "fixture", "ext-ruta": { supported_endpoints: ["/v1/chat/completions"] } }] });
    }
    if (req.method === "POST" && path === "/v1/chat/completions") {
      const { messages } = await req.json();
      const turns = messages.filter((m) => m.role === "user" || m.role === "assistant").map((m) => m.content);
      if (JSON.stringify(turns) !== JSON.stringify(completions === 0 ? [prompt] : [prompt, reply, nextPrompt])) {
        return new Response(`unexpected model context: ${JSON.stringify(turns)}`, { status: 400 });
      }
      const chunk = {
        id: "chunk", model: "fixture", created: 1,
        choices: [{ index: 0, delta: { role: "assistant", content: completions++ === 0 ? reply : nextReply }, finish_reason: "stop" }],
      };
      return new Response(`data: ${JSON.stringify(chunk)}\n\ndata: [DONE]\n\n`, { headers: { "Content-Type": "text/event-stream" } });
    }
    return new Response("unexpected request", { status: 404 });
  },
});

async function json(url: string, method = "GET", body?: object) {
  const res = await fetch(url, { method, headers, body: JSON.stringify(body), signal: AbortSignal.timeout(15_000) });
  const text = await res.text();
  assert.ok(res.ok, `${method} ${url}: ${res.status} ${text}`);
  return JSON.parse(text);
}

async function withServer(asset: string, engine: string, cwd: string, check: (url: string, runtime: string) => Promise<void>) {
  const runtime = join(cwd, "runtime");
  mkdirSync(runtime);
  const binary = join(cwd, "pwkd");
  cpSync(resolve("dist", asset), binary);
  const reservation = Bun.serve({ hostname: "127.0.0.1", port: 0, fetch: () => new Response() });
  const port = reservation.port!;
  await reservation.stop(true);
  const log = join(cwd, "server.log");
  const fd = openSync(log, "w");
  const proc = Bun.spawn([binary], {
    cwd, stdout: fd, stderr: fd,
    env: {
      HOME: cwd, PATH: "", PORT: String(port), PWK_WORKER_RUNTIME_DIR: runtime,
      PWK_MODEL: "fixture", PWK_PROVIDER_API_KEY: "fake-only",
      PWK_PROVIDER_BASE_URL: new URL("/v1", provider.url).href,
    },
  });
  closeSync(fd);
  try {
    try {
      const url = `http://127.0.0.1:${port}`;
      const deadline = Date.now() + 10_000;
      while (true) {
        assert.equal(proc.exitCode, null, `${asset} exited before readiness`);
        const res = await fetch(`${url}/health`, { signal: AbortSignal.timeout(500) }).catch(() => null);
        if (res?.ok && (await res.json()).status === "ok") break;
        assert.ok(Date.now() < deadline, `${asset} did not become ready`);
        await Bun.sleep(100);
      }
      assert.match(readFileSync(log, "utf8"), new RegExp(`engine=${engine}\\b`));
      await check(url, runtime);
    } finally {
      proc.kill("SIGTERM");
      const force = setTimeout(() => proc.kill("SIGKILL"), 35_000);
      try { await proc.exited; } finally { clearTimeout(force); }
    }
    assert.equal(proc.exitCode, 0, `${asset} did not shut down cleanly`);
    assert.deepEqual(readdirSync(runtime), [], `${asset} left an extracted worker behind`);
  } catch (error) {
    console.error(readFileSync(log, "utf8"));
    throw error;
  }
}

async function turn(url: string, uid: string, content: string, expected: string[]) {
  const ws = new WebSocket(`${url.replace("http:", "ws:")}/huddles/${uid}/connect`, { headers });
  const requestId = crypto.randomUUID();
  const submit = () => ws.send(JSON.stringify({ type: "submit", requestId, content }));
  let lastFrame = "no frames";
  let timer: ReturnType<typeof setTimeout> | undefined;
  let retry: ReturnType<typeof setTimeout> | undefined;
  try {
    await new Promise<void>((done, fail) => {
      timer = setTimeout(() => fail(new Error(`timed out waiting for ${content}: ${lastFrame}`)), 20_000);
      let submitted = false;
      ws.addEventListener("error", (event) => fail(new Error(`chat connection failed: ${event.message}`)));
      ws.addEventListener("close", (event) => fail(new Error(`chat closed (${event.code}): ${lastFrame}`)));
      ws.addEventListener("message", (event) => {
        lastFrame = event.data;
        try {
          const frame = JSON.parse(event.data);
          const { type, state } = frame;
          // The server can briefly lock the huddle again to mark restored replies seen.
          if (type === "error" && frame.code === "busy" && frame.requestId === requestId) {
            retry = setTimeout(() => { if (ws.readyState === WebSocket.OPEN) submit(); }, 50);
            return;
          }
          assert.ok(type !== "error" && state?.status !== "failed", lastFrame);
          if (!state) return;
          const transcript = state.messages.map((message) => message.content);
          if (!submitted && type === "snapshot") {
            // Wait for the initial refresh to release the huddle lock before submitting.
            assert.deepEqual(transcript, expected.slice(0, -2));
            submitted = true;
            submit();
          } else if (state.status === "idle" && state.finishedReplyId > 0 && transcript.length >= expected.length) {
            assert.deepEqual(transcript, expected);
            done();
          }
        } catch (error) { fail(error); }
      });
    });
  } finally {
    clearTimeout(timer);
    clearTimeout(retry);
    ws.close();
  }
}

const scratch = mkdtempSync(join(tmpdir(), "pwk-rollback-"));
try {
  const workspace = join(scratch, "workspace");
  const source = join(scratch, "moejs");
  const rollback = join(scratch, "bun");
  for (const dir of [workspace, source, rollback]) mkdirSync(dir);
  let uid: string;
  await withServer("pwkd-linux-amd64", "moejs", source, async (url) => {
    const huddle = await json(`${url}/huddles`, "POST", { cwd: workspace, preset: "bare" });
    assert.ok(huddle.uid);
    uid = huddle.uid;
    await turn(url, uid, prompt, [prompt, reply]);
  });
  assert.equal(completions, 1);

  // Copy both stores only after shutdown; keep using the same synthetic workspace.
  cpSync(join(source, "pwk.db"), join(rollback, "pwk.db"));
  cpSync(join(source, ".pwk", "engine"), join(rollback, ".pwk", "engine"), { recursive: true });
  providerEnabled = false;
  const before = providerRequests;
  await withServer("pwkd-bun-linux-amd64", "bun", rollback, async (url, runtime) => {
    const history = await json(`${url}/huddles/${uid}/history-preview`);
    assert.equal(history.first?.text, prompt);
    assert.equal(history.last?.text, reply);
    assert.equal(providerRequests, before, "offline history contacted the provider");
    assert.ok(readdirSync(runtime).some((name) => name.startsWith("pwk-worker-")), "embedded Bun worker did not launch");

    providerEnabled = true;
    await turn(url, uid, nextPrompt, [prompt, reply, nextPrompt, nextReply]);
  });
  assert.equal(completions, 2);
  console.log("Release smoke passed: moejs turn, offline history on a copy, and resumed Bun turn (empty PATH).");
} finally {
  await provider.stop(true);
  rmSync(scratch, { recursive: true, force: true });
}
