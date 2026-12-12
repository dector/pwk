import { expect, test } from "bun:test";
import type { AssistantMessage, Model, Api, ProviderResponse } from "@earendil-works/pi-ai";
import { createAssistantMessageEventStream } from "@earendil-works/pi-ai/utils/event-stream";
import { modelRetryDelay, retryModelStream, usageLimit, type ModelRetry } from "./model-retry.ts";

const model = { api: "openai-responses", provider: "pwk", id: "test" } as Model<Api>;
const message = (errorMessage: string): AssistantMessage => ({
  role: "assistant", content: [], api: model.api, provider: model.provider, model: model.id,
  errorMessage, timestamp: Date.now(), stopReason: "error",
  usage: { input: 0, output: 0, cacheRead: 0, cacheWrite: 0, totalTokens: 0,
    cost: { input: 0, output: 0, cacheRead: 0, cacheWrite: 0, total: 0 } },
});
const http = (status: number, headers: ProviderResponse["headers"] = {}): ProviderResponse => ({ status, headers });

const resetAt = 1_900_000_000;
for (const key of ["type", "code"]) {
  test(`Codex subscription limit in error.${key} overrides retry signals`, () => {
    const detail = `pwk API error (429): {"error":{"${key}":"usage_limit_reached","resets_at":${resetAt},"message":"server overloaded"}}`;
    expect(usageLimit(detail)).toEqual({ resetAtUnix: resetAt });
    expect(modelRetryDelay(message(detail), http(429, { "retry-after": "1" }), 1)).toBeUndefined();
  });
}

test("only confirmed transient failures retry, and provider delays must fit", () => {
  for (const [status, error] of [
    [429, "Too Many Requests"], [429, "subscription_sharing_usage_limit_exceeded"],
    [429, "usage_limit_reached"], [401, "server overloaded"], [400, "invalid request"],
  ] as const) {
    expect(modelRetryDelay(message(error), http(status, { "retry-after": "2" }), 1)).toBeUndefined();
  }
  expect(modelRetryDelay(message("rate_limit_exceeded"), http(429, { "retry-after": "2" }), 1)).toBe(2000);
  expect(modelRetryDelay(message("slow_down"), http(429, { "retry-after-ms": "200" }), 1)).toBe(200);
  expect(modelRetryDelay(message("server_is_overloaded"), http(200), 3)).toBeGreaterThanOrEqual(4000);
  expect(modelRetryDelay(message("connection error"), undefined, 1)).toBeGreaterThanOrEqual(1000);
  expect(modelRetryDelay(message("service unavailable"), http(503, { "retry-after": "11" }), 1)).toBeUndefined();
  expect(modelRetryDelay(message("service unavailable"), http(503, { "x-should-retry": "false" }), 1)).toBeUndefined();
});

test("stream retries at most three times and publishes waiting, running, and cleared states", async () => {
  const states: (ModelRetry | undefined)[] = [];
  let requests = 0;
  const stream = retryModelStream((options) => {
    requests++;
    expect(options.maxRetries).toBe(0);
    void options.onResponse?.(http(503, { "retry-after": "0" }), model);
    const events = createAssistantMessageEventStream();
    events.push({ type: "error", reason: "error", error: message("overloaded") });
    return events;
  }, model, undefined, (retry) => states.push(retry));
  expect((await stream.result()).stopReason).toBe("error");
  expect(requests).toBe(4);
  expect(states.map((state) => state && [state.attempt, state.maxAttempts, state.retryAtUnixMs !== undefined])).toEqual([
    [1, 3, true], [1, 3, false], [2, 3, true], [2, 3, false], [3, 3, true], [3, 3, false], undefined,
  ]);
});

test("interrupting the backoff cancels the retry", async () => {
  const abort = new AbortController();
  let requests = 0;
  const stream = retryModelStream(() => {
    requests++;
    const events = createAssistantMessageEventStream();
    events.push({ type: "error", reason: "error", error: message("overloaded") });
    return events;
  }, model, { signal: abort.signal }, (retry) => { if (retry) abort.abort(); });
  expect((await stream.result()).stopReason).toBe("aborted");
  expect(requests).toBe(1);
});

test("a stream that exposed partial tool content is never replayed", async () => {
  let requests = 0;
  const stream = retryModelStream(() => {
    requests++;
    const events = createAssistantMessageEventStream();
    events.push({ type: "toolcall_start", contentIndex: 0, partial: { ...message(""), content: [{ type: "toolCall", id: "one", name: "write", arguments: {} }] } });
    events.push({ type: "error", reason: "error", error: message("overloaded") });
    return events;
  }, model, undefined, () => { throw new Error("must not retry"); });
  expect((await stream.result()).errorMessage).toBe("overloaded");
  expect(requests).toBe(1);
});
