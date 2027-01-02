import { create, fromBinary, toBinary } from "@bufbuild/protobuf";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { RequestFailed, SignedOut, renewSession } from "../src/api";
import {
  ChangeKind,
  ChangesSchema,
  ClientMessageSchema,
  EntrySchema,
  GetExtentsResultSchema,
  LostChunksSchema,
  MissingChunksResultSchema,
  OpenResultSchema,
  Code,
  Disposition,
  Kind,
  ReplySchema,
  ServerMessageSchema,
  Want,
  type Change,
  type ClientMessage,
  type Entry,
  type Reply,
  type ServerMessage,
} from "../src/gen/flarefs/v1/flarefs_pb";
import { Disconnected, NotRenewed, RENEW_MARGIN_MS, Refused, Replaced, TimedOut, WebSocketSession, machineName, type Renewal, type Socket } from "../src/session";
import { change, entry } from "./fake";

/** A fake browser WebSocket: the test answers each message the Session sends. */
class FakeSocket implements Socket {
  binaryType: BinaryType = "blob";
  readonly sent: ClientMessage[] = [];
  closed = false;
  closeCode: number | undefined;
  private readonly listeners = new Map<string, ((event: MessageEvent<unknown>) => void)[]>();

  constructor(private readonly answer: (message: ClientMessage) => ServerMessage["kind"] | null) {}

  addEventListener(type: string, listener: (event: MessageEvent<unknown>) => void): void {
    this.listeners.set(type, [...(this.listeners.get(type) ?? []), listener]);
  }

  send(data: Uint8Array<ArrayBuffer>): void {
    const message = fromBinary(ClientMessageSchema, data);
    this.sent.push(message);
    const kind = this.answer(message);
    if (kind !== null) {
      queueMicrotask(() => {
        this.deliver(kind);
      });
    }
  }

  close(code?: number): void {
    this.closed = true;
    this.closeCode = code;
    this.emit("close");
  }

  /** Delivers a server message, as a binary WebSocket message. */
  deliver(kind: ServerMessage["kind"]): void {
    const bytes = toBinary(ServerMessageSchema, create(ServerMessageSchema, { kind }));
    this.emit("message", new MessageEvent("message", { data: bytes.buffer }));
  }

  emit(type: string, event = new MessageEvent<unknown>(type)): void {
    for (const listener of this.listeners.get(type) ?? []) {
      listener(event);
    }
  }
}

/** Answers Hello, and refuses anything else as the test says. */
function server(
  more: (message: ClientMessage) => ServerMessage["kind"] | null = () => null,
): (message: ClientMessage) => ServerMessage["kind"] | null {
  return (message: ClientMessage): ServerMessage["kind"] | null => {
    if (message.call.case === "hello") {
      return { case: "reply", value: create(ReplySchema, { id: message.id, result: { case: "hello", value: { session: "s", volumeLabel: "Office" } } }) };
    }
    return more(message);
  };
}

async function opened(socket: FakeSocket): Promise<WebSocketSession> {
  const session = WebSocketSession.open(socket, "Firefox on Linux (web)");
  socket.emit("open");
  return session;
}

