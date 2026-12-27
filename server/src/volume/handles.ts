import { Code, Kind } from "../gen/flarefs/v1/flarefs_pb";
import { Refusal } from "./refusal";
import { ALL, DELETE, WRITE, conflicts, type ShareAccess } from "./share";

/**
 * A Volume's Handles: the opens taking part in Share mode checks (design
 * review §4.4, ADR 0006). Each belongs to the Session that registered it, and
 * goes when it's released or that Session ends.
 */

/**
 * Refuses an open by `session` of file `ino` that conflicts with another
 * Session's Handle on it. The Session's own Handles aren't checked: the
 * client's kernel checks those (ADR 0006).
 *
 * @throws {@link Refusal} with {@link Code.SHARING_VIOLATION}.
 */
export function checkShare(sql: SqlStorage, session: string, ino: number, wanted: ShareAccess): void {
  const others = sql
    .exec<{ access: number; share: number }>(
      "SELECT access, share FROM handles WHERE ino = ? AND session != ?",
      ino,
      session,
    )
    .toArray();
  if (others.some((existing) => conflicts(existing, wanted))) {
    throw new Refusal(Code.SHARING_VIOLATION, "another Session's open of the file conflicts");
  }
}

/**
 * Reports whether another Session than `session` has a Handle on file `ino`
 * with write access (ADR 0043).
 */
export function otherWrites(sql: SqlStorage, session: string, ino: number): boolean {
  return (
    sql
      .exec(
        "SELECT 1 FROM handles WHERE ino = ? AND session != ? AND (access & ?) != 0 LIMIT 1",
        ino,
        session,
        WRITE,
      )
      .toArray().length > 0
  );
}

/**
 * Refuses a change to `entry` by `session` while another Session has it
 * open for writing, whatever either Share mode says: one Session at a time
 * writes a file (ADR 0043). A Session never blocks itself, and folders,
 * whose write access adds entries, are left to their Share modes.
 *
 * @param what - What's refused, for the detail: "opened for writing",
 * "deleted" or "replaced".
 * @throws {@link Refusal} with {@link Code.SHARING_VIOLATION}.
 */
export function checkWriter(
  sql: SqlStorage,
  session: string,
  entry: { readonly id: number; readonly kind: Kind },
  what: string,
): void {
  if (entry.kind === Kind.FILE && otherWrites(sql, session, entry.id)) {
    throw new Refusal(
      Code.SHARING_VIOLATION,
      `another Session has the file open for writing, so it can't be ${what}`,
    );
  }
}

/**
 * What a Handle keeps of its Open having created its file, for when the file
 * is deleted without being saved (ADR 0022).
 */
export interface Creation {
  /** The record of the deleted file whose history the file took over with its name, as history.ts's `returned` gives it, or `null`. */
  readonly departed: string | null;
  /** When the file left each name it has left while unsaved, as history.ts's `forgetNamesLeft` reads it, or `null` for none. */
  readonly namesLeft: string | null;
}

/** A Handle, or a Session's Handles, on a file that have been released. */
export interface Released {
  readonly ino: number;
  /** Set if the Open of one of them created the file. */
  readonly created: Creation | null;
}

/**
 * Registers a Handle on `ino` for `session`. Check it with {@link checkShare}
 * first.
 *
 * @param created - Set if the Open created the file.
 * @returns The Handle's ID, which is never reused.
 */
export function addHandle(
  sql: SqlStorage,
  session: string,
  ino: number,
  open: ShareAccess,
  created: Creation | null,
): number {
  return sql
    .exec<{ handle: number }>(
      "INSERT INTO handles (session, ino, access, share, created, departed) VALUES (?, ?, ?, ?, ?, ?) RETURNING handle",
      session,
      ino,
      open.access & ALL,
      open.share & ALL,
      created === null ? 0 : 1,
      created?.departed ?? null,
    )
    .one().handle;
}

/**
 * Keeps `departed`, the record of the deleted file whose history file `ino`
 * took over as it was renamed, with the Handle whose Open created `ino`, if
 * that's still open (see {@link Creation}).
 */
export function keepDeparted(sql: SqlStorage, ino: number, departed: string): void {
  sql.exec("UPDATE handles SET departed = ? WHERE ino = ? AND created = 1", departed, ino);
}

/**
 * Gives `departed` to the Handle that keeps the record of the delete of file
 * `ino`, if one does, in place of that record: another file with the history
 * of `lineage` took it over, and `ino` has now gone without being saved.
 */
export function replaceDeparted(sql: SqlStorage, lineage: number, ino: number, departed: string | null): void {
  sql.exec(
    `UPDATE handles SET departed = ?
     WHERE ino IN (SELECT ino FROM inodes WHERE lineage = ?) AND created = 1 AND departed ->> 'ino' = ?`,
    departed,
    lineage,
    ino,
  );
}

/** Keeps when file `ino` left a name, with the Handle whose Open created it, if that's still open (see {@link Creation}). */
export function keepNameLeft(sql: SqlStorage, ino: number, now: bigint): void {
  sql.exec(
    `UPDATE handles SET names_left = json_insert(COALESCE(names_left, '[]'), '$[#]', CAST(? AS INTEGER))
     WHERE ino = ? AND created = 1`,
    now.toString(),
    ino,
  );
}

/** A row of `handles`, as releasing it returns it. */
interface ReleasedRow extends Record<string, SqlStorageValue> {
  ino: number;
  created: number;
  departed: string | null;
  names_left: string | null;
}

