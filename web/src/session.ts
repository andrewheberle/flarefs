import { create, fromBinary, toBinary, type MessageInitShape } from "@bufbuild/protobuf";
import {
  ChangeKind,
  ChangeSchema,
  ClientMessageSchema,
  Code,
  Disposition,
  Kind,
  ServerMessageSchema,
  Want,
  type Change,
  type Entry,
  type GetExtentsResult,
  type LookupResult,
  type Reply,
} from "./gen/flarefs/v1/flarefs_pb";
import { ANSWER_LIMIT_MS, SignedOut, type RequestFailed } from "./api";
import type { Piece } from "./chunker";

/** The protocol version the app speaks. */
const PROTOCOL_VERSION = 1;

/**
 * How long before its sign-in expires a Session renews it (ADR 0041): the
 * native client's `RefreshMargin`.
 */
export const RENEW_MARGIN_MS = 5 * 60 * 1000;

/** What asking the Worker to renew a Session's sign-in came to (#417). */
export type Renewal =
  /** Renewed: the sign-in now expires at `expiresMs`, or never. With `cachesStale`, what the app shows may have missed changes. */
  | { readonly kind: "renewed"; readonly expiresMs: number | null; readonly cachesStale: boolean }
  /** The browser's sign-in has ended. */
  | { readonly kind: "signed-out" }
  /** The Session has gone, or the Volume refused to renew it and closed it. */
  | { readonly kind: "ended" }
  /** It couldn't be asked, or couldn't answer, for a reason that may pass: try again after `retryMs`. */
  | { readonly kind: "unavailable"; readonly failure: RequestFailed; readonly retryMs: number };

/** Asks the Worker to renew the sign-in of the Session with ID `session`. */
export type Renewer = (session: string) => Promise<Renewal>;

/** A file open for writing, through a **Handle** that keeps other writers out until it's released. */
export interface OpenFile {
  /** The file as it was when it was opened. */
  readonly entry: Entry;
  readonly handle: bigint;
}

/**
 * What the app needs from a **Session** (ADR 0025): the calls it makes, and
 * the changes pushed to it. Tests give the app a fake.
 */
export interface VolumeSession {
  /** Whether its connection has ended, after which every call fails with {@link Disconnected}. */
  readonly ended: boolean;
  /** Resolves a path from the root, one name per level. */
  lookup(path: readonly string[]): Promise<LookupResult>;
  /** Lists a folder. */
  readDir(folder: bigint): Promise<Entry[]>;
  /** Creates the folder `path`. Refused with CODE_EXISTS if the name is taken. */
  createFolder(path: readonly string[]): Promise<Entry>;
  /**
   * Moves `entry`, at `path`, to the path `to`, which can be a new name in
   * the same folder. Refused with CODE_EXISTS rather than replace anything.
   */
  rename(path: readonly string[], entry: Entry, to: readonly string[]): Promise<Entry>;
  /** Deletes `entry`, at `path`: a file, or a folder with nothing in it. */
  delete(path: readonly string[], entry: Entry): Promise<void>;
  /**
   * Creates the file `path` with `pieces`, whose chunks the Volume must have,
   * as its content, in one call (ADR 0050). Refused with CODE_EXISTS if the
   * name is taken, and with CODE_MISSING_CHUNK if the Volume lacks a chunk.
   */
  createFile(path: readonly string[], pieces: readonly Piece[]): Promise<Entry>;
  /**
   * Opens the file `path` to replace its content, sharing read, as Office
   * does. Refused with CODE_SHARING_VIOLATION if it's open elsewhere in a
   * way that rules that out.
   */
  openToReplace(path: readonly string[]): Promise<OpenFile>;
  /** The chunks that make up the content of the file with ID `id`, and the Generation they're of. */
  getExtents(id: bigint): Promise<GetExtentsResult>;
  /** Which of the chunks with these SHA-256s the Volume doesn't have. */
  missingChunks(hashes: readonly Uint8Array[]): Promise<readonly Uint8Array[]>;
  /**
   * Makes `pieces`, whose chunks the Volume must have, the file's content.
   * Refused with CODE_MISSING_CHUNK if it lacks one.
   */
  commit(file: OpenFile, pieces: readonly Piece[]): Promise<Entry>;
  /** Releases the file's Handle. Never throws: one that fails means the Session has ended, and its Handles go with it. */
  release(file: OpenFile): Promise<void>;
  /**
   * Calls `listener` with each batch of changes pushed to the Session, and
   * with those its own calls make, which the server doesn't push to it,
   * until the returned function is called.
   */
  subscribe(listener: (changes: readonly Change[]) => void): () => void;
}

