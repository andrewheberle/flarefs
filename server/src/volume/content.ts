import { ChangeKind, Code, Disposition, Kind, Want } from "../gen/flarefs/v1/flarefs_pb";
import type { Referenced } from "./background";
import { MAX_CHUNK_LENGTH, chunkLength } from "./chunks";
import {
  copyExtents,
  openBase,
  pageReader,
  readExtents,
  readHeldChunks,
  readPackedExtents,
  spliceExtents,
  splicesBetween,
  splicedChunks,
  splicedExtents,
  writeExtents,
  writeSpliced,
  type Extent,
  type HeldChunks,
  type PackedExtents,
  type Splice,
  type SplicedList,
} from "./extents";
import { requireHandle } from "./handles";
import {
  MADE_BY,
  capture,
  currentGeneration,
  deletedHistory,
  deletedPathKey,
  historyHolding,
  inherit,
  keptGeneration,
  lineageOf,
  listDeleted,
  listGenerations,
  pathKey,
  pathOf,
  type Deleted,
  tunneledFrom,
  wasLastAt,
  type HistoricGeneration,
  type Made,
} from "./history";
import { nameProblem } from "./names";
import { Refusal } from "./refusal";
import { WRITE } from "./share";
import { lostChunks } from "./sweep";
import { addUsed } from "./usage";
import { ARCHIVE, SETTABLE_ATTRIBUTES, entriesById, entryById, namedEntry, open, recordChange, type Entry } from "./volume";

/**
 * File content (design review §4.3): which chunks a Volume lacks, Commits of
 * new content, and reading a file's extents back. Like volume.ts, these run
 * inside the caller's transaction.
 */

/**
 * The most extents a Commit may carry, and hashes MissingChunks may ask about.
 * At the 256 KiB average (ADR 0016) that's a file of about 100 GiB. One of up
 * to 24 GiB always fits, as only a file's last chunk is under 64 KiB, and one
 * over 390.625 GiB never does, as a chunk is at most 1 MiB.
 *
 * The client and the web app refuse a file with more before they upload any of
 * it, so `MaxChunks` in `client/internal/work/limit.go` and `MAX_CHUNKS` in
 * `web/src/upload.ts` must match this, which a test of the web app's checks.
 * Lowering it would stop a restore to a Volume (`flarefs restore --to-volume`)
 * at the first file in the Backup with more.
 *
 * Measured under `wrangler dev` with V8's heap
 * capped (MINIFLARE_WORKERD_V8_FLAGS="--max-heap-size=<MB>"), each costs about
 * 150 bytes while a call is decoded, so 800,000 only just fit in 128 MB. This
 * many worked in 64 MB, leaving room for the Volume object's other work and
 * for other objects sharing its isolate.
 */
export const MAX_EXTENTS = 400_000;

/** A SHA-256's length in bytes. */
export const SHA256_LENGTH = 32;

/** A file's content, as {@link getExtents} returns it. */
export interface Content {
  readonly generation: number;
  readonly size: number;
  readonly extents: Extent[];
  /** When the Generation became the file's content, and who made it. */
  readonly made: Made;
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
    made: currentGeneration(sql, entry.id),
  };
}

/** A file's extents, whole, or as what changed since a Generation the client holds. */
export type ExtentsSince =
  | { readonly kind: "whole"; readonly generation: number; readonly size: number; readonly extents: Extent[] }
  | { readonly kind: "delta"; readonly generation: number; readonly size: number; readonly delta: Delta };

/** {@link ExtentsSince}, with when the Generation became the file's content, and who made it. */
export type ContentSince = ExtentsSince & { readonly made: Made };

/**
 * Returns file `id`'s content, as {@link getExtents} does, or what changed in
 * it since Generation `since`, if that Generation's extents are still stored
 * and the changes are smaller than the whole list.
 *
 * @throws {@link Refusal} as {@link getExtents} does.
 */
export function getExtentsSince(sql: SqlStorage, id: number, since: number): ContentSince {
  return { ...extentsSince(sql, fileById(sql, id), since), made: currentGeneration(sql, id) };
}

/**
 * Returns the extents of `file`'s current Generation, or what changed in them
 * since Generation `since`, as {@link getExtentsSince} does. `file` is as it
 * was read in the same transaction.
 */
