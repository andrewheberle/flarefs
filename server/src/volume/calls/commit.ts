import type { Commit } from "../../gen/flarefs/v1/flarefs_pb";
import { applyCommit, holdCommit } from "../commit";
import { type CommitRequest, MAX_EXTENTS } from "../content";
import { EXTENT_BYTES, HASH_BYTES, longFromEditor } from "./bytes";
import type { CallDefinition } from "./definition";
import { toCount, toHandle, toId } from "./wire";

/**
 * Makes new content a file's next Generation. It can be held until its
 * chunks arrive (ADR 0021), so its transaction may come long after the call.
 */
export const commitCall: CallDefinition<"commit"> = {
  needs: "editor",
  // A delta takes no more than its whole list would, or the client sends the list.
  bytes: longFromEditor(MAX_EXTENTS * (EXTENT_BYTES + HASH_BYTES)),
  movesNames: false,
  runs: "its own transaction",
  answer({ object, ws, id, session, attachment }, value) {
    const request = commitRequest(value, session);
    const held = value.awaitChunks ? holdCommit(object, { ws, id, request }) : null;
    return held ?? applyCommit(object, id, request, attachment.size);
  },
};

/**
 * Converts a Commit from the wire into what `commit` takes.
 *
 * @throws {@link Refusal} if an ID or count is out of range.
 */
function commitRequest(call: Commit, session: string): CommitRequest {
  const { writtenNs, changedNs, createdNs, attributes } = call;
  return {
    session,
    id: toId(call.id),
    handle: toHandle(call.handle),
    baseGeneration: toCount(call.baseGeneration, "base Generation"),
    size: toCount(call.size, "size"),
    // As decoded: copying them would cost memory a large file can't spare
    // (the Volume object has 128 MB).
    extents: call.extents,
    ...(call.delta === undefined ? {} : { delta: call.delta }),
    // Only a held Commit's are read (ADR 0022).
    uploading: call.awaitChunks ? call.uploading : [],
    writtenNs,
    changedNs,
    createdNs,
    attributes,
  };
}