/** A call the server refused. */
export class Refused extends Error {
  override readonly name = "Refused";

  constructor(
    readonly code: Code,
    detail: string,
  ) {
    super(detail === "" ? Code[code] : detail);
  }
}

/** The file or folder to change isn't the one its path leads to any more, so it was left alone. */
export class Replaced extends Error {
  override readonly name = "Replaced";
}

/** The Session's connection ended before a reply came. */
export class Disconnected extends Error {
  override readonly name = "Disconnected";
}

/**
 * A call wasn't sent, as the sign-in had expired and couldn't be renewed,
 * though the connection is up. Its cause is the {@link RequestFailed}.
 */
export class NotRenewed extends Disconnected {}

/** The Session was closed, as none of the calls waiting had been answered for {@link ANSWER_LIMIT_MS}. */
export class TimedOut extends Disconnected {}

/** On how many connections something may get no answer before the app stops asking for it by itself. */
const MAX_UNANSWERED = 2;

/**
 * Keeps something that's asked for again on each new **Session** from being
 * asked for without end: each time it gets no answer, that ends the Session.
 */
export class Patience {
  private readonly unanswered = new Set<VolumeSession>();

  /** Notes how asking through `session` failed, which counts only if it got no answer. */
  note(session: VolumeSession, err: unknown): void {
    if (err instanceof TimedOut) {
      this.unanswered.add(session);
    }
  }

  /** Whether it has gone unanswered often enough to stop asking. */
  get spent(): boolean {
    return this.unanswered.size >= MAX_UNANSWERED;
  }

  /** Starts afresh, as it has been answered, or the user has been told that it wasn't. */
  renew(): void {
    this.unanswered.clear();
  }
}

/** The parts of a browser WebSocket a {@link WebSocketSession} uses. */
export interface Socket {
  binaryType: BinaryType;
  send(data: Uint8Array<ArrayBuffer>): void;
  close(code?: number): void;
  addEventListener(type: "message", listener: (event: MessageEvent<unknown>) => void): void;
  addEventListener(type: "open" | "close" | "error", listener: () => void): void;
}

/** The close code that says the app is done with its Session, which ends it, and releases its Handles, at once (ADR 0040). */
const NORMAL_CLOSE = 1000;

/** What a new Session needs to take over one whose connection dropped (ADR 0040). */
export interface Resumable {
  readonly session: string;
  readonly secret: Uint8Array;
  readonly incarnation: Uint8Array;
}

/** `pieces` as a call gives a file's whole content. */
function contentOf(pieces: readonly Piece[]): { size: bigint; extents: { sha256: Uint8Array<ArrayBuffer>; length: number }[] } {
  return {
    size: BigInt(pieces.reduce((sum, p) => sum + p.length, 0)),
    extents: pieces.map((p) => ({ sha256: p.hash, length: p.length })),
  };
}

type Call = MessageInitShape<typeof ClientMessageSchema>["call"];

/** What a call the server didn't refuse was answered with. */
interface Answer {
  readonly result: Exclude<Reply["result"], { case: "error" }>;
  /** The folders whose names it changed, as they are after it. */
  readonly folders: readonly Entry[];
}

/**
 * A **Session** over the Volume's WebSocket. The browser isn't a **Device**:
 * its Hello carries only a name for display, and it keeps nothing beyond the
 * page's memory.
 */
