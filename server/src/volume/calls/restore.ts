import { create } from "@bufbuild/protobuf";
import { Code, ReplySchema } from "../../gen/flarefs/v1/flarefs_pb";
import { restore } from "../content";
import { sessionBy } from "../history";
import { loggedExtension } from "../logged-name";
import { toMessage } from "../push";
import { Refusal } from "../refusal";
import { withinSize } from "../usage";
import { type FolderToRestore, restoreFolder } from "../volume";
import { SMALL_CALL } from "./bytes";
import type { CallDefinition } from "./definition";
import { toCount, toHandle, toId } from "./wire";

/**
 * Makes a kept Generation a file's next one, in one transaction, and logs
 * who restored what once it's done. The line gives the file's ID and only
 * the extension of its name, as logs can be exported and kept elsewhere.
 */
export const restoreCall: CallDefinition<"restore"> = {
  needs: "editor",
  bytes: SMALL_CALL,
  movesNames: false,
  runs: "its own transaction",
  answer({ object, id, sql, session, attachment, now }, value) {
    const request = {
      session,
      id: toId(value.id),
      handle: toHandle(value.handle),
      baseGeneration: toCount(value.baseGeneration, "base Generation"),
      historyId: toId(value.historyId),
      fromId: toId(value.fromId),
      fromGeneration: toCount(value.fromGeneration, "Generation"),
      created: value.created,
    };
    // Unlike a Commit's, its chunks need no note for a mark in progress: the
    // history it came from still references them, and only a run's last
    // phase expires history.
    const { entry, into, superseded, machine } = object.ctx.storage.transactionSync(() =>
      withinSize(sql, attachment.size, () => restore(sql, request, now)),
    );
    console.log({
      message: "restored a Generation",
      volume: object.ctx.id.name ?? object.ctx.id.toString(),
      principal: attachment.principal,
      device: attachment.device,
      machine,
      into,
      file: entry.id,
      generation: entry.generation,
      superseded,
      from: `${String(request.fromId)}:${String(request.fromGeneration)}`,
      extension: loggedExtension(entry.name),
    });
    return create(ReplySchema, { id, result: { case: "restore", value: toMessage(entry) } });
  },
};

/**
 * Makes a deleted folder again, or the folders missing from a path, in
 * one transaction, and logs who restored each whose delete was recorded
 * once it's done. The lines give the folders' IDs, and nothing of their
 * names, as {@link restoreCall}'s doesn't. `asked` is whether it's the folder
 * the call named, rather than one on the way to what's being restored.
 */
export const restoreFolderCall: CallDefinition<"restoreFolder"> = {
  needs: "editor",
  bytes: SMALL_CALL,
  movesNames: true,
  runs: "its own transaction",
  answer({ object, id, sql, session, attachment, now }, value) {
    const deleted = toId(value.id);
    if (deleted !== 0 && value.path.length > 0) {
      throw new Refusal(Code.INVALID_ARGUMENT, "give a deleted folder's ID or a path, not both");
    }
    const folder: FolderToRestore = deleted === 0 ? { kind: "missing", path: value.path } : { kind: "deleted", id: deleted };
    const made = object.ctx.storage.transactionSync(() => restoreFolder(sql, session, folder, now));
    for (const { entry, from } of made) {
      if (from !== null) {
        console.log({
          message: "restored a folder",
          volume: object.ctx.id.name ?? object.ctx.id.toString(),
          principal: attachment.principal,
          device: attachment.device,
          machine: sessionBy(sql, session).machine,
          folder: entry.id,
          from,
          asked: from === deleted,
        });
      }
    }
    return create(ReplySchema, {
      id,
      result: {
        case: "restoreFolder",
        value: { folders: made.map(({ entry, from }) => ({ entry: toMessage(entry), recorded: from !== null })) },
      },
    });
  },
};
