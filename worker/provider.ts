import { createProvider } from "@earendil-works/pi-ai/models";
import { openAICompletionsApi } from "@earendil-works/pi-ai/api/openai-completions.lazy";
import { openAIResponsesApi } from "@earendil-works/pi-ai/api/openai-responses.lazy";
import type { ModelThinkingLevel, ProviderStreams, StreamOptions } from "@earendil-works/pi-ai";
import { retryModelStream, type ModelRetry } from "./model-retry.ts";
import type { RateLimitWindow } from "./state.ts";

export const providerId = "pwk";
export const standaloneProviderId = "openai-compatible";
export const thinkingLevels: readonly ModelThinkingLevel[] = ["off", "minimal", "low", "medium", "high", "xhigh", "max"];
export class ProviderConfigurationError extends Error {}
export class ModelUnavailableError extends ProviderConfigurationError {}

export function defaultModelConfig() {
  const model = process.env.PWK_MODEL?.trim() || "cheff";
  const prefix = `${providerId}/`;
  return {
    provider: providerId,
    model: model.startsWith(prefix) ? model.slice(prefix.length) : model,
    base_url: (process.env.PWK_PROVIDER_BASE_URL?.trim() || "http://127.0.0.1:23162/v1").replace(/\/+$/, ""),
  };
}

function object(value: unknown): Record<string, unknown> | undefined {
  return value !== null && typeof value === "object" && !Array.isArray(value) ? value as Record<string, unknown> : undefined;
}

async function discoverModel(baseUrl: string, modelId: string) {
  const apiKey = process.env.PWK_PROVIDER_API_KEY;
  const controller = new AbortController();
  const timer = setTimeout(() => controller.abort(), 10000);
  let reader: ReadableStreamDefaultReader<Uint8Array> | undefined;
  try {
    const response = await fetch(`${baseUrl.replace(/\/+$/, "")}/models`, {
      headers: { Accept: "application/json", ...(apiKey ? { Authorization: `Bearer ${apiKey}` } : {}) },
      signal: controller.signal,
      redirect: "error",
    });
    if (!response.ok) throw new ProviderConfigurationError(`Model discovery failed (HTTP ${response.status})`);
    if (!response.body) throw new ProviderConfigurationError("Model discovery returned an empty body");
    reader = response.body.getReader();
    const chunks: Uint8Array[] = [];
    let size = 0;
    while (true) {
      const { done, value } = await reader.read();
      if (done) break;
      size += value.byteLength;
      if (size > 2 * 1024 * 1024) throw new ProviderConfigurationError("Model discovery response exceeds 2 MiB");
      chunks.push(value);
    }
    let payload: unknown;
    try { payload = JSON.parse(Buffer.concat(chunks).toString("utf8")); }
    catch { throw new ProviderConfigurationError("Model discovery returned invalid JSON"); }
    const list = object(payload);
    const data = list?.data;
    if (!Array.isArray(data)) throw new ProviderConfigurationError("Model discovery response must contain a data array");
    const matches = data.map(object).filter((entry) => entry?.id === modelId);
    if (matches.length === 0) throw new ModelUnavailableError(`Model ${modelId} is not listed by the provider`);
    if (matches.length !== 1) throw new ProviderConfigurationError("Selected model must appear exactly once in provider /models");
    const ruta = object(list?.["ext-ruta"]);
    const capabilities = object(ruta?.capabilities);
    // TODO(tech-debt): Move Ruta capability discovery and credentialed tool
    // transport to the Go host. Pass resolved capabilities to the worker
    // instead of interpreting proxy metadata here.
    return { metadata: matches[0]!, projectTracking: capabilities?.project_tracking === true, toolsURL: ruta?.tools_url };
  } catch (error) {
    if (error instanceof ProviderConfigurationError) throw error;
    // Never expose transport messages, URLs, response bodies, or credentials.
    throw new ProviderConfigurationError(controller.signal.aborted ? "Model discovery timed out" : "Model discovery request failed");
  } finally {
    controller.abort();
    await reader?.cancel().catch(() => {});
    clearTimeout(timer);
  }
}

function responsesOptions<T extends StreamOptions>(options?: T) {
  const onPayload: NonNullable<StreamOptions["onPayload"]> = async (payload, model) => {
    const replacement = await options?.onPayload?.(payload, model);
    const body = replacement === undefined ? payload : replacement;
    // Raw Responses backends require this field; an empty value is valid for
    // standard Responses too. Keep pi-ai's instruction messages in input intact.
    const data = object(body);
    return data && data.instructions === undefined ? { ...data, instructions: "" } : body;
  };
  // Keep routing tied to the durable provider session even when caching is off.
  const headers = options?.sessionId
    ? { "session-id": options.sessionId, ...options.headers }
    : options?.headers;
  return { ...options, headers, onPayload };
}

function readRateLimits(headers: Record<string, string>): RateLimitWindow[] {
  const values = new Map(Object.entries(headers).map(([name, value]) => [name.toLowerCase(), value]));
  const now = Math.floor(Date.now() / 1000);
  return ["primary", "secondary"].flatMap((window) => {
    const number = (name: string) => {
      const value = values.get(`x-codex-${window}-${name}`)?.trim();
      return value && /^\d+(?:\.\d+)?$/.test(value) ? Number(value) : NaN;
    };
    const usedPercent = number("used-percent");
    const windowMinutes = number("window-minutes");
    if (!(usedPercent >= 0 && usedPercent <= 100) || !Number.isSafeInteger(windowMinutes) || windowMinutes <= 0) return [];
    const resetAt = number("reset-at");
    const resetAfter = number("reset-after-seconds");
    const resetAtUnix = Number.isSafeInteger(resetAt) && resetAt > 0 ? resetAt
      : Number.isSafeInteger(now + resetAfter) && resetAfter >= 0 ? now + resetAfter : undefined;
    return [{ usedPercent, windowMinutes, resetAtUnix }];
  });
}

