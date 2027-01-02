import { create, fromBinary, type MessageInitShape, toBinary } from "@bufbuild/protobuf";
import type { Role } from "../config";
import {
  type ClientMessage,
  ClientMessageSchema,
  Code,
  type Commit,
  type DeletedFile,
  DeletedFileSchema,
  type GetExtentsResultSchema,
  type HistoricGeneration as HistoricGenerationMessage,
  HistoricGenerationSchema,
  Kind,
  type Open,
  type Reply,
  ReplySchema,
  type Restore,
  type RestoreFolder,
  Role as RoleMessage,
  ServerMessageSchema,
} from "../gen/flarefs/v1/flarefs_pb";
import { annotate, type CallCase } from "../tracing";
import { nowNs } from "./alarms";
import { type Attachment, expired, readAttachment } from "./attachment";
import { hello, renew } from "./connect";
import {
  commit,
  type CommitRequest,
  type ContentSince,
  createFile,
  currentOf,
  deletedFiles,
  extentsSince,
  type ExtentsSince,
  generations,
  getExtentsSince,
  getKeptExtents,
  givenBy,
  missingChunks,
  restore,
} from "./content";
import { holders, otherHasHandle } from "./handles";
import { hold } from "./held";
import { byFields, type Deleted, type HistoricGeneration, type Made, sessionBy } from "./history";
import { oversized, type Oversized } from "./limits";
import { loggedExtension } from "./logged-name";
import type { VolumeObject } from "./object";
import { toMessage } from "./push";
import { Refusal } from "./refusal";
import { NEEDS, needs } from "./roles";
import { DELETE, effectiveAccess, READ, toBits, WRITE } from "./share";
import { withinSize } from "./usage";
import {
  entryById,
  type FolderToRestore,
  lookup,
  open,
  type OpenResult,
  posixRename,
  readDir,
  release,
  rename,
  restoreFolder,
  setDelete,
  setInfo,
  unlink,
} from "./volume";

/**
 * The close code for a message over its limit whose ID can't be read, so no
 * Reply could say which call it refuses: "message too big". FlareFS's own
 * clients write the ID first, so never get it.
 */
export const TOO_BIG_CLOSE = 1009;

/**
 * Answers the call in `message`, a binary {@link ClientMessage}.
 *
 * @returns the Reply, for the caller to send, or a promise that settles once
 * the call has been answered, or its WebSocket closed, without the caller.
 */