export class WebSocketSession implements VolumeSession {
  /** The Volume's label, from the Hello. */
  label = "";
  /** The Session's ID, from the Hello. */
  id = "";

  /** When the Session's sign-in expires, in milliseconds since the epoch, or `null` if it doesn't. */
  private expiresMs: number | null = null;
  /** The renewal under way, which calls made meanwhile wait for. */
  private renewing: Promise<void> | null = null;
  private readonly staleListeners = new Set<() => void>();
  private readonly signedOutListeners = new Set<() => void>();

  private nextId = 1n;
  private readonly waiting = new Map<bigint, { resolve: (reply: Reply) => void; reject: (err: Error) => void }>();
  private readonly listeners = new Set<(changes: readonly Change[]) => void>();
  private readonly closeListeners = new Set<() => void>();
  private closed = false;
  /** Ends the Session unless a call is answered first. Set only while calls wait. */
  private limit: ReturnType<typeof setTimeout> | undefined;
  /** How many Handles the server may hold for this Session, among them those of Opens not yet answered. */
  private handles = 0;
  /** How many files it has asked the server to create, and not been answered about. */
  private creating = 0;
  /** The secret to resume the Session with, from the Hello. */
  private secret = new Uint8Array(0);
  /** The Volume's Incarnation, from the Hello. */
  private incarnation = new Uint8Array(0);

  private constructor(
    private readonly socket: Socket,
    private readonly renewer: Renewer | undefined,
  ) {
    socket.binaryType = "arraybuffer";
    socket.addEventListener("message", (event) => {
      this.receive(event.data);
    });
    socket.addEventListener("close", () => {
      this.end();
    });
    socket.addEventListener("error", () => {
      this.end();
    });
  }

  /**
   * Opens a Session over `socket`, once it's open, and says Hello as
   * `machine`. With `renewer`, the Session renews its sign-in through it
   * rather than end when it expires (ADR 0041): before a call, once the
   * sign-in expires within {@link RENEW_MARGIN_MS}, and once more after a
   * call is refused with CODE_SIGN_IN_EXPIRED.
   *
   * With `dropped`, it takes over that Session, listing none of its Handles,
   * so that the server releases them now rather than when the dropped
   * Session's grace ends (ADR 0040): an upload it interrupted would
   * otherwise find its own file Locked when tried again. The server also
   * drops the old connection, if it still thinks it open, so no call left on
   * it can take effect after the Hello (ADR 0050).
   *
   * @throws {@link Disconnected} if the socket closes first, or the Session
   * isn't open within {@link ANSWER_LIMIT_MS}, or {@link Refused} if the Hello is
   * refused, having closed the socket.
   */
  static async open(socket: Socket, machine: string, renewer?: Renewer, dropped?: Resumable | null): Promise<WebSocketSession> {
    const session = new WebSocketSession(socket, renewer);
    const limit = setTimeout(() => {
      session.giveUp();
    }, ANSWER_LIMIT_MS);
    try {
      await new Promise<void>((resolve, reject) => {
        socket.addEventListener("open", () => {
          resolve();
        });
        session.onClose(() => {
          reject(new Disconnected("the Session's connection couldn't be opened"));
        });
      });
      const { result } = await session.send({
        case: "hello",
        value: {
          protocolVersion: PROTOCOL_VERSION,
          machine,
          renewsSignIn: renewer !== undefined,
          ...(dropped == null ? {} : { resume: { ...dropped, handles: [] } }),
        },
      });
      if (result.case !== "hello") {
        throw new Error(`the server answered Hello with ${String(result.case)}`);
      }
      session.label = result.value.volumeLabel;
      session.id = result.value.session;
      session.secret = new Uint8Array(result.value.resumeSecret);
      session.incarnation = new Uint8Array(result.value.incarnation);
      session.expiresMs = result.value.expiresMs === undefined ? null : Number(result.value.expiresMs);
      return session;
    } catch (err) {
      // The server keeps the WebSocket open after refusing a Hello.
      session.close();
      throw err;
    } finally {
      clearTimeout(limit);
    }
  }