function toReleased(row: ReleasedRow): Released {
  return { ino: row.ino, created: row.created === 1 ? { departed: row.departed, namesLeft: row.names_left } : null };
}

/**
 * Releases a Handle. One that `session` doesn't hold is left as it is.
 *
 * @returns The Handle, or `null` if nothing was released.
 */
export function releaseHandle(sql: SqlStorage, session: string, handle: number): Released | null {
  const row = sql
    .exec<ReleasedRow>(
      "DELETE FROM handles WHERE handle = ? AND session = ? RETURNING ino, created, departed, names_left",
      handle,
      session,
    )
    .toArray()[0];
  return row === undefined ? null : toReleased(row);
}

/**
 * Releases all of a Session's Handles, when it ends.
 *
 * @returns The files they were on, each once.
 */
export function releaseSessionHandles(sql: SqlStorage, session: string): Released[] {
  const files = new Map<number, Released>();
  for (const row of sql
    .exec<ReleasedRow>("DELETE FROM handles WHERE session = ? RETURNING ino, created, departed, names_left", session)
    .toArray()) {
    // They all close at once, so the one that created the file was open to the end.
    const released = toReleased(row);
    if (released.created !== null || !files.has(row.ino)) {
      files.set(row.ino, released);
    }
  }
  return [...files.values()];
}

/** Reports whether any Handle, in any Session, refers to file `ino`. */
export function hasHandles(sql: SqlStorage, ino: number): boolean {
  return sql.exec("SELECT 1 FROM handles WHERE ino = ? LIMIT 1", ino).toArray().length > 0;
}

/** Reports whether another Session than `session` has a Handle on file `ino`. */
export function otherHasHandle(sql: SqlStorage, session: string, ino: number): boolean {
  return (
    sql.exec("SELECT 1 FROM handles WHERE ino = ? AND session != ? LIMIT 1", ino, session).toArray()
      .length > 0
  );
}

/** Reports whether another Session than `session` has a Handle on file `ino` that denies delete. */
export function otherDeniesDelete(sql: SqlStorage, session: string, ino: number): boolean {
  return (
    sql
      .exec(
        "SELECT 1 FROM handles WHERE ino = ? AND session != ? AND (share & ?) = 0 LIMIT 1",
        ino,
        session,
        DELETE,
      )
      .toArray().length > 0
  );
}

/**
 * Reports whether another Session than `session` has a Handle on anything
 * inside folder `folder`, at any depth. The folder itself doesn't count.
 */
export function otherHasHandleInside(sql: SqlStorage, session: string, folder: number): boolean {
  return (
    sql
      .exec(
        `WITH RECURSIVE inside(ino) AS (
           SELECT ino FROM dirents WHERE parent = ?
           UNION ALL
           SELECT d.ino FROM dirents d JOIN inside ON d.parent = inside.ino
         )
         SELECT 1 FROM handles h JOIN inside ON h.ino = inside.ino
         WHERE h.session != ? LIMIT 1`,
        folder,
        session,
      )
      .toArray().length > 0
  );
}

/** A Handle on a file, with who holds it. */
export interface Holder {
  /** The Principal whose Session holds it. */
  readonly principal: string;
  /** The machine its Session's Hello named. */
  readonly machine: string;
  /** Its access, as the bits of share.ts: read, {@link WRITE} and {@link DELETE}. */
  readonly access: number;
  /** Its Share mode, as bits like `access`. */
  readonly share: number;
}

/**
 * Lists the Handles every Session holds on file `ino`, oldest first, with
 * the Principal and machine of the Session holding each.
 */
export function holders(sql: SqlStorage, ino: number): Holder[] {
  return sql
    .exec<{ principal: string; machine: string; access: number; share: number }>(
      `SELECT s.principal, s.machine, h.access, h.share
       FROM handles h JOIN sessions s ON s.session = h.session
       WHERE h.ino = ? ORDER BY h.handle`,
      ino,
    )
    .toArray()
    .map((row) => ({ principal: row.principal, machine: row.machine, access: row.access, share: row.share }));
}

/** A change made through a Handle (ADR 0010). */
export interface HandleUse {
  readonly session: string;
  readonly handle: number;
  /** The file being changed. */
  readonly ino: number;
  /** What the change needs: {@link WRITE} or {@link DELETE}. */
  readonly access: typeof WRITE | typeof DELETE;
}

/**
 * Refuses a change unless it's made through a Handle that the calling Session
 * holds on the file, with the access the change needs. This is the fencing in
 * design review §4.4: once a Session's Handles are gone, so is its say.
 *
 * @throws {@link Refusal} with {@link Code.NO_HANDLE} or {@link Code.ACCESS_DENIED}.
 */
export function requireHandle(sql: SqlStorage, use: HandleUse): void {
  const row = sql
    .exec<{ access: number }>(
      "SELECT access FROM handles WHERE handle = ? AND session = ? AND ino = ?",
      use.handle,
      use.session,
      use.ino,
    )
    .toArray()[0];
  if (row === undefined) {
    throw new Refusal(
      Code.NO_HANDLE,
      `this Session holds no Handle ${String(use.handle)} on ${String(use.ino)}`,
    );
  }
  if ((row.access & use.access) === 0) {
    throw new Refusal(
      Code.ACCESS_DENIED,
      `Handle ${String(use.handle)} wasn't opened for ${use.access === WRITE ? "write" : "delete"}`,
    );
  }
}
