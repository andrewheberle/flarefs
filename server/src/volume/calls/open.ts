import { create, type MessageInitShape } from "@bufbuild/protobuf";
import type { Role } from "../../config";
import { Disposition, type GetExtentsResultSchema, Kind, type Open, ReplySchema } from "../../gen/flarefs/v1/flarefs_pb";
import { extentsSince } from "../content";
import { toMessage } from "../push";
import { DELETE, effectiveAccess, READ, toBits, WRITE } from "../share";
import { open, type OpenResult, release } from "../volume";
import { SMALL_CALL } from "./bytes";
import type { CallDefinition } from "./definition";
import { listFields, toCount } from "./wire";

/** Opens a file or folder, or creates it. */
export const openCall: CallDefinition<"open"> = {
  needs: openNeeds,
  bytes: SMALL_CALL,
  movesNames: true,
  runs: "in a transaction",
  answer({ id, sql, session, role, now }, value) {
    const { path, disposition, want, attributes, posix } = value;
    const result = open(
      sql,
      {
        session,
        path,
        disposition,
        want,
        attributes,
        access: toBits(value.access),
        share: toBits(value.share),
        posix,
        existingOnly: role !== "editor",
      },
      now,
    );
    return create(ReplySchema, {
      id,
      result: {
        case: "open",
        value: {
          entry: toMessage(result.entry),
          created: result.created,
          handle: BigInt(result.handle),
          extents: openedExtents(sql, value, result),
        },
      },
    });
  },
};

/** Gives up a Handle. It's the Session's own, so a Viewer may. */
export const releaseCall: CallDefinition<"release"> = {
  needs: "viewer",
  bytes: SMALL_CALL,
  movesNames: true,
  runs: "in a transaction",
  answer({ id, sql, session, now }, value) {
    // No Handle has an ID beyond a safe number, and releasing one
    // that doesn't exist does nothing.
    if (value.handle <= BigInt(Number.MAX_SAFE_INTEGER)) {
      release(sql, session, Number(value.handle), now);
    }
    return create(ReplySchema, { id, result: { case: "release", value: {} } });
  },
};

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

/**
 * The extents to give with an Open's `result`, in the same transaction, or
 * `undefined` for none: the call doesn't ask for them, asks neither to read
 * nor to write, or didn't open a file that was there as it was.
 */
function openedExtents(sql: SqlStorage, call: Open, { entry, created }: OpenResult): MessageInitShape<typeof GetExtentsResultSchema> | undefined {
  const { extentsSince: since, disposition } = call;
  // Only an overwrite or a supersede implies access that wasn't asked for.
  const overwrote = effectiveAccess(0, disposition) !== 0;
  if (since === undefined || created || overwrote || entry.kind !== Kind.FILE || (toBits(call.access) & (READ | WRITE)) === 0) {
    return undefined;
  }
  return listFields(extentsSince(sql, entry, toCount(since, "Generation")));
}