describe("WebSocketSession", () => {
  it("says Hello with the browser's name and no device ID, and keeps the Volume's label", async () => {
    const socket = new FakeSocket(server());
    const session = await opened(socket);
    expect(socket.binaryType).toBe("arraybuffer");
    expect(session.label).toBe("Office");
    expect(socket.sent[0]?.call).toEqual({
      case: "hello",
      value: expect.objectContaining({ protocolVersion: 1, machine: "Firefox on Linux (web)" }) as unknown,
    });
  });

  it("lists a folder", async () => {
    const socket = new FakeSocket(
      server((m) =>
        m.call.case === "readDir"
          ? { case: "reply", value: create(ReplySchema, { id: m.id, result: { case: "readDir", value: { entries: [entry(3, 2, "a.txt")] } } }) }
          : null,
      ),
    );
    const session = await opened(socket);
    const entries = await session.readDir(2n);
    expect(entries.map((e) => e.name)).toEqual(["a.txt"]);
    expect(socket.sent[1]?.call).toMatchObject({ case: "readDir", value: { folder: 2n } });
  });

  it("throws a refusal", async () => {
    const socket = new FakeSocket(
      server((m) => ({ case: "reply", value: create(ReplySchema, { id: m.id, result: { case: "error", value: { code: Code.PATH_NOT_FOUND, detail: "" } } }) })),
    );
    const session = await opened(socket);
    await expect(session.lookup(["x"])).rejects.toEqual(new Refused(Code.PATH_NOT_FOUND, ""));
  });

  it("hands pushed changes to its listeners", async () => {
    const socket = new FakeSocket(server());
    const session = await opened(socket);
    const seen: ChangeKind[] = [];
    const unsubscribe = session.subscribe((changes) => seen.push(...changes.map((c) => c.kind)));
    socket.deliver({ case: "changes", value: create(ChangesSchema, { changes: [change(ChangeKind.UNLINKED, 3, 2)] }) });
    unsubscribe();
    socket.deliver({ case: "changes", value: create(ChangesSchema, { changes: [change(ChangeKind.UNLINKED, 4, 2)] }) });
    expect(seen).toEqual([ChangeKind.UNLINKED]);
  });

  it("ignores a push of lost chunks, as it keeps no chunks to heal them from", async () => {
    const socket = new FakeSocket(
      server((m) =>
        m.call.case === "readDir"
          ? { case: "reply", value: create(ReplySchema, { id: m.id, result: { case: "readDir", value: { entries: [entry(3, 2, "a.txt")] } } }) }
          : null,
      ),
    );
    const session = await opened(socket);
    let calls = 0;
    session.subscribe(() => calls++);
    socket.deliver({ case: "lostChunks", value: create(LostChunksSchema, { hashes: [new Uint8Array(32).fill(9)] }) });
    expect(calls).toBe(0);
    expect((await session.readDir(2n)).map((e) => e.name)).toEqual(["a.txt"]);
  });

  it("fails waiting calls when the connection drops, and tells its close listeners", async () => {
    const socket = new FakeSocket(server());
    const session = await opened(socket);
    let closed = 0;
    session.onClose(() => closed++);
    const call = session.readDir(1n);
    socket.emit("close");
    await expect(call).rejects.toBeInstanceOf(Disconnected);
    await expect(session.readDir(1n)).rejects.toBeInstanceOf(Disconnected);
    expect(closed).toBe(1);
    expect(session.ended).toBe(true);
  });

  it.each([
    { name: "refused", code: Code.UNSUPPORTED_PROTOCOL },
    { name: "answered with something else", code: null },
  ])("closes its socket when the Hello is $name", async ({ code }) => {
    const socket = new FakeSocket((m) =>
      code === null
        ? { case: "reply", value: create(ReplySchema, { id: m.id, result: { case: "readDir", value: {} } }) }
        : { case: "reply", value: create(ReplySchema, { id: m.id, result: { case: "error", value: { code, detail: "" } } }) },
    );
    await expect(opened(socket)).rejects.toThrow();
    expect(socket.closed).toBe(true);
  });

  it("fails to open if the connection closes first", async () => {
    const socket = new FakeSocket(server());
    const session = WebSocketSession.open(socket, "x");
    socket.emit("error");
    await expect(session).rejects.toBeInstanceOf(Disconnected);
  });
});

/** Answers each call by its case, with a result or a refusal's code and the folders it changed, and Release always. */
function answering(answers: Partial<Record<string, Reply["result"] | Code>>, folders: Partial<Record<string, Entry[]>> = {}): (message: ClientMessage) => ServerMessage["kind"] | null {
  return server((m) => {
    const answer = m.call.case === "release" ? { case: "release" as const, value: {} } : answers[m.call.case ?? ""];
    if (answer === undefined) {
      return null;
    }
    const result = typeof answer === "number" ? { case: "error" as const, value: { code: answer, detail: "" } } : answer;
    return { case: "reply", value: create(ReplySchema, { id: m.id, result, folders: folders[m.call.case ?? ""] ?? [] }) };
  });
}

/** An Open's answer: `e`, through Handle 7. */
const openedAs = (e: Entry): Reply["result"] => ({ case: "open", value: create(OpenResultSchema, { entry: e, handle: 7n }) });

/** The changes a Session hands its listeners, as they come. */
function changesOf(session: WebSocketSession): Change[] {
  const seen: Change[] = [];
  session.subscribe((changes) => seen.push(...changes));
  return seen;
}

