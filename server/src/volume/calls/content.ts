import { create } from "@bufbuild/protobuf";
import type { Role } from "../../config";
import { type GetExtents, ReplySchema } from "../../gen/flarefs/v1/flarefs_pb";
import { type ContentSince, createFile, getExtentsSince, getKeptExtents, MAX_EXTENTS, missingChunks } from "../content";
import { byFields, type Made } from "../history";
import { toMessage } from "../push";
import { withinSize } from "../usage";
import { EXTENT_BYTES, HASH_BYTES, longFromEditor, SMALL_CALL } from "./bytes";
import type { CallDefinition } from "./definition";
import { listFields, toCount, toId } from "./wire";

/** Reads a file's current content, or a Generation its history keeps. */
export const getExtentsCall: CallDefinition<"getExtents"> = {
  needs: extentsNeed,
  bytes: SMALL_CALL,
  movesNames: false,
  runs: "in a transaction",
  answer({ id, sql, role }, value) {
    const content: ContentSince =
      value.fromGeneration === 0n && value.fromId === 0n
        ? getExtentsSince(sql, toId(value.id), toCount(value.sinceGeneration, "Generation"))
        : {
            kind: "whole",
            ...getKeptExtents(sql, toId(value.id), toId(value.fromId), toCount(value.fromGeneration, "Generation")),
          };
    return create(ReplySchema, {
      id,
      result: {
        case: "getExtents",
        value: {
          ...listFields(content),
          // Only an Editor is told who saved a file (ADR 0053).
          ...(role === "editor" ? madeFields(content.made) : {}),
        },
      },
    });
  },
};

/** Says which chunks the Volume lacks. It's only of use before an upload, and would tell a Viewer which content the Volume holds. */
export const missingChunksCall: CallDefinition<"missingChunks"> = {
  needs: "editor",
  bytes: longFromEditor(MAX_EXTENTS * HASH_BYTES),
  movesNames: false,
  runs: "in a transaction",
  answer({ id, sql }, value) {
    const missing = missingChunks(sql, value.hashes);
    return create(ReplySchema, { id, result: { case: "missingChunks", value: { missing } } });
  },
};

/** Creates a file with its content (ADR 0050). */
export const createFileCall: CallDefinition<"createFile"> = {
  needs: "editor",
  bytes: longFromEditor(MAX_EXTENTS * EXTENT_BYTES),
  movesNames: true,
  runs: "in a transaction",
  answer({ object, id, sql, session, attachment, now }, value) {
    const { path, extents, writtenNs, changedNs, createdNs } = value;
    const request = { session, path, size: toCount(value.size, "size"), extents, writtenNs, changedNs, createdNs };
    const entry = object.background.referencing((referenced) =>
      withinSize(sql, attachment.size, () => createFile(sql, request, now, referenced)),
    );
    return create(ReplySchema, { id, result: { case: "createFile", value: toMessage(entry) } });
  },
};

/** Naming a Generation, by either field, reads the history, even if it's the current one. */
function extentsNeed(call: GetExtents): Role {
  return call.fromId === 0n && call.fromGeneration === 0n ? "viewer" : "editor";
}

/** The fields of a GetExtentsResult that say when its Generation became the file's content, and who made it. */
function madeFields(made: Made): { becameNs?: bigint; principal?: string; device?: string; machine?: string } {
  return { ...(made.becameNs === null ? {} : { becameNs: made.becameNs }), ...byFields(made.by) };
}
