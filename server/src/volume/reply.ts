import { create, toBinary } from "@bufbuild/protobuf";
import type { Role } from "../config";
import { type Code, type Reply, ReplySchema, Role as RoleMessage, ServerMessageSchema } from "../gen/flarefs/v1/flarefs_pb";
import { annotate } from "../tracing";

/** Records why `reply` refuses its call, if it does, on the call's span. */
export function annotateRefusal(reply: Reply): void {
  if (reply.result.case === "error") {
    annotate({ refusal: reply.result.value.code });
  }
}

/** Sends `reply` on `ws`, unless the WebSocket is closing. */
export function sendReply(ws: WebSocket, reply: Reply): void {
  try {
    ws.send(toBinary(ServerMessageSchema, create(ServerMessageSchema, { kind: { case: "reply", value: reply } })));
  } catch {
    // The WebSocket is closing; its close handler ends its Session.
  }
}

/** The Reply that refuses call `id` with `code`, and `detail` for people to read. */
export function refusal(id: bigint, code: Code, detail: string): Reply {
  return create(ReplySchema, { id, result: { case: "error", value: { code, detail } } });
}

/** `role` as it's sent, unspecified if the object can't tell. */
export function toRoleMessage(role: Role | null): RoleMessage {
  switch (role) {
    case "editor":
      return RoleMessage.EDITOR;
    case "viewer":
      return RoleMessage.VIEWER;
    case null:
      return RoleMessage.UNSPECIFIED;
    default:
      return role satisfies never;
  }
}