describe("a WebSocketSession's changes", () => {
  const file = entry(3, 2, "a.txt");
  const openToDelete = {
    case: "open",
    value: {
      path: ["Docs", "a.txt"],
      disposition: Disposition.OPEN,
      want: Want.FILE,
      access: { read: false, write: false, delete: true },
      share: { read: true, write: true, delete: true },
    },
  };
  const released = { case: "release", value: { handle: 7n } };

  it("creates a folder, and tells its listeners, as the server doesn't push it", async () => {
    const made = entry(9, 2, "New", Kind.FOLDER);
    const socket = new FakeSocket(answering({ open: { case: "open", value: create(OpenResultSchema, { entry: made, created: true }) } }));
    const session = await opened(socket);
    const seen = changesOf(session);
    expect((await session.createFolder(["Docs", "New"])).id).toBe(9n);
    expect(socket.sent.slice(1).map((m) => m.call)).toMatchObject([
      { case: "open", value: { path: ["Docs", "New"], disposition: Disposition.CREATE, want: Want.FOLDER } },
    ]);
    expect(seen).toMatchObject([{ kind: ChangeKind.CREATED, id: 9n, parent: 2n, entry: { name: "New" } }]);
  });

  it("renames through a Handle with delete access, never replacing, and releases it", async () => {
    const socket = new FakeSocket(answering({ open: openedAs(file), rename: { case: "rename", value: entry(3, 5, "b.txt") } }));
    const session = await opened(socket);
    const seen = changesOf(session);
    await session.rename(["Docs", "a.txt"], file, ["Other", "b.txt"]);
    expect(socket.sent.slice(1).map((m) => m.call)).toMatchObject([
      openToDelete,
      { case: "rename", value: { id: 3n, handle: 7n, to: ["Other", "b.txt"], replace: false } },
      released,
    ]);
    expect(seen).toMatchObject([{ kind: ChangeKind.RENAMED_TO, id: 3n, parent: 5n, entry: { name: "b.txt" } }]);
  });

  it("deletes by marking the file Delete pending through a Handle, and releases it", async () => {
    const marked = entry(3, 2, "a.txt", Kind.FILE, { deletePending: true });
    const socket = new FakeSocket(answering({ open: openedAs(file), setDelete: { case: "setDelete", value: marked } }));
    const session = await opened(socket);
    const seen = changesOf(session);
    await session.delete(["Docs", "a.txt"], file);
    expect(socket.sent.slice(1).map((m) => m.call)).toMatchObject([
      openToDelete,
      { case: "setDelete", value: { id: 3n, handle: 7n, deletePending: true } },
      released,
    ]);
    expect(seen).toMatchObject([{ kind: ChangeKind.INFO, id: 3n, entry: { deletePending: true } }]);
  });

  it("tells its listeners of the folders its calls changed names in, whose times moved", async () => {
    const folder = (writtenNs: bigint): Entry => entry(5, 2, "Done", Kind.FOLDER, { writtenNs });
    const socket = new FakeSocket(
      answering(
        {
          open: openedAs(file),
          rename: { case: "rename", value: entry(3, 5, "a.txt") },
          setDelete: { case: "setDelete", value: entry(3, 2, "a.txt", Kind.FILE, { deletePending: true }) },
        },
        { rename: [folder(7n)], release: [folder(8n)] },
      ),
    );
    const session = await opened(socket);
    const seen = changesOf(session);
    await session.rename(["Docs", "a.txt"], file, ["Docs", "Done", "a.txt"]);
    expect(seen.filter((c) => c.id === 5n)).toMatchObject([
      { kind: ChangeKind.INFO, parent: 2n, entry: { writtenNs: 7n } },
      { kind: ChangeKind.INFO, parent: 2n, entry: { writtenNs: 8n } },
    ]);
  });

  it("registers no Handle to release when the open is refused", async () => {
    const socket = new FakeSocket(answering({ open: Code.SHARING_VIOLATION }));
    const session = await opened(socket);
    const seen = changesOf(session);
    await expect(session.delete(["Docs", "a.txt"], file)).rejects.toEqual(new Refused(Code.SHARING_VIOLATION, ""));
    expect(socket.sent.map((m) => m.call.case)).toEqual(["hello", "open"]);
    expect(seen).toEqual([]);
  });

  it.each([
    { name: "a rename", code: Code.EXISTS, run: (s: WebSocketSession) => s.rename(["Docs", "a.txt"], file, ["Docs", "b.txt"]) },
    { name: "a delete", code: Code.CANNOT_DELETE, run: (s: WebSocketSession) => s.delete(["Docs", "a.txt"], file) },
  ])("releases its Handle after $name is refused, and tells its listeners nothing", async ({ code, run }) => {
    const socket = new FakeSocket(answering({ open: openedAs(file), rename: code, setDelete: code }));
    const session = await opened(socket);
    const seen = changesOf(session);
    await expect(run(session)).rejects.toEqual(new Refused(code, ""));
    expect(socket.sent.at(-1)?.call).toMatchObject(released);
    expect(seen).toEqual([]);
  });

  it("leaves alone another file that has taken the name, and releases its Handle", async () => {
    const socket = new FakeSocket(answering({ open: openedAs(entry(4, 2, "a.txt")) }));
    const session = await opened(socket);
    await expect(session.delete(["Docs", "a.txt"], file)).rejects.toBeInstanceOf(Replaced);
    expect(socket.sent.map((m) => m.call.case)).toEqual(["hello", "open", "release"]);
  });
});

