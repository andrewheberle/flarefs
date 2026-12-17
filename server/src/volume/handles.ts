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
 * Registers a Handle on `ino` for `session`. Check it with {@link checkShare}
 * first.
 *
 * @returns The Handle's ID, which is never reused.
 */
export function addHandle(sql: SqlStorage, session: string, ino: number, open: ShareAccess): number {
  return sql
    .exec<{ handle: number }>(
      "INSERT INTO handles (session, ino, access, share) VALUES (?, ?, ?, ?) RETURNING handle",
      session,
      ino,
      open.access & ALL,
      open.share & ALL,
    )
    .one().handle;
}

/**
 * Releases a Handle. One that `session` doesn't hold is left as it is.
 *
 * @returns The ID of the file it was on, or `null` if nothing was released.
 */
export function releaseHandle(sql: SqlStorage, session: string, handle: number): number | null {
  const row = sql
    .exec<{ ino: number }>(
      "DELETE FROM handles WHERE handle = ? AND session = ? RETURNING ino",
      handle,
      session,
    )
    .toArray()[0];
  return row?.ino ?? null;
}

/**
 * Releases all of a Session's Handles, when it ends.
 *
 * @returns The IDs of the files they were on.
 */
export function releaseSessionHandles(sql: SqlStorage, session: string): number[] {
  const inos = sql
    .exec<{ ino: number }>("DELETE FROM handles WHERE session = ? RETURNING ino", session)
    .toArray()
    .map((row) => row.ino);
  return [...new Set(inos)];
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
