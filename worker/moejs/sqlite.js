import { BACKGROUND_CONTEXT as context } from "@earendil-works/chord/context";
import { SqliteStorage } from "@earendil-works/pi-durable/storage/sqlite";

export const workspaceStore = route => `workspace:${route}`;

function hostDatabase(store, op, statement = "", params = []) {
  const result = JSON.parse(hostSQL(store, op, statement, JSON.stringify(params)));
  if (result.error !== undefined) throw new Error(result.error);
  return result.value;
}

export const databaseExists = store => hostDatabase(store, "exists");

// Dormant counts must not create stores, enable WAL, or migrate schemas.
export function readOnlyDatabase(store) {
  if (!hostDatabase(store, "openReadOnly")) return undefined;
  return {
    all: async (query, ...params) => hostDatabase(store, "query", query, params),
    close: () => hostDatabase(store, "close"),
  };
}

// Each callback exclusively owns the connection; hostSQL acts synchronously
// and never calls back into JS.
export function database(store, create = true) {
  let tail = Promise.resolve();
  let closed = false;
  const sql = (op, statement, params) => hostDatabase(store, op, statement, params);
  if (!sql(create ? "open" : "openExisting", "")) return undefined;
  const queue = fn => {
    const result = tail.then(() => {
      if (closed) throw new Error("database closed");
      return fn();
    });
    tail = result.catch(() => {});
    return result;
  };
  const executor = check => ({
    exec: async query => { check(); sql("run", query); },
    run: async (query, ...params) => { check(); sql("run", query, params); },
    runCounted: async (query, ...params) => { check(); return sql("run", query, params); },
    get: async (query, ...params) => { check(); return sql("query", query, params)[0]; },
    all: async (query, ...params) => { check(); return sql("query", query, params); },
  });
  const direct = executor(() => {});
  return {
    ...Object.fromEntries(Object.entries(direct).map(([name, fn]) => [name, (...args) => queue(() => fn(...args))])),
    transaction: fn => queue(async () => {
      sql("run", "BEGIN IMMEDIATE");
      let active = true;
      try {
        const result = await fn(executor(() => { if (!active) throw new Error("transaction ended"); }));
        active = false;
        sql("run", "COMMIT");
        return result;
      } catch (error) {
        active = false;
        try { sql("run", "ROLLBACK"); }
        catch (rollback) { throw new AggregateError([error, rollback], "SQLite rollback failed"); }
        throw error;
      }
    }),
    close: () => queue(() => { sql("close", ""); closed = true; }),
  };
}

export async function readExisting(store, fn) {
  const db = database(store, false);
  if (!db) return undefined;
  // Match Bun: the storage opener can migrate the schema, but browsing never
  // constructs a Harness, configures an agent, or resumes work.
  const storage = await SqliteStorage.open(db);
  try { return await fn(storage, db); }
  finally { await storage.close(context); }
}
