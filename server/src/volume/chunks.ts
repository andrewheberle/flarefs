import { SEAL_OVERHEAD, type ChunkCipher } from "./cipher";

/**
 * The chunks a Volume knows: those in R2 (ADR 0013). A row is added only once
 * R2 has the chunk's object, so a Commit can trust any hash with a live row.
 * Garbage collection condemns a row, then deletes it (ADR 0022): both count
 * as missing for a new reference.
 *
 * A live chunk whose object turns out missing or damaged is marked lost
 * (ADR 0030): by the Worker, when a download finds it so, or by garbage
 * collection's listing. A lost chunk counts as missing too, and the next
 * upload of it is the one upload that overwrites an object, which makes it
 * live again. It's marked by `lost_ns` rather than a {@link ChunkState}, as
 * the column's CHECK admits only three (schema.ts, step 17).
 */

/**
 * A chunk row's state in garbage collection (ADR 0022), as `chunks.state`
 * stores it.
 */
export const ChunkState = {
  /** In R2, and usable by any Commit. */
  LIVE: 0,
  /** Unreferenced and still in R2, but missing for a new reference until uploaded again. */
  CONDEMNED: 1,
  /** On its way out of R2; the row goes once the delete succeeds. */
  DELETING: 2,
} as const;

/** One of the {@link ChunkState} values. */
export type ChunkState = (typeof ChunkState)[keyof typeof ChunkState];

/**
 * What {@link storeChunk} did: created the chunk's object in R2, found it
 * there, or found the chunk deleting and recorded nothing.
 */
export type Stored = "created" | "existed" | "deleting";

/**
 * What the Volume's object answers an upload: what {@link storeChunk} did,
 * that the uploader's sign-in was revoked (ADR 0046), or that the chunk was
 * sealed under another key than the Volume's, so nothing was stored.
 */
export type UploadAnswer = Stored | "revoked" | "stale key";

/**
 * What {@link repairChunk} did: made the chunk live, found that it isn't lost,
 * or found that the bucket lock still keeps its damaged object.
 */
export type Repaired = "repaired" | "not lost" | "locked";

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

/**
 * R2's code for a change a bucket lock refuses, ObjectLockedByBucketPolicy,
 * which the binding ends its message with (ADR 0030).
 */
export const LOCKED = /\(10069\)\s*$/;

/** A chunk's SHA-256, as 64 lowercase hex characters: its name in URLs and R2 keys. */
const CHUNK_HASH = /^[0-9a-f]{64}$/;

/** Reports whether `hash` is a chunk's name: a SHA-256 in lowercase hex. */
export function isChunkHash(hash: string): boolean {
  return CHUNK_HASH.test(hash);
}

/**
 * The R2 key of a chunk of `volume` stored before ADR 0023, in plaintext:
 * `vol/<volume ID>/c/<sha256>`. Downloads fall back to it.
 */
export function chunkKey(volume: string, hash: string): string {
  return `vol/${volume}/c/${hash}`;
}

/**
 * The R2 key of a sealed chunk of `volume`, given its keyed name ({@link
 * ChunkCipher.name}): `vol/<volume ID>/c/<HMAC>` (ADR 0023).
 */
export function sealedChunkKey(volume: string, name: string): string {
  return `vol/${volume}/c/${name}`;
}

/**
 * Records that R2 has the chunk `hash` (lowercase hex), `length` bytes long,
 * sealed if `encrypted` (ADR 0023) or in plaintext if not. A chunk already
 * recorded keeps its row, and with it when it was first seen and how it's
 * stored.
 * A condemned chunk is made live again, with `unreferenced_since` cleared,
 * since R2 still has it (ADR 0022), and counted for the next garbage
 * collection run's report. One stored in plaintext that's revived
 * `encrypted` is marked so, as the caller has just sealed it. A chunk
 * that's deleting is left alone: its object may already have gone.
 *
 * @returns `false` if the chunk is deleting, so nothing was recorded.
 * @throws Error if `hash` isn't a chunk's name or `length` is out of range:
 * the Worker checks both, so either is a bug.
 */
