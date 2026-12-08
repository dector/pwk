import { createModels, createProvider } from "@earendil-works/pi-ai/models";
import { openAICompletionsApi } from "@earendil-works/pi-ai/api/openai-completions.lazy";

export const providerId = "pwk";
export function defaultModelConfig() {
  return {
    provider: providerId,
    model: process.env.PWK_MODEL?.trim() || "cheff",
    base_url: (process.env.PWK_PROVIDER_BASE_URL?.trim() || "http://127.0.0.1:23162/v1").replace(/\/+$/, ""),
  };
}

export function createWorkerModels(config: { provider: string; model: string; base_url: string }) {
  const { provider: providerId, model: modelId, base_url: baseUrl } = config;
  const models = createModels();
  // pi-ai 1.8.0 has no openaiChatProvider factory. This is its compatible-chat equivalent.
  models.setProvider(createProvider({
    id: providerId,
    name: "PWK OpenAI-compatible chat",
    baseUrl,
    auth: {
      apiKey: {
        name: "PWK provider API key",
        async resolve() {
          const apiKey = process.env.PWK_PROVIDER_API_KEY;
          return apiKey ? { auth: { apiKey }, source: "PWK_PROVIDER_API_KEY" } : undefined;
        },
      },
    },
    models: [{
      id: modelId,
      name: modelId,
      provider: providerId,
      api: "openai-completions",
      baseUrl,
      reasoning: true,
      thinkingLevelMap: { xhigh: "xhigh", max: "max" },
      input: ["text"],
      cost: { input: 0, output: 0, cacheRead: 0, cacheWrite: 0 },
      contextWindow: 128000,
      maxTokens: 8192,
      compat: { supportsStore: false, supportsDeveloperRole: false },
    }],
    api: openAICompletionsApi(),
  }));
  return models;
}
