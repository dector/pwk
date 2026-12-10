import type { SqliteDatabase, SqliteExecutor } from "@earendil-works/pi-durable/storage/sqlite";

export class PromptQueue {
  constructor(private readonly database: SqliteDatabase) {}

  async initialize(): Promise<void> {
    await this.database.exec(`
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
  }

  async summary(huddleId: string, db: SqliteExecutor = this.database) {
    const row = await db.get<{ count: number }>("SELECT count(*) AS count FROM pwk_queued_prompts WHERE huddle_id = ?", huddleId);
    return { count: row?.count ?? 0, autoAdvance: false };
  }

  async previews(huddleId: string, offset: number): Promise<string[]> {
    const rows = await this.database.all<{ content: string }>(`
      SELECT content FROM pwk_queued_prompts WHERE huddle_id = ? ORDER BY position LIMIT 10 OFFSET ?
    `, huddleId, offset);
    return rows.map(({ content }) => Array.from(content.trim().replace(/\s+/gu, " ")).slice(0, 512).join(""));
  }

  async append(huddleId: string, requestId: string, content: string) {
    return this.database.transaction(async (tx) => {
      await tx.run(`
        INSERT INTO pwk_queued_prompts (huddle_id, request_id, parent_request_id, content)
        VALUES (?, ?, (SELECT request_id FROM pwk_queued_prompts WHERE huddle_id = ? ORDER BY position DESC LIMIT 1), ?)
        ON CONFLICT (huddle_id, request_id) DO NOTHING
      `, huddleId, requestId, huddleId, content);
      const saved = await tx.get<{ content: string }>(
        "SELECT content FROM pwk_queued_prompts WHERE huddle_id = ? AND request_id = ?", huddleId, requestId,
      );
      if (saved?.content !== content) return;
      return this.summary(huddleId, tx);
    });
  }
}
