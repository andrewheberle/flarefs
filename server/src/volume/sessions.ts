import { releaseSession } from "./volume";

/** What a new Session records: who the Worker authenticated, and the client's machine. */
export interface NewSession {
  readonly principal: string;
  readonly machine: string;
}

/** The longest machine name a client can give in its Hello. */
export const MAX_MACHINE_LENGTH = 255;

/** Control characters, which have no place in a name shown to people. */
const CONTROL = /[\u0000-\u001f\u007f]/;

/** Reports whether `machine` can be shown as a Session's machine name. */
export function isValidMachine(machine: string): boolean {
  return machine.length > 0 && machine.length <= MAX_MACHINE_LENGTH && !CONTROL.test(machine);
}

/**
 * Records a new Session.
 *
 * @returns The Session's ID.
 */
export function openSession(sql: SqlStorage, session: NewSession): string {
  const id = crypto.randomUUID();
  sql.exec(
    "INSERT INTO sessions (session, principal, machine, connected) VALUES (?, ?, ?, 1)",
    id,
    session.principal,
    session.machine,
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
 * Ends every Session not in `live`: those whose WebSockets are gone without a
 * close reaching the object, for example after a crash.
 *
 * @returns The IDs of the Sessions ended.
 */
export function closeSessionsExcept(
  sql: SqlStorage,
  live: ReadonlySet<string>,
  now: bigint,
): string[] {
  const stale = sql
    .exec<{ session: string }>("SELECT session FROM sessions")
    .toArray()
    .map((row) => row.session)
    .filter((id) => !live.has(id));
  for (const id of stale) {
    closeSession(sql, id, now);
  }
  return stale;
}
