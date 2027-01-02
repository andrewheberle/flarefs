import { CHUNK_MAX, chunk, type Piece } from "./chunker";
import type { ChunkStore } from "./chunkstore";
import { Code, Kind, type Entry } from "./gen/flarefs/v1/flarefs_pb";
import { hex } from "./hex";
import { MAX_NAME } from "./names";
import { NOT_ALLOWED, because, inParallel, unanswered } from "./operations";
import { Disconnected, Refused, type OpenFile, type VolumeSession } from "./session";

/** How many of a file's chunks are uploaded at once. Each is at most 1 MiB, held in memory meanwhile. */
const CHUNKS_IN_FLIGHT = 4;

/** How many times saving a file is tried again after the chunks the Volume lacked are sent. */
const SAVE_RETRIES = 2;

/** How many names to try for a copy, before giving up. */
const COPY_NAMES = 100;

/**
 * The most chunks a file in a Volume can have. It matches the server's
 * `MAX_EXTENTS` and the Go client's `MaxChunks`. A file over 390.625 GiB always
 * has more, and one of up to 24 GiB never does.
 */
export const MAX_CHUNKS = 400_000;

/** The file has more chunks than a Volume allows, so no upload of it can work. */
export class TooLarge extends Error {
  override readonly name = "TooLarge";

  constructor() {
    super("the file has more chunks than a Volume allows");
  }
}

/** Every name tried for a copy is taken. */
export class TooManyCopies extends Error {
  override readonly name = "TooManyCopies";

  constructor() {
    super("too many copies of the file are there already");
  }
}

/**
 * What an upload does about a file already at its name: as a new file it
 * asks the user, and otherwise does what they chose.
 */
export type UploadAs = "new" | "replace" | "copy";

/** Why an upload stopped to ask the user what to do. Nothing has been changed. */
export type Conflict =
  /** A file has the name. */
  | "exists"
  /** The file to replace has changed, or another has its name, since the user chose. */
  | "changed"
  /** A folder has the name, so the file can't replace it. */
  | "folder"
  /** The file to replace is open elsewhere: **Locked**. */
  | "locked"
  /** The file to replace is read-only. */
  | "read-only";

/** A file as the user was asked about it: which file, and which of its Generations. */
export interface Asked {
  readonly id: bigint;
  readonly generation: bigint;
}

/** What an upload had asked the Volume to save when its connection dropped, for {@link settle} to look for. */
export interface Sent {
  /** The path of the file, which for a copy has the name it was trying. */
  readonly path: readonly string[];
  readonly pieces: readonly Piece[];
  /** The file it was replacing, as it was when it was opened, or `null` if it was creating one. */
  readonly replacing: Asked | null;
}

/** The connection dropped before the Volume answered an upload's CreateFile or Commit, so the file may have been uploaded or not. */
export class Unconfirmed extends Error {
  override readonly name = "Unconfirmed";

  constructor(
    readonly sent: Sent,
    options?: ErrorOptions,
  ) {
    super("the connection dropped before the Volume's answer", options);
  }
}

/** What an upload came to, if it didn't fail. */
export type UploadOutcome = { readonly kind: "done"; readonly entry: Entry } | Stopped;

/** An upload that stopped to ask the user. */
interface Stopped {
  readonly kind: "conflict";
  readonly conflict: Conflict;
  /** The file it asks about replacing, where it saw one. */
  readonly asked?: Asked;
}

/** How far an upload has got, in bytes of its file. */
export interface UploadProgress {
  /**
   * Cutting and hashing the file, sending the chunks the Volume lacks, or
   * waiting for the Volume to save it, which can't be called back once it's
   * asked to.
   */
  readonly phase: "reading" | "sending" | "saving";
  readonly done: number;
}

/** A file the user picked, cut into chunks once, however many times its upload is tried. */
export class Content {
  private pieces: readonly Piece[] | null = null;

  /** @param maxChunks - The most chunks it can have, which tests lower. */
  constructor(
    readonly file: Blob,
    private readonly maxChunks = MAX_CHUNKS,
  ) {}

  /**
   * Checks the file's size, without reading it.
   *
   * @throws {@link TooLarge} if it's too large however it's cut.
   */
  checkSize(): void {
    if (this.file.size > this.maxChunks * CHUNK_MAX) {
      throw new TooLarge();
    }
  }

