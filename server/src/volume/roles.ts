import type { Role } from "../config";
import { Disposition, type ClientMessage, type GetExtents, type Open } from "../gen/flarefs/v1/flarefs_pb";
import { DELETE, WRITE, effectiveAccess, toBits } from "./share";

/** A call, as a decoded ClientMessage carries it. */
type AnyCall = Exclude<ClientMessage["call"], { case: undefined }>;

/** The least {@link Role} a call needs: always the same, or by what it asks for. */
type Needs = {
  readonly [C in AnyCall["case"]]: Role | ((call: Extract<AnyCall, { case: C }>["value"]) => Role);
};

/**
 * The least {@link Role} each call needs (ADR 0053). A call that isn't here
 * doesn't compile, so one added to the schema has to be put in a group.
 * Whatever changes the Volume, or reads Generation history or deleted files,
 * needs an Editor.
 */
export const NEEDS: Needs = {
  // The Session itself.
  hello: "viewer",
  renew: "viewer",
  // Reading what's there now.
  lookup: "viewer",
  readDir: "viewer",
  listHolders: "viewer",
  open: openNeeds,
  getExtents: extentsNeed,
  // It only gives up the Session's own Handle.
  release: "viewer",
  // Changing something.
  createFile: "editor",
  commit: "editor",
  setInfo: "editor",
  setDelete: "editor",
  rename: "editor",
  posixRename: "editor",
  unlink: "editor",
  restore: "editor",
  restoreFolder: "editor",
  // Only of use before an upload, and it would tell which content the Volume holds.
  missingChunks: "editor",
  // Generation history and deleted files.
  listGenerations: "editor",
  listDeleted: "editor",
};

/** The least {@link Role} `call` needs. */
export function needs(call: AnyCall): Role {
  // TypeScript can't tell that a call's value goes with its own case's entry.
  const need = NEEDS[call.case] as Role | ((value: AnyCall["value"]) => Role);
  return typeof need === "function" ? need(call.value) : need;
}

/**
 * An Open that asks to write or delete, or always replaces what's there,
 * needs an Editor. One that would only create a missing name depends on
 * whether the name is missing, so it gets past here, and `open` refuses it
 * by its {@link OpenRequest.existingOnly} before it creates anything.
 */
function openNeeds(call: Open): Role {
  switch (call.disposition) {
    case Disposition.UNSPECIFIED: // Refused for everyone.
    case Disposition.OPEN:
    case Disposition.OPEN_IF:
    case Disposition.CREATE:
      return (effectiveAccess(toBits(call.access), call.disposition) & (WRITE | DELETE)) === 0 ? "viewer" : "editor";
    case Disposition.OVERWRITE:
    case Disposition.OVERWRITE_IF:
    case Disposition.SUPERSEDE:
    default: // A disposition from a newer client.
      return "editor";
  }
}

/** Naming a Generation, by either field, reads the history, even if it's the current one. */
function extentsNeed(call: GetExtents): Role {
  return call.fromId === 0n && call.fromGeneration === 0n ? "viewer" : "editor";
}
