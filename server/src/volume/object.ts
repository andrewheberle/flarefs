import { create, fromBinary, toBinary } from "@bufbuild/protobuf";
import { DurableObject } from "cloudflare:workers";
import {
  ClientMessageSchema,
  Code,
  ReplySchema,
  ServerMessageSchema,
  type ClientMessage,
  type Hello,
  type Reply,
} from "../gen/flarefs/v1/flarefs_pb";
import { MIGRATIONS, migrate } from "./schema";
import { closeSession, closeSessionsExcept, isValidMachine, openSession } from "./sessions";

/** The only protocol version this server speaks. */
export const PROTOCOL_VERSION = 1;

/** Headers the Worker sets on the upgrade request it forwards. Clients can't set them. */
export const PRINCIPAL_HEADER = "X-FlareFS-Principal";
export const VOLUME_LABEL_HEADER = "X-FlareFS-Volume-Label";

/**
 * What the object keeps on each WebSocket. It's kept with the WebSocket, so
 * it survives the object hibernating.
 */
interface Attachment {
  readonly principal: string;
  readonly volumeLabel: string;
  /** Set by a successful Hello. */
  readonly session: string | null;
}

/**
 * The Durable Object holding one Volume (ADR 0001). It accepts each Session's
 * WebSocket and answers the calls on it. It stays thin: the file-system rules
 * live in plain modules that take its SQLite storage.
 */
export class VolumeObject extends DurableObject<Env> {
  constructor(ctx: DurableObjectState, env: Env) {
    super(ctx, env);
    migrate(ctx.storage, MIGRATIONS);
    // A Session whose WebSocket has gone without a close reaching us (a crash
    // or a deploy) would otherwise keep its row, and later its Handles.
    const live = new Set<string>();
    for (const ws of ctx.getWebSockets()) {
      const session = readAttachment(ws)?.session;
      if (session != null) {
        live.add(session);
      }
    }
    closeSessionsExcept(ctx.storage.sql, live);
  }

  /** Accepts a Session's WebSocket, which the Worker has already authenticated. */
  override fetch(request: Request): Response {
    if (request.headers.get("Upgrade")?.toLowerCase() !== "websocket") {
      return new Response("Expected a WebSocket upgrade", { status: 426 });
    }
    const principal = request.headers.get(PRINCIPAL_HEADER);
    const volumeLabel = request.headers.get(VOLUME_LABEL_HEADER);
    if (principal === null || volumeLabel === null) {
      return new Response("Missing the Worker's headers", { status: 400 });
    }
    const { 0: client, 1: server } = new WebSocketPair();
    this.ctx.acceptWebSocket(server);
    const attachment: Attachment = { principal, volumeLabel, session: null };
    server.serializeAttachment(attachment);
    return new Response(null, { status: 101, webSocket: client });
  }

  /** Answers one call. Every WebSocket message is one binary {@link ClientMessage}. */
  override webSocketMessage(ws: WebSocket, message: string | ArrayBuffer): void {
    ws.send(
      toBinary(
        ServerMessageSchema,
        create(ServerMessageSchema, { kind: { case: "reply", value: this.answer(ws, message) } }),
      ),
    );
  }

  /** Ends the WebSocket's Session, if it had one. */
  override webSocketClose(ws: WebSocket): void {
    this.end(ws);
  }

  /** Ends the WebSocket's Session, if it had one. */
  override webSocketError(ws: WebSocket): void {
    this.end(ws);
  }

  private end(ws: WebSocket): void {
    const session = readAttachment(ws)?.session;
    if (session != null) {
      closeSession(this.ctx.storage.sql, session);
    }
  }

  private answer(ws: WebSocket, message: string | ArrayBuffer): Reply {
    if (typeof message === "string") {
      return refusal(0n, Code.BAD_MESSAGE, "messages must be binary");
    }
    let call: ClientMessage;
    try {
      call = fromBinary(ClientMessageSchema, new Uint8Array(message));
    } catch (err) {
      return refusal(0n, Code.BAD_MESSAGE, `undecodable message: ${String(err)}`);
    }
    const attachment = readAttachment(ws);
    if (attachment === null) {
      // Only fetch() accepts WebSockets, and it always attaches one.
      throw new Error("a WebSocket without an attachment");
    }
    switch (call.call.case) {
      case "hello":
        return this.hello(ws, call.id, call.call.value, attachment);
      case undefined:
        return refusal(call.id, Code.BAD_MESSAGE, "the message carries no call");
      default: {
        const unhandled: never = call.call;
        return refusal(call.id, Code.UNIMPLEMENTED, `unhandled call ${String(unhandled)}`);
      }
    }
  }

  private hello(ws: WebSocket, id: bigint, hello: Hello, attachment: Attachment): Reply {
    if (attachment.session !== null) {
      return refusal(id, Code.SESSION_EXISTS, "this WebSocket already has a Session");
    }
    if (hello.protocolVersion !== PROTOCOL_VERSION) {
      return refusal(
        id,
        Code.UNSUPPORTED_PROTOCOL,
        `the server speaks protocol version ${String(PROTOCOL_VERSION)}, not ${String(hello.protocolVersion)}`,
      );
    }
    if (!isValidMachine(hello.machine)) {
      return refusal(id, Code.INVALID_ARGUMENT, "the machine name must be 1–255 characters, with no control characters");
    }
    const session = openSession(this.ctx.storage.sql, {
      principal: attachment.principal,
      machine: hello.machine,
    });
    const updated: Attachment = { ...attachment, session };
    ws.serializeAttachment(updated);
    return create(ReplySchema, {
      id,
      result: { case: "hello", value: { session, volumeLabel: attachment.volumeLabel } },
    });
  }
}

/** Reads a WebSocket's {@link Attachment}, or `null` if it has none or it's malformed. */
function readAttachment(ws: WebSocket): Attachment | null {
  const value: unknown = ws.deserializeAttachment();
  if (typeof value !== "object" || value === null) {
    return null;
  }
  const principal: unknown = Reflect.get(value, "principal");
  const volumeLabel: unknown = Reflect.get(value, "volumeLabel");
  const session: unknown = Reflect.get(value, "session");
  if (
    typeof principal !== "string" ||
    typeof volumeLabel !== "string" ||
    (session !== null && typeof session !== "string")
  ) {
    return null;
  }
  return { principal, volumeLabel, session };
}

function refusal(id: bigint, code: Code, detail: string): Reply {
  return create(ReplySchema, { id, result: { case: "error", value: { code, detail } } });
}