export function extentsSince(sql: SqlStorage, file: Pick<Entry, "id" | "generation" | "size">, since: number): ExtentsSince {
  const { id, generation, size } = file;
  const read = pageReader(sql);
  const before = openBase(sql, id, since, read);
  if (before.length > 0) {
    // Most opens of a file the client has used before are at the Generation it holds.
    const after = since === generation ? before : openBase(sql, id, generation, read);
    const splices = splicesBetween(before, after);
    if (splices !== null) {
      return { kind: "delta", generation, size, delta: { splices, extents: after.length } };
    }
  }
  return { kind: "whole", generation, size, extents: readExtents(sql, id, generation) };
}

/**
 * Returns Generation `generation` of file `from`, with its size and extents,
 * if file `id`'s history keeps it. `id` can be a deleted file's last ID,
 * as for {@link generations}. Needs no Handle, as {@link getExtents} doesn't.
 *
 * @throws {@link Refusal} if there's no such file or deleted file, it's a
 * folder, or its history doesn't keep the Generation ({@link Code.NOT_FOUND}).
 */
export function getKeptExtents(sql: SqlStorage, id: number, from: number, generation: number): Content {
  const kept = keptGeneration(sql, historyOf(sql, id).lineage, from, generation);
  if (kept === null) {
    throw new Refusal(
      Code.NOT_FOUND,
      `file ${String(id)}'s history doesn't keep Generation ${String(generation)} of file ${String(from)}`,
    );
  }
  return { generation, size: kept.size, extents: readExtents(sql, from, generation), made: kept.made };
}

/**
 * Returns the earlier Generations file `id`'s history keeps, newest first,
 * for a file or a deleted file's last ID. Needs no Handle, as
 * {@link getExtents} doesn't.
 *
 * @throws {@link Refusal} if there's no such file or deleted file, or it's
 * a folder.
 */
export function generations(sql: SqlStorage, id: number): HistoricGeneration[] {
  return listGenerations(sql, historyOf(sql, id).lineage);
}

/**
 * Returns file `id`'s current Generation, described as {@link generations}
 * describes an earlier one, with a superseded time of 0, or `null` if no
 * file with a name has the ID, as for a deleted file's, though it's still
 * open.
 */
export function currentOf(sql: SqlStorage, id: number): HistoricGeneration | null {
  const entry = entriesById(sql, [id]).get(id);
  if (entry?.kind !== Kind.FILE || entry.parent === 0) {
    return null;
  }
  const { becameNs, by } = currentGeneration(sql, entry.id);
  return {
    id: entry.id,
    generation: entry.generation,
    size: entry.size,
    createdNs: entry.createdNs,
    writtenNs: entry.writtenNs,
    changedNs: entry.changedNs,
    supersededNs: 0n,
    becameNs,
    ...by,
    name: entry.name,
  };
}

/** The most deleted files and folders {@link deletedFiles} returns at once, and how many it returns unless asked for fewer. */
export const MAX_DELETED_PAGE = 100;

/** A {@link deletedFiles} request, as the object makes it from the wire. */
export interface DeletedRequest {
  /** The folder's path from the root; empty for the whole Volume. */
  readonly prefix: readonly string[];
  /** 0 for {@link MAX_DELETED_PAGE}. */
  readonly limit: number;
  /** The last file or folder of the previous page: both 0 for the first. */
  readonly afterDeletedNs: bigint;
  readonly afterId: number;
  /** Whether to list deleted folders among the files, as an older client doesn't ask. */
  readonly folders?: boolean;
}

/**
 * Returns a page of the deleted files whose history is kept, and of the
 * deleted folders if asked, at or under a path, newest first, and whether more follow. Needs no Handle, as
 * {@link generations} doesn't.
 *
 * @throws {@link Refusal} if a name on the path is one Windows can't use,
 * or the limit or where to start is out of range.
 */
