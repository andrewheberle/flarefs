import { ChangeKind, Code, Kind } from "../gen/flarefs/v1/flarefs_pb";
import { MAX_CHUNK_LENGTH, chunkLength } from "./chunks";
import { dropExtents, readExtents, writeExtents, type Extent } from "./extents";
import { requireHandle } from "./handles";
import { Refusal } from "./refusal";
import { WRITE } from "./share";
import { ARCHIVE, entryById, namedEntry, recordChange, type Entry } from "./volume";

/**
 * File content (design review §4.3): which chunks a Volume lacks, Commits of
 * new content, and reading a file's extents back. Like volume.ts, these run
 * inside the caller's transaction.
 */

/**
 * The most extents a Commit may carry, and hashes MissingChunks may ask about:
 * about 400 GiB at 1 MiB chunks. Measured under `wrangler dev` with V8's heap
 * capped (MINIFLARE_WORKERD_V8_FLAGS="--max-heap-size=<MB>"), each costs about
 * 150 bytes while a call is decoded, so 800,000 only just fit in 128 MB. This
 * many worked in 64 MB, leaving room for the Volume object's other work and
 * for other objects sharing its isolate.
 */
export const MAX_EXTENTS = 400_000;

/** A SHA-256's length in bytes. */
const SHA256_LENGTH = 32;

/** A file's content, as {@link getExtents} returns it. */
export interface Content {
  readonly generation: number;
  readonly size: number;
  readonly extents: Extent[];
}

/**
 * Returns file `id`'s current Generation, size and extents. Needs no Handle,
 * so it works for a file whose name a POSIX delete removed, by its ID.
 *
 * @throws {@link Refusal} if there's no such file, or it's a folder.
 */
export function getExtents(sql: SqlStorage, id: number): Content {
  const entry = fileById(sql, id);
  return {
    generation: entry.generation,
    size: entry.size,
    extents: readExtents(sql, entry.id, entry.generation),
  };
}

/** A file's name and current content, as {@link download} returns them. */
export interface Download {
  readonly name: string;
  readonly generation: number;
  readonly size: number;
  /** In order, each chunk named by its SHA-256 in lowercase hex. */
  readonly extents: readonly { readonly hash: string; readonly length: number }[];
}

/**
 * Returns file `id`'s name and current Generation, for the web's download
 * route (ADR 0025), or `null` if it isn't a file that can be listed: there's
 * none, it's a folder, a POSIX delete left it without a name, or it's
 * Delete pending. Like a read-only open sharing everything, it registers no
 * Handle (ADR 0006).
 */
export function download(sql: SqlStorage, id: number): Download | null {
  const entry = namedEntry(sql, id);
  if (entry?.kind !== Kind.FILE || entry.deletePending) {
    return null;
  }
  return {
    name: entry.name,
    generation: entry.generation,
    size: entry.size,
    extents: readExtents(sql, entry.id, entry.generation).map((e) => ({ hash: toHex(e.sha256), length: e.length })),
  };
}

/**
 * Returns those of `hashes` the Volume doesn't have (ADR 0013), in the order
 * given. A hash asked about twice is listed twice: removing duplicates would
 * cost memory a large file can't spare, and a client asks about each once.
 *
 * @throws {@link Refusal} if there are too many hashes or one isn't 32 bytes.
 */
export function missingChunks(sql: SqlStorage, hashes: readonly Uint8Array[]): Uint8Array[] {
  if (hashes.length > MAX_EXTENTS) {
    throw new Refusal(Code.INVALID_ARGUMENT, `ask about at most ${String(MAX_EXTENTS)} hashes at once`);
  }
  for (const hash of hashes) {
    checkHash(hash);
  }
  return hashes.filter((hash) => chunkLength(sql, hash) === null);
}

/** What {@link commit} is asked to do. */
export interface CommitRequest {
  readonly session: string;
  readonly id: number;
  /** The Handle the Commit is made through, which needs write access. */
  readonly handle: number;
  readonly baseGeneration: number;
  readonly size: number;
  readonly extents: readonly Extent[];
  /** Set to `now` unless given. */
  readonly writtenNs?: bigint;
  /** Set to `now` unless given. */
  readonly changedNs?: bigint;
  /** Unchanged unless given. */
  readonly createdNs?: bigint;
}

/**
 * Checks what a Commit carries, as nothing the Volume does can change: the
 * extents' count, hashes and lengths, and that they add up to the size. A
 * Commit held for its chunks (ADR 0021) is checked this far before it waits.
 *
 * @throws {@link Refusal} if the extents are malformed or too many, or the
 * size isn't their sum.
 */