describe("a WebSocketSession's uploads", () => {
  const file = entry(3, 2, "a.txt");
  const piece = { hash: new Uint8Array(32).fill(1), offset: 0, length: 5 };

  it("creates a file with its content, and tells its listeners", async () => {
    const socket = new FakeSocket(answering({ createFile: { case: "createFile", value: file } }, { createFile: [entry(2, 1, "Docs", Kind.FOLDER)] }));
    const session = await opened(socket);
    const seen = changesOf(session);
    expect(await session.createFile(["Docs", "a.txt"], [piece, { ...piece, offset: 5 }])).toMatchObject({ id: 3n });
    const extent = { sha256: piece.hash, length: 5 };
    expect(socket.sent[1]?.call).toMatchObject({ case: "createFile", value: { path: ["Docs", "a.txt"], size: 10n, extents: [extent, extent] } });
    expect(seen.map((c) => [c.kind, c.id])).toEqual([
      [ChangeKind.CREATED, 3n],
      [ChangeKind.INFO, 2n],
    ]);
  });

  it("opens a file to replace it for write, sharing read, and leaves its content alone", async () => {
    const socket = new FakeSocket(answering({ open: openedAs(file) }));
    const session = await opened(socket);
    await session.openToReplace(["Docs", "a.txt"]);
    expect(socket.sent[1]?.call).toMatchObject({
      case: "open",
      value: {
        disposition: Disposition.OPEN,
        want: Want.FILE,
        access: { read: false, write: true, delete: false },
        share: { read: true, write: false, delete: false },
      },
    });
  });

  it("asks which chunks are missing, and commits on the Generation it opened", async () => {
    const committed = entry(3, 2, "a.txt", Kind.FILE, { size: 10n });
    const socket = new FakeSocket(
      answering({ missingChunks: { case: "missingChunks", value: create(MissingChunksResultSchema, { missing: [piece.hash] }) }, commit: { case: "commit", value: committed } }),
    );
    const session = await opened(socket);
    const seen = changesOf(session);
    expect(await session.missingChunks([piece.hash])).toEqual([piece.hash]);
    await session.commit({ entry: create(EntrySchema, { ...file, generation: 4n }), handle: 7n }, [piece, { ...piece, offset: 5 }]);
    const extent = { sha256: piece.hash, length: 5 };
    expect(socket.sent[2]?.call).toMatchObject({ case: "commit", value: { id: 3n, handle: 7n, baseGeneration: 4n, size: 10n, extents: [extent, extent] } });
    expect(seen).toMatchObject([{ kind: ChangeKind.CONTENT, entry: { size: 10n } }]);
  });

  it("reads a file's extents", async () => {
    const extents = [{ sha256: piece.hash, length: 5 }];
    const socket = new FakeSocket(answering({ getExtents: { case: "getExtents", value: create(GetExtentsResultSchema, { generation: 2n, size: 5n, extents }) } }));
    const session = await opened(socket);
    expect(await session.getExtents(3n)).toMatchObject({ generation: 2n, extents });
    expect(socket.sent[1]?.call).toMatchObject({ case: "getExtents", value: { id: 3n } });
  });
});

