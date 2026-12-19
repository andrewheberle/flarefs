/**
 * The Volume's Incarnation (ADR 0027): a random value made with its storage,
 * which only a Rollback changes. Each Hello's answer carries it, so a client
 * that knew the Volume before a Rollback learns that the IDs, Generations and
 * Handles it holds may now name something else.
 */

/** An Incarnation, in bytes. */
export const INCARNATION_LENGTH = 16;

/**
 * Reads the Volume's Incarnation.
 *
 * @throws Error if the stored one is malformed.
 */
export function incarnation(sql: SqlStorage): Uint8Array<ArrayBuffer> {
  const { value } = sql.exec("SELECT value FROM incarnation").one();
  if (!(value instanceof ArrayBuffer) || value.byteLength !== INCARNATION_LENGTH) {
    throw new Error("malformed incarnation row");
  }
  return new Uint8Array(value);
}

/** Reports whether `a` and `b` are the same Incarnation. */
export function sameIncarnation(a: Uint8Array, b: Uint8Array): boolean {
  return a.length === b.length && a.every((byte, i) => byte === b[i]);
}
