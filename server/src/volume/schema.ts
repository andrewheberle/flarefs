/** One step of a Volume's schema, applied once and in order. */
export type Migration = (sql: SqlStorage) => void;

/**
 * A Volume's schema, oldest step first. Append new steps; once a step has
 * been deployed, never edit, remove or reorder it.
 */
export const MIGRATIONS: readonly Migration[] = [
  // 1: Sessions (design review §4.2). `connected` and `grace_until` were
  // first used by step 19's grace (ADR 0040).
  (sql: SqlStorage): void => {
    sql.exec(`CREATE TABLE sessions (
      session     TEXT    PRIMARY KEY,
      principal   TEXT    NOT NULL,
      machine     TEXT    NOT NULL,
      connected   INTEGER NOT NULL,
      grace_until INTEGER
    ) WITHOUT ROWID`);
  },

  // 2: The namespace (design review §4.2, ADR 0002, ADR 0011), and the root
  // folder, whose ID is 1. AUTOINCREMENT, so IDs are never reused. Times are
  // nanoseconds since the Unix epoch, so they're written and read as text:
  // the SQL API can't pass 64-bit integers exactly.
  (sql: SqlStorage): void => {
    sql.exec(`CREATE TABLE inodes (
      ino        INTEGER PRIMARY KEY AUTOINCREMENT,
      type       INTEGER NOT NULL,             -- 1 file, 2 folder
      size       INTEGER NOT NULL DEFAULT 0,
      generation INTEGER NOT NULL DEFAULT 0,
      btime_ns   INTEGER NOT NULL,             -- created
      mtime_ns   INTEGER NOT NULL,             -- written
      ctime_ns   INTEGER NOT NULL,             -- changed
      win_attrs  INTEGER NOT NULL DEFAULT 0
    )`);
    sql.exec(`CREATE TABLE dirents (
      parent   INTEGER NOT NULL,
      name_key TEXT    NOT NULL,
      name     TEXT    NOT NULL,
      ino      INTEGER NOT NULL,
      PRIMARY KEY (parent, name_key)
    ) WITHOUT ROWID`);
    sql.exec("CREATE INDEX dirents_by_ino ON dirents (ino)");
    sql.exec(`CREATE TABLE changes (
      seq    INTEGER PRIMARY KEY AUTOINCREMENT,
      ino    INTEGER NOT NULL,
      parent INTEGER,
      kind   INTEGER NOT NULL,
      at_ns  INTEGER NOT NULL
    )`);
    const now = (BigInt(Date.now()) * 1_000_000n).toString();
    sql.exec(
      `INSERT INTO inodes (ino, type, btime_ns, mtime_ns, ctime_ns)
       VALUES (1, 2, CAST(? AS INTEGER), CAST(? AS INTEGER), CAST(? AS INTEGER))`,
      now,
      now,
      now,
    );
  },

  // 3: Handles (design review §4.2 and §4.4). AUTOINCREMENT, so a Handle's ID
  // is never reused, even by another Session.
  (sql: SqlStorage): void => {
    sql.exec(`CREATE TABLE handles (
      handle  INTEGER PRIMARY KEY AUTOINCREMENT,
      session TEXT    NOT NULL,
      ino     INTEGER NOT NULL,
      access  INTEGER NOT NULL,             -- bitmask: 1 read, 2 write, 4 delete
      share   INTEGER NOT NULL              -- the same bits
    )`);
    sql.exec("CREATE INDEX handles_by_ino ON handles (ino)");
    sql.exec("CREATE INDEX handles_by_session ON handles (session)");
  },

  // 4: Delete pending, for classic deletes (ADR 0007).
  (sql: SqlStorage): void => {
    sql.exec("ALTER TABLE inodes ADD COLUMN delete_pending INTEGER NOT NULL DEFAULT 0");
  },

  // 5: Chunks (design review §4.2): a row for each distinct chunk in R2, and
  // only once it's there (ADR 0013). `first_seen` is nanoseconds since the
  // Unix epoch, for garbage collection's grace period.
  (sql: SqlStorage): void => {
    sql.exec(`CREATE TABLE chunks (
      hash       BLOB    PRIMARY KEY,
      len        INTEGER NOT NULL,
      first_seen INTEGER NOT NULL
    ) WITHOUT ROWID`);
  },

  // 6: Extent pages (ADR 0012): a file's current Generation's extents,
  // packed up to 1,024 to a row by extents.ts.
  (sql: SqlStorage): void => {
    sql.exec(`CREATE TABLE extent_pages (
      ino        INTEGER NOT NULL,
      generation INTEGER NOT NULL,
      page       INTEGER NOT NULL,
      extents    BLOB    NOT NULL,
      PRIMARY KEY (ino, generation, page)
    ) WITHOUT ROWID`);
  },

  // 7: Garbage collection's chunk states (ADR 0022). `state` is 0 live, 1
  // condemned or 2 deleting, as chunks.ts's ChunkState names them.
  // `unreferenced_since` is nanoseconds on the object's clock: when a mark
  // first found the chunk unreferenced, or NULL while it's referenced.
  (sql: SqlStorage): void => {
    sql.exec("ALTER TABLE chunks ADD COLUMN state INTEGER NOT NULL DEFAULT 0 CHECK (state IN (0, 1, 2))");
    sql.exec("ALTER TABLE chunks ADD COLUMN unreferenced_since INTEGER");
  },

  // 8: Garbage collection's mark (ADR 0022). The one `gc` row keeps the run
  // in progress, where its current slice of the hash space starts, what its
  // finished slices counted, and when the last run finished (gc.ts). Now
  // counts as a finished run, so a Volume is first collected a day after
  // this step.
  (sql: SqlStorage): void => {
    sql.exec(`CREATE TABLE gc (
      only               INTEGER PRIMARY KEY CHECK (only = 1),
      run                INTEGER NOT NULL,           -- the current or last run's number
      finished_ns        INTEGER NOT NULL,           -- when the last run finished
      started_ns         INTEGER,                    -- the current run's start; NULL between runs
      slice              INTEGER NOT NULL DEFAULT 0, -- the first 4 bytes of the current slice's lowest hash
      slices             INTEGER NOT NULL DEFAULT 0, -- the rest count the finished slices
      batches            INTEGER NOT NULL DEFAULT 0,
      referenced         INTEGER NOT NULL DEFAULT 0,
      referenced_bytes   INTEGER NOT NULL DEFAULT 0,
      unreferenced       INTEGER NOT NULL DEFAULT 0,
      unreferenced_bytes INTEGER NOT NULL DEFAULT 0,
      expired            INTEGER NOT NULL DEFAULT 0,
      expired_bytes      INTEGER NOT NULL DEFAULT 0,
      written            INTEGER NOT NULL DEFAULT 0
    )`);
    const now = (BigInt(Date.now()) * 1_000_000n).toString();
    sql.exec("INSERT INTO gc (only, run, finished_ns) VALUES (1, 0, CAST(? AS INTEGER))", now);
  },

  // 9: Encrypted chunks (ADR 0023). The one `volume_key` row holds the
  // Volume's key, wrapped by the master key whose ID `master_id` records
  // (keys.ts); the Volume has none until it first needs one. `encrypted` is
  // 1 for a chunk sealed under its keyed name, and 0 for one stored before,
  // in plaintext under its SHA-256.
  (sql: SqlStorage): void => {
    sql.exec(`CREATE TABLE volume_key (
      only       INTEGER PRIMARY KEY CHECK (only = 1),
      key_id     TEXT    NOT NULL,
      wrapped    BLOB    NOT NULL,
      master_id  TEXT    NOT NULL,
      created_ns INTEGER NOT NULL
    )`);
    sql.exec("ALTER TABLE chunks ADD COLUMN encrypted INTEGER NOT NULL DEFAULT 0 CHECK (encrypted IN (0, 1))");
  },

  // 10: Migrating chunks stored in plaintext (ADR 0023, migrate.ts).
  // `migrated_ns` is nanoseconds on the object's clock: when migration
  // sealed the chunk, while its plaintext object awaits deletion, or NULL.
  // The one `migration` row keeps the pass in progress: the garbage
  // collection run it follows, or NULL between passes, the last chunk it
  // handled, and its counts so far. `done` is 1 once nothing is left to
  // migrate or delete, after which no pass reads the chunks again.
  (sql: SqlStorage): void => {
    sql.exec("ALTER TABLE chunks ADD COLUMN migrated_ns INTEGER");
    sql.exec(`CREATE TABLE migration (
      only           INTEGER PRIMARY KEY CHECK (only = 1),
      run            INTEGER,                    -- the run the pass follows; NULL between passes
      started_ns     INTEGER,
      after          BLOB,                       -- the last chunk handled; NULL before the first
      batches        INTEGER NOT NULL DEFAULT 0,
      migrated       INTEGER NOT NULL DEFAULT 0,
      migrated_bytes INTEGER NOT NULL DEFAULT 0,
      failed         INTEGER NOT NULL DEFAULT 0,
      deleted        INTEGER NOT NULL DEFAULT 0,
      done           INTEGER NOT NULL DEFAULT 0 CHECK (done IN (0, 1))
    )`);
    sql.exec("INSERT INTO migration (only) VALUES (1)");
  },

  // 11: Each Device's cache key (ADR 0024, devices.ts), by the device ID
  // it sends at Hello, wrapped by a key derived from the Volume's key,
  // whose ID `volume_key_id` records.
  (sql: SqlStorage): void => {
    sql.exec(`CREATE TABLE device_keys (
      device        TEXT    PRIMARY KEY,
      volume_key_id TEXT    NOT NULL,
      wrapped       BLOB    NOT NULL,
      created_ns    INTEGER NOT NULL
    ) WITHOUT ROWID`);
  },

  // 12: Generation history (ADR 0022, history.ts). A file's history is its
  // lineage's: the ID of the file that started it, which `inodes.lineage`
  // holds once a file inherits another's, NULL meaning its own ID. The
  // partial index costs a write only for files that inherit. `machine` is
  // the machine that committed the current Generation, or NULL where that
  // isn't known. A `history` row is a superseded Generation, whose extent
  // pages stay in `extent_pages`; `parent` and `name` are where the file was
  // when it was superseded, NULL if it had lost its name. A `tunnels` row is
  // a file that left a name in the last 15 seconds, as NTFS tunnels.
  (sql: SqlStorage): void => {
    sql.exec("ALTER TABLE inodes ADD COLUMN lineage INTEGER");
    sql.exec("ALTER TABLE inodes ADD COLUMN machine TEXT");
    sql.exec("CREATE INDEX inodes_by_lineage ON inodes (lineage) WHERE lineage IS NOT NULL");
    sql.exec(`CREATE TABLE history (
      lineage       INTEGER NOT NULL,
      ino           INTEGER NOT NULL,
      generation    INTEGER NOT NULL,
      size          INTEGER NOT NULL,
      btime_ns      INTEGER NOT NULL,
      mtime_ns      INTEGER NOT NULL,
      ctime_ns      INTEGER NOT NULL,
      superseded_ns INTEGER NOT NULL,             -- on the object's clock
      machine       TEXT,
      parent        INTEGER,
      name          TEXT,
      PRIMARY KEY (lineage, ino, generation)
    ) WITHOUT ROWID`);
    sql.exec(`CREATE TABLE tunnels (
      parent   INTEGER NOT NULL,
      name_key TEXT    NOT NULL,
      lineage  INTEGER NOT NULL,
      left_ns  INTEGER NOT NULL,                  -- on the object's clock
      PRIMARY KEY (parent, name_key)
    ) WITHOUT ROWID`);
  },

  // 13: Garbage collection's deletion (ADR 0022, sweep.ts). A run goes
  // through phases after its mark: `phase` is 0 marking, 1 condemning and
  // deleting chunks, 2 listing R2 or 3 trimming `changes`, as gc.ts's
  // Phase names them. `after` is the last chunk the deletion phase handled.
  // A listing works through `list_slices` slices of the keyed names, and
  // `listed_ns` is when the last listing started, NULL before the first.
  // `revived` counts the chunks uploads made live again since the last run
  // finished. A `sweeping` row fences an object without a row while it's
  // deleted: its name in R2, which an upload checks before recording a
  // chunk under it. `fences` counts the batches that have written any, so an
  // upload can tell one came and went while it awaited R2. A chunk's
  // `condemned_ns` is when a run condemned it, on the object's clock, which
  // deletion counts from, or NULL while it isn't condemned.
  (sql: SqlStorage): void => {
    for (const column of [
      "phase INTEGER NOT NULL DEFAULT 0 CHECK (phase IN (0, 1, 2, 3))",
      "after BLOB",
      "list_slice INTEGER NOT NULL DEFAULT 0",
      "list_slices INTEGER NOT NULL DEFAULT 0",
      "listed_ns INTEGER",
      "condemned INTEGER NOT NULL DEFAULT 0",
      "revived INTEGER NOT NULL DEFAULT 0",
      "deleted INTEGER NOT NULL DEFAULT 0",
      "deleted_bytes INTEGER NOT NULL DEFAULT 0",
      "failed INTEGER NOT NULL DEFAULT 0",
      "listed INTEGER NOT NULL DEFAULT 0",
      "orphans_deleted INTEGER NOT NULL DEFAULT 0",
      "orphans_kept INTEGER NOT NULL DEFAULT 0",
      "missing INTEGER NOT NULL DEFAULT 0",
      "mismatched INTEGER NOT NULL DEFAULT 0",
      "trimmed INTEGER NOT NULL DEFAULT 0",
      "fences INTEGER NOT NULL DEFAULT 0",
    ]) {
      sql.exec(`ALTER TABLE gc ADD COLUMN ${column}`);
    }
    sql.exec("ALTER TABLE chunks ADD COLUMN condemned_ns INTEGER");
    sql.exec(`CREATE TABLE sweeping (
      name TEXT PRIMARY KEY
    ) WITHOUT ROWID`);
  },

  // 14: Expiring Generation history (ADR 0022, history.ts). The trimming
  // phase expires earlier Generations once it has trimmed `changes`:
  // `history_after` is the last lineage it handled, NULL while it's still
  // trimming `changes`, and `generations_expired` counts what it expired.
  (sql: SqlStorage): void => {
    sql.exec("ALTER TABLE gc ADD COLUMN history_after INTEGER");
    sql.exec("ALTER TABLE gc ADD COLUMN generations_expired INTEGER NOT NULL DEFAULT 0");
  },

  // 15: Deleted files (ADR 0022, history.ts). A `tunnels` row now names
  // the file that left, and is kept for an hour though it passes on history
  // only for 15 seconds, so a deleted file's last ID still leads to its
  // history after a file takes the name and its `departed` row goes. A
  // `departed` row is a file
  // that no file with a name has the history of any more: its lineage, its
  // last ID, the path it had from the root as names joined by "/", the same
  // path as name keys (ADR 0011) for listing by prefix, and when it was
  // deleted, on the object's clock. Listing reads the whole table rather
  // than an index by time, which would cost another row written for every
  // delete and its expiry.
  (sql: SqlStorage): void => {
    sql.exec(`CREATE TABLE departed (
      lineage    INTEGER PRIMARY KEY,
      ino        INTEGER NOT NULL,
      path       TEXT    NOT NULL,
      path_key   TEXT    NOT NULL,
      deleted_ns INTEGER NOT NULL
    ) WITHOUT ROWID`);
    sql.exec("ALTER TABLE tunnels ADD COLUMN ino INTEGER");
  },

  // 16: Revoked Grants (ADR 0034, object.ts). A row is the key of a Grant
  // an operator revoked, kept until every token it issued has expired, so
  // a Session can't open with one KV still shows, as KV is only eventually
  // consistent. Written only when Grants are revoked.
  (sql: SqlStorage): void => {
    sql.exec(`CREATE TABLE revoked_grants (
      grant_key TEXT    PRIMARY KEY,
      until_ms  INTEGER NOT NULL
    ) WITHOUT ROWID`);
  },

  // 17: Lost chunks (ADR 0030, chunks.ts). A live chunk whose object is
  // missing from R2, or damaged there, is lost: `lost_ns` is when it was
  // found so, on the object's clock, or NULL. It's a column rather than a
  // fourth `state`, as step 7's CHECK admits only three, and rebuilding the
  // table to change it would write every row. The partial index holds only
  // lost chunks, so finding them reads no others, and costs a write only
  // when a chunk is lost or healed. `healed` counts the lost chunks uploads
  // stored afresh since the last garbage collection run finished.
  // `stored_ns` is when an upload last wrote the object of a chunk whose
  // row it already had, as it does only for a lost or missing one, or NULL,
  // when `first_seen` says when it was stored. A report of the chunk lost
  // from a look at R2 that began before then is out of date, and ignored.
  (sql: SqlStorage): void => {
    sql.exec("ALTER TABLE chunks ADD COLUMN lost_ns INTEGER");
    sql.exec("ALTER TABLE chunks ADD COLUMN stored_ns INTEGER");
    sql.exec("CREATE INDEX chunks_lost ON chunks (lost_ns) WHERE lost_ns IS NOT NULL");
    sql.exec("ALTER TABLE gc ADD COLUMN healed INTEGER NOT NULL DEFAULT 0");
  },

  // 18: Used space (ADR 0037, usage.ts). The one `usage` row keeps the sum
  // of every live file's size, which the calls that change a size change
  // in the same transaction. Filled once here, which reads every inode.
  (sql: SqlStorage): void => {
    sql.exec(`CREATE TABLE usage (
      only INTEGER PRIMARY KEY CHECK (only = 1),
      used INTEGER NOT NULL
    )`);
    sql.exec("INSERT INTO usage (only, used) SELECT 1, COALESCE(SUM(size), 0) FROM inodes");
  },

  // 19: Resuming a Session (ADR 0040, sessions.ts). `resume_hash` is the
  // SHA-256 of the secret the Session's last HelloResult gave, or NULL for
  // one that can't be resumed, `resume_prev_hash` that of the secret its
  // last resume used, which its client still holds if that resume's
  // HelloResult was lost, and `device` the Device its Hello named, or NULL. A dropped Session holding Handles keeps its row, with `connected`
  // 0, until `grace_until`, in milliseconds since the epoch. The partial
  // index holds only those, so finding the next grace to end reads no
  // others, and a Session costs it a write only when it drops or resumes.
  (sql: SqlStorage): void => {
    sql.exec("ALTER TABLE sessions ADD COLUMN resume_hash BLOB");
    sql.exec("ALTER TABLE sessions ADD COLUMN resume_prev_hash BLOB");
    sql.exec("ALTER TABLE sessions ADD COLUMN device TEXT");
    sql.exec("CREATE INDEX sessions_grace ON sessions (grace_until) WHERE connected = 0");
  },

  // 20: Shared extent pages (ADR 0039, extents.ts). A `generations` row is
  // a Generation's extent list: the packed extents themselves if they fit
  // in one page, with `paged` 0, or an index of its pages, with `paged` 1.
  // A `pages` row is a page, by the SHA-256 of its packed extents, shared
  // by every Generation that names it, and `run` is the garbage collection
  // run in progress, or the last, when a Commit last wrote it. The partial
  // index holds only the Generations with an index, so collecting pages
  // (pages.ts) reads no others. That's a run's new last phase, 4, which step
  // 13's CHECK doesn't admit, so `gc.phase` is a new column holding the old
  // one's value. `gc.pages_deleted` counts the pages a run deleted.
  // Generations from before stay in `extent_pages` until they're moved.
  (sql: SqlStorage): void => {
    sql.exec(`CREATE TABLE generations (
      ino        INTEGER NOT NULL,
      generation INTEGER NOT NULL,
      paged      INTEGER NOT NULL CHECK (paged IN (0, 1)),
      extents    BLOB    NOT NULL,
      PRIMARY KEY (ino, generation)
    ) WITHOUT ROWID`);
    sql.exec("CREATE INDEX generations_paged ON generations (ino, generation) WHERE paged = 1");
    sql.exec(`CREATE TABLE pages (
      hash    BLOB    PRIMARY KEY,
      run     INTEGER NOT NULL,
      extents BLOB    NOT NULL
    ) WITHOUT ROWID`);
    sql.exec("ALTER TABLE gc ADD COLUMN pages_deleted INTEGER NOT NULL DEFAULT 0");
    sql.exec("ALTER TABLE gc ADD COLUMN new_phase INTEGER NOT NULL DEFAULT 0 CHECK (new_phase IN (0, 1, 2, 3, 4))");
    sql.exec("UPDATE gc SET new_phase = phase");
    sql.exec("ALTER TABLE gc DROP COLUMN phase");
    sql.exec("ALTER TABLE gc RENAME COLUMN new_phase TO phase");
  },

  // 21: Moving the Generations in `extent_pages` to step 20's tables (ADR
  // 0039, move.ts). The one `extent_move` row keeps the pass in progress:
  // the garbage collection run it follows, or NULL between passes, and its
  // counts so far. Moving a Generation deletes its `extent_pages` rows, so
  // those left are what's still to move, and none left means it's done.
  (sql: SqlStorage): void => {
    sql.exec(`CREATE TABLE extent_move (
      only       INTEGER PRIMARY KEY CHECK (only = 1),
      run        INTEGER,                        -- the run the pass follows; NULL between passes
      started_ns INTEGER,
      batches    INTEGER NOT NULL DEFAULT 0,
      moved      INTEGER NOT NULL DEFAULT 0
    )`);
    sql.exec("INSERT INTO extent_move (only) VALUES (1)");
  },

  // 22: The Volume's Incarnation (ADR 0027, incarnation.ts), in the one
  // `incarnation` row: random, and changed only by a Rollback.
  (sql: SqlStorage): void => {
    sql.exec(`CREATE TABLE incarnation (
      only  INTEGER PRIMARY KEY CHECK (only = 1),
      value BLOB    NOT NULL CHECK (length(value) = 16)
    )`);
    sql.exec("INSERT INTO incarnation (only, value) VALUES (1, randomblob(16))");
  },

  // 23: Rollbacks (ADR 0027, rollback.ts). The one `rollback` row holds the
  // attempt about to restore this storage, `begun`, which a restore takes
  // back with the rest, and the last that finished, each NULL before the
  // first.
  (sql: SqlStorage): void => {
    sql.exec(`CREATE TABLE rollback (
      only     INTEGER PRIMARY KEY CHECK (only = 1),
      begun    TEXT,
      finished TEXT
    )`);
    sql.exec("INSERT INTO rollback (only) VALUES (1)");
  },

  // 24: Exports for Backups (ADR 0028, export.ts). `lineage` is whose
  // Generation history a change may have touched: the file's, or NULL for a
  // folder, and for a row from before this step, which no export starts from.
  (sql: SqlStorage): void => {
    sql.exec("ALTER TABLE changes ADD COLUMN lineage INTEGER");
  },

  // 25: Device settings (ADR 0029, settings.ts). The Volume's own set is the
  // row whose `device` is the empty string, and each Device with a set of its
  // own has a row under its device ID. `settings` is the set as JSON.
  (sql: SqlStorage): void => {
    sql.exec(`CREATE TABLE device_settings (
      device   TEXT PRIMARY KEY,
      settings TEXT NOT NULL
    ) WITHOUT ROWID`);
  },

  // 26: Attributes in Generation history (ADR 0022, history.ts). A `history`
  // row's `win_attrs` are the file's Windows attributes when the Generation
  // was superseded, which a restore into a new file puts back. NULL for a row
  // from before this step, as they weren't kept. Adding the column writes no
  // row.
  (sql: SqlStorage): void => {
    sql.exec("ALTER TABLE history ADD COLUMN win_attrs INTEGER");
  },

  // 27: When and who (ADR 0022, history.ts). A file's `became_ns` is when
  // its current Generation became its content, on the object's clock, and
  // `principal` and `device` are the Principal and Device of the Session
  // that made it, beside step 12's `machine`. A `history` row keeps them
  // with the Generation, and a `departed` row has those of the Session that
  // deleted the file. A file that's Delete pending keeps the Session's that
  // marked it in `deleting_principal`, `deleting_device` and
  // `deleting_machine`, for its delete to record when it goes. Each is
  // NULL where it isn't known, as for anything from before this step, and
  // `device` for a Session that named no Device. A `names_left` row is a
  // name a file left by a rename or a move: the file, the folder and the
  // name, when, on the object's clock, and who. It's kept for 30 days, and
  // its key starts with the time, so garbage collection removes the
  // oldest without reading the rest, and a rename only adds a row. The key
  // has the name too, as a file can leave more than one in the same moment. Adding
  // the columns writes no row.
  (sql: SqlStorage): void => {
    for (const column of [
      "became_ns INTEGER",
      "principal TEXT",
      "device TEXT",
      "deleting_principal TEXT",
      "deleting_device TEXT",
      "deleting_machine TEXT",
    ]) {
      sql.exec(`ALTER TABLE inodes ADD COLUMN ${column}`);
    }
    for (const column of ["became_ns INTEGER", "principal TEXT", "device TEXT"]) {
      sql.exec(`ALTER TABLE history ADD COLUMN ${column}`);
    }
    for (const column of ["principal TEXT", "device TEXT", "machine TEXT"]) {
      sql.exec(`ALTER TABLE departed ADD COLUMN ${column}`);
    }
    sql.exec(`CREATE TABLE names_left (
      left_ns   INTEGER NOT NULL,                 -- on the object's clock
      ino       INTEGER NOT NULL,
      parent    INTEGER NOT NULL,
      name      TEXT    NOT NULL,
      principal TEXT,
      device    TEXT,
      machine   TEXT,
      PRIMARY KEY (left_ns, ino, parent, name)
    ) WITHOUT ROWID`);
  },

  // 28: Deleted folders (ADR 0022, history.ts). A row is a folder that was
  // deleted: its ID, the path it had from the root, as a `departed` row's,
  // its attributes and its created and written times then, when it was
  // deleted, on the object's clock, and who by, each NULL where it isn't
  // known. A folder has no lineage, so its row is keyed by the path, as name
  // keys (ADR 0011), and a later delete at the path replaces it. It's kept
  // for 30 days. There's no index by time or by ID, as each would cost two
  // more rows written for every folder: what reads by them reads the table.
  (sql: SqlStorage): void => {
    sql.exec(`CREATE TABLE departed_folders (
      path_key   TEXT    PRIMARY KEY,
      ino        INTEGER NOT NULL,
      path       TEXT    NOT NULL,
      win_attrs  INTEGER NOT NULL,
      btime_ns   INTEGER NOT NULL,
      mtime_ns   INTEGER NOT NULL,
      deleted_ns INTEGER NOT NULL,
      principal  TEXT,
      device     TEXT,
      machine    TEXT
    ) WITHOUT ROWID`);
  },

  // 29: Files deleted without being saved (ADR 0022, volume.ts). `created`
  // is 1 for a Handle whose Open created its file: if that's the last to
  // close, and the file was never saved, its delete isn't recorded.
  // `departed` is then the `departed` row, as JSON, of the deleted file whose
  // history the new one took over with its name, to put back, or NULL.
  // `names_left` is when the file left each name while it was unsaved, as a
  // JSON array of `names_left.left_ns`, to remove those, or NULL for none. A
  // Handle from before this step has 0, so a delete is recorded as it was.
  // Adding the columns writes no row.
  (sql: SqlStorage): void => {
    sql.exec("ALTER TABLE handles ADD COLUMN created INTEGER NOT NULL DEFAULT 0 CHECK (created IN (0, 1))");
    sql.exec("ALTER TABLE handles ADD COLUMN departed TEXT");
    sql.exec("ALTER TABLE handles ADD COLUMN names_left TEXT");
  },

  // 30: Names left without reading the rest (ADR 0022, history.ts). A
  // `tunnels` row is now kept for one to two hours, until the object's alarm
  // clears it, and its `lineage` is the one the file had as it left, or
  // took over in the same rename. If that history has joined another's
  // since, a `joined_lineages` row says which, and when, on the object's
  // clock. It's cleared as `tunnels` rows are, by when no older one is left.
  // A file's `renamed` is 1 once it has left a name by a rename or a move,
  // so `tunnels` rows may lead to its history. Adding the column writes no
  // row. Files renamed before this step that `tunnels` still has rows for
  // are marked here, by lineage too, as another file that left the same name
  // since has replaced the row's `ino`.
  (sql: SqlStorage): void => {
    sql.exec(`CREATE TABLE joined_lineages (
      lineage      INTEGER PRIMARY KEY,
      into_lineage INTEGER NOT NULL,
      joined_ns    INTEGER NOT NULL
    ) WITHOUT ROWID`);
    sql.exec("ALTER TABLE inodes ADD COLUMN renamed INTEGER NOT NULL DEFAULT 0 CHECK (renamed IN (0, 1))");
    sql.exec("UPDATE inodes SET renamed = 1 WHERE ino IN (SELECT ino FROM tunnels UNION SELECT lineage FROM tunnels)");
  },

  // 31: Every Rollback begun (ADR 0027, rollback.ts). A `rollbacks_begun` row
  // is an attempt that was about to restore this storage, since the last that
  // finished on it. It takes the place of `rollback.begun`, which held only
  // the latest.
  (sql: SqlStorage): void => {
    sql.exec("CREATE TABLE rollbacks_begun (attempt TEXT PRIMARY KEY NOT NULL) WITHOUT ROWID");
    sql.exec("INSERT INTO rollbacks_begun (attempt) SELECT begun FROM rollback WHERE begun IS NOT NULL");
    sql.exec("ALTER TABLE rollback DROP COLUMN begun");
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
