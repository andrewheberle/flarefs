/** One step of a Volume's schema, applied once and in order. */
export type Migration = (sql: SqlStorage) => void;

/**
 * A Volume's schema, oldest step first. Append new steps; once a step has
 * been deployed, never edit, remove or reorder it.
 */
export const MIGRATIONS: readonly Migration[] = [
  // 1: Sessions (design review §4.2). `connected` and `grace_until` wait for
  // Phase 3's grace period; until then a Session's row goes when its
  // WebSocket closes.
  (sql: SqlStorage): void => {
    sql.exec(`CREATE TABLE sessions (
      session     TEXT    PRIMARY KEY,
      principal   TEXT    NOT NULL,
      machine     TEXT    NOT NULL,
      connected   INTEGER NOT NULL,
      grace_until INTEGER
    ) WITHOUT ROWID`);
  },
];

/**
 * Applies the steps of `migrations` that `storage` hasn't had yet, each in its
 * own transaction, and records how far it got.
 *
 * @returns How many steps were applied.
 */
export function migrate(storage: DurableObjectStorage, migrations: readonly Migration[]): number {
  const { sql } = storage;
  sql.exec("CREATE TABLE IF NOT EXISTS schema_version (version INTEGER NOT NULL)");
  const row = sql.exec<{ version: number }>("SELECT version FROM schema_version").toArray()[0];
  const applied = row?.version ?? 0;
  if (row === undefined) {
    sql.exec("INSERT INTO schema_version (version) VALUES (0)");
  }
  if (applied > migrations.length) {
    throw new Error(
      `the stored schema is at version ${String(applied)}, newer than this code's ${String(migrations.length)}`,
    );
  }
  for (const [i, step] of migrations.slice(applied).entries()) {
    storage.transactionSync(() => {
      step(sql);
      sql.exec("UPDATE schema_version SET version = ?", applied + i + 1);
    });
  }
  return migrations.length - applied;
}
