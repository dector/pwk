import type { QueueSummary } from "./prompt-queue.ts";
import type { ModelThinkingLevel } from "@earendil-works/pi-ai";
import { InboxDoc, UsageDoc, type ConversationView, type InboxState, type LiveState, type UsageState } from "@earendil-works/pi-durable";

import { toneInput, type Tone } from "./tone.ts";
import { finalReply, originalDraft, turnBoundary } from "./fork.ts";

export type ToolCall = {
  id: string;
  name: string;
  arguments: Record<string, unknown>;
  argumentsTruncated?: boolean;
  status: "pending" | "running" | "sleeping" | "waiting" | "succeeded" | "failed" | "interrupted" | "unknown";
  resultEntryId?: string;
};
export type Message = { id: string; forkEntryId?: string; role: "user" | "assistant" | "tool" | "shell"; content: string; toneChange?: Tone; thinking?: string; latestActivity?: "thinking" | "tool"; timestamp: number; toolCalls?: ToolCall[] };
export type ContextUsage = { tokens: number; contextWindow: number };
export type SessionUsage = { input: number; output: number; cacheRead?: number };
export type RateLimitWindow = { usedPercent: number; windowMinutes: number; resetAtUnix?: number };
export type RateLimits = { model: string; windows: RateLimitWindow[] };
export type State = { queue?: QueueSummary & { revision: number }; tone?: Tone; messages: Message[]; status: "idle" | "running" | "failed"; error?: string; continueFailureId?: string; usageLimitResetAtUnix?: number; contextUsage?: ContextUsage; sessionUsage?: SessionUsage; rateLimits?: RateLimits; thinkingLevels?: { model: string; levels: ModelThinkingLevel[] }; finishedReplyId?: number; steeringQueued?: boolean };
const MAX_MESSAGES = 200;
const MAX_STATE_BYTES = 6 * 1024 * 1024;

function usageLimitResetAt(detail: string): number | undefined {
  // The provider exposes the structured 429 body inside the model error text.
  const body = detail.trim().replace(/^pwk API error \(429\):\s*/, "");
  try {
    const payload = JSON.parse(body);
    const error = payload?.error ?? payload;
    const reset = error?.resets_at;
    if (error?.type === "usage_limit_reached" && Number.isSafeInteger(reset) && reset > 0) return reset;
  } catch {
    // Other model errors may not contain JSON.
  }
  return undefined;
}

