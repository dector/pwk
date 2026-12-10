import { expect, test } from "bun:test";
import { mkdtemp, rm } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";

test("queue requests retain their reply IDs and replay a completed send", async () => {
  const dir = await mkdtemp(join(tmpdir(), "pwk-queue-test-"));
  const provider = Bun.serve({
    hostname: "127.0.0.1", port: 0,
    fetch(req) {
      if (new URL(req.url).pathname !== "/v1/models") return new Response("Test provider", { status: 400 });
      return Response.json({ data: [{ id: "test", "ext-ruta": { supported_endpoints: ["/v1/chat/completions"] } }] });
    },
  });
  const projectUuid = "00000000-0000-4000-8000-000000000001";
  const queue = { method: "prompt_queue", huddleId: "chat", projectUuid };
  const send = { ...queue, queueItemId: "item", queueVersion: 1, queueSend: true };
  const commands = [
    { ...queue, id: "inactive" },
    { id: "activate", method: "activate", huddleId: "chat", config: {
      provider: "pwk", model: "test", base_url: new URL("/v1", provider.url).href,
      cwd: dir, project_uuid: projectUuid, tools: [], skills: [], system_prompt: "", thinking_level: "off",
    } },
    { ...queue, id: "append", requestId: "item", content: "hello" },
    { ...queue, id: "read", queueItemId: "item" },
    { ...send, id: "send" },
    { ...send, id: "retry" },
  ];
  const worker = Bun.spawn([process.execPath, "run", join(import.meta.dir, "index.ts")], {
    stdin: new Blob([commands.map((cmd) => JSON.stringify(cmd)).join("\n") + "\n"]),
    stdout: "pipe", stderr: "pipe",
    env: { ...Bun.env, ENGINE_DATA_DIR: dir, PWK_PROVIDER_API_KEY: "test" },
    timeout: 8000,
  });
  try {
    const [exit, stdout, stderr] = await Promise.all([worker.exited, new Response(worker.stdout).text(), new Response(worker.stderr).text()]);
    if (exit !== 0) throw new Error(`Worker exited ${exit}: ${stderr}`);
    const replies = new Map<string, Record<string, unknown>>(stdout.trim().split("\n").map((line) => JSON.parse(line)).filter((frame) => frame.id).map((frame) => [frame.id, frame]));
    expect(replies.get("inactive")).toMatchObject({ ok: false, code: "not_active" });
    expect(replies.get("activate")).toMatchObject({ ok: true });
    expect(replies.get("append")).toMatchObject({ ok: true, queue: { count: 1 } });
    expect(replies.get("read")).toMatchObject({ ok: true, queueItem: { content: "hello", version: 1 } });
    const sent = replies.get("send");
    expect(sent).toMatchObject({ ok: true, queue: { count: 0 }, submissionId: expect.any(String) });
    expect(replies.get("retry")).toEqual({ ...sent, id: "retry" });
  } finally {
    provider.stop(true);
    await rm(dir, { recursive: true, force: true });
  }
}, 10000);
