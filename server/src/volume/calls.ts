import { fromBinary } from "@bufbuild/protobuf";
import type { Role } from "../config";
import { type ClientMessage, ClientMessageSchema, Code, type Reply } from "../gen/flarefs/v1/flarefs_pb";
import { annotate } from "../tracing";
import { type Attachment, expired, readAttachment } from "./attachment";
import { nowNs } from "./background";
import type { SessionContext } from "./calls/definition";
import { CALLS, definitionOf, needs } from "./calls/table";
import { oversized, type Oversized } from "./limits";
import type { VolumeObject } from "./object";
import { Refusal } from "./refusal";
import { refusal } from "./reply";
import { barredCall, NO_SESSION_DETAIL } from "./roles";

/**
 * The close code for a message over its limit whose ID can't be read, so no
 * Reply could say which call it refuses: "message too big". FlareFS's own
 * clients write the ID first, so never get it.
 */
export const TOO_BIG_CLOSE = 1009;

/**
 * Answers the call in `message`, a binary {@link ClientMessage}.
 *
 * @returns the Reply, for the caller to send, or a promise that settles once
 * the call has been answered, or its WebSocket closed, without the caller.
 */
export function answerCall(object: VolumeObject, ws: WebSocket, message: string | ArrayBuffer): Reply | Promise<void> {
  if (typeof message === "string") {
    return refusal(0n, Code.BAD_MESSAGE, "messages must be binary");
  }
  const attachment = readAttachment(ws);
  if (attachment === null) {
    // Only fetch() accepts WebSockets, and it always attaches one.
    throw new Error("a WebSocket without an attachment");
  }
  const role = attachment.session === null ? null : object.roleNow(attachment);
  const bytes = new Uint8Array(message);
  let read: ReadMessage;
  try {
    read = readMessage(bytes, role === "editor" && !expired(attachment));
  } catch (err) {
    return refusal(0n, Code.BAD_MESSAGE, `undecodable message: ${String(err)}`);
  }
  if (read.kind === "oversized") {
    return refuseOversized(ws, read.over, attachment, role);
  }
  const { call } = read;
  const c = call.call;
  if (c.case !== undefined) {
    annotate({ call: c.case });
  }
  if (c.case === undefined) {
    return refusal(call.id, Code.BAD_MESSAGE, "the message carries no call");
  }
  // Before a Commit is held, or anything is changed or logged (ADR 0053).
  const barred = barredCall(c.case, needs(c), attachment, role);
  if (barred !== null) {
    return refusal(call.id, barred.code, barred.message);
  }
  const { id } = call;
  const definition = definitionOf(c);
  if (definition.runs === "on the connection") {
    return definition.answer({ object, ws, id, attachment }, c.value);
  }
  const { session } = attachment;
  if (session === null) {
    // barredCall has refused every such call by now, which TypeScript can't tell.
    return refusal(id, Code.NO_SESSION, NO_SESSION_DETAIL);
  }
  const { storage } = object.ctx;
  const context: SessionContext = { object, ws, id, attachment, sql: storage.sql, session, role, now: nowNs() };
  try {
    switch (definition.runs) {
      case "in a transaction":
        return storage.transactionSync(() => definition.answer(context, c.value));
      case "its own transaction":
        return definition.answer(context, c.value);
      default:
        return definition satisfies never;
    }
  } catch (err) {
    if (err instanceof Refusal) {
      return refusal(id, err.code, err.message);
    }
    throw err;
  }
}

/**
 * Decodes a {@link ClientMessage}, dropping fields this server doesn't know:
 * it never sends a client's message on, and a held Commit keeps its extents
 * for up to `COMMIT_HOLD_MS`, so unknown fields on them would cost
 * memory `MAX_HELD_EXTENTS` doesn't count.
 *
 * @throws Error if `bytes` isn't a ClientMessage.
 */
export function decodeClientMessage(bytes: Uint8Array): ClientMessage {
  return fromBinary(ClientMessageSchema, bytes, { readUnknownFields: false });
}

/** A client's message as {@link readMessage} reads it. */
type ReadMessage = { readonly kind: "decoded"; readonly call: ClientMessage } | { readonly kind: "oversized"; readonly over: Oversized };

/**
 * Decodes a {@link ClientMessage} if it's within the limits for its sender,
 * as {@link oversized} says.
 *
 * @throws Error if `bytes` isn't a ClientMessage.
 */
function readMessage(bytes: Uint8Array, editing: boolean): ReadMessage {
  const over = oversized(bytes, editing);
  return over === null ? { kind: "decoded", call: decodeClientMessage(bytes) } : { kind: "oversized", over };
}

/**
 * Refuses a message over its limit, which wasn't decoded: as its call is
 * refused from this sender whatever its size, or else for its size. If its ID
 * can't be read, it closes the WebSocket instead, with
 * {@link TOO_BIG_CLOSE}.
 */
function refuseOversized(ws: WebSocket, { id, call, code, detail }: Oversized, attachment: Attachment, role: Role | null): Reply | Promise<void> {
  if (call !== null) {
    annotate({ call });
  }
  if (id === null) {
    ws.close(TOO_BIG_CLOSE, detail);
    return Promise.resolve();
  }
  // What an Open or a GetExtents needs depends on what it asks for, which
  // hasn't been read, so its size is what it's refused for.
  const barred = call === null ? null : barredCall(call, CALLS[call].needs === "editor" ? "editor" : "viewer", attachment, role);
  return refusal(id, barred?.code ?? code, barred?.message ?? detail);
}
