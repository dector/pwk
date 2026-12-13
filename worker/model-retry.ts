import type { AssistantMessage, AssistantMessageEventStream, Model, Api, ProviderResponse, StreamOptions } from "@earendil-works/pi-ai";
import { createAssistantMessageEventStream } from "@earendil-works/pi-ai/utils/event-stream";
import { sleep } from "@earendil-works/pi-ai/utils/sleep";
import { isContextOverflow } from "@earendil-works/pi-ai/utils/overflow";

const MAX_RETRIES = 3;
const MAX_DELAY_MS = 10_000;

export type ModelRetry = { attempt: number; maxAttempts: number; retryAtUnixMs?: number };

// Pi's Codex adapter inspects error.code/type and resets_at. Unlike Pi's
// generic retry classifier, do not treat an unqualified HTTP 429 as transient.
const usageLimitCode = /\b(?:usage_limit_reached|usage_not_included|subscription_sharing_usage_limit_exceeded|subscription_sharing_workplace_individual_usage_limit_exceeded|insufficient_quota)\b/i;

export function usageLimit(detail: string): { resetAtUnix?: number } | undefined {
  if (!usageLimitCode.test(detail) && !/\b(?:usage limit (?:reached|exceeded)|hit your ChatGPT usage limit|quota exceeded|out of budget)\b/i.test(detail)) return;
  // The SDK may prepend the HTTP status again and unwrap the error object.
  const body = detail.trim().replace(/^.*? API error \(\d{3}\):\s*/, "").replace(/^\d{3}\s+(?=\{)/, "");
  try {
    const payload = JSON.parse(body);
    const error = payload?.error ?? payload;
    if ([error?.type, error?.code].includes("usage_limit_reached")) {
      const reset = error.resets_at;
      if (Number.isSafeInteger(reset) && reset > 0) return { resetAtUnix: reset };
    }
  } catch {
    // Stream errors can carry the code without a JSON body.
  }
  return {};
}

const overload = /\b(?:server_is_overloaded|server_overloaded|overloaded_error|overloaded|server_busy|servers are currently busy|currently experiencing high demand|model is at capacity)\b/i;
const throttling = /\b(?:rate_limit_exceeded|slow_down|rate increased too quickly)\b/i;
const transport = /\b(?:connection (?:error|lost|closed|timed out)|fetch failed|network error|ECONNRESET|ECONNREFUSED|ETIMEDOUT|EPIPE|EAI_AGAIN|upstream_stream_read_error|stream (?:was interrupted|ended before a terminal response event))\b/i;

export function modelRetryDelay(message: AssistantMessage, response: ProviderResponse | undefined, attempt: number): number | undefined {
  const detail = message.errorMessage ?? "";
  if (attempt > MAX_RETRIES || message.stopReason !== "error" || usageLimit(detail) || isContextOverflow(message)) return;
  const status = response?.status;
  if (response?.headers["x-should-retry"]?.toLowerCase() === "false") return;
  if (status === 429) {
    if (!throttling.test(detail) && !overload.test(detail)) return;
  } else if (status === undefined || (status >= 200 && status < 300)) {
    if (!overload.test(detail) && !throttling.test(detail) && !transport.test(detail)) return;
  } else if (![500, 502, 503, 504].includes(status)) return;

  const ms = response?.headers["retry-after-ms"]?.trim();
  const after = response?.headers["retry-after"]?.trim();
  const hint = ms && Number.isFinite(Number(ms)) && Number(ms) >= 0 ? Number(ms)
    : after ? (/^\d+(?:\.\d+)?$/.test(after) ? Number(after) * 1000 : Date.parse(after) - Date.now()) : NaN;
  // Don't shorten a provider's wait just to fit the interactive budget.
  if (hint > MAX_DELAY_MS) return;
  if (Number.isFinite(hint) && hint >= 0) return hint;
  return Math.round(1000 * 2 ** (attempt - 1) * (1 + Math.random() * 0.25));
}

export function retryModelStream(
  start: (options: StreamOptions) => AssistantMessageEventStream,
  model: Model<Api>,
  options: StreamOptions | undefined,
  observe: (retry: ModelRetry | undefined) => void,
): AssistantMessageEventStream {
  const output = createAssistantMessageEventStream();
  const signal = options?.signal;
  let retrying = false;
  let started = false;
  let waitBudget = MAX_DELAY_MS;
  void (async () => {
    try {
      for (let attempt = 1; ; attempt++) {
        let response: ProviderResponse | undefined;
        let producedContent = false;
        let terminal: Parameters<typeof output.push>[0] | undefined;
        const events = start({
          ...options,
          maxRetries: 0, // Don't stack hidden SDK retries on these attempts.
          onResponse(info: ProviderResponse, model: Model<Api>) {
            response = info;
            return options?.onResponse?.(info, model);
          },
        });
        for await (const event of events) {
          if (event.type === "done" || event.type === "error") {
            terminal = event;
            continue;
          }
          if (event.type === "start") {
            if (started) continue;
            started = true;
          }
          if (event.partial.content.length > 0) producedContent = true;
          output.push(event);
        }
        const result = await events.result();
        // Never replay a partial answer/tool call. Retry just this model call,
        // not the user submission or any tools executed in earlier rounds.
        const delay = signal?.aborted || producedContent || result.content.length ? undefined : modelRetryDelay(result, response, attempt);
        if (delay === undefined || delay > waitBudget) {
          if (terminal) output.push(terminal);
          output.end(result);
          return;
        }
        waitBudget -= delay;
        retrying = true;
        const retry = { attempt, maxAttempts: MAX_RETRIES };
        observe({ ...retry, retryAtUnixMs: Date.now() + delay });
        if (signal) {
          await sleep(delay, signal).catch((error) => {
            if (!signal.aborted) throw error;
          });
        } else await new Promise<void>((resolve) => setTimeout(resolve, delay));
        if (signal?.aborted) {
          const { errorMessage: _, ...aborted } = result;
          output.push({ type: "error", reason: "aborted", error: { ...aborted, stopReason: "aborted" } });
          output.end();
          return;
        }
        observe(retry);
      }
    } finally {
      if (retrying) observe(undefined);
    }
  })().catch((error) => {
    const reason = signal?.aborted ? "aborted" : "error";
    output.push({ type: "error", reason, error: {
      role: "assistant", content: [], api: model.api, provider: model.provider, model: model.id,
      timestamp: Date.now(), stopReason: reason,
      errorMessage: reason === "error" && error instanceof Error ? error.message : undefined,
      usage: { input: 0, output: 0, cacheRead: 0, cacheWrite: 0, totalTokens: 0,
        cost: { input: 0, output: 0, cacheRead: 0, cacheWrite: 0, total: 0 } },
    } });
    output.end();
  });
  return output;
}