  /**
   * The file's chunks. Rejects with `signal`'s reason once it aborts, and
   * with {@link TooLarge}, reading no further, once it has cut as many as a
   * file can have and there's more.
   */
  async cut(signal: AbortSignal, onRead: (done: number) => void): Promise<readonly Piece[]> {
    if (this.pieces === null) {
      const pieces: Piece[] = [];
      for await (const piece of chunk(this.file)) {
        signal.throwIfAborted();
        pieces.push(piece);
        const done = piece.offset + piece.length;
        if (pieces.length >= this.maxChunks && done < this.file.size) {
          throw new TooLarge();
        }
        onRead(done);
      }
      this.pieces = pieces;
    }
    return this.pieces;
  }
}

/** A file to upload, and where to. */
export interface UploadRequest {
  readonly session: VolumeSession;
  readonly store: ChunkStore;
  /** The path of the folder it goes in. */
  readonly folder: readonly string[];
  readonly name: string;
  readonly content: Content;
  readonly as: UploadAs;
  /** To replace a file: the one the user chose to replace. If it's no longer that, the upload asks again. */
  readonly asked: Asked | null;
}

/**
 * Uploads a file: it cuts it into chunks, as the Go client does, sends
 * those the **Volume** lacks, and makes them the file's content in one call.
 * Until that call nothing has changed, so an upload that stops or fails
 * leaves everything as it was, and one tried again sends only the chunks
 * that didn't get there.
 *
 * A file being replaced is opened first, and held against other writers
 * until its Commit. A new one is created with its content (ADR 0050), so it's
 * never there empty, however the upload ends.
 *
 * It rejects with `signal`'s reason if it aborts before that call, with
 * {@link Unconfirmed} if the connection drops during it, with
 * {@link TooLarge} if the file can't be uploaded at all, and otherwise with
 * what went wrong, for {@link uploadProblem}.
 */
export async function upload(request: UploadRequest, signal: AbortSignal, onProgress: (progress: UploadProgress) => void): Promise<UploadOutcome> {
  const { session, folder, name, as } = request;
  const path = [...folder, name];
  // Before the user is asked about a name that's taken.
  request.content.checkSize();
  switch (as) {
    case "new": {
      // Asked first, so that the user needn't wait for a large file to be
      // sent to be told its name is taken.
      const taken = await conflictAt(session, path);
      if (taken !== null) {
        return taken;
      }
      const pieces = await send(request, signal, onProgress);
      const entry = await created(request, path, pieces, signal, onProgress);
      if (entry !== null) {
        return { kind: "done", entry };
      }
      // Something took the name while the chunks were sent.
      return (await conflictAt(session, path)) ?? { kind: "conflict", conflict: "exists" };
    }
    case "replace": {
      let file: OpenFile;
      try {
        file = await session.openToReplace(path);
      } catch (err) {
        const code = err instanceof Refused ? err.code : null;
        if (code === Code.NOT_FOUND) {
          // It has gone since the user chose, so there's nothing to replace.
          return upload({ ...request, as: "new" }, signal, onProgress);
        }
        const conflict = code === null ? undefined : REPLACE_CONFLICTS[code];
        if (conflict === undefined) {
          throw err;
        }
        return { kind: "conflict", conflict };
      }
      try {
        const now = askedOf(file.entry);
        if (request.asked?.id !== now.id || request.asked.generation !== now.generation) {
          return { kind: "conflict", conflict: "changed", asked: now };
        }
        const pieces = await send(request, signal, onProgress);
        return { kind: "done", entry: await save(request, { path, pieces, replacing: now }, signal, onProgress, () => session.commit(file, pieces)) };
      } finally {
        await session.release(file);
      }
    }
    case "copy": {
      const pieces = await send(request, signal, onProgress);
      for (let n = 2; n < 2 + COPY_NAMES; n++) {
        const entry = await created(request, [...folder, copyName(name, n)], pieces, signal, onProgress);
        if (entry !== null) {
          return { kind: "done", entry };
        }
      }
      throw new TooManyCopies();
    }
    default: {
      const unhandled: never = as;
      throw new Error(`unhandled upload ${JSON.stringify(unhandled)}`);
    }
  }
}