export function recordChunk(sql: SqlStorage, hash: string, length: number, now: bigint, encrypted: boolean): boolean {
  if (!isChunkHash(hash)) {
    throw new Error(`not a chunk hash: ${JSON.stringify(hash)}`);
  }
  if (!Number.isInteger(length) || length < 1 || length > MAX_CHUNK_LENGTH) {
    throw new Error(`chunk length out of range: ${String(length)}`);
  }
  const key = hexToBytes(hash).buffer;
  const state = chunkState(sql, key);
  if (state === ChunkState.DELETING) {
    return false;
  }
  if (state === ChunkState.CONDEMNED) {
    // The next run's report counts it.
    sql.exec("UPDATE gc SET revived = revived + 1");
  }
  sql.exec(
    `INSERT INTO chunks (hash, len, first_seen, encrypted) VALUES (?, ?, CAST(? AS INTEGER), ?)
     ON CONFLICT (hash) DO UPDATE SET state = ?, unreferenced_since = NULL, condemned_ns = NULL,
       encrypted = MAX(encrypted, excluded.encrypted)
     WHERE state = ?`,
    key,
    length,
    now.toString(),
    encrypted ? 1 : 0,
    ChunkState.LIVE,
    ChunkState.CONDEMNED,
  );
  return true;
}

/**
 * Reports whether garbage collection is deleting an object named `name`
 * that had no chunk's row (ADR 0022), so no chunk may be recorded under it
 * until it's gone.
 */
export function isSweeping(sql: SqlStorage, name: string): boolean {
  return sql.exec("SELECT 1 FROM sweeping WHERE name = ?", name).toArray().length > 0;
}

/** How many batches of garbage collection have fenced objects without a row, ever. */
function fencesWritten(sql: SqlStorage): number {
  return sql.exec<{ fences: number }>("SELECT fences FROM gc").one().fences;
}

/** The state of the chunk whose SHA-256 is `key`, or `null` if it has no row. */
function chunkState(sql: SqlStorage, key: ArrayBuffer): ChunkState | null {
  return chunkRow(sql, key)?.state ?? null;
}

/** How the chunk whose SHA-256 is `key` is held, or `null` if it has no row. */
function chunkRow(
  sql: SqlStorage,
  key: ArrayBuffer,
): { state: ChunkState; len: number; encrypted: boolean; lost: boolean } | null {
  const row = sql
    .exec("SELECT state, len, encrypted, lost_ns IS NOT NULL AS lost FROM chunks WHERE hash = ?", key)
    .toArray()[0];
  if (row === undefined) {
    return null;
  }
  const { state, len, encrypted, lost } = row;
  if (
    (state !== ChunkState.LIVE && state !== ChunkState.CONDEMNED && state !== ChunkState.DELETING) ||
    typeof len !== "number" ||
    (encrypted !== 0 && encrypted !== 1)
  ) {
    throw new Error(`malformed chunks row: ${JSON.stringify(row)}`);
  }
  return { state, len, encrypted: encrypted === 1, lost: lost === 1 };
}

/**
 * Marks the live chunk `hash` lost at `now` (ADR 0030): its object is
 * missing from R2, or damaged there. `hash` is its SHA-256, as 32 bytes or
 * in lowercase hex. A chunk that isn't live, or is lost already, is left as
 * it is, so the row is written only when its state changes. So is one
 * stored at or after `lookedAt`, when the look at R2 that found it so
 * began: an upload may have written its object since, so the finding is
 * out of date. The clocks count milliseconds, so a chunk stored in the
 * millisecond the look began may have been stored after it, and is left
 * too, for the next download or listing to find.
 *
 * @returns whether this marked it.
 * @throws Error if `hash` isn't a chunk's name: the Worker checks it, so it's a bug.
 */
