import { create, fromBinary, toBinary, type MessageInitShape } from "@bufbuild/protobuf";
import type { Page } from "@playwright/test";
import { E2E_ADMIN_TOKEN, WRITER_ACCOUNT } from "../playwright.config";
import {
  ClientMessageSchema,
  Disposition,
  ServerMessageSchema,
  Want,
  type Entry,
  type Reply,
} from "../src/gen/flarefs/v1/flarefs_pb";

type Call = MessageInitShape<typeof ClientMessageSchema>["call"];

/** The keys issued in this run, by the native hostname that issued them. */
const issued = new Map<string, Promise<string>>();

/**
 * A key of the writer's service account on the server at `nativeOrigin`,
 * issued with the operator's token once a run: any account an earlier
 * attempt issued goes first.
 */
export function writerKey(nativeOrigin: string): Promise<string> {
  const known = issued.get(nativeOrigin);
  if (known !== undefined) {
    return known;
  }
  const pending = (async (): Promise<string> => {
    const accounts = `${nativeOrigin}/v1/admin/service-accounts`;
    const headers = { Authorization: `Bearer ${E2E_ADMIN_TOKEN}` };
    await fetch(`${accounts}/${WRITER_ACCOUNT}`, { method: "DELETE", headers });
    const response = await fetch(accounts, { method: "POST", headers, body: JSON.stringify({ name: WRITER_ACCOUNT, scopes: ["client"], days: 1 }) });
    if (response.status !== 201) {
      throw new Error(`issuing the writer's service account: HTTP ${String(response.status)} ${await response.text()}`);
    }
    const body: unknown = await response.json();
    const key: unknown = typeof body === "object" && body !== null ? Reflect.get(Reflect.get(body, "key") ?? {}, "key") : undefined;
    if (typeof key !== "string") {
      throw new Error("issuing the writer's service account: no key in the answer");
    }
    return key;
  })();
  issued.set(nativeOrigin, pending);
  return pending;
}

/** What the writer keeps in its page between calls. */
interface WriterState {
  readonly ws: WebSocket;
  readonly inbox: number[][];
  readonly waiting: ((bytes: number[]) => void)[];
}

/**
 * Another **Session** on the Volume, to make changes the app under test
 * should see pushed. It's a WebSocket opened from a second page on the web
 * hostname, so it carries Access's cookie and the app's Origin as a browser
 * would; the messages are encoded here and sent from the page. Content goes
 * up through the native hostname's chunk route with a service account's
 * key, from {@link writerKey}, as a mounted client's does.
 */
export class Writer {
  private nextId = 1n;

  private constructor(
    private readonly page: Page,
    private readonly nativeOrigin: string,
    private readonly token: string,
  ) {}

  /** Opens a Session to Volume `volume` from `page`, which must be on the web hostname, and says Hello. */
  static async open(page: Page, volume: string, nativeOrigin: string, token: string): Promise<Writer> {
    await page.evaluate(async (volume) => {
      const ws = new WebSocket(`ws://${location.host}/v1/volumes/${volume}/session`);
      ws.binaryType = "arraybuffer";
      const state: WriterState = { ws, inbox: [], waiting: [] };
      ws.addEventListener("message", (event: MessageEvent<ArrayBuffer>) => {
        const bytes = Array.from(new Uint8Array(event.data));
        const waiter = state.waiting.shift();
        if (waiter === undefined) {
          state.inbox.push(bytes);
        } else {
          waiter(bytes);
        }
      });
      await new Promise((resolve, reject) => {
        ws.addEventListener("open", resolve);
        ws.addEventListener("error", reject);
      });
      Reflect.set(window, "flarefsWriter", state);
    }, volume);
    const writer = new Writer(page, nativeOrigin, token);
    await writer.call({ case: "hello", value: { protocolVersion: 1, machine: "Playwright writer" } });
    return writer;
  }

  /** Makes a call and returns its result, failing on a refusal. */
  async call(call: Call): Promise<Exclude<Reply["result"], { case: "error" | undefined }>> {
    const id = this.nextId++;
    const bytes = Array.from(toBinary(ClientMessageSchema, create(ClientMessageSchema, { id, call })));
    const answer = await this.page.evaluate(async (bytes) => {
      const state: unknown = Reflect.get(window, "flarefsWriter");
      // Set by open() in this page, with this shape.
      const { ws, inbox, waiting } = state as WriterState;
      const reply = new Promise<number[]>((resolve) => {
        const early = inbox.shift();
        if (early === undefined) {
          waiting.push(resolve);
        } else {
          resolve(early);
        }
      });
      ws.send(new Uint8Array(bytes));
      return reply;
    }, bytes);
    // Pushes can come before the reply: the changes the app under test makes,
    // and the Volume's Used space, which every Session is told of, after a
    // reply of the writer's own too (ADR 0037).
    let message = fromBinary(ServerMessageSchema, new Uint8Array(answer));
    while (message.kind.case === "usage" || message.kind.case === "changes") {
      message = fromBinary(ServerMessageSchema, new Uint8Array(await this.next()));
    }
    if (message.kind.case !== "reply" || message.kind.value.id !== id) {
      throw new Error(`expected the reply to call ${String(id)}, got ${JSON.stringify(message.kind)}`);
    }
    const { result } = message.kind.value;
    if (result.case === "error" || result.case === undefined) {
      throw new Error(`call ${String(call?.case)} refused: ${JSON.stringify(result.value)}`);
    }
    return result;
  }

