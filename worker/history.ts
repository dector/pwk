import { BACKGROUND_CONTEXT as context } from "@earendil-works/chord/context";
import { AssistantEntry, ROOT_CONVERSATION_ID, UserEntry, type ConversationId, type Cursor, type Storage } from "@earendil-works/pi-durable";
import { toneInput } from "./tone.ts";
import { messageText } from "./state.ts";
import { CommandError } from "./protocol.ts";

const MAX_EXCERPT = 640;
type Excerpt = { role: "user" | "assistant"; text: string };
export type HistoryPreview = { first?: Excerpt; last?: Excerpt };

function excerpt(content: string): string {
  let result = "";
  let length = 0;
  let space = false;
  for (const char of content) {
    if (/\s/u.test(char)) {
      space = length > 0;
      continue;
    }
    if (length + Number(space) >= MAX_EXCERPT) return result + "…";
    if (space) { result += " "; length++; space = false; }
    result += char;
    length++;
  }
  return result;
}

export async function historyPreview(storage: Storage, conversationId: ConversationId = ROOT_CONVERSATION_ID): Promise<HistoryPreview> {
  return (await readHistory(storage, conversationId)).preview;
}

export async function historyPreviewWithMessagePresence(storage: Storage, conversationId: ConversationId = ROOT_CONVERSATION_ID) {
  const { preview, hasMessages } = await readHistory(storage, conversationId);
  return { ...preview, hasMessages };
}

// Scan committed history. Excerpts omit synthetic prompts and non-text messages.
async function readHistory(storage: Storage, conversationId: ConversationId): Promise<{ preview: HistoryPreview; hasMessages: boolean }> {
  if (!await storage.conversation(conversationId, context)) return { preview: {}, hasMessages: false };
  let hasMessages = false;
  async function find(first: boolean) {
    let cursor: Cursor | undefined;
    do {
      const page = await storage.scanEntries({ conversationId, order: first ? "ascending" : "descending" }, 16, cursor, context);
      for (const entry of page.items) {
        hasMessages ||= entry.model?.some((model) => model.role === "user" || model.role === "assistant") ?? false;
        const transition = toneInput(entry);
        const role: Excerpt["role"] | undefined = (transition || UserEntry.is(entry)) ? "user" : !first && AssistantEntry.is(entry) ? "assistant" : undefined;
        if (!role) continue;
        const message = entry.model?.find((model) => model.role === role);
        const text = excerpt(transition?.text ?? messageText(message?.content));
        if (text) return { id: entry.id, excerpt: { role, text } };
      }
      cursor = page.next;
    } while (cursor);
  }
  const first = await find(true);
  const last = await find(false);
  const preview = { first: first?.excerpt, last: last?.id !== first?.id ? last?.excerpt : undefined };
  return { preview, hasMessages };
}

type TranscriptEntry = {
  role: "user" | "assistant" | "shell" | "tool-call" | "tool-result";
  timestamp: number;
  text: string;
  tool?: string;
  callId?: string;
  isError?: boolean;
};

export async function sharedTranscript(storage: Storage, conversationId: ConversationId): Promise<TranscriptEntry[]> {
  const latest = await storage.scanEntries({ conversationId, order: "descending" }, 1, undefined, context);
  const maxEntryId = latest.items[0]?.id;
  if (maxEntryId === undefined) return [];
  const transcript: TranscriptEntry[] = [];
  let bytes = 0;
  function append(item: TranscriptEntry) {
    bytes += Buffer.byteLength(JSON.stringify(item)) + 1;
    if (bytes > 7 * 1024 * 1024) throw new CommandError("transcript_too_large", "Shared transcript exceeds the worker response limit");
    transcript.push(item);
  }
  let cursor: Cursor | undefined;
  do {
    const page = await storage.scanEntries({ conversationId, maxEntryId, order: "ascending" }, 64, cursor, context);
    for (const entry of page.items) {
      const transition = toneInput(entry);
      for (const model of entry.model ?? []) {
        const timestamp = model.timestamp;
        // Allowlist transcript entries; synthetic prompts and thinking do not belong on the page.
        if (model.role === "user" && (transition || UserEntry.is(entry))) {
          append({ role: "user", timestamp, text: transition?.text ?? messageText(model.content) });
        } else if (model.role === "user" && entry.kind === "pwk.shell") {
          const data = entry.data;
          if (data && typeof data === "object" && !Array.isArray(data) && typeof data.content === "string") {
            append({ role: "shell", timestamp, text: data.content });
          }
        } else if (model.role === "assistant" && AssistantEntry.is(entry)) {
          for (const part of model.content) {
            if (part.type === "toolCall") {
              append({ role: "tool-call", timestamp, tool: part.name, callId: part.id, text: JSON.stringify(part.arguments, null, 2) });
            } else if (part.type === "text" && part.text) {
              append({ role: "assistant", timestamp, text: part.text });
            }
          }
        } else if (model.role === "toolResult" && entry.kind === "pi.tool-result") {
          append({ role: "tool-result", timestamp, tool: model.toolName, callId: model.toolCallId, text: messageText(model.content), isError: model.isError });
        }
      }
    }
    cursor = page.next;
  } while (cursor);
  return transcript;
}
