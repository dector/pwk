import { Database } from "bun:sqlite";
import { stat } from "node:fs/promises";
import type { SqliteDatabase, SqliteExecutor } from "@earendil-works/pi-durable/storage/sqlite";

export type QueueSummary = { count: number; autoAdvance: boolean; autoSendCount: number };

type QueueItem = { content: string; version: number; sending: number; submissionId: string | null; recallRequestId: string | null };

// Browse inactive projects without opening a harness or migrating their queue table.
export async function readQueueCounts(path: string, huddleIds: string[]) {
  try { await stat(path); }
  catch (error) {
    if ((error as NodeJS.ErrnoException).code === "ENOENT") return [];
    throw error;
  }
  const db = new Database(path, { readonly: true });
  try {
    const columns = db.query<{ name: string }, []>("PRAGMA table_info(pwk_queued_prompts)").all();
    if (!columns.length) return [];
    const pending = ["submission_id", "recall_request_id"]
      .filter((name) => columns.some((column) => column.name === name))
      .map((name) => ` AND ${name} IS NULL`).join("");
    return db.query<{ uid: string; count: number }, [string]>(`
      SELECT huddle_id AS uid, count(*) AS count FROM pwk_queued_prompts
      WHERE huddle_id IN (SELECT value FROM json_each(?))${pending} GROUP BY huddle_id
    `).all(JSON.stringify(huddleIds));
  } finally {
    db.close();
  }
}

export class PromptQueue {
  constructor(private readonly database: SqliteDatabase) {}

  async initialize(): Promise<void> {
    await this.database.transaction(async (tx) => {
      await tx.exec(`
        CREATE TABLE IF NOT EXISTS pwk_queued_prompts (
          position INTEGER PRIMARY KEY,
          huddle_id TEXT NOT NULL,
          request_id TEXT NOT NULL,
          parent_request_id TEXT,
          content TEXT NOT NULL,
          UNIQUE (huddle_id, request_id),
          FOREIGN KEY (huddle_id, parent_request_id) REFERENCES pwk_queued_prompts (huddle_id, request_id)
        );
        CREATE INDEX IF NOT EXISTS pwk_queued_prompts_order ON pwk_queued_prompts (huddle_id, position);
      `);
      const columns = await tx.all<{ name: string }>("PRAGMA table_info(pwk_queued_prompts)");
      if (!columns.some(({ name }) => name === "version")) {
        await tx.exec(`
          ALTER TABLE pwk_queued_prompts ADD COLUMN version INTEGER NOT NULL DEFAULT 1;
          ALTER TABLE pwk_queued_prompts ADD COLUMN original_content TEXT;
          ALTER TABLE pwk_queued_prompts ADD COLUMN sending INTEGER NOT NULL DEFAULT 0;
          ALTER TABLE pwk_queued_prompts ADD COLUMN submission_id TEXT;
        `);
      }
      if (!columns.some(({ name }) => name === "recall_request_id")) {
        await tx.exec("ALTER TABLE pwk_queued_prompts ADD COLUMN recall_request_id TEXT");
      }
      if (!columns.some(({ name }) => name === "auto_send")) {
        await tx.exec("ALTER TABLE pwk_queued_prompts ADD COLUMN auto_send INTEGER NOT NULL DEFAULT 0");
      }
    });
  }

  async summary(huddleId: string, db: SqliteExecutor = this.database): Promise<QueueSummary> {
    const row = await db.get<{ count: number; autoSendCount: number }>(`
      SELECT count(*) AS count, coalesce(sum(auto_send), 0) AS autoSendCount
      FROM pwk_queued_prompts WHERE huddle_id = ? AND submission_id IS NULL AND recall_request_id IS NULL
    `, huddleId);
    return { count: row?.count ?? 0, autoAdvance: false, autoSendCount: row?.autoSendCount ?? 0 };
  }

  async nextAutoSend(huddleId: string) {
    return this.database.get<{ id: string; version: number }>(`
      SELECT request_id AS id, version FROM pwk_queued_prompts
      WHERE huddle_id = ? AND auto_send = 1 AND submission_id IS NULL AND recall_request_id IS NULL
      ORDER BY position LIMIT 1
    `, huddleId);
  }

