/**
 * The chunks a Volume knows: those in R2 (ADR 0013). A row is added only once
 * R2 has the chunk's object, so a Commit can trust any hash with a row.
 */

/** The largest chunk a Volume accepts (design review §3.2.6). */
export const MAX_CHUNK_LENGTH = 4 * 1024 * 1024;

/** A chunk's SHA-256, as 64 lowercase hex characters: its name in URLs and R2 keys. */
const CHUNK_HASH = /^[0-9a-f]{64}$/;

/** Reports whether `hash` is a chunk's name: a SHA-256 in lowercase hex. */
export function isChunkHash(hash: string): boolean {
  return CHUNK_HASH.test(hash);
}

/** The R2 key of a chunk of `volume`: `vol/<volume ID>/c/<sha256>`. */
export function chunkKey(volume: string, hash: string): string {
  return `vol/${volume}/c/${hash}`;
}

/**
 * Records that R2 has the chunk `hash` (lowercase hex), `length` bytes long.
 * A chunk already recorded keeps its row, and with it when it was first seen.
 *
 * @throws Error if `hash` isn't a chunk's name or `length` is out of range:
 * the Worker checks both, so either is a bug.
 */
export function recordChunk(sql: SqlStorage, hash: string, length: number, now: bigint): void {
  if (!isChunkHash(hash)) {
    throw new Error(`not a chunk hash: ${JSON.stringify(hash)}`);
  }
  if (!Number.isInteger(length) || length < 1 || length > MAX_CHUNK_LENGTH) {
    throw new Error(`chunk length out of range: ${String(length)}`);
  }
  sql.exec(
    "INSERT OR IGNORE INTO chunks (hash, len, first_seen) VALUES (?, ?, CAST(? AS INTEGER))",
    hexToBytes(hash).buffer,
    length,
    now.toString(),
  );
}

/** Decodes lowercase hex, which {@link isChunkHash} has already checked. */
function hexToBytes(hex: string): Uint8Array<ArrayBuffer> {
  const bytes = new Uint8Array(hex.length / 2);
  for (let i = 0; i < bytes.length; i++) {
    bytes[i] = Number.parseInt(hex.slice(i * 2, i * 2 + 2), 16);
  }
  return bytes;
}

/**
 * The length of the chunk whose SHA-256 is `sha256` (32 bytes), or `null`
 * if the Volume doesn't have it.
 */
export function chunkLength(sql: SqlStorage, sha256: Uint8Array): number | null {
  const row = sql
    .exec("SELECT len FROM chunks WHERE hash = ?", sha256.slice().buffer)
    .toArray()[0];
  if (row === undefined) {
    return null;
  }
  if (typeof row.len !== "number") {
    throw new Error(`malformed chunks row: ${JSON.stringify(row)}`);
  }
  return row.len;
}
