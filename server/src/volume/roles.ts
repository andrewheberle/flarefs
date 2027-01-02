import type { Role } from "../config";
import { Code } from "../gen/flarefs/v1/flarefs_pb";
import type { CallCase } from "../tracing";
import { type Attachment, expired } from "./attachment";
import { Refusal } from "./refusal";

/** The detail of a call refused as it needs an Editor and the Principal's role is `role`, `null` if the object can't tell. */
export function editorOnly(role: "viewer" | null): string {
  return role === null
    ? "the server can't read its config, so can't tell whether you may do this: try again later"
    : "you're a Viewer of this Volume, so you can only read its current content";
}

/** The detail of a call refused with CODE_NO_SESSION. */
export const NO_SESSION_DETAIL = "the Session's first call must be Hello";

/** The detail of a call refused with CODE_SIGN_IN_EXPIRED. */
const SIGN_IN_EXPIRED_DETAIL = "the sign-in's token has expired: renew it, then send the call again";

/**
 * Why a `call` that needs the role `need` is refused whatever it asks for,
 * from a WebSocket with `attachment` whose Principal's role is `role`, or
 * `null` if it isn't. A held Commit is checked again as it lands.
 */
export function barredCall(call: CallCase, need: Role, attachment: Attachment, role: Role | null): Refusal | null {
  if (call === "hello") {
    return attachment.session === null ? null : new Refusal(Code.SESSION_EXISTS, "this WebSocket already has a Session");
  }
  if (attachment.session === null) {
    return new Refusal(Code.NO_SESSION, NO_SESSION_DETAIL);
  }
  if (call === "renew") {
    return null;
  }
  // Only a Session that renews gets here expired (ADR 0041). A Release is
  // answered all the same: it only gives up the Session's own Handle, and
  // refused, it would leave a closed file locked once the Session renews.
  if (expired(attachment) && call !== "release") {
    return new Refusal(Code.SIGN_IN_EXPIRED, SIGN_IN_EXPIRED_DETAIL);
  }
  return role !== "editor" && need === "editor" ? new Refusal(Code.ACCESS_DENIED, editorOnly(role)) : null;
}