export function deletedFiles(sql: SqlStorage, request: DeletedRequest): { files: Deleted[]; more: boolean } {
  for (const name of request.prefix) {
    const problem = nameProblem(name);
    if (problem !== null) {
      throw new Refusal(Code.INVALID_NAME, problem);
    }
  }
  if (!Number.isInteger(request.limit) || request.limit < 0 || request.limit > MAX_DELETED_PAGE) {
    throw new Refusal(Code.INVALID_ARGUMENT, `list 1 to ${String(MAX_DELETED_PAGE)} deleted files at once, or 0 for ${String(MAX_DELETED_PAGE)}`);
  }
  if (request.afterDeletedNs < 0n || (request.afterId === 0) !== (request.afterDeletedNs === 0n)) {
    throw new Refusal(Code.INVALID_ARGUMENT, "a page starts after a deleted file's time and ID, or both are 0");
  }
  return listDeleted(sql, {
    prefix: request.prefix,
    limit: request.limit === 0 ? MAX_DELETED_PAGE : request.limit,
    after: request.afterId === 0 ? null : { deletedNs: request.afterDeletedNs, id: request.afterId },
    folders: request.folders === true,
  });
}

/**
 * Returns the history of file `id`, or of the deleted file whose last ID
 * it was, with the path that deleted file had, or `null` for a file that
 * isn't deleted. A deleted file whose history a file has inherited since,
 * by taking its name within moments, as a restore to its path can, is
 * found through the record of it leaving the name, or else in that history.
 *
 * @throws {@link Refusal} if there's no such file or deleted file, or it's
 * a folder.
 */
function historyOf(sql: SqlStorage, id: number): { lineage: number; deletedPathKey: string | null } {
  const deleted = deletedHistory(sql, id);
  if (deleted !== null) {
    return { lineage: deleted.lineage, deletedPathKey: deleted.pathKey };
  }
  const inherited = tunneledFrom(sql, id) ?? historyHolding(sql, id);
  if (inherited !== null) {
    return { lineage: inherited, deletedPathKey: null };
  }
  const lineage = lineageOf(sql, fileById(sql, id).id);
  return { lineage, deletedPathKey: deletedPathKey(sql, lineage) };
}

/**
 * A file's name and current content, as {@link download} returns them.
 *
 * The Volume's object answers the Worker with it over RPC, which takes at
 * most 32 MiB, so the chunks are packed: a file of {@link MAX_EXTENTS} takes
 * 14.4 MB. For some minutes after a deploy the two can run different
 * releases, so a later form of the chunks needs names of its own, as this one
 * has: up to v0.11.0 they were a list named `extents`.
 */