export function messageText(content: unknown): string {
  if (typeof content === "string") return content;
  if (!Array.isArray(content)) return "";
  return content.flatMap((part) => {
    if (!part || typeof part !== "object") return [];
    if (part.type === "text" && typeof part.text === "string") return [part.text];
    if (part.type === "image") return ["[image]"];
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

function toolCalls(content: unknown, streaming = false): ToolCall[] | undefined {
  if (!Array.isArray(content)) return undefined;
  const calls: ToolCall[] = content.flatMap((part) => {
    if (!part || typeof part !== "object" || Array.isArray(part) || part.type !== "toolCall" || typeof part.id !== "string" || typeof part.name !== "string") return [];
    return [{
      id: part.id, name: part.name,
      arguments: part.arguments && typeof part.arguments === "object" && !Array.isArray(part.arguments) ? part.arguments : {},
      status: streaming ? "pending" : "unknown",
    }];
  });
  return calls.length ? calls : undefined;
}

// Preserve ordering between thinking and tools, which are projected into separate fields.
function latestActivity(content: unknown): Message["latestActivity"] {
  if (!Array.isArray(content)) return undefined;
  for (let i = content.length - 1; i >= 0; i--) {
    const part = content[i];
    if (!part || typeof part !== "object") continue;
    if (part.type === "thinking" && !part.redacted && typeof part.thinking === "string" && part.thinking.trim()) return "thinking";
    if (part.type === "toolCall" && typeof part.id === "string" && typeof part.name === "string") return "tool";
  }
  return undefined;
}

function sessionUsage(view: ConversationView): SessionUsage | undefined {
  // Use the durable ledger, not the bounded transcript window. It also counts
  // tool rounds and compaction calls that aren't shown as chat replies.
  const usage = view.docs[UsageDoc.definition.kind] as UsageState | undefined;
  let input = 0;
  let output = 0;
  let cacheRead = 0;
  for (const model of Object.values(usage?.models ?? {})) {
    // Pi separates uncached input, cache reads and cache writes.
    input += model.input + model.cacheRead + model.cacheWrite;
    output += model.output;
    cacheRead += model.cacheRead;
  }
  if (input === 0 && output === 0) return undefined;
  // Pi's OpenAI adapters normalize missing cache counters to zero.
  return { input, output, cacheRead: cacheRead > 0 ? cacheRead : undefined };
}

export function runFailureText(failure: NonNullable<LiveState["runFailure"]>): string {
  return `${failure.reason}${failure.detail ? `: ${failure.detail}` : ""}`;
}

export function snapshot(view: ConversationView, contextUsage?: ContextUsage, canFork = false): State {
  const messages: Message[] = [];
  let finishedReplyId: number | undefined;
  const results = new Map<string, { entryId: string; status: ToolCall["status"] }>();
  let safeBefore = view.before === undefined;
  for (const entry of view.entries) {
    const forkEntryId = canFork && (finalReply(entry) || (safeBefore && originalDraft(entry) !== undefined)) ? String(entry.id) : undefined;
    if (canFork) safeBefore = turnBoundary(entry) ?? safeBefore;
    const transition = toneInput(entry);
    for (const [index, model] of (entry.model ?? []).entries()) {
      if (model.role === "toolResult") {
        if (entry.kind === "pi.tool-result") {
          const data = entry.data;
          const diagnostics = data && typeof data === "object" && !Array.isArray(data) ? data.diagnostics : undefined;
          const interrupted = Array.isArray(diagnostics) && diagnostics.some((diagnostic) =>
            diagnostic && typeof diagnostic === "object" && !Array.isArray(diagnostic) &&
            (diagnostic.code === "aborted" || diagnostic.code === "interrupted")
          );
          results.set(model.toolCallId, { entryId: String(entry.id), status: interrupted ? "interrupted" : model.isError ? "failed" : "succeeded" });
        }
        continue;
      }
      const role = model.role;
      if (role !== "user" && role !== "assistant") continue;
      // Project only committed final replies, not streamed text, tool rounds, or errors.
      if (entry.kind === "pi.assistant" && model.role === "assistant" &&
          (model.stopReason === "stop" || model.stopReason === "length" ||
           (model.stopReason === "toolUse" && !model.content.some((part) => part.type === "toolCall")))) {
        finishedReplyId = entry.id;
      }
      const data = entry.kind === "pwk.shell" ? entry.data : undefined;
      const shellContent = data && typeof data === "object" && !Array.isArray(data) && typeof data.content === "string" ? data.content : undefined;
      messages.push({
        id: `${entry.id}:${index}`, forkEntryId, role: shellContent === undefined ? role : "shell", content: shellContent ?? transition?.text ?? messageText(model.content),
        toneChange: transition?.tone,
        thinking: role === "assistant" ? thinking(model.content) : undefined,
        latestActivity: role === "assistant" ? latestActivity(model.content) : undefined,
        toolCalls: role === "assistant" ? toolCalls(model.content) : undefined,
        timestamp: model.timestamp,
      });
    }
  }
  const live = view.docs["pi.live"] as LiveState | undefined;
  const inbox = view.docs[InboxDoc.definition.kind] as InboxState | undefined;
  const partial = live?.generation?.message;
  if (partial) messages.push({
    id: `stream:${live?.run?.taskId ?? "generation"}:${live?.generation?.attempt ?? 0}`,
    role: "assistant",
    content: messageText(partial.content),
    thinking: thinking(partial.content),
    latestActivity: latestActivity(partial.content),
    toolCalls: toolCalls(partial.content, true),
    timestamp: partial.timestamp,
  });
  const slots = new Map((live?.tools ?? []).map((tool) => [tool.callId, tool]));
  for (const message of messages) {
    for (const call of message.toolCalls ?? []) {
      const result = results.get(call.id);
      if (result) {
        call.resultEntryId = result.entryId;
        call.status = result.status;
      }
      const slot = slots.get(call.id);
      if (!slot) continue;
      if (slot.entry !== undefined) call.resultEntryId = String(slot.entry);
      // A settled task without a result is not evidence that the tool succeeded.
      const status: string = slot.status;
      if (status === "done") {
        const interrupted = slot.diagnostics?.some((diagnostic) => diagnostic.code === "aborted" || diagnostic.code === "interrupted");
        call.status = result && (slot.entry === undefined || String(slot.entry) === result.entryId) ? result.status : interrupted ? "interrupted" : slot.unoffered ? "failed" : "unknown";
      } else if (status === "pending" || status === "running" || status === "sleeping" || status === "waiting") {
        call.status = status;
      } else if (status === "error" || status === "failed") {
        call.status = "failed";
      } else if (status === "interrupted") {
        call.status = "interrupted";
      } else {
        call.status = "unknown";
      }
    }
  }
  const failure = live?.runFailure;
  const failed = failure && failure.reason !== "aborted" && failure.reason !== "reset";
  const state: State = {
    messages: messages.slice(-MAX_MESSAGES),
    status: live?.run ? "running" : failed ? "failed" : "idle",
    contextUsage,
    sessionUsage: sessionUsage(view),
    finishedReplyId,
    steeringQueued: live?.run && inbox?.items.some((item) => item.mode === "steer") ? true : undefined,
  };
  if (state.status === "failed" && failure) {
    if (failure.reason === "model_error") {
      state.continueFailureId = String(failure.taskId);
      if (failure.detail) state.usageLimitResetAtUnix = usageLimitResetAt(failure.detail);
    }
    state.error = state.usageLimitResetAtUnix !== undefined ? "Usage limit reached" : runFailureText(failure).slice(0, 4096);
  }
  // Bound oversized snapshots without silently changing argument values or
  // evicting the whole transcript for one large write/edit call.
  while (Buffer.byteLength(JSON.stringify(state)) > MAX_STATE_BYTES && state.messages.length) {
    const largest = state.messages.flatMap((message) =>
      (["content", "thinking"] as const).map((field) => ({ message, field, length: message[field]?.length ?? 0 }))
    ).reduce((a, b) => a.length >= b.length ? a : b);
    const largestCall = state.messages.flatMap((message) => message.toolCalls ?? [])
      .filter((call) => !call.argumentsTruncated)
      .map((call) => ({ call, bytes: Buffer.byteLength(JSON.stringify(call.arguments)) }))
      .sort((a, b) => b.bytes - a.bytes)[0];
    if (largestCall && largestCall.bytes > Math.max(128, largest.length)) {
      largestCall.call.arguments = {};
      largestCall.call.argumentsTruncated = true;
    } else if (largest.length > 128) {
      const value = largest.message[largest.field]!;
      largest.message[largest.field] = `[earlier content truncated]\n${value.slice(-Math.floor(value.length / 2))}`;
    } else {
      state.messages.shift();
    }
  }
  return state;
}
