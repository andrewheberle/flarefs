import { release, releaseSession } from "./volume";

/** What a new Session records: who the Worker authenticated, and the client's machine and Device. */
export interface NewSession {
  readonly principal: string;
  readonly machine: string;
  /** The Device the Hello named, or `null` for none. */
  readonly device: string | null;
  /** The SHA-256 of the Session's resume secret (ADR 0040), or `null` for a Session that can't be resumed. */
  readonly resumeHash: ArrayBuffer | null;
}

/** The longest machine name a client can give in its Hello. */
export const MAX_MACHINE_LENGTH = 255;

/**
 * Control characters, line and paragraph separators, and characters that
 * change the direction of text, which have no place in a machine's name.
 */
const REFUSED = /[\p{Cc}\p{Zl}\p{Zp}\p{Bidi_Control}]/u;

/** Reports whether `machine` can be shown as a Session's machine name. */
export function isValidMachine(machine: string): boolean {
  return machine.length > 0 && machine.length <= MAX_MACHINE_LENGTH && !REFUSED.test(machine);
}

/**
 * Records a new Session.
 *
 * @returns The Session's ID.
 */
export function openSession(sql: SqlStorage, session: NewSession): string {
  const id = crypto.randomUUID();
  sql.exec(
    "INSERT INTO sessions (session, principal, machine, connected, resume_hash, device) VALUES (?, ?, ?, 1, ?, ?)",
    id,
    session.principal,
    session.machine,
    session.resumeHash,
    session.device,
  );
  return id;
}

/**
 * Ends a Session, releasing its Handles, which removes any file waiting for
 * them to go.
 */
export function closeSession(sql: SqlStorage, id: string, now: bigint): void {
  releaseSession(sql, id, now);
  sql.exec("DELETE FROM sessions WHERE session = ?", id);
}

/**
 * Puts a Session whose connection dropped into its grace until `untilMs`
 * (ADR 0040), if it holds a Handle. One that holds none has nothing to keep,
 * so it's ended at once.
 *
 * @returns Whether it's in its grace, rather than ended.
 */
export function graceSession(sql: SqlStorage, id: string, untilMs: number, now: bigint): boolean {
  if (sql.exec("SELECT 1 FROM handles WHERE session = ? LIMIT 1", id).toArray().length === 0) {
    closeSession(sql, id, now);
    return false;
  }
  sql.exec("UPDATE sessions SET connected = 0, grace_until = ? WHERE session = ?", untilMs, id);
  return true;
}

/**
 * Deals with every connected Session not in `live`, whose WebSocket has gone
 * without a close reaching the object, as after a deploy or a crash: each
 * is put into its grace until `untilMs` by {@link graceSession}, or ended.
 * A Session already in its grace keeps it.
 *
 * @returns The IDs of the Sessions ended.
 */
export function graceSessionsExcept(sql: SqlStorage, live: ReadonlySet<string>, untilMs: number, now: bigint): string[] {
  const gone = sql
    .exec<{ session: string }>("SELECT session FROM sessions WHERE connected = 1")
    .toArray()
    .map((row) => row.session)
    .filter((id) => !live.has(id));
  return gone.filter((id) => !graceSession(sql, id, untilMs, now));
}

/**
 * Releases every Handle whose Session no longer exists, as a Close would,
 * which removes any file waiting for them. Nothing else ever would, and the
 * file stays locked meanwhile. A Session in its grace exists, so it keeps
 * its Handles.
 *
 * @returns The file each was on, once for each Handle.
 */
export function releaseOwnerless(sql: SqlStorage, now: bigint): number[] {
  const ownerless = sql
    .exec<{ session: string; ino: number }>(
      "SELECT session, ino FROM handles h WHERE NOT EXISTS (SELECT 1 FROM sessions s WHERE s.session = h.session) ORDER BY handle",
    )
    .toArray();
  for (const session of new Set(ownerless.map((row) => row.session))) {
    releaseSession(sql, session, now);
  }
  return ownerless.map((row) => row.ino);
}

/** When the first grace now running ends, in milliseconds since the epoch, or `null` if none is. */
export function nextGraceEnd(sql: SqlStorage): number | null {
  const row = sql
    .exec<{ until: number | null }>("SELECT MIN(grace_until) AS until FROM sessions WHERE connected = 0")
    .toArray()[0];
  return row?.until ?? null;
}

/**
 * Ends every Session whose grace ended by `nowMs`.
 *
 * @returns The IDs of the Sessions ended.
 */
export function endGraces(sql: SqlStorage, nowMs: number, now: bigint): string[] {
  const ended = sql
    .exec<{ session: string }>("SELECT session FROM sessions WHERE connected = 0 AND grace_until <= ?", nowMs)
    .toArray()
    .map((row) => row.session);
  for (const id of ended) {
    closeSession(sql, id, now);
  }
  return ended;
}

/** What {@link storedSession} gives of a Session, to check a resume of it. */
export interface StoredSession {
  readonly principal: string;
  readonly device: string | null;
  readonly resumeHash: ArrayBuffer | null;
  /** The hash of the secret its last resume used, or `null` if it hasn't been resumed. */
  readonly previousHash: ArrayBuffer | null;
  /** When its grace ends, in milliseconds since the epoch, or `null` if it's connected. */
  readonly graceUntil: number | null;
}

/** Returns Session `id`, or `null` if there's none. */
export function storedSession(sql: SqlStorage, id: string): StoredSession | null {
  const row = sql
    .exec<{
      principal: string;
      device: string | null;
      resume_hash: ArrayBuffer | null;
      resume_prev_hash: ArrayBuffer | null;
      connected: number;
      grace_until: number | null;
    }>(
      "SELECT principal, device, resume_hash, resume_prev_hash, connected, grace_until FROM sessions WHERE session = ?",
      id,
    )
    .toArray()[0];
  if (row === undefined) {
    return null;
  }
  return {
    principal: row.principal,
    device: row.device,
    resumeHash: row.resume_hash,
    previousHash: row.resume_prev_hash,
    graceUntil: row.connected === 0 ? row.grace_until : null,
  };
}

/**
 * Forgets the secret Session `id`'s last resume used, once its client has
 * shown it got the new one (ADR 0040), so it can't resume the Session again.
 */
export function confirmResume(sql: SqlStorage, id: string): void {
  sql.exec("UPDATE sessions SET resume_prev_hash = NULL WHERE session = ?", id);
}

/**
 * Resumes Session `id` (ADR 0040): marks it connected, ends its grace, and
 * gives it `resumeHash` for its next resume, keeping `usedHash`, the hash
 * of the secret this resume used, in case its HelloResult is lost. It
 * releases each of its Handles not in `keep`, as a Close would, which
 * removes any file waiting for them.
 */
export function resumeSession(
  sql: SqlStorage,
  id: string,
  keep: ReadonlySet<number>,
  resumeHash: ArrayBuffer | null,
  usedHash: ArrayBuffer,
  now: bigint,
): void {
  sql.exec(
    "UPDATE sessions SET connected = 1, grace_until = NULL, resume_hash = ?, resume_prev_hash = ? WHERE session = ?",
    resumeHash,
    usedHash,
    id,
  );
  const handles = sql
    .exec<{ handle: number }>("SELECT handle FROM handles WHERE session = ?", id)
    .toArray()
    .map((row) => row.handle);
  for (const handle of handles) {
    if (!keep.has(handle)) {
      release(sql, id, handle, now);
    }
  }
}
