import { create, fromBinary, toBinary } from "@bufbuild/protobuf";
import { DurableObject } from "cloudflare:workers";
import {
  ClientMessageSchema,
  Code,
  ReplySchema,
  ServerMessageSchema,
  type ClientMessage,
  type Reply,
} from "../gen/flarefs/v1/flarefs_pb";
import { MIGRATIONS, migrate } from "./schema";

/**
 * The Durable Object holding one Volume (ADR 0001). It accepts each Session's
 * WebSocket and answers the calls on it. It stays thin: the file-system rules
 * live in plain modules that take its SQLite storage.
 */
export class VolumeObject extends DurableObject<Env> {
  constructor(ctx: DurableObjectState, env: Env) {
    super(ctx, env);
    migrate(ctx.storage, MIGRATIONS);
  }

  /** Accepts a Session's WebSocket, which the Worker has already authenticated. */
  override fetch(request: Request): Response {
    if (request.headers.get("Upgrade")?.toLowerCase() !== "websocket") {
      return new Response("Expected a WebSocket upgrade", { status: 426 });
    }
    const { 0: client, 1: server } = new WebSocketPair();
    this.ctx.acceptWebSocket(server);
    return new Response(null, { status: 101, webSocket: client });
  }

  /** Answers one call. Every WebSocket message is one binary {@link ClientMessage}. */
  override webSocketMessage(ws: WebSocket, message: string | ArrayBuffer): void {
    ws.send(toBinary(ServerMessageSchema, create(ServerMessageSchema, {
      kind: { case: "reply", value: this.answer(message) },
    })));
  }

  private answer(message: string | ArrayBuffer): Reply {
    if (typeof message === "string") {
      return refusal(0n, Code.BAD_MESSAGE, "messages must be binary");
    }
    let call: ClientMessage;
    try {
      call = fromBinary(ClientMessageSchema, new Uint8Array(message));
    } catch (err) {
      return refusal(0n, Code.BAD_MESSAGE, `undecodable message: ${String(err)}`);
    }
    switch (call.call.case) {
      case "hello":
        return refusal(call.id, Code.UNIMPLEMENTED, "Hello isn't implemented yet");
      case undefined:
        return refusal(call.id, Code.BAD_MESSAGE, "the message carries no call");
      default: {
        const unhandled: never = call.call;
        return refusal(call.id, Code.UNIMPLEMENTED, `unhandled call ${String(unhandled)}`);
      }
    }
  }
}

function refusal(id: bigint, code: Code, detail: string): Reply {
  return create(ReplySchema, { id, result: { case: "error", value: { code, detail } } });
}
