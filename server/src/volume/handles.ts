import { Code } from "../gen/flarefs/v1/flarefs_pb";
import { Refusal } from "./refusal";
import { ALL, WRITE, conflicts, type DELETE, type ShareAccess } from "./share";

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

/** Releases a Handle. One that `session` doesn't hold is left as it is. */
export function releaseHandle(sql: SqlStorage, session: string, handle: number): void {
  sql.exec("DELETE FROM handles WHERE handle = ? AND session = ?", handle, session);
}

/** Releases all of a Session's Handles, when it ends. */
export function releaseSessionHandles(sql: SqlStorage, session: string): void {
  sql.exec("DELETE FROM handles WHERE session = ?", session);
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