export function checkCommit(request: CommitRequest): void {
  const { extents } = request;
  if (extents.length > MAX_EXTENTS) {
    throw new Refusal(Code.INVALID_ARGUMENT, `a Commit carries at most ${String(MAX_EXTENTS)} extents`);
  }
  let sum = 0;
  for (const extent of extents) {
    checkHash(extent.sha256);
    if (!Number.isInteger(extent.length) || extent.length < 1 || extent.length > MAX_CHUNK_LENGTH) {
      throw new Refusal(
        Code.INVALID_ARGUMENT,
        `an extent is 1 to ${String(MAX_CHUNK_LENGTH)} bytes, not ${String(extent.length)}`,
      );
    }
    sum += extent.length;
  }
  if (sum !== request.size) {
    throw new Refusal(
      Code.INVALID_ARGUMENT,
      `the extents add up to ${String(sum)} bytes, not the size ${String(request.size)}`,
    );
  }
}

/**
 * Returns the chunks `extents` name that the Volume has no row for, as
 * lowercase hex: those a held Commit waits for (ADR 0021). A chunk recorded
 * with another length isn't waited for, as its row won't change.
 */
export function unrecordedChunks(sql: SqlStorage, extents: readonly Extent[]): Set<string> {
  const missing = new Set<string>();
  for (const extent of extents) {
    if (chunkLength(sql, extent.sha256) === null) {
      missing.add(toHex(extent.sha256));
    }
  }
  return missing;
}

/**
 * Makes `extents` file `id`'s content, as its next Generation: the old pages
 * go, the new ones are written, and the file's size, times and archive
 * attribute follow. Allowed on a file that's Delete pending or has lost its
 * name, as long as the Handle is still held.
 *
 * @throws {@link Refusal} if the extents are malformed or too many, the size
 * isn't their sum, the file is missing or a folder, the Handle isn't the
 * Session's or lacks write, `baseGeneration` isn't current
 * ({@link Code.STALE_GENERATION}), or a chunk is missing or the wrong length
 * ({@link Code.MISSING_CHUNK}).
 */
export function commit(sql: SqlStorage, request: CommitRequest, now: bigint): Entry {
  checkCommit(request);
  const { extents } = request;
  const entry = fileById(sql, request.id);
  requireHandle(sql, { session: request.session, handle: request.handle, ino: entry.id, access: WRITE });
  if (request.baseGeneration !== entry.generation) {
    throw new Refusal(
      Code.STALE_GENERATION,
      `the Commit is based on Generation ${String(request.baseGeneration)}, but the file is at ${String(entry.generation)}`,
    );
  }
  for (const extent of extents) {
    const length = chunkLength(sql, extent.sha256);
    if (length !== extent.length) {
      throw new Refusal(
        Code.MISSING_CHUNK,
        length === null
          ? `the Volume has no chunk ${toHex(extent.sha256)}`
          : `chunk ${toHex(extent.sha256)} is ${String(length)} bytes, not ${String(extent.length)}`,
      );
    }
  }

  const generation = entry.generation + 1;
  dropExtents(sql, entry.id);
  writeExtents(sql, entry.id, generation, extents);
  sql.exec(
    `UPDATE inodes SET size = ?, generation = ?, win_attrs = win_attrs | ?,
       btime_ns = CAST(? AS INTEGER), mtime_ns = CAST(? AS INTEGER), ctime_ns = CAST(? AS INTEGER)
     WHERE ino = ?`,
    request.size,
    generation,
    ARCHIVE,
    (request.createdNs ?? entry.createdNs).toString(),
    (request.writtenNs ?? now).toString(),
    (request.changedNs ?? now).toString(),
    entry.id,
  );
  recordChange(sql, entry.id, entry.parent, ChangeKind.CONTENT, now);
  return entryById(sql, entry.id);
}

/** Returns the file with ID `id`, named or not, refusing a folder. */
function fileById(sql: SqlStorage, id: number): Entry {
  const entry = entryById(sql, id);
  if (entry.kind !== Kind.FILE) {
    throw new Refusal(Code.IS_A_FOLDER, `${String(id)} is a folder`);
  }
  return entry;
}

function checkHash(hash: Uint8Array): void {
  if (hash.length !== SHA256_LENGTH) {
    throw new Refusal(Code.INVALID_ARGUMENT, `a SHA-256 is ${String(SHA256_LENGTH)} bytes, not ${String(hash.length)}`);
  }
}

function toHex(bytes: Uint8Array): string {
  return Array.from(bytes, (b) => b.toString(16).padStart(2, "0")).join("");
}
