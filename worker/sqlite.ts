import { Database } from "bun:sqlite";
import { SqliteStorage, type SqliteDatabase, type SqliteExecutor, type SqliteValue } from "@earendil-works/pi-durable/storage/sqlite";

/** Async, serialized facade: transactions exclusively own their connection until settled. */
class BunSqliteDatabase implements SqliteDatabase {
  private readonly db: Database;
  private tail: Promise<unknown> = Promise.resolve();
  private closed = false;

  constructor(path: string, create: boolean) {
    this.db = new Database(path, { create, strict: true });
    this.db.exec("PRAGMA journal_mode=WAL; PRAGMA synchronous=FULL; PRAGMA foreign_keys=ON; PRAGMA busy_timeout=5000;");
  }

  private queue<T>(fn: () => T | Promise<T>): Promise<T> {
    const result = this.tail.then(() => {
      if (this.closed) throw new Error("SQLite database is closed");
      return fn();
    });
    this.tail = result.catch(() => {});
    return result;
  }

  private executor(valid: () => boolean): SqliteExecutor {
    const check = () => { if (!valid()) throw new Error("SQLite transaction is closed"); };
    return {
      exec: async (sql) => { check(); this.db.exec(sql); },
      run: async (sql, ...params) => { check(); this.db.query(sql).run(...params); },
      runCounted: async (sql, ...params) => { check(); return this.db.query(sql).run(...params).changes; },
      get: async <T extends object>(sql: string, ...params: SqliteValue[]) => {
        check(); return (this.db.query(sql).get(...params) ?? undefined) as T | undefined;
      },
      all: async <T extends object>(sql: string, ...params: SqliteValue[]) => {
        check(); return this.db.query(sql).all(...params) as T[];
      },
    };
  }

  exec(sql: string) { return this.queue(() => this.executor(() => true).exec(sql)); }
  run(sql: string, ...params: SqliteValue[]) { return this.queue(() => this.executor(() => true).run(sql, ...params)); }
  runCounted(sql: string, ...params: SqliteValue[]) { return this.queue(() => this.executor(() => true).runCounted(sql, ...params)); }
  get<T extends object>(sql: string, ...params: SqliteValue[]) { return this.queue(() => this.executor(() => true).get<T>(sql, ...params)); }
  all<T extends object>(sql: string, ...params: SqliteValue[]) { return this.queue(() => this.executor(() => true).all<T>(sql, ...params)); }

  transaction<T>(callback: (tx: SqliteExecutor) => Promise<T>): Promise<T> {
    return this.queue(async () => {
      this.db.exec("BEGIN IMMEDIATE");
      let active = true;
      try {
        const result = await callback(this.executor(() => active));
        active = false;
        this.db.exec("COMMIT");
        return result;
      } catch (error) {
        active = false;
        try { this.db.exec("ROLLBACK"); }
        catch (rollback) { throw new AggregateError([error, rollback], "SQLite rollback failed"); }
        throw error;
      }
    });
  }

  close(): Promise<void> {
    return this.queue(() => { this.db.close(); this.closed = true; });
  }
}

// 1.8.0 exposes the portable opener as SqliteStorage.open, not a named factory.
export async function openSqliteWorkspace(path: string, create = true): Promise<{ storage: SqliteStorage; database: SqliteDatabase }> {
  const database = new BunSqliteDatabase(path, create);
  try { return { storage: await SqliteStorage.open(database), database }; }
  catch (error) { await database.close(); throw error; }
}

export async function openSqliteStorage(path: string, create = true): Promise<SqliteStorage> {
  return (await openSqliteWorkspace(path, create)).storage;
}