  get ended(): boolean {
    return this.closed;
  }

  async lookup(path: readonly string[]): Promise<LookupResult> {
    const { result } = await this.call({ case: "lookup", value: { path: [...path] } });
    if (result.case !== "lookup") {
      throw new Error(`the server answered Lookup with ${String(result.case)}`);
    }
    return result.value;
  }

  async readDir(folder: bigint): Promise<Entry[]> {
    const { result } = await this.call({ case: "readDir", value: { folder } });
    if (result.case !== "readDir") {
      throw new Error(`the server answered ReadDir with ${String(result.case)}`);
    }
    return result.value.entries;
  }

  async createFolder(path: readonly string[]): Promise<Entry> {
    const { result, folders } = await this.call({
      case: "open",
      // It asks for no access, so it registers no Handle to release.
      value: { path: [...path], disposition: Disposition.CREATE, want: Want.FOLDER, access: {} },
    });
    if (result.case !== "open" || result.value.entry === undefined) {
      throw new Error(`the server answered Open with ${String(result.case)}`);
    }
    this.made(ChangeKind.CREATED, result.value.entry);
    this.touched(folders);
    return result.value.entry;
  }

  rename(path: readonly string[], entry: Entry, to: readonly string[]): Promise<Entry> {
    return this.withDeleteHandle(path, entry, async (handle) => {
      const { result, folders } = await this.call({ case: "rename", value: { id: entry.id, handle, to: [...to], replace: false } });
      if (result.case !== "rename") {
        throw new Error(`the server answered Rename with ${String(result.case)}`);
      }
      this.made(ChangeKind.RENAMED_TO, result.value);
      this.touched(folders);
      return result.value;
    });
  }

  delete(path: readonly string[], entry: Entry): Promise<void> {
    return this.withDeleteHandle(path, entry, async (handle) => {
      const { result } = await this.call({ case: "setDelete", value: { id: entry.id, handle, deletePending: true } });
      if (result.case !== "setDelete") {
        throw new Error(`the server answered SetDelete with ${String(result.case)}`);
      }
      this.made(ChangeKind.INFO, result.value);
    });
  }

  /**
   * Runs `change` through a **Handle** with delete access on `entry`, as a
   * Windows client renames and deletes (ADR 0007), and releases it after.
   *
   * @throws {@link Replaced} if another file or folder has taken the path
   * since `entry` was listed there, as the open is by path.
   */
  private async withDeleteHandle<T>(path: readonly string[], entry: Entry, change: (handle: bigint) => Promise<T>): Promise<T> {
    const { file: opened } = await this.openHandle({
      path: [...path],
      disposition: Disposition.OPEN,
      want: entry.kind === Kind.FOLDER ? Want.FOLDER : Want.FILE,
      access: { delete: true },
      share: { read: true, write: true, delete: true },
    });
    try {
      if (opened.entry.id !== entry.id) {
        throw new Replaced("another file or folder has taken its name since it was listed");
      }
      return await change(opened.handle);
    } finally {
      await this.release(opened);
    }
  }

  async createFile(path: readonly string[], pieces: readonly Piece[]): Promise<Entry> {
    // Counted until it's answered: after a drop, only taking over the Session
    // stops a call that's still on its way from creating the file.
    this.creating++;
    let answer: Answer;
    try {
      answer = await this.call({ case: "createFile", value: { path: [...path], ...contentOf(pieces) } });
    } catch (err) {
      if (err instanceof Refused) {
        this.creating--;
      }
      throw err;
    }
    this.creating--;
    const { result, folders } = answer;
    if (result.case !== "createFile") {
      throw new Error(`the server answered CreateFile with ${String(result.case)}`);
    }
    this.made(ChangeKind.CREATED, result.value);
    this.touched(folders);
    return result.value;
  }

