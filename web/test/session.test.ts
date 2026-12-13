import { create, fromBinary, toBinary } from "@bufbuild/protobuf";
import { describe, expect, it } from "vitest";
import {
  ChangeKind,
  ChangesSchema,
  ClientMessageSchema,
  LostChunksSchema,
  Code,
  ReplySchema,
  ServerMessageSchema,
  type ClientMessage,
  type ServerMessage,
} from "../src/gen/flarefs/v1/flarefs_pb";
import { Disconnected, Refused, WebSocketSession, machineName, type Socket } from "../src/session";
import { change, entry } from "./fake";

/** A fake browser WebSocket: the test answers each message the Session sends. */
class FakeSocket implements Socket {
  binaryType: BinaryType = "blob";
  readonly sent: ClientMessage[] = [];
  closed = false;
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

  close(): void {
    this.closed = true;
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
    const seen: unknown[] = [];
    session.subscribe((changes) => seen.push(...changes));
    socket.deliver({ case: "lostChunks", value: create(LostChunksSchema, { hashes: [new Uint8Array(32).fill(9)] }) });
    expect(seen).toEqual([]);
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
