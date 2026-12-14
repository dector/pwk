import { defineTool } from "@earendil-works/pi-durable";
import { obj, str } from "@earendil-works/pi-schema";

const specs = {
  web_search: { path: "web-search", field: "query", description: "Search the public web. Returns result URLs, titles, and snippets." },
  web_fetch: { path: "web-fetch", field: "url", description: "Extract text from a public HTTP or HTTPS URL." },
};
export const isWebTool = name => Object.hasOwn(specs, name);

async function request(url, timeout, body, signal) {
  const apiKey = process.env.PWK_PROVIDER_API_KEY;
  if (!apiKey) throw new Error("Ruta web tools require a provider API key.");
  const controller = new AbortController();
  const abort = () => controller.abort();
  signal?.throwIfAborted();
  signal?.addEventListener("abort", abort, { once: true });
  const timer = setTimeout(abort, timeout);
  let reader;
  try {
    const response = await fetch(url, {
      headers: { Accept: "application/json", Authorization: `Bearer ${apiKey}`,
        ...(body === undefined ? {} : { "Content-Type": "application/json" }) },
      method: body === undefined ? "GET" : "POST", body, redirect: "error", signal: controller.signal,
    });
    reader = response.body?.getReader();
    if (!response.ok) return { status: response.status };
    if (!reader) throw new Error("Missing response body");
    const chunks = [];
    let size = 0;
    for (;;) {
      const { done, value } = await reader.read();
      if (done) break;
      size += value.byteLength;
      if (size > 256 * 1024) throw new Error("Response too large");
      chunks.push(value);
    }
    return { data: JSON.parse(Buffer.concat(chunks).toString("utf8")) };
  } catch {
    signal?.throwIfAborted();
    // Never pass proxy response bodies, credentials, or transport errors through.
    throw new Error(controller.signal.aborted ? "Ruta web tool request timed out." : "Ruta web tool request failed.");
  } finally {
    clearTimeout(timer);
    signal?.removeEventListener("abort", abort);
    controller.abort();
    await reader?.cancel().catch(() => {});
  }
}

export async function discoverWebTools(config, toolsURL) {
  const available = new Set();
  if (!config.tools?.some(isWebTool) || typeof toolsURL !== "string") return available;
  try {
    const base = config.base_url.replace(/\/+$/, "");
    const expected = new URL(`${base}/tools`);
    // The catalog is only a capability signal, never authority to send credentials elsewhere.
    if (new URL(toolsURL, `${base}/`).href !== expected.href) return available;
    const { data } = await request(expected.href, 10_000);
    if (Array.isArray(data?.tools)) {
      for (const entry of data.tools) {
        const name = entry?.name;
        if (typeof name === "string" && isWebTool(name) && entry.method === "POST" &&
            entry.path === `${expected.pathname}/${specs[name].path}`) available.add(name);
      }
    }
  } catch {
    // Unavailable discovery should not prevent chat or huddle recovery.
  }
  return available;
}

function errorResult(text) {
  return { output: [{ type: "text", text }], isError: true };
}

export function createWebTools(huddleFor) {
  return Object.entries(specs).map(([name, { path, field, description }]) => defineTool({
    name, description,
    parameters: obj({ [field]: str({ minLength: 1, description: field === "query" ? "Search query (1–400 characters)" : "Public URL (up to 4096 bytes)" }) }),
    replay: "unsafe", // A repeat may incur an upstream provider charge.
    async execute(args, api, context) {
      const huddle = huddleFor(api.conversationId);
      if (!huddle?.config.tools.includes(name) || !huddle.webTools.has(name)) return errorResult(`Ruta tool ${name} is unavailable.`);
      const input = args[field].trim();
      if (!input || (field === "query" ? [...input].length > 400 : Buffer.byteLength(input) > 4096)) {
        return errorResult(field === "query" ? "Expected a query of 1–400 characters." : "Expected a URL of up to 4096 bytes.");
      }
      const body = JSON.stringify({ [field]: input });
      if (Buffer.byteLength(body) > 8192) return errorResult("Ruta tool request exceeds 8 KiB.");
      const { status, data } = await request(`${huddle.config.base_url.replace(/\/+$/, "")}/tools/${path}`, 35_000, body, context.abortSignal);
      if (status) return errorResult(`Ruta tool ${name} failed (HTTP ${status}).`);
      return { output: [{ type: "text", text: JSON.stringify(data) }] };
    },
  }));
}
