import { create, fromBinary, toBinary, type MessageInitShape } from "@bufbuild/protobuf";
import { exports } from "cloudflare:workers";
import {
  ClientMessageSchema,
  ServerMessageSchema,
  type Change,
  type Reply,
} from "../src/gen/flarefs/v1/flarefs_pb";
import { TEST_TOKEN } from "./token";

/** A call, as the `call` field of a ClientMessage. */
export type Call = MessageInitShape<typeof ClientMessageSchema>["call"];

/** A test's end of a Session's WebSocket. */
export interface TestClient {
  /** Sends `call` and waits for its Reply. */
  call(call: Call): Promise<Reply>;
  /** Sends raw bytes, and waits for the Reply with ID 0 that undecodable messages get. */
  sendRaw(bytes: Uint8Array): Promise<Reply>;
  /**
   * The changes pushed to this Session so far, in arrival order. Those sent
   * before a Reply are here by the time the Reply's promise settles.
   */
  readonly pushed: Change[];
  /** The lists of lost chunks pushed to this Session so far, in arrival order (ADR 0030). */
  readonly lost: Uint8Array[][];
  /** Settles with the close code once the server closes the WebSocket. */
  readonly closed: Promise<number>;
  close(): void;
}

/**
 * Opens a WebSocket to the dev Volume through the Worker. `headers` are added
 * to the upgrade request, which `send` sends: by default, to the Worker
 * with the tests' usual environment.
 */
export async function connect(
  headers: Record<string, string> = {},
  send: (request: Request) => Promise<Response> = (request) => exports.default.fetch(request),
): Promise<TestClient> {
  const response = await send(
    new Request("https://flarefs.test/v1/volumes/dev/session", {
      headers: { Upgrade: "websocket", Authorization: `Bearer ${TEST_TOKEN}`, ...headers },
    }),
  );
  const ws = response.webSocket;
  if (ws === null) {
    throw new Error(`no WebSocket: HTTP ${String(response.status)}`);
  }
  ws.accept();
  const closed = new Promise<number>((resolve) => {
    ws.addEventListener("close", (event) => {
      resolve(event.code);
    });
  });

  const waiting = new Map<bigint, (reply: Reply) => void>();
  const pushed: Change[] = [];
  const lost: Uint8Array[][] = [];
  // Binary messages arrive here as Blobs; decode them in arrival order.
  let decoded = Promise.resolve();
  ws.addEventListener("message", (event) => {
    const data: unknown = event.data;
    if (!(data instanceof Blob)) {
      return;
    }
    decoded = decoded.then(async () => {
      const message = fromBinary(ServerMessageSchema, new Uint8Array(await data.arrayBuffer()));
      switch (message.kind.case) {
        case "reply":
          waiting.get(message.kind.value.id)?.(message.kind.value);
          waiting.delete(message.kind.value.id);
          break;
        case "changes":
          pushed.push(...message.kind.value.changes);
          break;
        case "lostChunks":
          lost.push(message.kind.value.hashes);
          break;
        case undefined:
          break;
      }
    });
  });

  let nextId = 1n;
  const replyTo = (id: bigint): Promise<Reply> =>
    new Promise((resolve) => waiting.set(id, resolve));
  return {
    call(call: Call): Promise<Reply> {
      const id = nextId++;
      const reply = replyTo(id);
      ws.send(toBinary(ClientMessageSchema, create(ClientMessageSchema, { id, call })));
      return reply;
    },
    sendRaw(bytes: Uint8Array): Promise<Reply> {
      const reply = replyTo(0n);
      ws.send(bytes);
      return reply;
    },
    pushed,
    lost,
    closed,
    close(): void {
      ws.close();
    },
  };
}

/** A valid Hello. */
export function hello(machine = "test-machine"): Call {
  return { case: "hello", value: { protocolVersion: 1, machine } };
}