describe("taking over a dropped WebSocketSession (ADR 0040)", () => {
  const secret = new Uint8Array(32).fill(8);
  const incarnation = new Uint8Array(16).fill(9);
  /** Answers as `answers` says, and a Hello with what a resume needs. */
  const resumable = (answers: Parameters<typeof answering>[0]): ((m: ClientMessage) => ServerMessage["kind"] | null) => {
    const others = answering(answers);
    return (m) =>
      m.call.case === "hello"
        ? { case: "reply", value: create(ReplySchema, { id: m.id, result: { case: "hello", value: { session: "s", resumeSecret: secret, incarnation } } }) }
        : others(m);
  };

  it("offers it only while the server may hold a Handle for it", async () => {
    const socket = new FakeSocket(resumable({ open: openedAs(entry(3, 2, "a.txt")) }));
    const session = await opened(socket);
    expect(session.resumable).toBeNull();
    const file = await session.openToReplace(["a.txt"]);
    expect(session.resumable).toEqual({ session: "s", secret, incarnation });
    await session.release(file);
    expect(session.resumable).toBeNull();
  });

  it("holds none after a refused open, but may after one whose reply is lost", async () => {
    const refused = await opened(new FakeSocket(resumable({ open: Code.SHARING_VIOLATION })));
    await expect(refused.openToReplace(["a.txt"])).rejects.toBeInstanceOf(Refused);
    expect(refused.resumable).toBeNull();
    const socket = new FakeSocket(resumable({}));
    const lost = await opened(socket);
    const open = lost.openToReplace(["a.txt"]);
    socket.emit("close");
    await expect(open).rejects.toBeInstanceOf(Disconnected);
    expect(lost.resumable).not.toBeNull();
  });

  it("offers it while the server may still be creating a file for it", async () => {
    const made = await opened(new FakeSocket(resumable({ createFile: { case: "createFile", value: entry(3, 2, "a.txt") } })));
    const creating = made.createFile(["a.txt"], []);
    expect(made.resumable).toEqual({ session: "s", secret, incarnation });
    await creating;
    expect(made.resumable).toBeNull();
    const refused = await opened(new FakeSocket(resumable({ createFile: Code.EXISTS })));
    await expect(refused.createFile(["a.txt"], [])).rejects.toBeInstanceOf(Refused);
    expect(refused.resumable).toBeNull();
    const socket = new FakeSocket(resumable({}));
    const lost = await opened(socket);
    const unanswered = lost.createFile(["a.txt"], []);
    socket.emit("close");
    await expect(unanswered).rejects.toBeInstanceOf(Disconnected);
    expect(lost.resumable).not.toBeNull();
  });

  it("names it in the next Hello, listing no Handles, so the server releases them", async () => {
    const socket = new FakeSocket(server());
    const session = WebSocketSession.open(socket, "x", undefined, { session: "s", secret, incarnation });
    socket.emit("open");
    await session;
    expect(socket.sent[0]?.call).toMatchObject({ case: "hello", value: { resume: { session: "s", secret, incarnation, handles: [] } } });
  });

  it("ends at once when the app closes it, rather than keep its Handles for a grace", async () => {
    const socket = new FakeSocket(server());
    (await opened(socket)).close();
    expect(socket.closeCode).toBe(1000);
  });
});

describe("machineName", () => {
  it.each([
    {
      ua: "Mozilla/5.0 (X11; Linux x86_64; rv:140.0) Gecko/20100101 Firefox/140.0",
      want: "Firefox on Linux (web)",
    },
    {
      ua: "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/140.0.0.0 Safari/537.36 Edg/140.0.0.0",
      want: "Edge on Windows (web)",
    },
    {
      ua: "Mozilla/5.0 (iPhone; CPU iPhone OS 18_0 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.0 Mobile/15E148 Safari/604.1",
      want: "Safari on iOS (web)",
    },
    {
      ua: "Mozilla/5.0 (Linux; Android 15) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/140.0.0.0 Mobile Safari/537.36",
      want: "Chrome on Android (web)",
    },
    { ua: "", want: "A browser (web)" },
  ])("names $want", ({ ua, want }) => {
    expect(machineName(ua)).toBe(want);
  });
});

/** A Hello answered with an expiry, then lookups answered as `lookups` says, each from the next of its answers. */
function renewingServer(expiresMs: number, lookups: ("ok" | "expired")[] = []): (message: ClientMessage) => ServerMessage["kind"] | null {
  return (m) => {
    if (m.call.case === "hello") {
      return {
        case: "reply",
        value: create(ReplySchema, { id: m.id, result: { case: "hello", value: { session: "s1", volumeLabel: "Office", expiresMs: BigInt(expiresMs) } } }),
      };
    }
    if (m.call.case !== "lookup") {
      return null;
    }
    return lookups.shift() === "expired"
      ? { case: "reply", value: create(ReplySchema, { id: m.id, result: { case: "error", value: { code: Code.SIGN_IN_EXPIRED, detail: "" } } }) }
      : { case: "reply", value: create(ReplySchema, { id: m.id, result: { case: "lookup", value: { entry: entry(2, 1, "a") } } }) };
  };
}