export function answerCall(object: VolumeObject, ws: WebSocket, message: string | ArrayBuffer): Reply | Promise<void> {
  if (typeof message === "string") {
    return refusal(0n, Code.BAD_MESSAGE, "messages must be binary");
  }
  const attachment = readAttachment(ws);
  if (attachment === null) {
    // Only fetch() accepts WebSockets, and it always attaches one.
    throw new Error("a WebSocket without an attachment");
  }
  const role = attachment.session === null ? null : object.roleNow(attachment);
  const bytes = new Uint8Array(message);
  let read: ReadMessage;
  try {
    read = readMessage(bytes, role === "editor" && !expired(attachment));
  } catch (err) {
    return refusal(0n, Code.BAD_MESSAGE, `undecodable message: ${String(err)}`);
  }
  if (read.kind === "oversized") {
    return refuseOversized(ws, read.over, attachment, role);
  }
  const { call } = read;
  const c = call.call;
  if (c.case !== undefined) {
    annotate({ call: c.case });
  }
  if (c.case === undefined) {
    return refusal(call.id, Code.BAD_MESSAGE, "the message carries no call");
  }
  // Before a Commit is held, or anything is changed or logged (ADR 0053).
  const barred = barredCall(c.case, needs(c), attachment, role);
  if (barred !== null) {
    return refusal(call.id, barred.code, barred.message);
  }
  if (c.case === "hello") {
    return hello(object, ws, call.id, c.value, attachment);
  }
  if (attachment.session === null) {
    // barredCall has refused every other call by now, which TypeScript can't tell.
    return refusal(call.id, Code.NO_SESSION, NO_SESSION_DETAIL);
  }
  if (c.case === "renew") {
    return renew(object, ws, call.id, c.value.credential);
  }
  const { id } = call;
  const { session } = attachment;
  const { sql } = object.ctx.storage;
  const now = nowNs();
  try {
    if (c.case === "commit" && c.value.awaitChunks) {
      const held = hold(object, ws, id, commitRequest(c.value, session));
      if (held !== null) {
        return held;
      }
    }
    if (c.case === "restore") {
      return answerRestore(object, id, c.value, attachment, session, now);
    }
    if (c.case === "restoreFolder") {
      return answerRestoreFolder(object, id, c.value, attachment, session, now);
    }
    // Each call is one transaction, so a refusal part-way leaves nothing behind.
    return object.ctx.storage.transactionSync((): Reply => {
      switch (c.case) {
        case "lookup": {
          const result = lookup(sql, c.value.path);
          return create(ReplySchema, {
            id,
            result: {
              case: "lookup",
              value: { entry: toMessage(result.entry), folders: result.folders.map(BigInt) },
            },
          });
        }
        case "readDir": {
          const entries = readDir(sql, toId(c.value.folder));
          return create(ReplySchema, {
            id,
            result: { case: "readDir", value: { entries: entries.map(toMessage) } },
          });
        }
        case "open": {
          const { path, disposition, want, attributes, posix } = c.value;
          const result = open(
            sql,
            {
              session,
              path,
              disposition,
              want,
              attributes,
              access: toBits(c.value.access),
              share: toBits(c.value.share),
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
                extents: openedExtents(sql, c.value, result),
              },
            },
          });
        }
        case "setInfo": {
          const { attributes, createdNs, writtenNs, changedNs } = c.value;
          const entry = setInfo(
            sql,
            { id: toId(c.value.id), attributes, createdNs, writtenNs, changedNs },
            now,
          );
          return create(ReplySchema, { id, result: { case: "setInfo", value: toMessage(entry) } });
        }
        case "release": {
          // No Handle has an ID beyond a safe number, and releasing one
          // that doesn't exist does nothing.
          if (c.value.handle <= BigInt(Number.MAX_SAFE_INTEGER)) {
            release(sql, session, Number(c.value.handle), now);
          }
          return create(ReplySchema, { id, result: { case: "release", value: {} } });
        }
        case "setDelete": {
          const entry = setDelete(
            sql,
            {
              session,
              id: toId(c.value.id),
              handle: toHandle(c.value.handle),
              deletePending: c.value.deletePending,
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
        }
        case "rename": {
          const { moved, replaced } = rename(
            sql,
            {
              session,
              id: toId(c.value.id),
              handle: toHandle(c.value.handle),
              to: c.value.to,
              replace: c.value.replace,
            },
            now,
          );
          return create(ReplySchema, {
            id,
            result: { case: "rename", value: toMessage(moved) },
            removed: BigInt(replaced ?? 0),
          });
        }
        case "posixRename": {
          const { moved, replaced } = posixRename(
            sql,
            {
              session,
              folder: toId(c.value.folder),
              name: c.value.name,
              toFolder: toId(c.value.toFolder),
              toName: c.value.toName,
            },
            now,
          );
          return create(ReplySchema, {
            id,
            result: { case: "posixRename", value: toMessage(moved) },
            removed: BigInt(replaced ?? 0),
          });
        }
        case "unlink": {
          const removed = unlink(
            sql,
            {
              session,
              folder: toId(c.value.folder),
              name: c.value.name,
              isFolder: c.value.isFolder,
            },
            now,
          );
          return create(ReplySchema, { id, result: { case: "unlink", value: {} }, removed: BigInt(removed) });
        }
        case "getExtents": {
          const content: ContentSince =
            c.value.fromGeneration === 0n && c.value.fromId === 0n
              ? getExtentsSince(sql, toId(c.value.id), toCount(c.value.sinceGeneration, "Generation"))
              : {
                  kind: "whole",
                  ...getKeptExtents(sql, toId(c.value.id), toId(c.value.fromId), toCount(c.value.fromGeneration, "Generation")),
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
        }
        case "missingChunks": {
          const missing = missingChunks(sql, c.value.hashes);
          return create(ReplySchema, { id, result: { case: "missingChunks", value: { missing } } });
        }
        case "commit": {
          const request = commitRequest(c.value, session);
          const entry = withinSize(sql, attachment.size, () => commit(sql, request, now));
          object.gcMark?.note(givenBy(request));
          return create(ReplySchema, { id, result: { case: "commit", value: toMessage(entry) } });
        }
        case "createFile": {
          const { path, extents, writtenNs, changedNs, createdNs } = c.value;
          const request = { session, path, size: toCount(c.value.size, "size"), extents, writtenNs, changedNs, createdNs };
          const entry = withinSize(sql, attachment.size, () => createFile(sql, request, now));
          object.gcMark?.note(extents);
          return create(ReplySchema, { id, result: { case: "createFile", value: toMessage(entry) } });
        }
        case "listGenerations": {
          const kept = generations(sql, toId(c.value.id));
          const current = currentOf(sql, toId(c.value.id));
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
        }
        case "listDeleted": {
          const page = deletedFiles(sql, {
            prefix: c.value.path,
            limit: c.value.limit,
            afterDeletedNs: c.value.afterDeletedNs,
            afterId: toCount(c.value.afterId, "ID"),
            folders: c.value.folders,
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
        }
        case "listHolders": {
          const file = entryById(sql, toId(c.value.id));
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
        }
        default: {
          const unhandled: never = c;
          return refusal(id, Code.UNIMPLEMENTED, `unhandled call ${String(unhandled)}`);
        }
      }
    });
  } catch (err) {
    if (err instanceof Refusal) {
      return refusal(id, err.code, err.message);
    }
    throw err;
  }
}

/**
 * Makes a kept Generation a file's next one, in one transaction, and logs
 * who restored what once it's done. The line gives the file's ID and only
 * the extension of its name, as logs can be exported and kept elsewhere.
 */
function answerRestore(object: VolumeObject, id: bigint, call: Restore, attachment: Attachment, session: string, now: bigint): Reply {
  const { sql } = object.ctx.storage;
  const request = {
    session,
    id: toId(call.id),
    handle: toHandle(call.handle),
    baseGeneration: toCount(call.baseGeneration, "base Generation"),
    historyId: toId(call.historyId),
    fromId: toId(call.fromId),
    fromGeneration: toCount(call.fromGeneration, "Generation"),
    created: call.created,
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
}

/**
 * Makes a deleted folder again, or the folders missing from a path, in
 * one transaction, and logs who restored each whose delete was recorded
 * once it's done. The lines give the folders' IDs, and nothing of their
 * names, as {@link answerRestore}'s doesn't. `asked` is whether it's the folder
 * the call named, rather than one on the way to what's being restored.
 */
function answerRestoreFolder(object: VolumeObject, id: bigint, call: RestoreFolder, attachment: Attachment, session: string, now: bigint): Reply {
  const { sql } = object.ctx.storage;
  const deleted = toId(call.id);
  if (deleted !== 0 && call.path.length > 0) {
    throw new Refusal(Code.INVALID_ARGUMENT, "give a deleted folder's ID or a path, not both");
  }
  const folder: FolderToRestore = deleted === 0 ? { kind: "missing", path: call.path } : { kind: "deleted", id: deleted };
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
}

/**
 * Decodes a {@link ClientMessage}, dropping fields this server doesn't know:
 * it never sends a client's message on, and a held Commit keeps its extents
 * for up to `COMMIT_HOLD_MS`, so unknown fields on them would cost
 * memory `MAX_HELD_EXTENTS` doesn't count.
 *
 * @throws Error if `bytes` isn't a ClientMessage.
 */
export function decodeClientMessage(bytes: Uint8Array): ClientMessage {
  return fromBinary(ClientMessageSchema, bytes, { readUnknownFields: false });
}

/** A client's message as {@link readMessage} reads it. */
type ReadMessage = { readonly kind: "decoded"; readonly call: ClientMessage } | { readonly kind: "oversized"; readonly over: Oversized };

/**
 * Decodes a {@link ClientMessage} if it's within the limits for its sender,
 * as {@link oversized} says.
 *
 * @throws Error if `bytes` isn't a ClientMessage.
 */
function readMessage(bytes: Uint8Array, editing: boolean): ReadMessage {
  const over = oversized(bytes, editing);
  return over === null ? { kind: "decoded", call: decodeClientMessage(bytes) } : { kind: "oversized", over };
}

/**
 * Converts a Commit from the wire into what {@link commit} takes.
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

/** Records why `reply` refuses its call, if it does, on the call's span. */
export function annotateRefusal(reply: Reply): void {
  if (reply.result.case === "error") {
    annotate({ refusal: reply.result.value.code });
  }
}

/** Sends `reply` on `ws`, unless the WebSocket is closing. */
export function sendReply(ws: WebSocket, reply: Reply): void {
  try {
    ws.send(toBinary(ServerMessageSchema, create(ServerMessageSchema, { kind: { case: "reply", value: reply } })));
  } catch {
    // The WebSocket is closing; its close handler ends its Session.
  }
}

/** The Reply that refuses call `id` with `code`, and `detail` for people to read. */
export function refusal(id: bigint, code: Code, detail: string): Reply {
  return create(ReplySchema, { id, result: { case: "error", value: { code, detail } } });
}

/** The detail of a call refused as it needs an Editor and the Principal's role is `role`, `null` if the object can't tell. */
export function editorOnly(role: "viewer" | null): string {
  return role === null
    ? "the server can't read its config, so can't tell whether you may do this: try again later"
    : "you're a Viewer of this Volume, so you can only read its current content";
}

/** `role` as it's sent, unspecified if the object can't tell. */
export function toRoleMessage(role: Role | null): RoleMessage {
  switch (role) {
    case "editor":
      return RoleMessage.EDITOR;
    case "viewer":
      return RoleMessage.VIEWER;
    case null:
      return RoleMessage.UNSPECIFIED;
    default:
      return role satisfies never;
  }
}

/** The detail of a call refused with CODE_NO_SESSION. */
const NO_SESSION_DETAIL = "the Session's first call must be Hello";

/** The detail of a call refused with CODE_SIGN_IN_EXPIRED. */
export const SIGN_IN_EXPIRED_DETAIL = "the sign-in's token has expired: renew it, then send the call again";

/**
 * Why a `call` that needs the role `need` is refused whatever it asks for,
 * from a WebSocket with `attachment` whose Principal's role is `role`, or
 * `null` if it isn't.
 */
function barredCall(call: CallCase, need: Role, attachment: Attachment, role: Role | null): Refusal | null {
  if (call === "hello") {
    return attachment.session === null ? null : new Refusal(Code.SESSION_EXISTS, "this WebSocket already has a Session");
  }
  if (attachment.session === null) {
    return new Refusal(Code.NO_SESSION, NO_SESSION_DETAIL);
  }
  if (call === "renew") {
    return null;
  }
  // Only a Session that renews gets here expired (ADR 0041). A Release is
  // answered all the same: it only gives up the Session's own Handle, and
  // refused, it would leave a closed file locked once the Session renews.
  if (expired(attachment) && call !== "release") {
    return new Refusal(Code.SIGN_IN_EXPIRED, SIGN_IN_EXPIRED_DETAIL);
  }
  return role !== "editor" && need === "editor" ? new Refusal(Code.ACCESS_DENIED, editorOnly(role)) : null;
}

/**
 * Refuses a message over its limit, which wasn't decoded: as its call is
 * refused from this sender whatever its size, or else for its size. If its ID
 * can't be read, it closes the WebSocket instead, with
 * {@link TOO_BIG_CLOSE}.
 */
function refuseOversized(ws: WebSocket, { id, call, code, detail }: Oversized, attachment: Attachment, role: Role | null): Reply | Promise<void> {
  if (call !== null) {
    annotate({ call });
  }
  if (id === null) {
    ws.close(TOO_BIG_CLOSE, detail);
    return Promise.resolve();
  }
  // What an Open or a GetExtents needs depends on what it asks for, which
  // hasn't been read, so its size is what it's refused for.
  const barred = call === null ? null : barredCall(call, NEEDS[call] === "editor" ? "editor" : "viewer", attachment, role);
  return refusal(id, barred?.code ?? code, barred?.message ?? detail);
}

/**
 * The replies to calls that can add a name to a folder or take one from
 * it: a Release can remove a file Delete pending. Others, such as a
 * Commit, read nothing back for `changedFolders`.
 */
export const NAMING_CALLS: ReadonlySet<Reply["result"]["case"]> = new Set([
  "open",
  "createFile",
  "unlink",
  "rename",
  "posixRename",
  "release",
  "restoreFolder",
]);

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

/** The fields of a GetExtentsResult that hold a file's extents, whole or as a delta. */
function listFields(content: ExtentsSince): MessageInitShape<typeof GetExtentsResultSchema> {
  const fields = { generation: BigInt(content.generation), size: BigInt(content.size) };
  if (content.kind === "whole") {
    return { ...fields, extents: content.extents };
  }
  const { splices, extents } = content.delta;
  return { ...fields, delta: { splices: splices.map((splice) => ({ ...splice, insert: [...splice.insert] })), extents } };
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

/** The fields of a GetExtentsResult that say when its Generation became the file's content, and who made it. */
function madeFields(made: Made): { becameNs?: bigint; principal?: string; device?: string; machine?: string } {
  return { ...(made.becameNs === null ? {} : { becameNs: made.becameNs }), ...byFields(made.by) };
}

/**
 * Converts an ID from the wire. One beyond what a number holds safely can't
 * name anything, since IDs count up from 1.
 */
function toId(id: bigint): number {
  if (id > BigInt(Number.MAX_SAFE_INTEGER)) {
    throw new Refusal(Code.NOT_FOUND, `no file or folder has ID ${id.toString()}`);
  }
  return Number(id);
}

/** Converts a Handle ID from the wire, as {@link toId} does a file's. */
function toHandle(handle: bigint): number {
  if (handle > BigInt(Number.MAX_SAFE_INTEGER)) {
    throw new Refusal(Code.NO_HANDLE, `no Handle has ID ${handle.toString()}`);
  }
  return Number(handle);
}

/**
 * Converts a Generation or a size from the wire. Neither gets beyond what a
 * number holds safely: a Volume would run out of storage first.
 */
function toCount(value: bigint, what: string): number {
  if (value > BigInt(Number.MAX_SAFE_INTEGER)) {
    throw new Refusal(Code.INVALID_ARGUMENT, `the ${what} ${value.toString()} is out of range`);
  }
  return Number(value);
}

/** The Access message for `bits`, the inverse of {@link toBits}. */
function fromBits(bits: number): { read: boolean; write: boolean; delete: boolean } {
  return { read: (bits & READ) !== 0, write: (bits & WRITE) !== 0, delete: (bits & DELETE) !== 0 };
}
