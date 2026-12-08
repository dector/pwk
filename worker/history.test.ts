import { expect, test } from "bun:test";
import { mkdtemp, rm } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { BACKGROUND_CONTEXT as context } from "@earendil-works/chord/context";
import { ROOT_CONVERSATION_ID as conversationId, type EntryRecord, type EntryId, type StorageWrite } from "@earendil-works/pi-durable";
import { historyPreview } from "./history.ts";
import { openSqliteStorage } from "./sqlite.ts";

function user(content: string, kind = "pi.user"): Omit<EntryRecord, "id" | "conversationId"> {
  return { kind, model: [{ role: "user", timestamp: 0, content }] };
}

test("history excerpts survive reopening and ignore non-conversation entries", async () => {
  const dir = await mkdtemp(join(tmpdir(), "pwk-history-"));
  const path = join(dir, "agent.sqlite");
  let storage = await openSqliteStorage(path);
  try {
    expect(await historyPreview(storage)).toEqual({});
    const append = async (entries: Omit<EntryRecord, "id" | "conversationId">[], create = false) => {
      const writes: StorageWrite[] = create ? [{ type: "conversation", value: { id: conversationId } }] : [];
      for (const entry of entries) {
        writes.push({ type: "entry", value: { ...entry, conversationId, id: await storage.mintId<EntryId>() } });
      }
      const result = await storage.commit([writes], () => {}, context);
      expect(result.kind).toBe("stored");
    };
    await append([user("  First\n  prompt  ")], true);
    expect(await historyPreview(storage)).toEqual({ first: { role: "user", text: "First prompt" } });
    const reply: Omit<EntryRecord, "id" | "conversationId"> = {
      kind: "pi.assistant",
      model: [{
        role: "assistant", timestamp: 0, content: [{ type: "text", text: "🎉".repeat(800) }],
        api: "openai-completions", provider: "openai", model: "test", stopReason: "stop",
        usage: { input: 0, output: 0, cacheRead: 0, cacheWrite: 0, totalTokens: 0, cost: { input: 0, output: 0, cacheRead: 0, cacheWrite: 0, total: 0 } },
      }],
    };
    await append([...Array.from({ length: 205 }, (_, i) => user(`Earlier prompt ${i}`)), reply,
      ...Array.from({ length: 18 }, () => user("Synthetic summary", "pi.compaction"))]);
    await storage.close(context);
    storage = await openSqliteStorage(path, false);
    expect(await historyPreview(storage)).toEqual({
      first: { role: "user", text: "First prompt" },
      last: { role: "assistant", text: "🎉".repeat(640) + "…" },
    });
  } finally {
    await storage.close(context);
    await rm(dir, { recursive: true, force: true });
  }
});