/** A renewer that records the Sessions it renews, and answers each with the next of `answers`, or the last again. */
function renewer(...answers: Renewal[]): { renew: (session: string) => Promise<Renewal>; renewed: string[] } {
  const renewed: string[] = [];
  return {
    renewed,
    renew: (session) => {
      renewed.push(session);
      const answer = answers.length > 1 ? answers.shift() : answers[0];
      return Promise.resolve(answer ?? { kind: "ended" });
    },
  };
}

async function openedWith(socket: FakeSocket, renew: (session: string) => Promise<Renewal>): Promise<WebSocketSession> {
  const session = WebSocketSession.open(socket, "Firefox on Linux (web)", renew);
  socket.emit("open");
  return session;
}

describe("renewing a WebSocketSession's sign-in (ADR 0041)", () => {
  afterEach(() => {
    vi.useRealTimers();
  });

  it("says in its Hello that it renews, only with a renewer, and keeps its ID", async () => {
    const plain = new FakeSocket(server());
    await opened(plain);
    expect(plain.sent[0]?.call).toMatchObject({ case: "hello", value: { renewsSignIn: false } });
    const socket = new FakeSocket(renewingServer(Date.now() + 3_600_000));
    const session = await openedWith(socket, renewer().renew);
    expect(socket.sent[0]?.call).toMatchObject({ case: "hello", value: { renewsSignIn: true } });
    expect(session.id).toBe("s1");
  });

  it("calls the route first for a call within the margin of the expiry, and not before", async () => {
    vi.useFakeTimers({ toFake: ["Date"], now: 1_000_000_000 });
    const r = renewer({ kind: "renewed", expiresMs: Date.now() + 3_600_000 + 3_600_000, cachesStale: false });
    const session = await openedWith(new FakeSocket(renewingServer(Date.now() + 3_600_000)), r.renew);
    await session.lookup(["a"]);
    expect(r.renewed).toEqual([]);
    vi.setSystemTime(Date.now() + 3_600_000 - RENEW_MARGIN_MS + 1);
    await session.lookup(["a"]);
    expect(r.renewed).toEqual(["s1"]);
    expect(session.renewalDueIn()).toBeGreaterThan(0);
  });

  it("renews and sends a call again once it's refused as expired", async () => {
    const r = renewer({ kind: "renewed", expiresMs: Date.now() + 3_600_000, cachesStale: false });
    const socket = new FakeSocket(renewingServer(Date.now() + 3_600_000, ["expired", "ok"]));
    const session = await openedWith(socket, r.renew);
    await expect(session.lookup(["a"])).resolves.toMatchObject({ entry: { name: "a" } });
    expect(r.renewed).toEqual(["s1"]);
    expect(socket.sent.map((m) => m.call.case)).toEqual(["hello", "lookup", "lookup"]);
  });

  it("fails a call refused as expired twice", async () => {
    const r = renewer({ kind: "renewed", expiresMs: Date.now() + 3_600_000, cachesStale: false });
    const session = await openedWith(new FakeSocket(renewingServer(Date.now() + 3_600_000, ["expired", "expired"])), r.renew);
    await expect(session.lookup(["a"])).rejects.toEqual(new Refused(Code.SIGN_IN_EXPIRED, ""));
    expect(r.renewed).toEqual(["s1"]);
  });

  it("makes one renewal for calls made while it's under way", async () => {
    vi.useFakeTimers({ toFake: ["Date"], now: 1_000_000_000 });
    let release = (): void => undefined;
    const renewed: string[] = [];
    const renew = (session: string): Promise<Renewal> => {
      renewed.push(session);
      return new Promise((resolve) => {
        release = () => {
          resolve({ kind: "renewed", expiresMs: Date.now() + 3_600_000, cachesStale: false });
        };
      });
    };
    const session = await openedWith(new FakeSocket(renewingServer(Date.now() + 60_000)), renew);
    const calls = Promise.all([session.lookup(["a"]), session.lookup(["a"])]);
    await Promise.resolve();
    release();
    await calls;
    expect(renewed).toEqual(["s1"]);
  });

  it("tells its listeners when a renewal says the caches are stale", async () => {
    const r = renewer({ kind: "renewed", expiresMs: Date.now() + 3_600_000, cachesStale: true });
    const session = await openedWith(new FakeSocket(renewingServer(Date.now() + 3_600_000)), r.renew);
    let stale = 0;
    session.onCachesStale(() => stale++);
    await session.renew();
    expect(stale).toBe(1);
  });

  it("tells its listeners, and fails, when the sign-in has ended", async () => {
    const session = await openedWith(new FakeSocket(renewingServer(Date.now() + 3_600_000)), renewer({ kind: "signed-out" }).renew);
    let signedOut = 0;
    session.onSignedOut(() => signedOut++);
    await expect(session.renew()).rejects.toBeInstanceOf(SignedOut);
    expect(signedOut).toBe(1);
  });

  it("still sends a call within the margin when the renewal may pass, until the sign-in expires", async () => {
    vi.useFakeTimers({ toFake: ["Date"], now: 1_000_000_000 });
    const r = renewer({ kind: "unavailable", failure: new RequestFailed({ kind: "status", status: 503 }), retryMs: 30_000 });
    const session = await openedWith(new FakeSocket(renewingServer(Date.now() + 60_000)), r.renew);
    await expect(session.lookup(["a"])).resolves.toMatchObject({ entry: { name: "a" } });
    vi.setSystemTime(Date.now() + 60_000);
    await expect(session.lookup(["a"])).rejects.toBeInstanceOf(NotRenewed);
  });

  it("closes itself when the renewal says the Session has ended, so the app reconnects", async () => {
    const socket = new FakeSocket(renewingServer(Date.now() + 3_600_000));
    const session = await openedWith(socket, renewer({ kind: "ended" }).renew);
    let closed = 0;
    session.onClose(() => closed++);
    await expect(session.renew()).rejects.toBeInstanceOf(Disconnected);
    expect(socket.closed).toBe(true);
    expect(closed).toBe(1);
    expect(session.ended).toBe(true);
  });

  it("keeps its Session open when the renewal may pass", async () => {
    const socket = new FakeSocket(renewingServer(Date.now() + 3_600_000));
    const session = await openedWith(socket, renewer({ kind: "unavailable", failure: new RequestFailed({ kind: "status", status: 503 }), retryMs: 30_000 }).renew);
    await expect(session.renew()).rejects.toBeInstanceOf(NotRenewed);
    expect(socket.closed).toBe(false);
  });

  it("fails a call that waits for a renewal when its connection drops, without waiting for the renewal", async () => {
    vi.useFakeTimers({ toFake: ["Date"], now: 1_000_000_000 });
    const socket = new FakeSocket(renewingServer(Date.now() + 60_000));
    const session = await openedWith(socket, () => new Promise<Renewal>(() => undefined));
    const call = session.createFolder(["a"]);
    socket.emit("close");
    await expect(call).rejects.toBeInstanceOf(Disconnected);
    expect(socket.sent.map((m) => m.call.case)).toEqual(["hello"]);
  });

  it("tells no one what a renewal that settles after it closed says", async () => {
    let answer: (renewal: Renewal) => void = () => undefined;
    const renew = (): Promise<Renewal> =>
      new Promise((resolve) => {
        answer = resolve;
      });
    const session = await openedWith(new FakeSocket(renewingServer(Date.now() + 3_600_000)), renew);
    let told = 0;
    session.onSignedOut(() => told++);
    session.onCachesStale(() => told++);
    const renewing = session.renew();
    session.close();
    answer({ kind: "signed-out" });
    await expect(renewing).rejects.toBeInstanceOf(Disconnected);
    expect(told).toBe(0);
  });

  it("drops its listeners when closed, before its socket's close event arrives", async () => {
    let answer: (renewal: Renewal) => void = () => undefined;
    const renew = (): Promise<Renewal> =>
      new Promise((resolve) => {
        answer = resolve;
      });
    // A browser's socket says it has closed only later, if at all.
    const socket = new FakeSocket(renewingServer(Date.now() + 3_600_000));
    socket.close = (): void => {
      socket.closed = true;
    };
    const session = await openedWith(socket, renew);
    let told = 0;
    session.onCachesStale(() => told++);
    const renewing = session.renew();
    session.close();
    answer({ kind: "renewed", expiresMs: Date.now() + 3_600_000, cachesStale: true });
    await expect(renewing).rejects.toBeInstanceOf(Disconnected);
    expect(told).toBe(0);
  });
});

