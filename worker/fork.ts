import { BACKGROUND_CONTEXT as context } from "@earendil-works/chord/context";
import { AssistantEntry, CompactionEntry, ResetEntry, SystemEntry, UserEntry, type Conversation, type EntryId, type EntryRecord } from "@earendil-works/pi-durable";
import { toneInput } from "./tone.ts";

export function finalReply(entry: EntryRecord): boolean {
  const message = entry.model?.[0];
  return AssistantEntry.is(entry) && entry.model?.length === 1 && message?.role === "assistant" &&
    (message.stopReason === "stop" || message.stopReason === "length" || message.stopReason === "toolUse") &&
    !message.content.some((part) => part.type === "toolCall");
}

export function originalDraft(entry: EntryRecord): string | undefined {
  const message = entry.model?.[0];
  const transition = toneInput(entry);
  if ((!UserEntry.is(entry) && !transition) || entry.model?.length !== 1 || message?.role !== "user") return;
  const text = transition?.text ?? message.content;
  // PWK's persisted draft is plain text. Don't silently convert or truncate it.
  if (typeof text === "string" && text.trim() && Buffer.byteLength(text) <= 64 * 1024 &&
      !/[\x00-\x09\x0b-\x1f\x7f-\x9f]/u.test(text)) return text;
}

// Undefined means this entry doesn't establish or disturb a turn boundary.
// A user input placed during a tool round is not the start of a fresh turn.
export function turnBoundary(entry: EntryRecord): boolean | undefined {
  if (entry.edits?.length) return false;
  if (entry.head === entry.id && ResetEntry.is(entry)) return true;
  if (CompactionEntry.is(entry) || SystemEntry.is(entry) || entry.kind === "pwk.shell" ||
      (entry.head === undefined && !entry.model?.length)) return;
  return finalReply(entry);
}

export async function forkPoint(source: Conversation, entryId: EntryId, role: "user" | "assistant") {
  const { items: [entry] } = await source.entries({ minEntryId: entryId, maxEntryId: entryId }, 1, undefined, context);
  if (!entry) return;
  if (role === "assistant") return finalReply(entry) ? { at: entry.id, draft: "" } : undefined;
  const draft = originalDraft(entry);
  if (draft === undefined) return;
  if (entryId === 1) return { at: undefined, draft };
  const query = { maxEntryId: (entryId - 1) as EntryId };
  let page = await source.entries(query, 32, undefined, context);
  const at = page.items[0]?.id;
  // Keep the immediate predecessor as the native cutoff, even if a system or
  // shell entry lies between it and the last completed turn.
  for (;;) {
    for (const previous of page.items) {
      const safe = turnBoundary(previous);
      if (safe !== undefined) return safe ? { at, draft } : undefined;
    }
    if (!page.next) return { at, draft }; // No preceding turn, possibly no entries at all.
    page = await source.entries(query, 32, page.next, context);
  }
}
