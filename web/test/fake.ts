import { create } from "@bufbuild/protobuf";
import {
  ChangeKind,
  ChangeSchema,
  Code,
  EntrySchema,
  GetExtentsResultSchema,
  Kind,
  type Change,
  type Entry,
  type GetExtentsResult,
  type LookupResult,
} from "../src/gen/flarefs/v1/flarefs_pb";
import type { Piece } from "../src/chunker";
import type { ChunkStore } from "../src/chunkstore";
import type { ConnectedSession } from "../src/connection";
import { hex } from "../src/hex";
import { Disconnected, Refused, Replaced, TimedOut, type OpenFile, type Resumable, type VolumeSession } from "../src/session";

/** An entry, with the fields a listing uses. */
export function entry(
  id: number,
  parent: number,
  name: string,
  kind: Kind = Kind.FILE,
  more: { readonly size?: bigint; readonly writtenNs?: bigint; readonly deletePending?: boolean; readonly attributes?: number } = {},
): Entry {
  return create(EntrySchema, { id: BigInt(id), parent: BigInt(parent), name, kind, ...more });
}

/** A change, as the server pushes it. */
export function change(kind: ChangeKind, id: number, parent: number, e?: Entry): Change {
  return create(ChangeSchema, { id: BigInt(id), parent: BigInt(parent), kind, entry: e });
}

const sizeOf = (pieces: readonly Piece[]): bigint => BigInt(pieces.reduce((sum, p) => sum + p.length, 0));

/** A fake chunk store: the chunks a **Volume** has, by their SHA-256 in hex. */
export class FakeStore implements ChunkStore {
  readonly chunks = new Map<string, Uint8Array>();
  /** The chunks sent, in order. */
  readonly sent: string[] = [];
  /** Called before each chunk is stored, to fail or delay it. */
  before: (signal: AbortSignal) => Promise<void> | void = () => undefined;

  async put(hash: Uint8Array, bytes: Uint8Array<ArrayBuffer>, signal: AbortSignal): Promise<void> {
    const digest = new Uint8Array(await crypto.subtle.digest("SHA-256", bytes));
    if (hex(digest) !== hex(hash)) {
      throw new Error("the server answered 400");
    }
    signal.throwIfAborted();
    await this.before(signal);
    // As fetch rejects once its signal aborts.
    signal.throwIfAborted();
    this.sent.push(hex(hash));
    this.chunks.set(hex(hash), bytes);
  }
}

/**
 * A fake **Session** over a tree of entries: Lookup resolves names, ReadDir
 * lists a folder, and {@link FakeSession.push} pushes changes as the server
 * would. Changes follow the server's rules for a classic rename and delete
 * (ADR 0007). A call can be held until the test releases it.
 */
export class FakeSession implements VolumeSession {
  /** Every entry, by ID. The root is 1. */
  readonly entries = new Map<bigint, Entry>([[1n, entry(1, 0, "", Kind.FOLDER)]]);
  readonly calls: string[] = [];
  /** The files another **Session** has open without sharing delete. */
  readonly locked = new Set<bigint>();
  /** The files another **Session** has open, sharing delete. */
  readonly shared = new Set<bigint>();
  /** Each file's content, once it's had any. */
  readonly contents = new Map<bigint, readonly Piece[]>();
  /** The **Handles** the Session holds, and their files. */
  readonly handles = new Map<bigint, bigint>();
  private nextId = 1000;
  private readonly listeners = new Set<(changes: readonly Change[]) => void>();
  private held: Promise<void> | null = null;
  private dropHeld: (err: Error) => void = () => undefined;
  ended = false;

  constructor(
    entries: readonly Entry[] = [],
    /** Where the chunks a Commit names must be. */
    readonly store = new FakeStore(),
  ) {
    for (const e of entries) {
      this.entries.set(e.id, e);
    }
  }

  /** Holds every call until the returned function is called. */
  hold(): () => void {
    let release = (): void => undefined;
    this.held = new Promise((resolve, reject) => {
      release = resolve;
      this.dropHeld = reject;
    });
    // Rejected with no call waiting for it, it isn't a failure.
    this.held.catch(() => undefined);
    return () => {
      this.held = null;
      release();
    };
  }

