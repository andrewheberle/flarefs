/**
 * The chunks a Volume knows: those in R2 (ADR 0013). A row is added only once
 * R2 has the chunk's object, so a Commit can trust any hash with a row.
 */

/**
 * The largest chunk a Commit's extents may name (design review §3.2.6).
 * Chunks this large were uploaded before ADR 0016, and stay readable.
 */
export const MAX_CHUNK_LENGTH = 4 * 1024 * 1024;

/**
 * The largest chunk an upload may carry: the largest the client cuts (ADR
 * 0016). Each upload's body passes through the Volume's object, whose memory
 * everything it does shares (ADR 0020).
 */
export const MAX_UPLOAD_LENGTH = 1024 * 1024;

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

/**
 * Puts the chunk `hash` of `volume` to R2 unless R2 already has it, then
 * records it with the length R2 holds (ADR 0013). The Volume's object calls
 * this, so the put and the row happen in one place (ADR 0020).
 *
 * @returns whether this call created the chunk's object in R2.
 * @throws Error if `hash` isn't a chunk's name or `body` is empty or over
 * {@link MAX_UPLOAD_LENGTH}: the Worker checks all three, so any is a bug. Also
 * if R2 fails, in which case no row is added.
 */
export async function storeChunk(
  bucket: R2Bucket,
  sql: SqlStorage,
  volume: string,
  hash: string,
  body: ArrayBuffer,
  now: () => bigint,
): Promise<boolean> {
  if (!isChunkHash(hash)) {
    throw new Error(`not a chunk hash: ${JSON.stringify(hash)}`);
  }
  if (body.byteLength < 1 || body.byteLength > MAX_UPLOAD_LENGTH) {
    throw new Error(`upload length out of range: ${String(body.byteLength)}`);
  }
  const key = chunkKey(volume, hash);
  // R2 checks the hash too, and If-None-Match: * never overwrites a chunk.
  const created = await bucket.put(key, body, {
    sha256: hash,
    onlyIf: new Headers({ "If-None-Match": "*" }),
  });
  // A put that finds the chunk there returns null. Record the length R2 has,
  // whether or not this call stored it.
  const stored = created ?? (await bucket.head(key));
  if (stored === null) {
    throw new Error(`R2 refused to create ${key}, but has no object there`);
  }
  recordChunk(sql, hash, stored.size, now());
  return created !== null;
}