  /** Waits for the next message the writer's Session is sent. */
  private next(): Promise<number[]> {
    return this.page.evaluate(() => {
      const state: unknown = Reflect.get(window, "flarefsWriter");
      // Set by open() in this page, with this shape.
      const { inbox, waiting } = state as WriterState;
      return new Promise<number[]>((resolve) => {
        const early = inbox.shift();
        if (early === undefined) {
          waiting.push(resolve);
        } else {
          resolve(early);
        }
      });
    });
  }

  /** Creates the folder `path`. */
  async mkdir(path: readonly string[]): Promise<Entry> {
    const result = await this.call({
      case: "open",
      value: { path: [...path], disposition: Disposition.CREATE, want: Want.FOLDER, access: {} },
    });
    if (result.case !== "open" || result.value.entry === undefined) {
      throw new Error("Open answered with something else");
    }
    return result.value.entry;
  }

  /** Creates the file `path` holding `data`, text or bytes, in one chunk. */
  async writeFile(path: readonly string[], data: string | Uint8Array<ArrayBuffer>): Promise<Entry> {
    const content = typeof data === "string" ? new TextEncoder().encode(data) : data;
    const hash = new Uint8Array(await crypto.subtle.digest("SHA-256", content));
    const hex = Array.from(hash, (b) => b.toString(16).padStart(2, "0")).join("");
    const uploaded = await fetch(`${this.nativeOrigin}/v1/volumes/dev/chunks/${hex}`, {
      method: "PUT",
      body: content,
      headers: { Authorization: `Bearer ${this.token}` },
    });
    if (!uploaded.ok) {
      throw new Error(`uploading a chunk: HTTP ${String(uploaded.status)}`);
    }
    const opened = await this.call({
      case: "open",
      value: {
        path: [...path],
        disposition: Disposition.CREATE,
        want: Want.FILE,
        access: { read: true, write: true },
        share: { read: true, write: true, delete: true },
      },
    });
    if (opened.case !== "open" || opened.value.entry === undefined) {
      throw new Error("Open answered with something else");
    }
    const committed = await this.call({
      case: "commit",
      value: {
        id: opened.value.entry.id,
        handle: opened.value.handle,
        baseGeneration: opened.value.entry.generation,
        size: BigInt(content.byteLength),
        extents: [{ sha256: hash, length: content.byteLength }],
      },
    });
    await this.call({ case: "release", value: { handle: opened.value.handle } });
    if (committed.case !== "commit") {
      throw new Error("Commit answered with something else");
    }
    return committed.value;
  }

  /**
   * Opens the file `path` to read, as an application that lets others only
   * read it does, or with `shareDelete`, delete it too.
   *
   * @returns The Handle, for {@link release}.
   */
  async hold(path: readonly string[], shareDelete = false): Promise<bigint> {
    const opened = await this.call({
      case: "open",
      value: {
        path: [...path],
        disposition: Disposition.OPEN,
        want: Want.FILE,
        access: { read: true },
        share: { read: true, delete: shareDelete },
      },
    });
    if (opened.case !== "open") {
      throw new Error("Open answered with something else");
    }
    return opened.value.handle;
  }

  /**
   * Opens the file `path` for writing, as Office does a document it's
   * editing: others can only read it.
   *
   * @returns The Handle, for {@link release}.
   */
  async edit(path: readonly string[]): Promise<bigint> {
    const opened = await this.call({
      case: "open",
      value: {
        path: [...path],
        disposition: Disposition.OPEN,
        want: Want.FILE,
        access: { read: true, write: true },
        share: { read: true },
      },
    });
    if (opened.case !== "open") {
      throw new Error("Open answered with something else");
    }
    return opened.value.handle;
  }

  /** The entries of the folder `path`. */
  async list(path: readonly string[]): Promise<Entry[]> {
    const found = await this.call({ case: "lookup", value: { path: [...path] } });
    if (found.case !== "lookup" || found.value.entry === undefined) {
      throw new Error("Lookup answered with something else");
    }
    const listed = await this.call({ case: "readDir", value: { folder: found.value.entry.id } });
    if (listed.case !== "readDir") {
      throw new Error("ReadDir answered with something else");
    }
    return listed.value.entries;
  }

  /** Releases a Handle. */
  async release(handle: bigint): Promise<void> {
    await this.call({ case: "release", value: { handle } });
  }

  /** Sets the Windows attributes of the file or folder `id`. */
  async setAttributes(id: bigint, attributes: number): Promise<void> {
    await this.call({ case: "setInfo", value: { id, attributes } });
  }

  /** Renames `name` in folder `folder` to `to`, as a POSIX rename. */
  async rename(folder: bigint, name: string, to: string): Promise<void> {
    await this.call({ case: "posixRename", value: { folder, name, toFolder: folder, toName: to } });
  }

  /** Moves `name` from folder `folder` to folder `to`, keeping its name, as a POSIX rename. */
  async move(folder: bigint, name: string, to: bigint): Promise<void> {
    await this.call({ case: "posixRename", value: { folder, name, toFolder: to, toName: name } });
  }

  /** Removes the file `name` from folder `folder`, as a POSIX delete. */
  async unlink(folder: bigint, name: string): Promise<void> {
    await this.call({ case: "unlink", value: { folder, name } });
  }

  /** Removes the empty folder `name` from folder `folder`, as a POSIX delete. */
  async rmdir(folder: bigint, name: string): Promise<void> {
    await this.call({ case: "unlink", value: { folder, name, isFolder: true } });
  }
}