  async previews(huddleId: string, offset: number) {
    const rows = await this.database.all<{ id: string; content: string; version: number; autoSend: number }>(`
      SELECT request_id AS id, content, version, auto_send AS autoSend FROM pwk_queued_prompts
      WHERE huddle_id = ? AND submission_id IS NULL AND recall_request_id IS NULL ORDER BY position LIMIT 10 OFFSET ?
    `, huddleId, offset);
    return rows.map(({ id, version, content, autoSend }) => ({
      id, version, autoSend: autoSend === 1, preview: Array.from(content.trim().replace(/\s+/gu, " ")).slice(0, 512).join(""),
    }));
  }

  async item(huddleId: string, id: string, db: SqliteExecutor = this.database): Promise<QueueItem | undefined> {
    return db.get<QueueItem>(`
      SELECT content, version, sending, submission_id AS submissionId, recall_request_id AS recallRequestId
      FROM pwk_queued_prompts WHERE huddle_id = ? AND request_id = ?
    `, huddleId, id);
  }

  async edit(huddleId: string, id: string, version: number, content: string) {
    return this.database.transaction(async (tx) => {
      const item = await this.item(huddleId, id, tx);
      if (!item || item.submissionId || item.recallRequestId) return "not_found";
      if (item.sending) return "busy";
      if (item.version === version + 1 && item.content === content) return; // Retry after a lost reply.
      if (item.version !== version) return "queue_conflict";
      await tx.run(`
        UPDATE pwk_queued_prompts SET original_content = coalesce(original_content, content), content = ?, version = version + 1
        WHERE huddle_id = ? AND request_id = ?
      `, content, huddleId, id);
    });
  }

  async recall(huddleId: string, id: string, version: number, requestId: string) {
    return this.database.transaction(async (tx) => {
      const item = await this.item(huddleId, id, tx);
      if (!item || item.submissionId) return "not_found";
      if (item.recallRequestId !== null) {
        return item.recallRequestId === requestId && item.version === version ? this.summary(huddleId, tx) : "not_found";
      }
      if (item.sending) return "busy";
      if (item.version !== version) return "queue_conflict";
      // Retain the row for retry deduplication and to preserve its parent links.
      await tx.run("UPDATE pwk_queued_prompts SET recall_request_id = ? WHERE huddle_id = ? AND request_id = ?", requestId, huddleId, id);
      return this.summary(huddleId, tx);
    });
  }

  async reserveSend(huddleId: string, id: string, version: number) {
    return this.database.transaction(async (tx) => {
      const item = await this.item(huddleId, id, tx);
      if (!item || item.recallRequestId) return "not_found";
      if (item.submissionId) return item;
      if (item.version !== version) return "queue_conflict";
      // Keep the text frozen across a lost admission response. A retry uses the same durable submission key.
      await tx.run("UPDATE pwk_queued_prompts SET sending = 1 WHERE huddle_id = ? AND request_id = ?", huddleId, id);
      return item;
    });
  }

  async finishSend(huddleId: string, id: string, submissionId: string | null) {
    // Keep sent rows as idempotency records and to preserve the parent links.
    await this.database.run(`
      UPDATE pwk_queued_prompts SET sending = 0, submission_id = ? WHERE huddle_id = ? AND request_id = ?
    `, submissionId, huddleId, id);
  }

  async append(huddleId: string, requestId: string, content: string, autoSend = false) {
    return this.database.transaction(async (tx) => {
      const changes = await tx.runCounted(`
        INSERT INTO pwk_queued_prompts (huddle_id, request_id, parent_request_id, content, auto_send)
        VALUES (?, ?, (SELECT request_id FROM pwk_queued_prompts WHERE huddle_id = ? ORDER BY position DESC LIMIT 1), ?, ?)
        ON CONFLICT (huddle_id, request_id) DO NOTHING
      `, huddleId, requestId, huddleId, content, Number(autoSend));
      const saved = await tx.get<{ content: string; autoSend: number }>(`
        SELECT coalesce(original_content, content) AS content, auto_send AS autoSend FROM pwk_queued_prompts WHERE huddle_id = ? AND request_id = ?
      `, huddleId, requestId);
      if (saved?.content !== content || saved.autoSend !== Number(autoSend)) return;
      return { summary: await this.summary(huddleId, tx), added: changes > 0 };
    });
  }
}
