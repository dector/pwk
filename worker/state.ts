import type { ConversationView, LiveState } from "@earendil-works/pi-durable";

export type Message = { id: string; role: "user" | "assistant" | "tool"; content: string; thinking?: string; timestamp: number };
export type State = { messages: Message[]; status: "idle" | "running" | "failed"; error?: string };
const MAX_MESSAGES = 200;
const MAX_STATE_BYTES = 6 * 1024 * 1024;

function text(content: unknown): string {
  if (typeof content === "string") return content;
  if (!Array.isArray(content)) return "";
  return content.flatMap((part) => {
    if (!part || typeof part !== "object") return [];
    if (part.type === "text" && typeof part.text === "string") return [part.text];
    if (part.type === "image") return ["[image]"];
    if (part.type === "toolCall") return [`[tool call: ${String(part.name)}]`];
    return [];
  }).join("\n");
}

function thinking(content: unknown): string | undefined {
  if (!Array.isArray(content)) return undefined;
  return content.flatMap((part) => {
    if (!part || typeof part !== "object" || part.redacted) return [];
    return part.type === "thinking" && typeof part.thinking === "string" ? [part.thinking] : [];
  }).join("\n") || undefined;
}

export function snapshot(view: ConversationView): State {
  const messages: Message[] = [];
  for (const entry of view.entries) {
    for (const [index, model] of (entry.model ?? []).entries()) {
      const role = model.role === "toolResult" ? "tool" : model.role;
      if (role !== "user" && role !== "assistant" && role !== "tool") continue;
      messages.push({ id: `${entry.id}:${index}`, role, content: text(model.content), thinking: role === "assistant" ? thinking(model.content) : undefined, timestamp: model.timestamp });
    }
  }
  const live = view.docs["pi.live"] as LiveState | undefined;
  const partial = live?.generation?.message;
  if (partial) messages.push({
    id: `stream:${live?.run?.taskId ?? "generation"}:${live?.generation?.attempt ?? 0}`,
    role: "assistant",
    content: text(partial.content),
    thinking: thinking(partial.content),
    timestamp: partial.timestamp,
  });
  for (const tool of live?.tools ?? []) {
    if (tool.output && !tool.entry) messages.push({ id: `tool:${tool.callId}`, role: "tool", content: tool.output, timestamp: messages.at(-1)?.timestamp ?? 0 });
  }
  const failure = live?.runFailure;
  const failed = failure && failure.reason !== "aborted" && failure.reason !== "reset";
  const state: State = {
    messages: messages.slice(-MAX_MESSAGES),
    status: live?.run ? "running" : failed ? "failed" : "idle",
  };
  if (state.status === "failed") state.error = `${failure!.reason}${failure!.detail ? `: ${failure!.detail}` : ""}`.slice(0, 4096);
  // Preserve the message window; trim either answer or thinking when output is oversized.
  while (Buffer.byteLength(JSON.stringify(state)) > MAX_STATE_BYTES) {
    const largest = state.messages.flatMap((message) =>
      (["content", "thinking"] as const).map((field) => ({ message, field, length: message[field]?.length ?? 0 }))
    ).reduce((a, b) => a.length >= b.length ? a : b);
    const value = largest.message[largest.field]!;
    largest.message[largest.field] = `[earlier content truncated]\n${value.slice(-Math.floor(value.length / 2))}`;
  }
  return state;
}