  async getExtents(id: bigint): Promise<GetExtentsResult> {
    const { result } = await this.call({ case: "getExtents", value: { id } });
    if (result.case !== "getExtents") {
      throw new Error(`the server answered GetExtents with ${String(result.case)}`);
    }
    return result.value;
  }

  async openToReplace(path: readonly string[]): Promise<OpenFile> {
    const { file } = await this.openHandle({
      path: [...path],
      disposition: Disposition.OPEN,
      want: Want.FILE,
      access: { write: true },
      share: { read: true },
    });
    return file;
  }

  async missingChunks(hashes: readonly Uint8Array[]): Promise<readonly Uint8Array[]> {
    const { result } = await this.call({ case: "missingChunks", value: { hashes: [...hashes] } });
    if (result.case !== "missingChunks") {
      throw new Error(`the server answered MissingChunks with ${String(result.case)}`);
    }
    return result.value.missing;
  }

  async commit({ entry, handle }: OpenFile, pieces: readonly Piece[]): Promise<Entry> {
    const { result } = await this.call({
      case: "commit",
      value: {
        id: entry.id,
        handle,
        baseGeneration: entry.generation,
        ...contentOf(pieces),
      },
    });
    if (result.case !== "commit") {
      throw new Error(`the server answered Commit with ${String(result.case)}`);
    }
    this.made(ChangeKind.CONTENT, result.value);
    return result.value;
  }

  async release({ handle }: OpenFile): Promise<void> {
    // Sent without renewing the sign-in first, as the server takes a Release
    // from an expired Session.
    try {
      const released = await this.send({ case: "release", value: { handle } });
      this.handles--;
      // The Release is what removes a file marked Delete pending, and so what
      // changes its folder's times.
      this.touched(released.folders);
    } catch {
      // The Session has ended.
    }
  }

  /** Makes an Open that registers a **Handle**, and returns it with the folders the Open changed. */
  private async openHandle(open: Extract<Call, { case: "open" }>["value"]): Promise<{ readonly file: OpenFile; readonly folders: readonly Entry[] }> {
    // Counted before the reply, as one that's lost can leave a Handle too.
    this.handles++;
    try {
      const { result, folders } = await this.call({ case: "open", value: open });
      if (result.case !== "open" || result.value.entry === undefined) {
        throw new Error(`the server answered Open with ${String(result.case)}`);
      }
      return { file: { entry: result.value.entry, handle: result.value.handle }, folders };
    } catch (err) {
      if (err instanceof Refused) {
        this.handles--;
      }
      throw err;
    }
  }

  /**
   * What the next Session needs to take over this one once its connection
   * has dropped, or `null` if it needn't, as this one held no Handles and has
   * been answered about every file it asked to create.
   */
  get resumable(): Resumable | null {
    return this.handles + this.creating > 0 && this.secret.length > 0 ? { session: this.id, secret: this.secret, incarnation: this.incarnation } : null;
  }

  /** Tells the listeners of a change this Session made to `entry`. */
  private made(kind: ChangeKind, entry: Entry): void {
    const change = create(ChangeSchema, { id: entry.id, parent: entry.parent, kind, entry });
    for (const listener of this.listeners) {
      listener([change]);
    }
  }

  /**
   * Tells the listeners of the folders a call of this Session's changed names
   * in, whose times have moved.
   */
  private touched(folders: readonly Entry[]): void {
    for (const folder of folders) {
      this.made(ChangeKind.INFO, folder);
    }
  }

  subscribe(listener: (changes: readonly Change[]) => void): () => void {
    this.listeners.add(listener);
    return () => this.listeners.delete(listener);
  }

  /** Calls `listener` once the Session's connection ends, or at once if it has. */
  onClose(listener: () => void): void {
    if (this.closed) {
      listener();
      return;
    }
    this.closeListeners.add(listener);
  }

  /** Ends the Session, which releases its Handles at once. */
  close(): void {
    this.socket.close(NORMAL_CLOSE);
    this.end();
  }