/** What refusals to open a file to replace it ask the user. */
const REPLACE_CONFLICTS: Partial<Record<Code, Conflict>> = {
  [Code.SHARING_VIOLATION]: "locked",
  [Code.ACCESS_DENIED]: "read-only",
  [Code.IS_A_FOLDER]: "folder",
};

const askedOf = ({ id, generation }: Entry): Asked => ({ id, generation });

/** Asks about what has the name `path`, or returns `null` if nothing has. */
async function conflictAt(session: VolumeSession, path: readonly string[]): Promise<Stopped | null> {
  try {
    const { entry } = await session.lookup(path);
    if (entry?.deletePending === true) {
      throw new Refused(Code.DELETE_PENDING, "");
    }
    if (entry?.kind === Kind.FOLDER) {
      return { kind: "conflict", conflict: "folder" };
    }
    return { kind: "conflict", conflict: "exists", ...(entry === undefined ? {} : { asked: askedOf(entry) }) };
  } catch (err) {
    if (err instanceof Refused && err.code === Code.NOT_FOUND) {
      return null;
    }
    throw err;
  }
}

/** Creates the file `path` with `pieces` as its content, or returns `null` if the name is taken. */
async function created(
  request: UploadRequest,
  path: readonly string[],
  pieces: readonly Piece[],
  signal: AbortSignal,
  onProgress: (progress: UploadProgress) => void,
): Promise<Entry | null> {
  try {
    return await save(request, { path, pieces, replacing: null }, signal, onProgress, () => request.session.createFile(path, pieces));
  } catch (err) {
    if (err instanceof Refused && err.code === Code.EXISTS) {
      return null;
    }
    throw err;
  }
}

/** Cuts the file, and sends the chunks the Volume lacks. */
async function send(request: UploadRequest, signal: AbortSignal, onProgress: (progress: UploadProgress) => void): Promise<readonly Piece[]> {
  signal.throwIfAborted();
  const pieces = await request.content.cut(signal, (done) => {
    onProgress({ phase: "reading", done });
  });
  await sendMissing(request, pieces, signal, onProgress);
  return pieces;
}

/** Sends those of `pieces`' chunks that the Volume lacks, a few at a time. */
async function sendMissing(
  { session, store, content }: UploadRequest,
  pieces: readonly Piece[],
  signal: AbortSignal,
  onProgress: (progress: UploadProgress) => void,
): Promise<void> {
  signal.throwIfAborted();
  const distinct = new Map(pieces.map((p) => [hex(p.hash), p]));
  if (distinct.size === 0) {
    return;
  }
  const missing = (await session.missingChunks([...distinct.values()].map((p) => p.hash))).map((hash) => {
    const piece = distinct.get(hex(hash));
    if (piece === undefined) {
      throw new Error("the server listed a missing chunk it wasn't asked about");
    }
    return piece;
  });
  let done = content.file.size - missing.reduce((sum, p) => sum + p.length, 0);
  onProgress({ phase: "sending", done });
  // Stops the others once one fails.
  const failed = new AbortController();
  const either = AbortSignal.any([signal, failed.signal]);
  await inParallel(
    missing,
    either,
    async ({ hash, offset, length }) => {
      try {
        await store.put(hash, new Uint8Array(await content.file.slice(offset, offset + length).arrayBuffer()), either);
      } catch (err) {
        failed.abort(err);
        throw err;
      }
      done += length;
      onProgress({ phase: "sending", done });
    },
    CHUNKS_IN_FLIGHT,
  );
  signal.throwIfAborted();
}

/**
 * Has the Volume save the file through `call`, which makes `sent`'s pieces
 * its content, sending again any chunk that has gone from the Volume since it
 * was asked about.
 */
async function save(
  request: UploadRequest,
  sent: Sent,
  signal: AbortSignal,
  onProgress: (progress: UploadProgress) => void,
  call: () => Promise<Entry>,
): Promise<Entry> {
  for (let retries = 0; ; retries++) {
    signal.throwIfAborted();
    onProgress({ phase: "saving", done: request.content.file.size });
    try {
      return await call();
    } catch (err) {
      if (err instanceof Disconnected) {
        throw new Unconfirmed(sent, { cause: err });
      }
      if (!(err instanceof Refused) || err.code !== Code.MISSING_CHUNK || retries === SAVE_RETRIES) {
        throw err;
      }
    }
    await sendMissing(request, sent.pieces, signal, onProgress);
  }
}