describe("a WebSocketSession that isn't answered", () => {
  beforeEach(() => {
    vi.useFakeTimers();
  });
  afterEach(() => {
    vi.useRealTimers();
  });

  /** Answers each call only when the test does. */
  async function silent(): Promise<{ readonly socket: FakeSocket; readonly session: WebSocketSession; readonly answer: (n: number) => void }> {
    const socket = new FakeSocket(server());
    const session = await opened(socket);
    return {
      socket,
      session,
      answer: (n) => {
        const id = socket.sent[n]?.id;
        socket.deliver({ case: "reply", value: create(ReplySchema, { id, result: { case: "readDir", value: { entries: [] } } }) });
      },
    };
  }

  it("ends after 30 seconds, as a dropped connection does", async () => {
    const { socket, session } = await silent();
    let closed = 0;
    session.onClose(() => closed++);
    const calls = Promise.allSettled([session.readDir(2n), session.createFolder(["a"])]);
    await vi.advanceTimersByTimeAsync(29_999);
    expect(session.ended).toBe(false);
    await vi.advanceTimersByTimeAsync(1);
    expect(await calls).toEqual([
      { status: "rejected", reason: expect.any(TimedOut) as unknown },
      { status: "rejected", reason: expect.any(TimedOut) as unknown },
    ]);
    expect(session.ended).toBe(true);
    expect(socket.closed).toBe(true);
    expect(closed).toBe(1);
  });

  it("goes on for as long as answers keep coming, however long the calls take in all", async () => {
    const { session, answer } = await silent();
    const calls = [session.readDir(2n), session.readDir(3n), session.readDir(4n)];
    for (const n of [1, 2, 3]) {
      await vi.advanceTimersByTimeAsync(29_000);
      answer(n);
    }
    await Promise.all(calls);
    expect(session.ended).toBe(false);
  });

  it("takes only an answer to one of its calls for an answer, not a pushed change", async () => {
    const { socket, session } = await silent();
    const call = expect(session.readDir(2n)).rejects.toBeInstanceOf(TimedOut);
    await vi.advanceTimersByTimeAsync(20_000);
    socket.deliver({ case: "changes", value: create(ChangesSchema, { changes: [change(ChangeKind.UNLINKED, 3, 2)] }) });
    await vi.advanceTimersByTimeAsync(10_000);
    await call;
  });

  it("stays open with no call waiting", async () => {
    const { session, answer } = await silent();
    const call = session.readDir(2n);
    answer(1);
    await call;
    await vi.advanceTimersByTimeAsync(3_600_000);
    expect(session.ended).toBe(false);
  });

  it.each([
    { name: "its socket never opens", opens: false },
    { name: "its Hello isn't answered", opens: true },
  ])("can't be opened if $name within 30 seconds", async ({ opens }) => {
    const socket = new FakeSocket(() => null);
    const outcomes: unknown[] = [];
    void WebSocketSession.open(socket, "x").catch((err: unknown) => outcomes.push(err));
    // The limit is for the whole of it.
    await vi.advanceTimersByTimeAsync(10_000);
    if (opens) {
      socket.emit("open");
    }
    await vi.advanceTimersByTimeAsync(19_999);
    expect(outcomes).toEqual([]);
    await vi.advanceTimersByTimeAsync(1);
    expect(outcomes).toEqual([expect.any(Disconnected)]);
    expect(socket.closed).toBe(true);
  });

  it("fails a call that waits for a renewal that isn't answered, and stays open", async () => {
    const silentFetch: typeof fetch = (_, init) =>
      new Promise((_, reject) => {
        init?.signal?.addEventListener("abort", () => {
          reject(new DOMException("aborted", "AbortError"));
        });
      });
    const socket = new FakeSocket(renewingServer(Date.now() - 1));
    const session = await openedWith(socket, (id) => renewSession("dev", id, silentFetch));
    const call = expect(session.createFolder(["a"])).rejects.toBeInstanceOf(NotRenewed);
    await vi.advanceTimersByTimeAsync(30_000);
    await call;
    expect(session.ended).toBe(false);
  });
});
