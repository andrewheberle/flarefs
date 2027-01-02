import type { Role } from "../../config";
import type { Reply } from "../../gen/flarefs/v1/flarefs_pb";
import type { CallCase } from "../../tracing";
import { commitCall } from "./commit";
import { createFileCall, getExtentsCall, missingChunksCall } from "./content";
import type { AnyCall, CallDefinition, CallTable } from "./definition";
import { listDeletedCall, listGenerationsCall } from "./history";
import { posixRenameCall, renameCall, setDeleteCall, setInfoCall, unlinkCall } from "./names";
import { openCall, releaseCall } from "./open";
import { listHoldersCall, lookupCall, readDirCall } from "./read";
import { restoreCall, restoreFolderCall } from "./restore";
import { helloCall, renewCall } from "./session";

/**
 * Every call a client can make. A call that isn't here, or whose definition
 * leaves something out, doesn't compile, so one added to the schema has to
 * be given its role, its limit and the rest. {@link CallDefinition} says what
 * each is.
 */
export const CALLS: CallTable = {
  hello: helloCall,
  renew: renewCall,
  listHolders: listHoldersCall,
  lookup: lookupCall,
  readDir: readDirCall,
  open: openCall,
  release: releaseCall,
  posixRename: posixRenameCall,
  rename: renameCall,
  setDelete: setDeleteCall,
  setInfo: setInfoCall,
  unlink: unlinkCall,
  createFile: createFileCall,
  getExtents: getExtentsCall,
  missingChunks: missingChunksCall,
  commit: commitCall,
  restore: restoreCall,
  restoreFolder: restoreFolderCall,
  listDeleted: listDeletedCall,
  listGenerations: listGenerationsCall,
};

/** The definition of `call`, to be given that call's own value. */
export function definitionOf(call: AnyCall): CallDefinition<CallCase> {
  // TypeScript can't tell that a call's value goes with its own case's entry.
  return CALLS[call.case] as CallDefinition<CallCase>;
}

/** The least {@link Role} `call` needs. */
export function needs(call: AnyCall): Role {
  const { needs: need } = definitionOf(call);
  return typeof need === "function" ? need(call.value) : need;
}

/**
 * The most bytes a message with a `call` may have. `editing` is whether its
 * sender is an Editor with a Session whose sign-in hasn't expired.
 */
export function byteLimit(call: CallCase, editing: boolean): number {
  const { bytes } = CALLS[call];
  return editing ? bytes.editing : bytes.otherwise;
}

/** Whether `reply` is to a call that can move names, so gives the folders it changed. A refusal isn't. */
export function movesNames({ result }: Reply): boolean {
  return result.case !== undefined && result.case !== "error" && CALLS[result.case].movesNames;
}
