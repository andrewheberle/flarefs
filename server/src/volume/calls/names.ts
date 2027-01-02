import { create } from "@bufbuild/protobuf";
import { ReplySchema } from "../../gen/flarefs/v1/flarefs_pb";
import { otherHasHandle } from "../handles";
import { toMessage } from "../push";
import { posixRename, rename, setDelete, setInfo, unlink } from "../volume";
import { SMALL_CALL } from "./bytes";
import type { CallDefinition } from "./definition";
import { toHandle, toId } from "./wire";

/** Sets a file or folder's attributes and times. */
export const setInfoCall: CallDefinition<"setInfo"> = {
  needs: "editor",
  bytes: SMALL_CALL,
  movesNames: false,
  runs: "in a transaction",
  answer({ id, sql, now }, value) {
    const { attributes, createdNs, writtenNs, changedNs } = value;
    const entry = setInfo(
      sql,
      { id: toId(value.id), attributes, createdNs, writtenNs, changedNs },
      now,
    );
    return create(ReplySchema, { id, result: { case: "setInfo", value: toMessage(entry) } });
  },
};

/** Marks a file or folder Delete pending, or unmarks it. Its name stays until the last Handle is released. */
export const setDeleteCall: CallDefinition<"setDelete"> = {
  needs: "editor",
  bytes: SMALL_CALL,
  movesNames: false,
  runs: "in a transaction",
  answer({ id, sql, session, now }, value) {
    const entry = setDelete(
      sql,
      {
        session,
        id: toId(value.id),
        handle: toHandle(value.handle),
        deletePending: value.deletePending,
      },
      now,
    );
    // While it's marked no other Session can open it, so the answer
    // holds until this Session unmarks it or releases its last Handle.
    return create(ReplySchema, {
      id,
      result: { case: "setDelete", value: toMessage(entry) },
      soleHolder: entry.deletePending && !otherHasHandle(sql, session, entry.id),
    });
  },
};

/** Renames or moves what a Handle has open, as Windows does. */
export const renameCall: CallDefinition<"rename"> = {
  needs: "editor",
  bytes: SMALL_CALL,
  movesNames: true,
  runs: "in a transaction",
  answer({ id, sql, session, now }, value) {
    const { moved, replaced } = rename(
      sql,
      {
        session,
        id: toId(value.id),
        handle: toHandle(value.handle),
        to: value.to,
        replace: value.replace,
      },
      now,
    );
    return create(ReplySchema, {
      id,
      result: { case: "rename", value: toMessage(moved) },
      removed: BigInt(replaced ?? 0),
    });
  },
};

/** Renames or moves a name, as POSIX does. */
export const posixRenameCall: CallDefinition<"posixRename"> = {
  needs: "editor",
  bytes: SMALL_CALL,
  movesNames: true,
  runs: "in a transaction",
  answer({ id, sql, session, now }, value) {
    const { moved, replaced } = posixRename(
      sql,
      {
        session,
        folder: toId(value.folder),
        name: value.name,
        toFolder: toId(value.toFolder),
        toName: value.toName,
      },
      now,
    );
    return create(ReplySchema, {
      id,
      result: { case: "posixRename", value: toMessage(moved) },
      removed: BigInt(replaced ?? 0),
    });
  },
};

/** Removes a name, as POSIX does. */
export const unlinkCall: CallDefinition<"unlink"> = {
  needs: "editor",
  bytes: SMALL_CALL,
  movesNames: true,
  runs: "in a transaction",
  answer({ id, sql, session, now }, value) {
    const removed = unlink(
      sql,
      {
        session,
        folder: toId(value.folder),
        name: value.name,
        isFolder: value.isFolder,
      },
      now,
    );
    return create(ReplySchema, { id, result: { case: "unlink", value: {} }, removed: BigInt(removed) });
  },
};