  /**
   * How long until the Session should renew its sign-in, in milliseconds,
   * negative if it's due, or `null` if it never needs to: its sign-in
   * doesn't expire, or it doesn't renew.
   */
  renewalDueIn(): number | null {
    if (this.renewer === undefined || this.expiresMs === null) {
      return null;
    }
    return this.expiresMs - RENEW_MARGIN_MS - Date.now();
  }

  /**
   * Renews the Session's sign-in, or joins the renewal under way.
   *
   * @throws {@link SignedOut} if the browser's sign-in has ended, having told
   * {@link onSignedOut}'s listeners, or {@link Disconnected} if it couldn't be
   * renewed, with the reason.
   */
  renew(): Promise<void> {
    const renewer = this.renewer;
    if (renewer === undefined) {
      return Promise.resolve();
    }
    if (this.renewing === null) {
      let dropped = (): void => undefined;
      this.renewing = new Promise<void>((resolve, reject) => {
        // The request can outlast the connection, and what waits for it
        // mustn't.
        dropped = () => {
          reject(new Disconnected("the Session's connection ended"));
        };
        this.onClose(dropped);
        renewer(this.id)
          .then((renewal) => {
            this.renewed(renewal);
          })
          .then(resolve, reject);
      }).finally(() => {
        this.closeListeners.delete(dropped);
        this.renewing = null;
      });
    }
    return this.renewing;
  }

  /** Calls `listener` when a renewal says what the app shows may have missed changes, so it reloads. */
  onCachesStale(listener: () => void): () => void {
    this.staleListeners.add(listener);
    return () => this.staleListeners.delete(listener);
  }

  /** Calls `listener` when a renewal finds the browser's sign-in has ended. */
  onSignedOut(listener: () => void): () => void {
    this.signedOutListeners.add(listener);
    return () => this.signedOutListeners.delete(listener);
  }

  private renewed(renewal: Renewal): void {
    // A renewal that settles after its Session has ended tells no one: the
    // app has moved on, perhaps to another Session.
    if (this.closed) {
      throw new Disconnected("the Session ended while its sign-in was being renewed");
    }
    switch (renewal.kind) {
      case "renewed":
        this.expiresMs = renewal.expiresMs;
        if (renewal.cachesStale) {
          for (const listener of this.staleListeners) {
            listener();
          }
        }
        return;
      case "signed-out":
        for (const listener of this.signedOutListeners) {
          listener();
        }
        throw new SignedOut("the sign-in has ended");
      case "ended":
        // The Volume closed it, or it isn't this sign-in's any more, such as
        // after another tab signed in as someone else. Either way it can't
        // be renewed, so it's closed here too, which starts the app's
        // reconnect.
        this.close();
        throw new Disconnected("the Session's sign-in couldn't be renewed");
      case "unavailable":
        throw new NotRenewed(`the Session's sign-in couldn't be renewed: ${renewal.failure.message}`, { cause: renewal.failure });
      default: {
        const unhandled: never = renewal;
        throw new Error(`unhandled renewal ${JSON.stringify(unhandled)}`);
      }
    }
  }

  /**
   * Sends `call`, renewing the sign-in first if it's due, and once more if
   * the server refuses the call as expired. A call refused so wasn't applied,
   * so sending it again is safe, even one that changes something.
   */
  private async call(call: Call): Promise<Answer> {
    if (this.renewer === undefined) {
      return this.send(call);
    }
    await this.renewIfDue();
    try {
      return await this.send(call);
    } catch (err) {
      if (!(err instanceof Refused) || err.code !== Code.SIGN_IN_EXPIRED) {
        throw err;
      }
    }
    await this.renew();
    return this.send(call);
  }

  /**
   * Renews the sign-in if it's due. A renewal that fails for a reason that
   * may pass doesn't stop a call while the sign-in hasn't yet expired.
   */
  private async renewIfDue(): Promise<void> {
    const due = this.renewalDueIn();
    if (due === null || due > 0) {
      return;
    }
    try {
      await this.renew();
    } catch (err) {
      if (err instanceof SignedOut || this.expiresMs === null || Date.now() >= this.expiresMs) {
        throw err;
      }
    }
  }

