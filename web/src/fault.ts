import { RequestFailed, type RequestFault } from "./api";
import { Code } from "./gen/flarefs/v1/flarefs_pb";
import { Disconnected, NotRenewed, Refused } from "./session";

/** Why something failed, as far as a page says it: never an error's own text, which can hold anything. */
export type Fault =
  | RequestFault
  /** The Volume refused a call. */
  | { readonly kind: "refused"; readonly code: Code }
  | { readonly kind: "unexpected-error" };

/** What was being done when it failed. */
export type Doing =
  | "loading the Volumes"
  | "listing a folder"
  | "connecting to a Volume"
  | "creating a folder"
  | "renaming an item"
  | "moving an item"
  | "deleting an item"
  | "checking what to delete"
  | "uploading a file";

/** What `err` comes to as a {@link Fault}. */
export function faultOf(err: unknown): Fault {
  if (err instanceof RequestFailed) {
    return err.fault;
  }
  if (err instanceof NotRenewed) {
    return faultOf(err.cause);
  }
  if (err instanceof Refused) {
    return { kind: "refused", code: err.code };
  }
  return { kind: err instanceof Disconnected ? "no-answer" : "unexpected-error" };
}

/** The technical reason to show below a message that something failed, for someone to pass on. */
export function reasonFor(fault: Fault, doing: Doing): string {
  return `${what(fault)}, ${doing}`;
}

function what(fault: Fault): string {
  switch (fault.kind) {
    case "status":
      return `Error ${String(fault.status)}`;
    case "no-answer":
      return "No answer";
    case "unexpected-answer":
      return "Unexpected answer";
    case "refused":
      // A server newer than the app can send a code the app has no name for.
      return `Refused (${fault.code in Code ? Code[fault.code] : String(fault.code)})`;
    case "unexpected-error":
      return "Unexpected error";
    default: {
      const unhandled: never = fault;
      throw new Error(`unhandled fault ${JSON.stringify(unhandled)}`);
    }
  }
}
