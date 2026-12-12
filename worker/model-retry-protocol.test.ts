import { expect, test } from "bun:test";
import { mkdtemp, rm } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
import type { State } from "./state.ts";

test("worker retries overload, then stops on a Codex subscription limit", async () => {
  const dir = await mkdtemp(join(tmpdir(), "pwk-retry-test-"));
  const resetAt = Math.floor(Date.now() / 1000) + 5 * 3600;
  let requests = 0;
  const provider = Bun.serve({
    hostname: "127.0.0.1", port: 0,
    fetch(req) {
      switch (new URL(req.url).pathname) {
        case "/v1/models":
          return Response.json({ data: [{ id: "test", "ext-ruta": { supported_endpoints: ["/v1/responses"] } }] });
        case "/v1/responses":
          if (++requests === 1) return Response.json({ error: { code: "server_overloaded" } }, {
            status: 503, headers: { "retry-after-ms": "200" },
          });
          return Response.json({ error: { type: "usage_limit_reached", resets_at: resetAt } }, {
            status: 429, headers: { "retry-after-ms": "200" },
          });
        default:
          return new Response(null, { status: 404 });
      }
    },
  });
  const worker = Bun.spawn([process.execPath, "run", join(import.meta.dir, "index.ts")], {
    stdin: "pipe", stdout: "pipe", stderr: "inherit",
    env: { ...Bun.env, ENGINE_DATA_DIR: dir, PWK_PROVIDER_API_KEY: "test" },
    timeout: 5000,
  });
  const config = {
    provider: "pwk", model: "test", base_url: new URL("/v1", provider.url).href,
    cwd: dir, tools: [], skills: [], system_prompt: "", thinking_level: "off",
  };
  const states: State[] = [];
  try {
    for (const command of [
      { id: "activate", method: "activate", huddleId: "chat", config },
      { id: "submit", method: "submit", huddleId: "chat", config, requestId: "hello", content: "hello" },
    ]) worker.stdin.write(JSON.stringify(command) + "\n");
    worker.stdin.flush();
    let pending = "";
    for await (const chunk of worker.stdout.pipeThrough(new TextDecoderStream())) {
      const lines = (pending + chunk).split("\n");
      pending = lines.pop()!;
      for (const line of lines) {
        const frame = JSON.parse(line);
        if (frame.ok === false) throw new Error(frame.error);
        if (frame.event === "state") states.push(frame.state);
      }
      if (states.some((state) => state.status === "failed")) break;
    }
    expect(states.find((state) => state.retry?.retryAtUnixMs)?.retry).toEqual({ attempt: 1, maxAttempts: 3, retryAtUnixMs: expect.any(Number) });
    expect(states.find((state) => state.retry && !state.retry.retryAtUnixMs)?.retry).toEqual({ attempt: 1, maxAttempts: 3 });
    const failed = states.find((state) => state.status === "failed");
    expect(failed).toMatchObject({ error: "Usage limit reached", usageLimitResetAtUnix: resetAt, continueFailureId: expect.any(String) });
    expect(failed?.retry).toBeUndefined();
    expect(requests).toBe(2);
  } finally {
    worker.stdin.end();
    await worker.exited;
    provider.stop(true);
    await rm(dir, { recursive: true, force: true });
  }
}, 8000);