  /** Drops the connection: calls held, and those made from now on, fail. */
  drop(why: Error = new Disconnected("the Session's connection ended")): void {
    this.ended = true;
    if (this.held === null) {
      this.hold();
    }
    this.dropHeld(why);
  }

  /** Ends the Session as one whose calls aren't answered in time. */
  timeOut(): void {
    this.drop(new TimedOut("the Session's calls weren't answered in time"));
  }

  async lookup(path: readonly string[]): Promise<LookupResult> {
    this.calls.push(`lookup ${path.join("/")}`);
    await this.held;
    let at = this.entries.get(1n);
    const folders: bigint[] = [];
    for (const name of path) {
      if (at?.kind !== Kind.FOLDER) {
        throw new Refused(Code.PATH_NOT_FOUND, "");
      }
      folders.push(at.id);
      const parent: bigint = at.id;
      at = [...this.entries.values()].find((e) => e.parent === parent && e.name.toLowerCase() === name.toLowerCase());
    }
    if (at === undefined) {
      throw new Refused(Code.NOT_FOUND, "");
    }
    return { $typeName: "flarefs.v1.LookupResult", entry: at, folders };
  }

  async readDir(folder: bigint): Promise<Entry[]> {
    this.calls.push(`readDir ${folder.toString()}`);
    await this.held;
    return [...this.entries.values()].filter((e) => e.parent === folder && e.id !== 1n);
  }

  async createFolder(path: readonly string[]): Promise<Entry> {
    this.calls.push(`createFolder ${path.join("/")}`);
    await this.held;
    const parent = this.at(path.slice(0, -1));
    const name = path.at(-1) ?? "";
    this.checkName(name);
    this.checkFree(parent.id, name);
    const made = entry(this.nextId++, Number(parent.id), name, Kind.FOLDER);
    this.entries.set(made.id, made);
    this.push(change(ChangeKind.CREATED, Number(made.id), Number(made.parent), made));
    return made;
  }

  async rename(path: readonly string[], e: Entry, to: readonly string[]): Promise<Entry> {
    this.calls.push(`rename ${path.join("/")} ${to.join("/")}`);
    await this.held;
    const stored = this.openToDelete(path, e);
    const parent = this.at(to.slice(0, -1));
    const name = to.at(-1) ?? "";
    this.checkName(name);
    this.checkFree(parent.id, name, e.id);
    if (this.inside(e.id).some((id) => this.locked.has(id) || this.shared.has(id))) {
      throw new Refused(Code.ACCESS_DENIED, "");
    }
    const moved = create(EntrySchema, { ...stored, parent: parent.id, name });
    this.entries.set(e.id, moved);
    this.push(change(ChangeKind.RENAMED_TO, Number(e.id), Number(parent.id), moved));
    return moved;
  }

  async delete(path: readonly string[], e: Entry): Promise<void> {
    this.calls.push(`delete ${path.join("/")}`);
    await this.held;
    const stored = this.openToDelete(path, e);
    if ((stored.attributes & 0x1) !== 0) {
      throw new Refused(Code.CANNOT_DELETE, "");
    }
    if (this.inside(e.id).length > 0) {
      throw new Refused(Code.NOT_EMPTY, "");
    }
    const pending = create(EntrySchema, { ...stored, deletePending: true });
    if (this.shared.has(e.id)) {
      this.entries.set(e.id, pending);
    } else {
      this.entries.delete(e.id);
    }
    this.push(change(ChangeKind.INFO, Number(e.id), Number(e.parent), pending));
  }