/** What {@link settle} found. */
export type Settled =
  /** The upload's content is there. */
  | { readonly kind: "done"; readonly entry: Entry }
  /** The Volume never saved it. */
  | { readonly kind: "not-uploaded" }
  /** It can't be told, as something else is there. */
  | { readonly kind: "unknown" };

/**
 * Finds out, on the next **Session**, whether an upload whose connection
 * dropped before the Volume's answer was saved, by comparing what's at its
 * path with what it sent. It takes the same content for the upload's own,
 * whoever put it there.
 */
export async function settle(session: VolumeSession, { path, pieces, replacing }: Sent): Promise<Settled> {
  let entry: Entry | undefined;
  try {
    ({ entry } = await session.lookup(path));
  } catch (err) {
    if (err instanceof Refused && (err.code === Code.NOT_FOUND || err.code === Code.PATH_NOT_FOUND)) {
      return { kind: "not-uploaded" };
    }
    throw err;
  }
  if (entry?.kind !== Kind.FILE || (replacing !== null && entry.id !== replacing.id)) {
    return { kind: "unknown" };
  }
  if (entry.generation === replacing?.generation) {
    return { kind: "not-uploaded" };
  }
  // The size is known already, and rules out most other content.
  const size = pieces.reduce((sum, p) => sum + p.length, 0);
  if (entry.deletePending || entry.size !== BigInt(size)) {
    return { kind: "unknown" };
  }
  // Extents of a later Generation don't say what was at the path, as the file
  // can have been moved since the lookup.
  const { generation, extents } = await session.getExtents(entry.id);
  const same =
    generation === entry.generation &&
    extents.length === pieces.length &&
    pieces.every(({ hash, length }, i) => extents[i]?.length === length && hex(extents[i].sha256) === hex(hash));
  return same ? { kind: "done", entry } : { kind: "unknown" };
}

/** The `n`th name for `name`'s file beside it: `<name> (n).<ext>`, cut to fit. */
export function copyName(name: string, n: number): string {
  const tag = ` (${String(n)})`;
  const dot = name.lastIndexOf(".");
  let [stem, ext] = dot > 0 ? [name.slice(0, dot), name.slice(dot)] : [name, ""];
  if (tag.length + ext.length >= MAX_NAME) {
    // An extension this long is no extension worth keeping.
    [stem, ext] = [name, ""];
  }
  const room = MAX_NAME - tag.length - ext.length;
  if (stem.length > room) {
    // Never half of a character outside the BMP.
    stem = stem.slice(0, room).replace(/[\ud800-\udbff]$/, "");
  }
  return stem + tag + ext;
}

/** Says why the upload of `name` failed. Unless it's {@link Unconfirmed}, the file it would have replaced is as it was. */
export function uploadProblem(name: string, err: unknown): string {
  if (err instanceof Unconfirmed) {
    return `"${name}" may not have been uploaded, as the connection dropped before the Volume confirmed it. Check whether it's there before trying again.`;
  }
  const what = `"${name}" wasn't uploaded`;
  if (unanswered(err)) {
    return `${what}, as the connection dropped. Trying again sends only what's left.`;
  }
  if (err instanceof TooLarge) {
    return `${what}, as it's too large for a Volume.`;
  }
  if (err instanceof TooManyCopies) {
    return `${what}: too many copies of it are here already.`;
  }
  if (err instanceof DOMException && (err.name === "NotReadableError" || err.name === "NotFoundError")) {
    return `${what}, as your browser can't read it. It may have changed or moved since you chose it.`;
  }
  const known: Partial<Record<Code, string>> = {
    [Code.ACCESS_DENIED]: `${what}, ${NOT_ALLOWED}.`,
    [Code.NO_SPACE]: `${what}, as the Volume is full.`,
    [Code.PATH_NOT_FOUND]: `${what}, as its folder has been moved or deleted.`,
    [Code.DELETE_PENDING]: `${what}, as something of that name, or its folder, is being deleted.`,
    [Code.STALE_GENERATION]: `${what}, as someone else changed the file meanwhile.`,
  };
  return (err instanceof Refused ? known[err.code] : undefined) ?? because(what, err, "uploading a file", [name]);
}