export interface Download extends PackedExtents {
  readonly name: string;
  readonly generation: number;
  readonly size: number;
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
    ...readPackedExtents(sql, entry.id, entry.generation),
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

/** New content as changes to the base Generation's extents (ADR 0039). */
export interface Delta {
  /** In ascending order, and not overlapping. */
  readonly splices: readonly Splice[];
  /** How many extents the new content has. */
  readonly extents: number;
}

/**
 * How many extents and splices a Commit carries, which is what it costs in
 * memory: its whole content's, or its delta's.
 */
export function carriedBy({ extents, delta }: CommitRequest): number {
  return extents.length + (delta?.splices.reduce((n, splice) => n + 1 + splice.insert.length, 0) ?? 0);
}

/** The extents a Commit gives: its whole content, or what its delta inserts. */
function givenBy({ extents, delta }: CommitRequest): readonly Extent[] {
  return delta === undefined ? extents : delta.splices.flatMap((splice) => splice.insert);
}

/** What {@link commit} is asked to do. */
export interface CommitRequest {
  readonly session: string;
  readonly id: number;
  /** The Handle the Commit is made through, which needs write access. */
  readonly handle: number;
  readonly baseGeneration: number;
  readonly size: number;
  /** The whole content, or empty with a {@link delta}. */
  readonly extents: readonly Extent[];
  /** What changed since the base Generation, in place of its whole content. */
  readonly delta?: Delta;
  /**
   * For a held Commit, the SHA-256 of each chunk the client is uploading
   * alongside it (ADR 0022). Empty if it didn't say.
   */
  readonly uploading?: readonly Uint8Array[];
  /** Set to `now` unless given. */
  readonly writtenNs?: bigint;
  /** Set to `now` unless given. */
  readonly changedNs?: bigint;
  /** Unchanged unless given. */
  readonly createdNs?: bigint;
  /**
   * Those of a file the client overwrote, which replace its own, as an
   * overwrite at {@link open} does (ADR 0010). Bits outside
   * {@link SETTABLE_ATTRIBUTES} are dropped. Unchanged unless given.
   */
  readonly attributes?: number;
}

/**
 * Checks what a Commit carries, as nothing the Volume does can change: the
 * extents' count, hashes and lengths, that they add up to the size, and the
 * hashes of the chunks uploaded alongside. A delta's splices must be in order
 * and within the limits; what they make of the base is checked once it's
 * read ({@link splice}). A Commit held for its chunks
 * (ADR 0021) is checked this far before it waits.
 *
 * @throws {@link Refusal} if the extents or uploads are malformed or too
 * many, or the size isn't the extents' sum.
 */
export function checkCommit(request: CommitRequest): void {
  const { extents, delta, uploading = [] } = request;
  if (delta !== undefined) {
    if (extents.length > 0) {
      throw new Refusal(Code.INVALID_ARGUMENT, "a Commit carries extents or a delta, not both");
    }
    checkDelta(delta);
  }
  if (uploading.length > MAX_EXTENTS) {
    throw new Refusal(Code.INVALID_ARGUMENT, `a Commit lists at most ${String(MAX_EXTENTS)} chunks uploading`);
  }
  for (const hash of uploading) {
    checkHash(hash);
  }
  if (delta === undefined) {
    checkContent(extents, request.size);
  }
}

/** Refuses a file's whole content if its extents are malformed or too many, or don't add up to `size`. */
function checkContent(extents: readonly Extent[], size: number): void {
  if (extents.length > MAX_EXTENTS) {
    throw new Refusal(Code.INVALID_ARGUMENT, `a file has at most ${String(MAX_EXTENTS)} extents`);
  }
  let sum = 0;
  for (const extent of extents) {
    checkExtent(extent);
    sum += extent.length;
  }
  checkSize(sum, size);
}

/** Refuses a delta whose splices are out of order, overlap, do nothing or carry too much, or whose extents are malformed. */
function checkDelta({ splices, extents }: Delta): void {
  if (extents > MAX_EXTENTS) {
    throw new Refusal(Code.INVALID_ARGUMENT, `a file has at most ${String(MAX_EXTENTS)} extents`);
  }
  if (splices.length > MAX_EXTENTS) {
    throw new Refusal(Code.INVALID_ARGUMENT, `a delta has at most ${String(MAX_EXTENTS)} splices`);
  }
  let inserted = 0;
  let end = 0;
  for (const { at, remove, insert } of splices) {
    if (at < end) {
      throw new Refusal(Code.INVALID_ARGUMENT, "a delta's splices are in ascending order, and don't overlap");
    }
    if (remove === 0 && insert.length === 0) {
      throw new Refusal(Code.INVALID_ARGUMENT, "a splice removes or inserts extents");
    }
    end = at + remove;
    inserted += insert.length;
    if (inserted > MAX_EXTENTS) {
      throw new Refusal(Code.INVALID_ARGUMENT, `a delta inserts at most ${String(MAX_EXTENTS)} extents`);
    }
    insert.forEach(checkExtent);
  }
}

function checkExtent({ sha256, length }: Extent): void {
  checkHash(sha256);
  if (!Number.isInteger(length) || length < 1 || length > MAX_CHUNK_LENGTH) {
    throw new Refusal(Code.INVALID_ARGUMENT, `an extent is 1 to ${String(MAX_CHUNK_LENGTH)} bytes, not ${String(length)}`);
  }
}

function checkSize(sum: number, size: number): void {
  if (sum !== size) {
    throw new Refusal(Code.INVALID_ARGUMENT, `the extents add up to ${String(sum)} bytes, not the size ${String(size)}`);
  }
}

/**
 * Applies a Commit's delta to its base Generation, which must be file
 * `id`'s current one, writing nothing.
 *
 * @throws {@link Refusal} if a splice runs past the base's end, or the
 * result doesn't have the extents or the size the Commit gives.
 */
function splice(sql: SqlStorage, id: number, { baseGeneration, size }: CommitRequest, delta: Delta): SplicedList {
  const base = openBase(sql, id, baseGeneration);
  const last = delta.splices.at(-1);
  if (last !== undefined && last.at + last.remove > base.length) {
    throw new Refusal(Code.INVALID_ARGUMENT, `a splice runs past the end of Generation ${String(baseGeneration)}'s extents`);
  }
  // Checked before the pages are read, so a result over the limit costs no more.
  const count = delta.splices.reduce((n, { remove, insert }) => n - remove + insert.length, base.length);
  if (count !== delta.extents) {
    throw new Refusal(Code.INVALID_ARGUMENT, `the splices make ${String(count)} extents, not ${String(delta.extents)}`);
  }
  const list = spliceExtents(base, delta.splices);
  checkSize(list.bytes, size);
  return list;
}

/**
 * Returns the chunks a held Commit waits for, as lowercase hex: those its
 * content names that the Volume lacks, has condemned or is deleting (ADR
 * 0021, ADR 0022). A chunk recorded with another length isn't waited for,
 * as its row won't change. Chunks the base Generation holds aren't looked
 * up, unless they're lost ({@link unheldExtents}), if the Session may write
 * the file and the base is current. Otherwise every chunk is, so that a
 * Commit that will be refused costs no more than the extents it carries.
 * It isn't refused here, as the base may be current by the time it lands.
 *
 * A Commit that lists the chunks uploaded alongside it waits only for
 * those. If another chunk it names is missing, this returns an empty set,
 * so the Commit runs at once and is refused for it.
 */
export function awaitedChunks(sql: SqlStorage, request: CommitRequest): Set<string> {
  const missing = new Set<string>();
  const given = givenBy(request);
  const { delta } = request;
  let extents = given;
  if (mayWrite(sql, request)) {
    extents =
      delta === undefined
        ? unheldExtents(sql, request.id, request.baseGeneration, given)
        : unheldSpliced(sql, given, () => splice(sql, request.id, request, delta));
  }
  for (const extent of extents) {
    if (chunkLength(sql, extent.sha256) === null) {
      missing.add(toHex(extent.sha256));
    }
  }
  const { uploading = [] } = request;
  if (uploading.length === 0 || missing.size === 0) {
    return missing;
  }
  const listed = new Set(uploading.map(toHex));
  for (const hash of missing) {
    if (!listed.has(hash)) {
      return new Set();
    }
  }
  return missing;
}

/**
 * Makes `extents`, or the base Generation with `delta` applied, file
 * `id`'s content, as its next Generation: the one it
 * supersedes joins the file's history, keeping its extents, the new ones are
 * stored, and the file's size, times, attributes and the Session's
 * Principal, Device and machine follow, with when it became the file's
 * content. Allowed on a file that's Delete pending or has lost its name, as
 * long as the Handle is still held.
 *
 * @param referenced - Called in the transaction with the extents whose chunks garbage collection must hear of.
 * @throws {@link Refusal} if the extents are malformed or too many, the size
 * isn't their sum, the delta doesn't fit the base, the file is missing or a folder, the Handle isn't the
 * Session's or lacks write, `baseGeneration` isn't current
 * ({@link Code.STALE_GENERATION}), or a chunk is missing, condemned,
 * deleting or the wrong length ({@link Code.MISSING_CHUNK}), in which case
 * the message lists the first few.
 */
export function commit(sql: SqlStorage, request: CommitRequest, now: bigint, referenced: Referenced): Entry {
  checkCommit(request);
  const { extents, delta } = request;
  const entry = writableFile(sql, request, "Commit");
  if (delta !== undefined) {
    const list = splice(sql, entry.id, request, delta);
    const given = unheldSpliced(sql, givenBy(request), () => list);
    requireChunks(sql, given);
    return supersede(sql, entry, request, now, (generation) => {
      writeSpliced(sql, entry.id, generation, list);
      referenced(given);
    });
  }
  const unheld = unheldExtents(sql, entry.id, entry.generation, extents);
  requireChunks(sql, unheld);
  return supersede(sql, entry, request, now, (generation) => {
    writeExtents(sql, entry.id, generation, extents, entry.generation);
    // Not those the superseded Generation holds, which the file's history
    // keeps: garbage collection finds them there.
    referenced(unheld);
  });
}

/** What {@link createFile} is asked to do. */
export interface CreateFileRequest {
  readonly session: string;
  readonly path: readonly string[];
  readonly size: number;
  /** The whole content, or none for an empty file. */
  readonly extents: readonly Extent[];
  /** Set to `now` unless given, as are the others. */
  readonly writtenNs?: bigint;
  readonly changedNs?: bigint;
  readonly createdNs?: bigint;
}

/**
 * Creates the file `path` with `extents` as its content (ADR 0050), and
 * leaves it as an {@link open} that creates it, a {@link commit} and a
 * release would. No other **Session** sees it empty, and it's held by no
 * **Handle**.
 *
 * @param referenced - Called in the transaction with the extents whose chunks garbage collection must hear of.
 * @throws {@link Refusal} as {@link open} does for a file it's to create,
 * among them {@link Code.EXISTS} if the name is taken, and as {@link commit}
 * does for its content.
 */
export function createFile(sql: SqlStorage, request: CreateFileRequest, now: bigint, referenced: Referenced): Entry {
  const { session, path, size, extents } = request;
  checkContent(extents, size);
  // It asks for no access, so it registers no Handle.
  const { entry } = open(
    sql,
    { session, path, disposition: Disposition.CREATE, want: Want.FILE, attributes: 0, access: 0, share: 0, posix: false },
    now,
  );
  requireChunks(sql, extents);
  return supersede(sql, entry, request, now, (generation) => {
    writeExtents(sql, entry.id, generation, extents);
    referenced(extents);
  });
}

/** A {@link restore}'s request, as the object makes it from the wire. */
export interface RestoreRequest {
  readonly session: string;
  readonly id: number;
  /** The Handle the restore is made through, which needs write access. */
  readonly handle: number;
  readonly baseGeneration: number;
  /** The file whose history keeps the Generation. */
  readonly historyId: number;
  readonly fromId: number;
  readonly fromGeneration: number;
  /**
   * The Open that gave the Handle created the file, for this restore, so it
   * takes the Generation's attributes. Unset by a client from before them.
   */
  readonly created?: boolean;
}

/**
 * The attributes a {@link restore} into a file it created puts back:
 * read-only, hidden and system. The rest are the new file's, so archive is
 * set, as on any file written.
 */
export const RESTORED_ATTRIBUTES = 0x1 | 0x2 | 0x4;

/** Where a {@link restore} put a Generation, in the words its log line uses. */
export type RestoredInto =
  /** The file the Generation already belonged to. */
  | "existing file"
  /** A new file at the path the history's deleted file had. */
  | "deleted file's old path"
  /** Any other file, such as a new one beside the file. */
  | "another file";

/** What a {@link restore} did. */
export interface Restored {
  /** The file restored into, as it is now. */
  readonly entry: Entry;
  readonly into: RestoredInto;
  /** The Generation it superseded, or `null` if the file had never been saved to. */
  readonly superseded: number | null;
  /** The machine whose Session made it, or `null` where that isn't known. */
  readonly machine: string | null;
}

/**
 * Makes an earlier Generation that file `historyId`'s history keeps file
 * `id`'s next Generation, as a {@link commit} of its extents would: the
 * Generation it supersedes joins the file's history, so the restore can be
 * undone, and the file's size follows. Its created and written times are
 * the Generation's, and its changed time is `now`. A file the request says
 * was created for the restore, and that has never been saved to, also takes
 * the Generation's {@link RESTORED_ATTRIBUTES}, in the same change, so a
 * read-only one still has its content. Any other keeps its own, even an
 * empty one, as does a Generation captured before history kept them.
 *
 * `historyId` can be a deleted file's last ID. A restore of one into a
 * file at the path it had gives that file its history, as a file taking
 * the name within moments of the delete would have inherited it.
 *
 * @throws {@link Refusal} as {@link commit} does, and if `historyId` is
 * neither a file nor a deleted file, or its history doesn't keep the
 * Generation ({@link Code.NOT_FOUND}).
 */
export function restore(sql: SqlStorage, request: RestoreRequest, now: bigint): Restored {
  const history = historyOf(sql, request.historyId);
  const kept = keptGeneration(sql, history.lineage, request.fromId, request.fromGeneration);
  if (kept === null) {
    throw new Refusal(
      Code.NOT_FOUND,
      `file ${String(request.historyId)}'s history doesn't keep Generation ${String(request.fromGeneration)} of file ${String(request.fromId)}`,
    );
  }
  const entry = writableFile(sql, request, "restore");
  requireKept(sql, request.fromId, request.fromGeneration);
  const toDeletedPath =
    history.deletedPathKey !== null && entry.name !== "" && pathKey(pathOf(sql, entry.id)) === history.deletedPathKey;
  const into = toDeletedPath ? "deleted file's old path" : restoringInto(sql, entry, request.historyId, history.lineage);
  if (toDeletedPath) {
    inherit(sql, entry.id, history.lineage, now);
  }
  const fresh = request.created === true && entry.generation === 0;
  const content = {
    session: request.session,
    size: kept.size,
    createdNs: kept.createdNs,
    writtenNs: kept.writtenNs,
    ...(fresh && kept.attributes !== null ? { attributes: kept.attributes, mask: RESTORED_ATTRIBUTES } : {}),
  };
  const restored = supersede(sql, entry, content, now, (generation) => {
    copyExtents(sql, request.fromId, request.fromGeneration, entry.id, generation);
  });
  return {
    entry: restored,
    into,
    superseded: entry.generation === 0 ? null : entry.generation,
    machine: sql.exec<{ machine: string }>("SELECT machine FROM sessions WHERE session = ?", request.session).toArray()[0]?.machine ?? null,
  };
}

/**
 * Returns where a restore from the history `lineage`, which `historyId`
 * named, puts a Generation, if not at the path a record of a delete gives.
 * A new file, never saved to, can have that history already, as it took a
 * name moments after a file left it. That's how a file deleted moments ago
 * is restored to its path, when `historyId` no longer has a name. The new
 * file can have been moved since, so where it is now is checked too.
 */
function restoringInto(sql: SqlStorage, entry: Entry, historyId: number, lineage: number): RestoredInto {
  if (lineageOf(sql, entry.id) !== lineage) {
    return "another file";
  }
  if (entry.id === historyId || entry.generation > 0) {
    return "existing file";
  }
  const deleted = namedEntry(sql, historyId) === null;
  return deleted && entry.name !== "" && wasLastAt(sql, historyId, lineage, entry.parent, entry.name)
    ? "deleted file's old path"
    : "another file";
}

/**
 * Returns the file a Commit or a restore names, once it's checked that the
 * Handle is the Session's with write access, and that the change is based
 * on the file's current Generation.
 */
function writableFile(
  sql: SqlStorage,
  request: { readonly session: string; readonly id: number; readonly handle: number; readonly baseGeneration: number },
  what: string,
): Entry {
  const entry = fileById(sql, request.id);
  requireHandle(sql, { session: request.session, handle: request.handle, ino: entry.id, access: WRITE });
  if (request.baseGeneration !== entry.generation) {
    throw new Refusal(
      Code.STALE_GENERATION,
      `the ${what} is based on Generation ${String(request.baseGeneration)}, but the file is at ${String(entry.generation)}`,
    );
  }
  return entry;
}

/** Whether {@link writableFile} would let the Commit `request` through now. */
function mayWrite(sql: SqlStorage, request: CommitRequest): boolean {
  try {
    writableFile(sql, request, "Commit");
    return true;
  } catch (err) {
    if (err instanceof Refusal) {
      return false;
    }
    throw err;
  }
}

/**
 * Returns those of `extents` whose chunk must be checked before file `id`
 * can name it, given its Generation `generation`, which the change is based
 * on: the chunks that Generation doesn't hold, or holds at another length.
 *
 * Every chunk a kept Generation names is live, and has no
 * `unreferenced_since`, as garbage collection counts it referenced. So
 * almost every chunk of a large file committed again needs no row read. The
 * exception is a chunk found lost since (ADR 0030), so those are returned
 * too, found through the index that holds only lost chunks. If too many are
 * lost to list, every extent is returned.
 */
function unheldExtents(sql: SqlStorage, id: number, generation: number, extents: readonly Extent[]): readonly Extent[] {
  // A truncation names no chunk, so the base's pages needn't be read.
  const lost = extents.length === 0 ? null : lostChunks(sql);
  if (lost === null) {
    return extents;
  }
  const held = readHeldChunks(sql, id, generation);
  for (const hash of lost) {
    held.forget(hash);
  }
  return extents.filter((extent) => held.lengthOf(extent.sha256) !== extent.length);
}

/**
 * Returns the extents whose chunk must be checked before a delta's result can
 * be a file's content: those it inserts, `given`, and any of the rest whose
 * chunk is lost, as {@link unheldExtents} does. `list` gives the result,
 * which is read in full only when the Volume has lost chunks. If too many are
 * lost to list, every extent of it is returned.
 */
function unheldSpliced(sql: SqlStorage, given: readonly Extent[], list: () => SplicedList): readonly Extent[] {
  const lost = lostChunks(sql);
  if (lost === null) {
    return splicedExtents(sql, list());
  }
  return lost.length === 0 ? given : [...given, ...lostAmong(splicedChunks(sql, list()), lost)];
}

/** Those of the `lost` chunks that `held` names, as extents. */
function lostAmong(held: HeldChunks, lost: readonly Uint8Array[]): Extent[] {
  return lost.flatMap((sha256) => {
    const length = held.lengthOf(sha256);
    return length === null ? [] : [{ sha256, length }];
  });
}

/**
 * Refuses a Generation a history keeps if it names a lost chunk (ADR 0030).
 * Its other chunks are live, as garbage collection counts them referenced,
 * so they aren't looked up unless too many are lost to list.
 */
function requireKept(sql: SqlStorage, ino: number, generation: number): void {
  const lost = lostChunks(sql);
  if (lost === null) {
    requireChunks(sql, readExtents(sql, ino, generation));
    return;
  }
  if (lost.length === 0) {
    return;
  }
  requireChunks(sql, lostAmong(readHeldChunks(sql, ino, generation), lost));
}

/**
 * Refuses extents naming a chunk the Volume lacks, has condemned or is
 * deleting, or giving it the wrong length. The refusal only counts them, as
 * clients log it, and a hash would confirm a known file.
 */
function requireChunks(sql: SqlStorage, extents: readonly Extent[]): void {
  const lacking = new Set<string>();
  const wrongLength = new Set<string>();
  for (const extent of extents) {
    const length = chunkLength(sql, extent.sha256);
    if (length !== extent.length) {
      (length === null ? lacking : wrongLength).add(toHex(extent.sha256));
    }
  }
  const problems: string[] = [];
  if (lacking.size > 0) {
    problems.push(`the Volume lacks ${String(lacking.size)} of the chunks`);
  }
  if (wrongLength.size > 0) {
    problems.push(`the length given is wrong for ${String(wrongLength.size)} of the chunks`);
  }
  if (problems.length > 0) {
    throw new Refusal(Code.MISSING_CHUNK, problems.join(", and "));
  }
}

/**
 * Makes `content` file `entry`'s next Generation: the one it supersedes
 * joins the file's history, keeping its extents, `store` stores the new
 * Generation's, and the file's size, times, archive attribute and the
 * Session's Principal, Device and machine follow, with `now` as when it
 * became the file's content. So do the file's attributes if `content` gives
 * them: all of {@link SETTABLE_ATTRIBUTES}, or only those in `mask`.
 */
function supersede(
  sql: SqlStorage,
  entry: Entry,
  content: Pick<CommitRequest, "session" | "size" | "writtenNs" | "changedNs" | "createdNs" | "attributes"> & {
    readonly mask?: number;
  },
  now: bigint,
  store: (generation: number) => void,
): Entry {
  const generation = entry.generation + 1;
  capture(sql, entry.id, now);
  store(generation);
  addUsed(sql, content.size - entry.size);
  const { attributes, mask = SETTABLE_ATTRIBUTES } = content;
  const replaced = attributes === undefined ? 0 : mask;
  sql.exec(
    `UPDATE inodes SET size = ?, generation = ?, win_attrs = (win_attrs & ~?) | ? | ?,
       ${MADE_BY},
       btime_ns = CAST(? AS INTEGER), mtime_ns = CAST(? AS INTEGER), ctime_ns = CAST(? AS INTEGER)
     WHERE ino = ?`,
    content.size,
    generation,
    replaced,
    (attributes ?? 0) & replaced,
    ARCHIVE,
    content.session,
    now.toString(),
    (content.createdNs ?? entry.createdNs).toString(),
    (content.writtenNs ?? now).toString(),
    (content.changedNs ?? now).toString(),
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