export type ProviderObservers = {
  rateLimits: (windows: RateLimitWindow[]) => void;
  retry: (retry: ModelRetry | undefined) => void;
};

function observedApi(api: ProviderStreams, observe?: ProviderObservers, responses = false, project?: string): ProviderStreams {
  function withOptions<T extends StreamOptions>(options?: T) {
    let configured: StreamOptions | undefined = responses ? responsesOptions(options) : options;
    if (project) {
      const callFetch = configured?.fetch ?? fetch;
      // Discovery rejects redirects; tagged requests must stay on that endpoint too.
      const taggedFetch = (...[input, init]: Parameters<typeof fetch>) => callFetch(input, { ...init, redirect: "error" });
      configured = {
        ...configured,
        headers: { ...configured?.headers, "X-Ruta-Project": project },
        fetch: Object.assign(taggedFetch, { preconnect: callFetch.preconnect }),
      };
    }
    if (!observe) return configured;
    const onResponse: NonNullable<StreamOptions["onResponse"]> = async (response, model) => {
      const windows = readRateLimits(response.headers);
      if (windows.length) observe.rateLimits(windows);
      await options?.onResponse?.(response, model);
    };
    return { ...configured, onResponse };
  }
  return {
    ...api,
    stream: (model, context, options) => observe
      ? retryModelStream((attempt) => api.stream(model, context, attempt), model, withOptions(options), observe.retry)
      : api.stream(model, context, withOptions(options)),
    streamSimple: (model, context, options) => observe
      ? retryModelStream((attempt) => api.streamSimple(model, context, { ...options, ...attempt }), model, withOptions(options), observe.retry)
      : api.streamSimple(model, context, withOptions(options)),
  };
}

function positiveInteger(value: unknown, fallback: number): number {
  return typeof value === "number" && Number.isSafeInteger(value) && value > 0 ? value : fallback;
}

export async function discoverWorkerProvider(config: { provider: string; model: string; base_url: string; project_name?: string; thinking_level?: ModelThinkingLevel }, observe?: ProviderObservers, providerId = config.provider) {
  const { model: modelId, base_url: baseUrl } = config;
  const standalone = config.provider === standaloneProviderId;
  const { metadata, projectTracking, toolsURL } = await discoverModel(baseUrl, modelId);
  const project = !standalone && projectTracking ? config.project_name : undefined;
  const ruta = object(metadata["ext-ruta"]);
  const efforts: unknown = ruta?.reasoning_efforts;
  const advertisedThinkingLevels = Array.isArray(efforts)
    ? [...new Set(efforts.filter((level): level is ModelThinkingLevel => typeof level === "string" && thinkingLevels.includes(level as ModelThinkingLevel)))]
    : [];
  const extension = ruta ?? object(metadata["ext-pproxy"]);
  // Standard OpenAI-compatible catalogs need only advertise a model ID.
  const endpoints = extension?.supported_endpoints ?? (standalone ? ["/v1/chat/completions"] : undefined);
  if (!Array.isArray(endpoints) || endpoints.length === 0 || endpoints.some((endpoint) => typeof endpoint !== "string")) {
    throw new ProviderConfigurationError("Selected model requires a nonempty supported_endpoints array in ext-ruta or legacy ext-pproxy metadata");
  }
  const api = endpoints.includes("/v1/chat/completions") ? "openai-completions"
    : endpoints.includes("/v1/responses") ? "openai-responses" : undefined;
  if (!api) throw new ProviderConfigurationError("Selected model advertises no supported chat/completions or responses endpoint");
  const input: ("text" | "image")[] = Array.isArray(extension?.input) && extension.input.length > 0 && extension.input.every((item) => item === "text" || item === "image")
    ? extension.input : ["text"];
  const provider = createProvider({
    id: providerId,
    name: standalone ? "OpenAI-compatible provider" : "PWK OpenAI-compatible provider",
    baseUrl,
    auth: {
      apiKey: {
        name: "PWK provider API key",
        async resolve() {
          const apiKey = process.env.PWK_PROVIDER_API_KEY;
          if (apiKey) return { auth: { apiKey }, source: "PWK_PROVIDER_API_KEY" };
          // Satisfy the SDK's key requirement without sending a bearer token.
          if (standalone) return { auth: { apiKey: "unused", headers: { Authorization: null } }, source: "unauthenticated" };
          return undefined;
        },
      },
    },
    models: [{
      id: modelId,
      name: modelId,
      provider: providerId,
      api,
      baseUrl,
      reasoning: !standalone || (config.thinking_level !== undefined && config.thinking_level !== "off"),
      thinkingLevelMap: { xhigh: "xhigh", max: "max" },
      input,
      cost: { input: 0, output: 0, cacheRead: 0, cacheWrite: 0 },
      contextWindow: positiveInteger(extension?.context_window, 128000),
      maxTokens: positiveInteger(extension?.max_tokens, 8192),
      ...(api === "openai-completions" ? { compat: { supportsStore: false, supportsDeveloperRole: false } } : {}),
    }],
    api: {
      "openai-completions": observedApi(openAICompletionsApi(), observe, false, project),
      "openai-responses": observedApi(openAIResponsesApi(), observe, true, project),
    },
  });
  return { provider, advertisedThinkingLevels, toolsURL: standalone ? undefined : toolsURL };
}