  async createFile(path: readonly string[], pieces: readonly Piece[]): Promise<Entry> {
    this.calls.push(`createFile ${path.join("/")}`);
    await this.held;
    const parent = this.at(path.slice(0, -1));
    const name = path.at(-1) ?? "";
    this.checkName(name);
    this.checkFree(parent.id, name);
    this.checkChunks(pieces);
    const made = create(EntrySchema, { ...entry(this.nextId++, Number(parent.id), name, Kind.FILE, { size: sizeOf(pieces) }), generation: 1n });
    this.entries.set(made.id, made);
    this.contents.set(made.id, pieces);
    this.push(change(ChangeKind.CREATED, Number(made.id), Number(made.parent), made));
    return made;
  }

  async getExtents(id: bigint): Promise<GetExtentsResult> {
    this.calls.push(`getExtents ${id.toString()}`);
    await this.held;
    const stored = this.entries.get(id);
    if (stored === undefined) {
      throw new Refused(Code.NOT_FOUND, "");
    }
    const extents = (this.contents.get(id) ?? []).map(({ hash, length }) => ({ sha256: hash, length }));
    return create(GetExtentsResultSchema, { generation: stored.generation, size: stored.size, extents });
  }

  async openToReplace(path: readonly string[]): Promise<OpenFile> {
    this.calls.push(`openToReplace ${path.join("/")}`);
    await this.held;
    const found = this.child(this.at(path.slice(0, -1)).id, path.at(-1) ?? "");
    if (found === undefined) {
      throw new Refused(Code.NOT_FOUND, "");
    }
    if (found.kind === Kind.FOLDER) {
      throw new Refused(Code.IS_A_FOLDER, "");
    }
    if ((found.attributes & 0x1) !== 0) {
      throw new Refused(Code.ACCESS_DENIED, "");
    }
    if (this.locked.has(found.id)) {
      throw new Refused(Code.SHARING_VIOLATION, "");
    }
    return this.handleOn(found);
  }

  async missingChunks(hashes: readonly Uint8Array[]): Promise<readonly Uint8Array[]> {
    this.calls.push(`missingChunks ${String(hashes.length)}`);
    await this.held;
    return hashes.filter((h) => !this.store.chunks.has(hex(h)));
  }

  async commit(file: OpenFile, pieces: readonly Piece[]): Promise<Entry> {
    this.calls.push("commit");
    await this.held;
    const stored = this.entries.get(file.entry.id);
    if (stored === undefined || this.handles.get(file.handle) !== stored.id) {
      throw new Refused(Code.NO_HANDLE, "");
    }
    if (stored.generation !== file.entry.generation) {
      throw new Refused(Code.STALE_GENERATION, "");
    }
    this.checkChunks(pieces);
    const committed = create(EntrySchema, { ...stored, size: sizeOf(pieces), generation: stored.generation + 1n });
    this.entries.set(stored.id, committed);
    this.contents.set(stored.id, pieces);
    this.push(change(ChangeKind.CONTENT, Number(stored.id), Number(stored.parent), committed));
    return committed;
  }

  release(file: OpenFile): Promise<void> {
    this.calls.push("release");
    this.handles.delete(file.handle);
    return Promise.resolve();
  }

  private handleOn(e: Entry): OpenFile {
    const handle = BigInt(this.nextId++);
    this.handles.set(handle, e.id);
    return { entry: e, handle };
  }

  /** The names left in the tree, as paths, sorted, without any **Delete pending**. */
  get paths(): string[] {
    const path = (e: Entry): string => {
      const parent = this.entries.get(e.parent);
      return parent === undefined || parent.id === 1n ? e.name : `${path(parent)}/${e.name}`;
    };
    return [...this.entries.values()]
      .filter((e) => e.id !== 1n && !e.deletePending)
      .map(path)
      .sort();
  }

  private child(parent: bigint, name: string): Entry | undefined {
    return [...this.entries.values()].find((e) => e.parent === parent && e.name.toLowerCase() === name.toLowerCase());
  }

  /** The folder at `path`. */
  private at(path: readonly string[]): Entry {
    let id = 1n;
    for (const name of path) {
      const next = this.child(id, name);
      if (next?.kind !== Kind.FOLDER) {
        throw new Refused(Code.PATH_NOT_FOUND, "");
      }
      id = next.id;
    }
    const found = this.entries.get(id);
    if (found === undefined) {
      throw new Refused(Code.PATH_NOT_FOUND, "");
    }
    return found;
  }

