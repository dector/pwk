import { Database } from "bun:sqlite";
import { stat } from "node:fs/promises";
import type { SqliteValue } from "@earendil-works/pi-durable/storage/sqlite";
import { readQueueCounts } from "./prompt-queue.ts";

export async function readBunQueueCounts(path: string, huddleIds: readonly string[]) {
  try { await stat(path); }
  catch (error) {
    if ((error as NodeJS.ErrnoException).code === "ENOENT") return [];
    throw error;
  }
  const db = new Database(path, { readonly: true });
  try {
    return await readQueueCounts({
      async all<T extends object>(sql: string, ...params: SqliteValue[]) {
        return db.query<T, SqliteValue[]>(sql).all(...params);
      },
    }, huddleIds);
  } finally {
    db.close();
  }
}
