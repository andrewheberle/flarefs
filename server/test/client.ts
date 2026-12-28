import { create, fromBinary, toBinary, type MessageInitShape } from "@bufbuild/protobuf";
import { env } from "cloudflare:workers";
import {
  ClientMessageSchema,
  ServerMessageSchema,
  type Change,
  type Reply,
  type Usage,
} from "../src/gen/flarefs/v1/flarefs_pb";
import { setSessionHeaders } from "../src/mcp/session";

/** A call, as the `call` field of a ClientMessage. */
export type Call = MessageInitShape<typeof ClientMessageSchema>["call"];

/** A test's end of a Session's WebSocket. */
export interface TestClient {
  /** Sends `call` and waits for its Reply. */
  call(call: Call): Promise<Reply>;
  /** Sends raw bytes, and waits for the Reply with ID `id`: by default 0, which undecodable messages get. */
  sendRaw(bytes: Uint8Array, id?: bigint): Promise<Reply>;
  /**
   * The changes pushed to this Session so far, in arrival order. Those sent
   * before a Reply are here by the time the Reply's promise settles.
   */
  readonly pushed: Change[];
  /** The lists of lost chunks pushed to this Session so far, in arrival order (ADR 0030). */
  readonly lost: Uint8Array[][];
  /** The Usage messages pushed to this Session so far, in arrival order (ADR 0037). */
  readonly usage: Usage[];
  /** Settles with the close code once the server closes the WebSocket. */
  readonly closed: Promise<number>;
  /** Closes the WebSocket as a client does at unmount, with code 1000, which ends its Session at once. */
  close(): void;
  /** Closes the WebSocket with no close code, as the server sees a dropped connection: its Session gets a grace (ADR 0040). */
  drop(): void;
  /** Closes the WebSocket with close code `code`. */
  closeWith(code: number): void;
}

/** Who a Session {@link toVolume} opens is from, as the Worker would say once it authenticated them. */
export const TEST_PRINCIPAL = "tests@example.com";

/**
 * Sends a Session's upgrade straight to Volume `id`'s object, as the Worker
 * does once it has authenticated the request, from {@link TEST_PRINCIPAL},
 * signed in on `device` if it's given, which is then the only Device the
 * Hello may name, or else on no Device, when the Hello may name none. The
 * Worker's own checks have tests of their own.
 */
export function toVolume(id = "dev", label = "FlareFS dev", size?: number, device?: string): (request: Request) => Promise<Response> {
  return (request) => {
    const headers = new Headers(request.headers);
    const principal = device === undefined ? { name: TEST_PRINCIPAL } : { name: TEST_PRINCIPAL, device };
    setSessionHeaders(headers, principal, size === undefined ? { label } : { label, size });
    return env.VOLUMES.get(env.VOLUMES.idFromName(id)).fetch(new Request(request, { headers }));
  };
}

/** The tests' own FLAREFS_VOLUMES, for {@link setObjectVolumes} to put back. */
const testVolumes: unknown = env.FLAREFS_VOLUMES;

/**
 * Gives the Volumes' objects `setting` as their FLAREFS_VOLUMES, until
 * {@link restoreObjectVolumes}. An object's env reads through to the tests'
 * `env`, while a Worker's env that overrides FLAREFS_VOLUMES, such as
 * `oauthEnv`'s, is a copy, which this doesn't change.
 */
export function setObjectVolumes(setting: unknown): void {
  Reflect.set(env, "FLAREFS_VOLUMES", setting);
}

/** Undoes {@link setObjectVolumes}. */
export function restoreObjectVolumes(): void {
  Reflect.set(env, "FLAREFS_VOLUMES", testVolumes);
}

/**
 * Opens a WebSocket to the dev Volume. `headers` are added to the upgrade
 * request, which `send` sends: by default, straight to the dev Volume's
 * object, as {@link toVolume} does.
 */
export async function connect(
  headers: Record<string, string> = {},
  send: (request: Request) => Promise<Response> = toVolume(),
): Promise<TestClient> {
  const response = await send(
    new Request("https://flarefs.test/v1/volumes/dev/session", {
      headers: { Upgrade: "websocket", ...headers },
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
  const usage: Usage[] = [];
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
        case "usage":
          usage.push(message.kind.value);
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
    sendRaw(bytes: Uint8Array, id = 0n): Promise<Reply> {
      const reply = replyTo(id);
      ws.send(bytes);
      return reply;
    },
    pushed,
    lost,
    usage,
    closed,
    close(): void {
      ws.close(1000);
    },
    drop(): void {
      ws.close();
    },
    closeWith(code: number): void {
      ws.close(code);
    },
  };
}

/** A valid Hello. */
export function hello(machine = "test-machine"): Call {
  return { case: "hello", value: { protocolVersion: 1, machine } };
}
