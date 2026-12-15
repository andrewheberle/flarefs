import { create, fromBinary, toBinary, type MessageInitShape } from "@bufbuild/protobuf";
import {
  ClientMessageSchema,
  Code,
  ServerMessageSchema,
  type Change,
  type Entry,
  type LookupResult,
  type Reply,
} from "./gen/flarefs/v1/flarefs_pb";

/** The protocol version the app speaks. */
const PROTOCOL_VERSION = 1;

/**
 * What the app needs from a **Session** (ADR 0025): the calls it makes, and
 * the changes pushed to it. Tests give the app a fake.
 */
export interface VolumeSession {
  /** Resolves a path from the root, one name per level. */
  lookup(path: readonly string[]): Promise<LookupResult>;
  /** Lists a folder. */
  readDir(folder: bigint): Promise<Entry[]>;
  /** Calls `listener` with each batch of changes pushed to the Session, until the returned function is called. */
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

/** The Session's connection ended before a reply came. */
export class Disconnected extends Error {
  override readonly name = "Disconnected";
}

/** The parts of a browser WebSocket a {@link WebSocketSession} uses. */
export interface Socket {
  binaryType: BinaryType;
  send(data: Uint8Array<ArrayBuffer>): void;
  close(): void;
  addEventListener(type: "message", listener: (event: MessageEvent<unknown>) => void): void;
  addEventListener(type: "open" | "close" | "error", listener: () => void): void;
}

type Call = MessageInitShape<typeof ClientMessageSchema>["call"];

/**
 * A **Session** over the Volume's WebSocket. The browser isn't a **Device**:
 * its Hello carries only a name for display, and it keeps nothing beyond the
 * page's memory.
 */
export class WebSocketSession implements VolumeSession {
  /** The Volume's label, from the Hello. */
  label = "";

  private nextId = 1n;
  private readonly waiting = new Map<bigint, { resolve: (reply: Reply) => void; reject: (err: Error) => void }>();
  private readonly listeners = new Set<(changes: readonly Change[]) => void>();
  private readonly closeListeners = new Set<() => void>();
  private closed = false;

  private constructor(private readonly socket: Socket) {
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
   * `machine`.
   *
   * @throws {@link Disconnected} if the socket closes first, or
   * {@link Refused} if the Hello is refused, having closed the socket.
   */
  static async open(socket: Socket, machine: string): Promise<WebSocketSession> {
    const session = new WebSocketSession(socket);
    await new Promise<void>((resolve, reject) => {
      socket.addEventListener("open", () => {
        resolve();
      });
      session.onClose(() => {
        reject(new Disconnected("the Session's connection couldn't be opened"));
      });
    });
    try {
      const result = await session.call({ case: "hello", value: { protocolVersion: PROTOCOL_VERSION, machine } });
      if (result.case !== "hello") {
        throw new Error(`the server answered Hello with ${String(result.case)}`);
      }
      session.label = result.value.volumeLabel;
      return session;
    } catch (err) {
      // The server keeps the WebSocket open after refusing a Hello.
      session.close();
      throw err;
    }
  }

  async lookup(path: readonly string[]): Promise<LookupResult> {
    const result = await this.call({ case: "lookup", value: { path: [...path] } });
    if (result.case !== "lookup") {
      throw new Error(`the server answered Lookup with ${String(result.case)}`);
    }
    return result.value;
  }

  async readDir(folder: bigint): Promise<Entry[]> {
    const result = await this.call({ case: "readDir", value: { folder } });
    if (result.case !== "readDir") {
      throw new Error(`the server answered ReadDir with ${String(result.case)}`);
    }
    return result.value.entries;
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

  /** Ends the Session. */
  close(): void {
    this.socket.close();
    this.end();
  }

  private call(call: Call): Promise<Exclude<Reply["result"], { case: "error" }>> {
    if (this.closed) {
      return Promise.reject(new Disconnected("the Session has ended"));
    }
    const id = this.nextId++;
    const reply = new Promise<Reply>((resolve, reject) => {
      this.waiting.set(id, { resolve, reject });
    });
    this.socket.send(toBinary(ClientMessageSchema, create(ClientMessageSchema, { id, call })));
    return reply.then((r) => {
      if (r.result.case === "error") {
        throw new Refused(r.result.value.code, r.result.value.detail);
      }
      return r.result;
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
        this.waiting.get(id)?.resolve(message.kind.value);
        this.waiting.delete(id);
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

  private end(): void {
    if (this.closed) {
      return;
    }
    this.closed = true;
    for (const { reject } of this.waiting.values()) {
      reject(new Disconnected("the Session's connection ended"));
    }
    this.waiting.clear();
    for (const listener of this.closeListeners) {
      listener();
    }
    this.closeListeners.clear();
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