export function markLost(sql: SqlStorage, hash: string | ArrayBuffer, now: bigint, lookedAt: bigint): boolean {
  if (typeof hash === "string" && !isChunkHash(hash)) {
    throw new Error(`not a chunk hash: ${JSON.stringify(hash)}`);
  }
  const key = typeof hash === "string" ? hexToBytes(hash).buffer : hash;
  return (
    sql
      .exec(
        `UPDATE chunks SET lost_ns = CAST(? AS INTEGER)
         WHERE hash = ? AND state = ? AND lost_ns IS NULL AND COALESCE(stored_ns, first_seen) < CAST(? AS INTEGER)
         RETURNING hash`,
        now.toString(),
        key,
        ChunkState.LIVE,
        lookedAt.toString(),
      )
      .toArray().length > 0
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
 * if the Volume doesn't have it live: it has no row, or is condemned or
 * deleting, which count as missing for a new reference (ADR 0022), or is
 * lost, so a client that has it uploads it (ADR 0030).
 */
export function chunkLength(sql: SqlStorage, sha256: Uint8Array): number | null {
  const row = sql
    .exec(
      "SELECT len FROM chunks WHERE hash = ? AND state = ? AND lost_ns IS NULL",
      sha256.slice().buffer,
      ChunkState.LIVE,
    )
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
 * Puts the chunk `hash` of `volume`, `sealed` already under the key of
 * `cipher`, to R2 under its keyed name unless R2 already has it there, then
 * records it (ADR 0013, ADR 0023). The Volume's object calls this, so the put
 * and the row happen in one place (ADR 0020), with a chunk the Worker sealed.
 *
 * A lost chunk (ADR 0030) is stored afresh, overwriting whatever R2 holds
 * under its keyed name: see {@link healChunk}.
 *
 * A chunk whose row says it's stored in plaintext, from before ADR 0023,
 * keeps that object, which migration seals (migrate.ts): this only records it
 * again, as if R2 had answered that it exists. A condemned one is checked in
 * R2 first, and if its object has gone, `sealed` is put as for a new chunk,
 * and its row marked encrypted. The row is checked again once
 * the awaits on R2 return, as garbage collection may have moved it on
 * meanwhile: a condemned chunk is made live, and a deleting one gets no row,
 * so the client retries (ADR 0022). So does a chunk whose row went
 * altogether while the awaits were out, as only deletion removes a row, and
 * one whose keyed name garbage collection is sweeping, as an object without
 * a row (sweep.ts). A chunk that had no row, whose object the put found
 * already there, is also told to retry if a sweep fenced any name while the
 * awaits were out, as that may have been its object, now gone. `recorded`,
 * if given, hears the keyed name of each chunk this records, before
 * anything else can run.
 *
 * @returns what this call did: see {@link Stored}.
 * @throws Error if `hash` isn't a chunk's name, or `sealed` is longer than
 * a chunk of {@link MAX_UPLOAD_LENGTH} sealed or too short to hold any
 * content: the Worker checks all three, so any is a bug. Also if R2 fails, in
 * which case no row is added.
 */
export async function storeChunk(
  bucket: R2Bucket,
  sql: SqlStorage,
  cipher: ChunkCipher,
  volume: string,
  hash: string,
  sealed: ArrayBuffer,
  now: () => bigint,
  recorded?: (name: string) => void,
): Promise<Stored> {
  const length = sealed.byteLength - SEAL_OVERHEAD;
  if (!isChunkHash(hash)) {
    throw new Error(`not a chunk hash: ${JSON.stringify(hash)}`);
  }
  if (length < 1 || length > MAX_UPLOAD_LENGTH) {
    throw new Error(`sealed upload length out of range: ${String(sealed.byteLength)}`);
  }
  const key = hexToBytes(hash).buffer;
  const row = chunkRow(sql, key);
  if (row?.state === ChunkState.DELETING) {
    return "deleting";
  }
  if (row?.lost === true) {
    return healChunk(bucket, sql, cipher, volume, hash, key, sealed, now, recorded);
  }
  if (row !== null && !row.encrypted) {
    if (row.state === ChunkState.LIVE) {
      return "existed";
    }
    // Condemned, as a point-in-time restore can bring back a row whose
    // object has gone since: revive it only if the object is still there.
    const plain = await bucket.head(chunkKey(volume, hash));
    if (plain?.size === row.len) {
      if (chunkState(sql, key) === null) {
        return "deleting";
      }
      return recordChunk(sql, hash, row.len, now(), false) ? "existed" : "deleting";
    }
    // Otherwise it's put sealed, under its keyed name, like a new chunk.
  }

  const name = await cipher.name(hash);
  // Taken together, with no await between: a fence written before this is
  // seen now, and one written after moves the count.
  if (isSweeping(sql, name)) {
    return "deleting";
  }
  const fences = fencesWritten(sql);
  const created = await putSealed(bucket, sealedChunkKey(volume, name), sealed);
  // Garbage collection may have deleted the object since the put found or
  // made it: its row went, or the object had none and was swept.
  if (
    (row !== null && chunkState(sql, key) === null) ||
    isSweeping(sql, name) ||
    (row === null && !created && fencesWritten(sql) !== fences)
  ) {
    return "deleting";
  }
  if (!recordChunk(sql, hash, length, now(), true)) {
    return "deleting";
  }
  if (created && row !== null) {
    // The chunk had a row but R2 had no object, so a download or a listing
    // may have found it lost while the put was out (ADR 0030).
    restored(sql, key, now());
  }
  recorded?.(name);
  return created ? "created" : "existed";
}

/**
 * Records that an upload has just written the object of the chunk whose
 * SHA-256 is `key`, which already had a row, sealed under its keyed name:
 * it's live again if it was lost, counted for the next garbage collection run's report, and a report
 * of it lost from before now is out of date (ADR 0030).
 */
function restored(sql: SqlStorage, key: ArrayBuffer, now: bigint): void {
  const lost = chunkRow(sql, key)?.lost === true;
  sql.exec("UPDATE chunks SET lost_ns = NULL, encrypted = 1, stored_ns = CAST(? AS INTEGER) WHERE hash = ?", now.toString(), key);
  if (lost) {
    sql.exec("UPDATE gc SET healed = healed + 1");
  }
}

/**
 * Stores afresh the lost chunk `hash`, whose SHA-256 is `key` (ADR 0030):
 * puts it, `sealed` already, under its keyed name, overwriting whatever R2 holds
 * there, the one upload that does, then makes it live, marks it sealed, and
 * counts it for the next garbage collection run's report. A chunk stored in
 * plaintext before ADR 0023 is stored sealed too, as its plaintext object is gone or
 * damaged. A write the bucket lock refuses, as it does for 7 days after a
 * damaged object was written, leaves the chunk lost, for a later upload.
 *
 * @throws Error if R2 fails or refuses the write.
 */
async function healChunk(
  bucket: R2Bucket,
  sql: SqlStorage,
  cipher: ChunkCipher,
  volume: string,
  hash: string,
  key: ArrayBuffer,
  sealed: ArrayBuffer,
  now: () => bigint,
  recorded?: (name: string) => void,
): Promise<Stored> {
  const name = await cipher.name(hash);
  try {
    await putSealed(bucket, sealedChunkKey(volume, name), sealed, true);
  } catch (err) {
    if (err instanceof Error && LOCKED.test(err.message)) {
      throw new Error(`the bucket lock keeps a lost chunk's damaged object, so it stays lost: ${err.message}`);
    }
    throw err;
  }
  if (!healed(sql, hash, key, sealed.byteLength - SEAL_OVERHEAD, now())) {
    return "deleting";
  }
  recorded?.(name);
  return "created";
}

/**
 * Records that the lost chunk `hash`, whose SHA-256 is `key`, has just been
 * stored afresh.
 *
 * @returns `false` if garbage collection moved the row on to deleting, or
 * deleted it, while the put was out, as its delete may follow the put.
 */
function healed(sql: SqlStorage, hash: string, key: ArrayBuffer, length: number, now: bigint): boolean {
  if (chunkState(sql, key) === null || !recordChunk(sql, hash, length, now, true)) {
    return false;
  }
  restored(sql, key, now);
  return true;
}

/** Reports whether the object R2 has under `key` is the chunk `hash`, whole. */
async function holdsChunk(bucket: R2Bucket, key: string, cipher: ChunkCipher, hash: string): Promise<boolean> {
  const object = await bucket.get(key);
  const content = object === null ? null : await cipher.open(hash, await object.arrayBuffer());
  return content !== null && new Uint8Array(await crypto.subtle.digest("SHA-256", content)).toHex() === hash;
}

/**
 * Puts the lost chunk `hash` of `volume` back as a Backup holds it (ADR
 * 0030): `sealed` already, under the Volume's key, which the Worker has
 * checked. It overwrites whatever R2 holds under the chunk's keyed name, then
 * makes the chunk live again, as an upload that heals it does. A chunk that
 * isn't both live and marked lost is left alone, with its object. If the
 * bucket lock refuses the write, but the object it keeps is the chunk whole,
 * that one makes the chunk live. `recorded` is as for {@link storeChunk}.
 *
 * @throws Error if `hash` isn't a chunk's name or `sealed` has a length no
 * sealed chunk has: the Worker checks both, so either is a bug. Also if R2
 * fails, in which case the chunk stays lost.
 */
export async function repairChunk(
  bucket: R2Bucket,
  sql: SqlStorage,
  cipher: ChunkCipher,
  volume: string,
  hash: string,
  sealed: ArrayBuffer,
  now: () => bigint,
  recorded?: (name: string) => void,
): Promise<Repaired> {
  const length = sealed.byteLength - SEAL_OVERHEAD;
  if (!isChunkHash(hash)) {
    throw new Error(`not a chunk hash: ${JSON.stringify(hash)}`);
  }
  if (length < 1 || length > MAX_CHUNK_LENGTH) {
    throw new Error(`sealed chunk length out of range: ${String(sealed.byteLength)}`);
  }
  const key = hexToBytes(hash).buffer;
  const name = await cipher.name(hash);
  const sha256 = await crypto.subtle.digest("SHA-256", sealed);
  const isLost = (): boolean => {
    const row = chunkRow(sql, key);
    return row?.state === ChunkState.LIVE && row.lost;
  };
  // Looked up just before the put, with no await between, so a chunk healed
  // before then isn't overwritten.
  if (!isLost()) {
    return "not lost";
  }
  const object = sealedChunkKey(volume, name);
  try {
    await bucket.put(object, sealed, { sha256 });
  } catch (err) {
    if (!(err instanceof Error && LOCKED.test(err.message))) {
      throw err;
    }
    // What the lock keeps may be whole: an earlier repair's or upload's,
    // which the object stopped before recording, or which a Rollback
    // forgot. Then it only has to be recorded.
    const whole = await holdsChunk(bucket, object, cipher, hash);
    if (!isLost()) {
      return "not lost"; // A client healed it meanwhile.
    }
    if (!whole) {
      return "locked";
    }
  }
  if (!healed(sql, hash, key, length, now())) {
    return "not lost";
  }
  recorded?.(name);
  return "repaired";
}

/**
 * Puts a `sealed` chunk to R2 under `key`, from {@link sealedChunkKey},
 * unless R2 already has it there (ADR 0023), or whatever R2 has there if
 * `overwrite`, as only a lost chunk's upload asks (ADR 0030). It records
 * nothing: the caller does.
 *
 * @returns `true` if this call created or overwrote the object, `false`
 * if R2 had it.
 * @throws Error if R2 fails, or holds an object there that isn't the size
 * of this one.
 */
export async function putSealed(
  bucket: R2Bucket,
  key: string,
  sealed: ArrayBuffer | Uint8Array<ArrayBuffer>,
  overwrite = false,
): Promise<boolean> {
  // R2 checks the sealed bytes' hash too, and If-None-Match: * never
  // overwrites a chunk, though two seals of one chunk differ.
  const sha256 = await crypto.subtle.digest("SHA-256", sealed);
  const created = overwrite
    ? await bucket.put(key, sealed, { sha256 })
    : await createUnlessLocked(bucket, key, sealed, sha256);
  // A put that finds the chunk there returns null.
  const stored = created ?? (await bucket.head(key));
  if (stored === null) {
    throw new Error(`R2 refused to create ${key}, but has no object there`);
  }
  if (stored.size !== sealed.byteLength) {
    throw new Error(`R2 holds ${String(stored.size)} bytes at ${key}, not ${String(sealed.byteLength)}`);
  }
  return created !== null;
}

/**
 * Puts `sealed` to R2 under `key` unless R2 has an object there, and returns
 * `null` if it has.
 *
 * While the bucket lock (ADR 0030) holds that object, as it does for 7 days
 * after it was written, R2 refuses the put with the lock's error, rather than
 * with the failed condition that gives `null`. So the error is expected here,
 * and means the same. The local R2 that tests use has no bucket lock, so they
 * only imitate it.
 *
 * @throws Error if R2 fails in any other way.
 */
async function createUnlessLocked(
  bucket: R2Bucket,
  key: string,
  sealed: ArrayBuffer | Uint8Array<ArrayBuffer>,
  sha256: ArrayBuffer,
): Promise<R2Object | null> {
  try {
    return await bucket.put(key, sealed, { sha256, onlyIf: new Headers({ "If-None-Match": "*" }) });
  } catch (err) {
    if (err instanceof Error && LOCKED.test(err.message)) {
      return null;
    }
    throw err;
  }
}
