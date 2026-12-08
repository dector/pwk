import type { ConversationView, LiveState } from "@earendil-works/pi-durable";

export type Message = { id: string; role: "user" | "assistant" | "tool"; content: string; timestamp: number };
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

export function snapshot(view: ConversationView): State {
  const messages: Message[] = [];
  for (const entry of view.entries) {
    for (const [index, model] of (entry.model ?? []).entries()) {
      const role = model.role === "toolResult" ? "tool" : model.role;
      if (role !== "user" && role !== "assistant" && role !== "tool") continue;
      messages.push({ id: `${entry.id}:${index}`, role, content: text(model.content), timestamp: model.timestamp });
    }
  }
  const live = view.docs["pi.live"] as LiveState | undefined;
  const partial = live?.generation?.message;
  if (partial) messages.push({
    id: `stream:${live?.run?.taskId ?? "generation"}:${live?.generation?.attempt ?? 0}`,
    role: "assistant",
    content: text(partial.content),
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
  // Preserve the message window even for pathological tool/model output; only trim content.
  while (Buffer.byteLength(JSON.stringify(state)) > MAX_STATE_BYTES) {
    const largest = state.messages.reduce((a, b) => a.content.length >= b.content.length ? a : b);
    largest.content = `[earlier content truncated]\n${largest.content.slice(-Math.floor(largest.content.length / 2))}`;
  }
  return state;
}
