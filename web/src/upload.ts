import { SignedOut } from "./api";
import { chunk, type Piece } from "./chunker";
import type { ChunkStore } from "./chunkstore";
import { Code, Kind, type Entry } from "./gen/flarefs/v1/flarefs_pb";
import { hex } from "./hex";
import { inParallel, reason } from "./operations";
import { Disconnected, Refused, type OpenFile, type VolumeSession } from "./session";

/** How many of a file's chunks are uploaded at once. Each is at most 1 MiB, held in memory meanwhile. */
const CHUNKS_IN_FLIGHT = 4;

/** How many times a Commit is tried again after the chunks it lacked are sent. */
const COMMIT_RETRIES = 2;

/** How many names to try for a copy, before giving up. */
const COPY_NAMES = 100;

/** The longest name, in UTF-16 code units (ADR 0011). */
const MAX_NAME = 255;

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

/** The connection dropped before the Volume answered an upload's Commit, so the file may have been uploaded or not. */
export class Unconfirmed extends Error {
  override readonly name = "Unconfirmed";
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
   * waiting for its Commit, which can't be called back once it's sent.
   */
  readonly phase: "reading" | "sending" | "saving";
  readonly done: number;
}

/** A file the user picked, cut into chunks once, however many times its upload is tried. */
export class Content {
  private pieces: readonly Piece[] | null = null;

  constructor(readonly file: Blob) {}

  /** The file's chunks. Rejects with `signal`'s reason once it aborts. */
  async cut(signal: AbortSignal, onRead: (done: number) => void): Promise<readonly Piece[]> {
    if (this.pieces === null) {
      const pieces: Piece[] = [];
      for await (const piece of chunk(this.file)) {
        signal.throwIfAborted();
        pieces.push(piece);
        onRead(piece.offset + piece.length);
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
 * Uploads a file as the Go client saves one: it cuts it into chunks, sends
 * those the **Volume** lacks, and makes them the file's content in one
 * Commit. Until that Commit the file stays as it was, so an upload that
 * stops or fails changes nothing, and one tried again sends only the chunks
 * that didn't get there.
 *
 * A file being replaced is opened first, and held against other writers
 * throughout. A new one is created only once its chunks are there, so that
 * an interrupted upload leaves no empty file behind, unless its connection
 * drops between the Create and the Commit (#623).
 *
 * It rejects with `signal`'s reason if it aborts before the Commit, with
 * {@link Unconfirmed} if the connection drops during it, and otherwise with
 * what went wrong, for {@link uploadProblem}.
 */
export async function upload(request: UploadRequest, signal: AbortSignal, onProgress: (progress: UploadProgress) => void): Promise<UploadOutcome> {
  const { session, folder, name, as } = request;
  const path = [...folder, name];
  switch (as) {
    case "new": {
      // Asked first, so that the user needn't wait for a large file to be
      // sent to be told its name is taken.
      const taken = await conflictAt(session, path);
      if (taken !== null) {
        return taken;
      }
      const pieces = await send(request, signal, onProgress);
      const file = await created(session, path);
      if (file !== null) {
        return { kind: "done", entry: await fill(request, file, pieces, signal, onProgress, () => session.discard(file)) };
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
      const now = askedOf(file.entry);
      if (request.asked?.id !== now.id || request.asked.generation !== now.generation) {
        await session.release(file);
        return { kind: "conflict", conflict: "changed", asked: now };
      }
      let pieces: readonly Piece[];
      try {
        pieces = await send(request, signal, onProgress);
      } catch (err) {
        await session.release(file);
        throw err;
      }
      return { kind: "done", entry: await fill(request, file, pieces, signal, onProgress, () => session.release(file)) };
    }
    case "copy": {
      const pieces = await send(request, signal, onProgress);
      for (let n = 2; n < 2 + COPY_NAMES; n++) {
        signal.throwIfAborted();
        const file = await created(session, [...folder, copyName(name, n)]);
        if (file !== null) {
          return { kind: "done", entry: await fill(request, file, pieces, signal, onProgress, () => session.discard(file)) };
        }
      }
      throw new Error("too many copies of it are here already");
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

/** Creates the file `path`, or returns `null` if the name is taken. */
async function created(session: VolumeSession, path: readonly string[]): Promise<OpenFile | null> {
  try {
    return await session.createFile(path);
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
 * Makes `pieces` the content of `file`, and releases it. If it can't, it
 * calls `undo`, which releases the file too.
 */
async function fill(
  request: UploadRequest,
  file: OpenFile,
  pieces: readonly Piece[],
  signal: AbortSignal,
  onProgress: (progress: UploadProgress) => void,
  undo: () => Promise<void>,
): Promise<Entry> {
  let entry: Entry;
  try {
    entry = await commit(request, file, pieces, signal, onProgress);
  } catch (err) {
    await undo();
    throw err;
  }
  await request.session.release(file);
  return entry;
}

/** Commits `pieces`, sending again any chunk that has gone from the Volume since it was asked about. */
async function commit(
  request: UploadRequest,
  file: OpenFile,
  pieces: readonly Piece[],
  signal: AbortSignal,
  onProgress: (progress: UploadProgress) => void,
): Promise<Entry> {
  for (let retries = 0; ; retries++) {
    signal.throwIfAborted();
    onProgress({ phase: "saving", done: request.content.file.size });
    try {
      return await request.session.commit(file, pieces);
    } catch (err) {
      if (err instanceof Disconnected) {
        throw new Unconfirmed("the connection dropped before the Commit's reply", { cause: err });
      }
      if (!(err instanceof Refused) || err.code !== Code.MISSING_CHUNK || retries === COMMIT_RETRIES) {
        throw err;
      }
    }
    await sendMissing(request, pieces, signal, onProgress);
  }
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
  if (err instanceof Disconnected) {
    return `${what}, as the connection dropped. Trying again sends only what's left.`;
  }
  if (err instanceof SignedOut) {
    return `${what}, as your sign-in has ended.`;
  }
  if (err instanceof DOMException && (err.name === "NotReadableError" || err.name === "NotFoundError")) {
    return `${what}, as your browser can't read it. It may have changed or moved since you chose it.`;
  }
  const known: Partial<Record<Code, string>> = {
    [Code.NO_SPACE]: `${what}, as the Volume is full.`,
    [Code.PATH_NOT_FOUND]: `${what}, as its folder has been moved or deleted.`,
    [Code.DELETE_PENDING]: `${what}, as something of that name, or its folder, is being deleted.`,
    [Code.STALE_GENERATION]: `${what}, as someone else changed the file meanwhile.`,
  };
  return (err instanceof Refused ? known[err.code] : undefined) ?? `${what}: ${reason(err)}.`;
}
