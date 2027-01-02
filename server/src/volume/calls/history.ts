import { create } from "@bufbuild/protobuf";
import { type DeletedFile, DeletedFileSchema, type HistoricGeneration as HistoricGenerationMessage, HistoricGenerationSchema, ReplySchema } from "../../gen/flarefs/v1/flarefs_pb";
import { currentOf, deletedFiles, generations } from "../content";
import { byFields, type Deleted, type HistoricGeneration } from "../history";
import { SMALL_CALL } from "./bytes";
import type { CallDefinition } from "./definition";
import { toCount, toId } from "./wire";

/** Lists the Generations a file's history keeps. */
export const listGenerationsCall: CallDefinition<"listGenerations"> = {
  needs: "editor",
  bytes: SMALL_CALL,
  movesNames: false,
  runs: "in a transaction",
  answer({ id, sql }, value) {
    const kept = generations(sql, toId(value.id));
    const current = currentOf(sql, toId(value.id));
    return create(ReplySchema, {
      id,
      result: {
        case: "listGenerations",
        value: {
          generations: kept.map(toGenerationMessage),
          ...(current === null ? {} : { current: toGenerationMessage(current) }),
        },
      },
    });
  },
};

/** Lists deleted files and folders. */
export const listDeletedCall: CallDefinition<"listDeleted"> = {
  needs: "editor",
  bytes: SMALL_CALL,
  movesNames: false,
  runs: "in a transaction",
  answer({ id, sql }, value) {
    const page = deletedFiles(sql, {
      prefix: value.path,
      limit: value.limit,
      afterDeletedNs: value.afterDeletedNs,
      afterId: toCount(value.afterId, "ID"),
      folders: value.folders,
    });
    return create(ReplySchema, {
      id,
      result: {
        case: "listDeleted",
        value: {
          files: page.files.map(toDeletedMessage),
          more: page.more,
        },
      },
    });
  },
};

/** Converts a deleted file or folder to its message. */
function toDeletedMessage(d: Deleted): DeletedFile {
  return create(DeletedFileSchema, {
    id: BigInt(d.id),
    path: [...d.path],
    deletedNs: d.deletedNs,
    ...(d.kind === "folder"
      ? { folder: { attributes: d.attributes, createdNs: d.createdNs, writtenNs: d.writtenNs } }
      : { newest: toGenerationMessage(d.newest) }),
    ...byFields(d.deletedBy),
  });
}

/** Converts a Generation a history keeps to its message. */
function toGenerationMessage(g: HistoricGeneration): HistoricGenerationMessage {
  return create(HistoricGenerationSchema, {
    id: BigInt(g.id),
    generation: BigInt(g.generation),
    size: BigInt(g.size),
    createdNs: g.createdNs,
    writtenNs: g.writtenNs,
    changedNs: g.changedNs,
    supersededNs: g.supersededNs,
    ...byFields({ principal: g.principal, device: g.device, machine: g.machine }),
    ...(g.becameNs === null ? {} : { becameNs: g.becameNs }),
    name: g.name,
  });
}