  /** The IDs of everything inside `folder`, at any depth. */
  private inside(folder: bigint): bigint[] {
    return [...this.entries.values()].filter((e) => e.parent === folder && e.id !== folder).flatMap((e) => [e.id, ...this.inside(e.id)]);
  }

  /** Checks `e` can be opened to delete at `path`, and returns it as it's stored. */
  private openToDelete(path: readonly string[], e: Entry): Entry {
    const found = this.child(this.at(path.slice(0, -1)).id, path.at(-1) ?? "");
    if (found === undefined) {
      throw new Refused(Code.NOT_FOUND, "");
    }
    if (found.deletePending) {
      throw new Refused(Code.DELETE_PENDING, "");
    }
    if (this.locked.has(found.id)) {
      throw new Refused(Code.SHARING_VIOLATION, "");
    }
    if (found.id !== e.id) {
      throw new Replaced("another has taken its name");
    }
    return found;
  }

  private checkChunks(pieces: readonly Piece[]): void {
    if (pieces.some((p) => !this.store.chunks.has(hex(p.hash)))) {
      throw new Refused(Code.MISSING_CHUNK, "");
    }
  }

  private checkName(name: string): void {
    if (name.includes(":")) {
      throw new Refused(Code.INVALID_NAME, "a name can't contain :");
    }
  }

  private checkFree(parent: bigint, name: string, except?: bigint): void {
    const taken = this.child(parent, name);
    if (taken !== undefined && taken.id !== except) {
      throw new Refused(Code.EXISTS, "");
    }
  }

  subscribe(listener: (changes: readonly Change[]) => void): () => void {
    this.listeners.add(listener);
    return () => this.listeners.delete(listener);
  }

  /** How many listeners are subscribed. */
  get subscribers(): number {
    return this.listeners.size;
  }

  /** Pushes `changes` to every listener, as the server pushes another Session's changes. */
  push(...changes: Change[]): void {
    for (const listener of this.listeners) {
      listener(changes);
    }
  }
}

/** What the next **Session** needs to take over the one with ID `session`. */
export function resumable(session: string): Resumable {
  return { session, secret: new Uint8Array([1]), incarnation: new Uint8Array([2]) };
}

/**
 * A {@link FakeSession} with a connection that the test drops, and a sign-in
 * that the test ends. Its sign-in needs renewing only if the test says when.
 */
export class FakeConnectedSession extends FakeSession implements ConnectedSession {
  resumable: Resumable | null = null;
  /** Whether the app closed it, rather than its connection dropping. */
  closedByApp = false;
  /** When its sign-in is due to be renewed, or `null` for never. Renewing it clears it. */
  renewAt: number | null = null;
  renewals = 0;
  private readonly closeListeners = new Set<() => void>();
  private readonly signedOutListeners = new Set<() => void>();
  private readonly staleListeners = new Set<() => void>();

  renewalDueIn(): number | null {
    return this.renewAt === null ? null : this.renewAt - Date.now();
  }

  renew(): Promise<void> {
    this.renewals++;
    this.renewAt = null;
    return Promise.resolve();
  }

  onClose(listener: () => void): void {
    if (this.ended) {
      listener();
      return;
    }
    this.closeListeners.add(listener);
  }

  onSignedOut(listener: () => void): void {
    this.signedOutListeners.add(listener);
  }

  onCachesStale(listener: () => void): void {
    this.staleListeners.add(listener);
  }

  close(): void {
    this.closedByApp ||= !this.ended;
    this.drop();
  }

  override drop(why?: Error): void {
    if (this.ended) {
      return;
    }
    super.drop(why);
    for (const listener of this.closeListeners) {
      listener();
    }
  }

  /** Says that a renewal found the sign-in ended. */
  signOut(): void {
    for (const listener of this.signedOutListeners) {
      listener();
    }
  }

  /** Says that a renewal found changes were missed. */
  missChanges(): void {
    for (const listener of this.staleListeners) {
      listener();
    }
  }
}
