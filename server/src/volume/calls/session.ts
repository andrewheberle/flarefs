import { hello, renew } from "../connect";
import { fromAnyone, HELLO_BYTES, SMALL_CALL } from "./bytes";
import type { CallDefinition } from "./definition";

/** Starts the connection's Session, so it's the one call made without one. */
export const helloCall: CallDefinition<"hello"> = {
  needs: "viewer",
  bytes: fromAnyone(HELLO_BYTES),
  movesNames: false,
  runs: "on the connection",
  answer: ({ object, ws, id, attachment }, value) => hello(object, ws, id, value, attachment),
};

/** Renews the sign-in of the connection's Session, which can have expired (ADR 0041). */
export const renewCall: CallDefinition<"renew"> = {
  needs: "viewer",
  bytes: SMALL_CALL,
  movesNames: false,
  runs: "on the connection",
  answer: ({ object, ws, id }, value) => renew(object, ws, id, value.credential),
};
