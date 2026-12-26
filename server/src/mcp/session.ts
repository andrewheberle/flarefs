import { create, fromBinary, toBinary, type MessageInitShape } from "@bufbuild/protobuf";
import type { Principal } from "../auth";
import { ClientMessageSchema, ServerMessageSchema, type Reply } from "../gen/flarefs/v1/flarefs_pb";
import { roleOf, type VolumeConfig } from "../config";
import {
  DEVICE_HEADER,
  EXPIRES_HEADER,
  GRANT_HEADER,
  PRINCIPAL_HEADER,
  PROTOCOL_VERSION,
  ROLE_HEADER,
  TOOL_HEADER,
  VOLUME_LABEL_HEADER,
  VOLUME_SIZE_HEADER,
} from "../volume/object";
import { Refusal } from "../volume/refusal";

/** A call, as the `call` field of a ClientMessage. */
export type Call = MessageInitShape<typeof ClientMessageSchema>["call"];

/** The machine name an MCP tool call's Session gives in its Hello, which history and holders show. */
export const MCP_MACHINE = "MCP";

/** How long a call on an MCP tool call's Session may take before it's given up. */
const CALL_TIMEOUT_MS = 30_000;

/** The result of a call, by its case. */
export type ResultOf<C extends NonNullable<Reply["result"]["case"]>> = Extract<Reply["result"], { case: C }>["value"];

/**
 * A short-lived Session the Worker holds on a Volume's object for one MCP
 * tool call (ADR 0035): `Hello` as it opens, its calls, then close. It
 * isn't a Device, so it gets no cache key.
 */
export interface WorkerSession {
  /**
   * Sends `call` and waits for its Reply's result, which {@link ask} checks
   * is the call's.
   *
   * @throws {@link Refusal} if the Volume refuses the call.
   */
  call(call: Call): Promise<Reply["result"]>;
  close(): void;
}

/** What of a Volume's config each Session is opened with. Its object is told the Principal's role, not the lists. */
export type SessionVolume = Pick<VolumeConfig, "label" | "size" | "users" | "viewers">;

/**
 * Overwrites, on `headers`, the Worker's headers telling a Volume's object
 * who opened a Session (`principal`), the Volume's label and size, the role
 * its lists give them (ADR 0053), and
 * whether it's the Worker's own Session for an MCP tool call (`tool`). A
 * client can't set them, as anything it sent under the same names goes.
 */
export function setSessionHeaders(headers: Headers, principal: Principal, volume: SessionVolume, tool = false): void {
  headers.set(PRINCIPAL_HEADER, principal.name);
  headers.set(VOLUME_LABEL_HEADER, volume.label);
  setOrDelete(headers, VOLUME_SIZE_HEADER, volume.size === undefined ? null : String(volume.size));
  setOrDelete(headers, ROLE_HEADER, roleOf(volume, principal.name));
  setOrDelete(headers, GRANT_HEADER, principal.grant ?? null);
  setOrDelete(headers, DEVICE_HEADER, principal.device ?? null);
  setOrDelete(headers, EXPIRES_HEADER, principal.expires === undefined ? null : String(principal.expires));
  setOrDelete(headers, TOOL_HEADER, tool ? "1" : null);
}

function setOrDelete(headers: Headers, name: string, value: string | null): void {
  if (value === null) {
    headers.delete(name);
  } else {
    headers.set(name, value);
  }
}

/**
 * Opens a Session as `principal` on the Volume whose object `fetch` reaches,
 * and says Hello.
 *
 * @throws {@link Error} if the object refuses the WebSocket, and
 * {@link Refusal} if it refuses the Hello.
 */
export async function openWorkerSession(
  fetch: (request: Request) => Promise<Response>,
  principal: Principal,
  volume: SessionVolume,
): Promise<WorkerSession> {
  const headers = new Headers({ Upgrade: "websocket" });
  setSessionHeaders(headers, principal, volume, true);
  const response = await fetch(new Request("https://volume.invalid/session", { headers }));
  const ws = response.webSocket;
  if (ws === null) {
    throw new Error(`the Volume refused the Session: HTTP ${String(response.status)}`);
  }
  ws.accept();

  const waiting = new Map<bigint, { resolve: (reply: Reply) => void; reject: (err: Error) => void }>();
  const fail = (err: Error): void => {
    for (const w of waiting.values()) {
      w.reject(err);
    }
    waiting.clear();
  };
  const receive = (bytes: Uint8Array): void => {
    const message = fromBinary(ServerMessageSchema, bytes);
    // Pushed changes, lost chunks and usage are for clients that cache or
    // report space; this Session does neither.
    if (message.kind.case === "reply") {
      const reply = message.kind.value;
      waiting.get(reply.id)?.resolve(reply);
      waiting.delete(reply.id);
    }
  };
  // workerd hands binary messages over as Blobs, which are read in arrival order.
  let received = Promise.resolve();
  ws.addEventListener("message", (event) => {
    const data: unknown = event.data;
    if (data instanceof ArrayBuffer) {
      receive(new Uint8Array(data));
    } else if (data instanceof Blob) {
      received = received.then(async () => {
        receive(new Uint8Array(await data.arrayBuffer()));
      });
    }
  });
  ws.addEventListener("close", (event) => {
    fail(new Error(`the Volume closed the Session: ${String(event.code)} ${event.reason}`));
  });

  let nextId = 1n;
  const send = (call: Call): Promise<Reply> => {
    const id = nextId++;
    return new Promise<Reply>((resolve, reject) => {
      const timer = setTimeout(() => {
        waiting.delete(id);
        reject(new Error("the Volume didn't answer in time"));
      }, CALL_TIMEOUT_MS);
      waiting.set(id, {
        resolve: (reply) => {
          clearTimeout(timer);
          resolve(reply);
        },
        reject: (err) => {
          clearTimeout(timer);
          reject(err);
        },
      });
      ws.send(toBinary(ClientMessageSchema, create(ClientMessageSchema, { id, call })));
    });
  };
  const session: WorkerSession = {
    async call(call) {
      const { result } = await send(call);
      if (result.case === "error") {
        throw new Refusal(result.value.code, result.value.detail);
      }
      return result;
    },
    close(): void {
      fail(new Error("the Session was closed"));
      ws.close(1000, "done");
    },
  };
  try {
    await ask(session, { case: "hello", value: { protocolVersion: PROTOCOL_VERSION, machine: MCP_MACHINE } });
  } catch (err) {
    session.close();
    throw err;
  }
  return session;
}

/**
 * Makes `call` on `session`, and returns its result.
 *
 * @throws {@link Refusal} if the Volume refuses the call, and {@link Error}
 * if it answers with another call's result.
 */
export async function ask<C extends NonNullable<Reply["result"]["case"]>>(
  session: WorkerSession,
  call: Call & { case: C },
): Promise<ResultOf<C>> {
  const result = await session.call(call);
  if (result.case !== call.case) {
    throw new Error(`the Volume answered ${call.case} with ${result.case ?? "nothing"}`);
  }
  // The Reply's case is the call's, C, but TypeScript can't narrow a union
  // by a generic's value.
  return result.value as ResultOf<C>;
}
