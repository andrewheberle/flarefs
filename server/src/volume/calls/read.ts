import { create } from "@bufbuild/protobuf";
import { ReplySchema } from "../../gen/flarefs/v1/flarefs_pb";
import { holders } from "../handles";
import { toMessage } from "../push";
import { DELETE, READ, WRITE } from "../share";
import { entryById, lookup, readDir } from "../volume";
import { SMALL_CALL } from "./bytes";
import type { CallDefinition } from "./definition";
import { toId } from "./wire";

/** Finds a path. */
export const lookupCall: CallDefinition<"lookup"> = {
  needs: "viewer",
  bytes: SMALL_CALL,
  movesNames: false,
  runs: "in a transaction",
  answer({ id, sql }, value) {
    const result = lookup(sql, value.path);
    return create(ReplySchema, {
      id,
      result: {
        case: "lookup",
        value: { entry: toMessage(result.entry), folders: result.folders.map(BigInt) },
      },
    });
  },
};

/** Lists a folder. */
export const readDirCall: CallDefinition<"readDir"> = {
  needs: "viewer",
  bytes: SMALL_CALL,
  movesNames: false,
  runs: "in a transaction",
  answer({ id, sql }, value) {
    const entries = readDir(sql, toId(value.folder));
    return create(ReplySchema, {
      id,
      result: { case: "readDir", value: { entries: entries.map(toMessage) } },
    });
  },
};

/** Lists who has a file open. */
export const listHoldersCall: CallDefinition<"listHolders"> = {
  needs: "viewer",
  bytes: SMALL_CALL,
  movesNames: false,
  runs: "in a transaction",
  answer({ id, sql }, value) {
    const file = entryById(sql, toId(value.id));
    return create(ReplySchema, {
      id,
      result: {
        case: "listHolders",
        value: {
          holders: holders(sql, file.id).map((h) => ({
            principal: h.principal,
            machine: h.machine,
            access: fromBits(h.access),
            share: fromBits(h.share),
          })),
        },
      },
    });
  },
};

/** The Access message for `bits`, the inverse of {@link toBits}. */
function fromBits(bits: number): { read: boolean; write: boolean; delete: boolean } {
  return { read: (bits & READ) !== 0, write: (bits & WRITE) !== 0, delete: (bits & DELETE) !== 0 };
}