  private send(call: Call): Promise<Answer> {
    if (this.closed) {
      return Promise.reject(new Disconnected("the Session has ended"));
    }
    const id = this.nextId++;
    const reply = new Promise<Reply>((resolve, reject) => {
      this.waiting.set(id, { resolve, reject });
    });
    if (this.waiting.size === 1) {
      this.restartLimit();
    }
    this.socket.send(toBinary(ClientMessageSchema, create(ClientMessageSchema, { id, call })));
    return reply.then((r) => {
      if (r.result.case === "error") {
        throw new Refused(r.result.value.code, r.result.value.detail);
      }
      return { result: r.result, folders: r.folders };
    });
  }

  private receive(data: unknown): void {
    if (!(data instanceof ArrayBuffer)) {
      return;
    }
    const message = fromBinary(ServerMessageSchema, new Uint8Array(data));
    switch (message.kind.case) {
      case "reply": {
        const { id } = message.kind.value;
        const call = this.waiting.get(id);
        if (call !== undefined) {
          this.waiting.delete(id);
          this.restartLimit();
          call.resolve(message.kind.value);
        }
        break;
      }
      case "changes":
        for (const listener of this.listeners) {
          listener(message.kind.value.changes);
        }
        break;
      case "lostChunks":
        // The browser keeps no chunk cache to heal them from (ADR 0030).
        break;
      case "usage":
        // The browser doesn't show the Volume's free space (ADR 0037).
        break;
      case undefined:
        break;
      default: {
        const unhandled: never = message.kind;
        throw new Error(`unhandled message ${JSON.stringify(unhandled)}`);
      }
    }
  }

  /** Gives the calls waiting, if any, {@link ANSWER_LIMIT_MS} from now for one of them to be answered. */
  private restartLimit(): void {
    clearTimeout(this.limit);
    this.limit =
      this.waiting.size === 0
        ? undefined
        : setTimeout(() => {
            this.giveUp();
          }, ANSWER_LIMIT_MS);
  }

  /**
   * Ends the Session as no answer has come, which starts the app's reconnect.
   * A network that has gone quiet doesn't close the connection by itself.
   */
  private giveUp(): void {
    this.end(new TimedOut("the Session's calls weren't answered in time"));
    this.socket.close(NORMAL_CLOSE);
  }

  /** Fails the calls waiting with `why`, and tells the listeners. */
  private end(why = new Disconnected("the Session's connection ended")): void {
    if (this.closed) {
      return;
    }
    this.closed = true;
    clearTimeout(this.limit);
    for (const { reject } of this.waiting.values()) {
      reject(why);
    }
    this.waiting.clear();
    for (const listener of this.closeListeners) {
      listener();
    }
    this.closeListeners.clear();
    this.staleListeners.clear();
    this.signedOutListeners.clear();
  }
}

/**
 * A name for the browser's Hello, shown to other users as the **Session**'s
 * machine: the browser and the system it runs on, as far as the user agent
 * says.
 */
export function machineName(userAgent: string): string {
  const browser =
    [
      ["Edg/", "Edge"],
      ["Firefox/", "Firefox"],
      ["Chrome/", "Chrome"],
      ["Safari/", "Safari"],
    ].find(([token]) => token !== undefined && userAgent.includes(token))?.[1] ?? "A browser";
  const system =
    [
      ["Android", "Android"],
      ["iPhone", "iOS"],
      ["iPad", "iPadOS"],
      ["Windows", "Windows"],
      ["Mac OS X", "macOS"],
      ["Linux", "Linux"],
      ["CrOS", "ChromeOS"],
    ].find(([token]) => token !== undefined && userAgent.includes(token))?.[1];
  return system === undefined ? `${browser} (web)` : `${browser} on ${system} (web)`;
}
