import { create, type MessageInitShape, toBinary } from "@bufbuild/protobuf";
import {
  ChangeKind,
  type ChangeSchema,
  type Entry as EntryMessage,
  EntrySchema,
  Kind,
  ServerMessageSchema,
} from "../gen/flarefs/v1/flarefs_pb";
import { TUNNEL_CLEAR_MS, wake } from "./alarms";
import { abandoned, type Attachment, expired, readAttachment } from "./attachment";
import { type Change, changesBetween, changesSince, lastSeq } from "./changes";
import { EXPIRED_CLOSE, shut } from "./connect";
import type { VolumeObject } from "./object";
import { lostChunks, MAX_LOST_PUSHED, type RunReport } from "./sweep";
import { usedSpace } from "./usage";
import { entriesById, type Entry, folderEntry } from "./volume";

/**
 * Sends the changes after `since` to every Session's WebSocket except
 * `except`'s, in one Changes message, each with the file's entry as it is
 * now where {@link pushedEntry} gives one. It reaches hibernating
 * WebSockets too, since getWebSockets() lists them. If the Used space
 * has changed, it first tells every Session, `except`'s too
 * ({@link pushUsage}).
 */
export function push(object: VolumeObject, since: number, except: string | null): void {
  const sql = object.ctx.storage.sql;
  // Before the Used space is read, as ending them can release Handles
  // that free space.
  shutExpired(object, except);
  pushUsage(object);
  const changes = changesSince(sql, since);
  if (changes.length === 0) {
    return;
  }
  if (!object.clearing && changes.some(({ kind }) => LEAVES_NAME.has(kind))) {
    object.clearing = true;
    wake(object, Date.now() + TUNNEL_CLEAR_MS).catch((err: unknown) => {
      // The next name left tries again.
      object.clearing = false;
      console.error({ message: "scheduling the clearing of names left", error: err instanceof Error ? err.message : String(err) });
    });
  }
  const message = changesMessage(changeMessages(sql, changes));
  for (const ws of object.ctx.getWebSockets()) {
    const attachment = readAttachment(ws);
    const session = attachment?.session;
    if (attachment === null || session == null || session === except) {
      continue;
    }
    if (expired(attachment)) {
      if (!attachment.renews) {
        shut(object, ws, attachment, EXPIRED_CLOSE, "the sign-in's token expired: reconnect with a renewed one");
      } else {
        // Withheld until it renews (ADR 0041), from the first change, as
        // `since` is 0 once trimming has emptied the log. The earliest
        // boundary wins: ending another Session above pushes its own
        // changes first, in a push nested in this one, which sets a later
        // boundary than this push's.
        const boundary = (changes[0]?.seq ?? since + 1) - 1;
        if (attachment.withheldSince === null || boundary < attachment.withheldSince) {
          ws.serializeAttachment({ ...attachment, withheldSince: boundary } satisfies Attachment);
        }
      }
      continue;
    }
    try {
      ws.send(message);
    } catch {
      // The WebSocket is closing; its close handler ends its Session.
    }
  }
}

/**
 * Ends the Sessions whose token has expired, but `except`'s, which the
 * caller is already ending, and those that renew (ADR 0041), unless their
 * Grant must have expired unused ({@link abandoned}). A push is the first
 * after expiry for every Session it would reach, so each ends then, as
 * {@link expired} says.
 */
function shutExpired(object: VolumeObject, except: string | null): void {
  const due = object.ctx.getWebSockets().flatMap((ws) => {
    const attachment = readAttachment(ws);
    return attachment?.session != null && attachment.session !== except && expired(attachment) && (!attachment.renews || abandoned(attachment))
      ? [{ ws, attachment }]
      : [];
  });
  for (const { ws, attachment } of due) {
    // An earlier one's push may have ended it already.
    const current = readAttachment(ws) ?? attachment;
    if (current.session !== null) {
      shut(object, ws, current, EXPIRED_CLOSE, "the sign-in's token expired: reconnect with a renewed one");
    }
  }
}

/**
 * Sends every Session a Usage message if the Used space has changed since
 * they were last told (ADR 0037), each with its own Volume size, as a
 * Session opened before a deploy keeps the size it had.
 */
function pushUsage(object: VolumeObject): void {
  const used = usedSpace(object.ctx.storage.sql);
  if (used === object.toldUsed) {
    return;
  }
  object.toldUsed = used;
  for (const ws of object.ctx.getWebSockets()) {
    const attachment = readAttachment(ws);
    if (attachment?.session == null || expired(attachment)) {
      continue;
    }
    try {
      ws.send(
        toBinary(ServerMessageSchema, create(ServerMessageSchema, { kind: { case: "usage", value: usage(attachment.size, used) } })),
      );
    } catch {
      // The WebSocket is closing; its close handler ends its Session.
    }
  }
}

/**
 * Sends every Editor's Session the chunks that are lost after a garbage
 * collection run, so a client that holds any uploads them (ADR 0030). A
 * Viewer's isn't sent them, as it can't upload one, and with an earlier
 * Generation's hash could read it once another client has (ADR 0053).
 * Nothing is sent if none are, nor if more are than {@link MAX_LOST_PUSHED}, when the
 * Volume needs a restore from a Backup instead, which it logs. Nothing
 * records which Sessions were sent the list: the next run sends it again.
 */
export function pushLost(object: VolumeObject, report: RunReport): void {
  if (report.lost === 0) {
    return;
  }
  const volume = object.ctx.id.name ?? object.ctx.id.toString();
  const hashes = lostChunks(object.ctx.storage.sql);
  if (hashes === null) {
    console.error({
      message: "too many chunks are lost to heal from clients: restore them from a Backup",
      volume,
      lost: report.lost,
      limit: MAX_LOST_PUSHED,
    });
    return;
  }
  if (hashes.length === 0) {
    return;
  }
  const message = toBinary(
    ServerMessageSchema,
    create(ServerMessageSchema, { kind: { case: "lostChunks", value: { hashes } } }),
  );
  let sessions = 0;
  for (const ws of object.ctx.getWebSockets()) {
    const attachment = readAttachment(ws);
    if (attachment?.session == null || expired(attachment) || object.roleNow(attachment) !== "editor") {
      continue;
    }
    try {
      ws.send(message);
      sessions++;
    } catch {
      // The WebSocket is closing; its close handler ends its Session.
    }
  }
  console.log({ message: "asked Sessions to upload lost chunks", volume, chunks: hashes.length, sessions });
}

/** A change as it's sent. */
export type ChangeMessage = MessageInitShape<typeof ChangeSchema>;

/**
 * `changes` as they're sent, each with the file's entry as it is now where
 * {@link pushedEntry} gives one, and its folder's where {@link pushedFolder}
 * does. The entries and folders are read with one query.
 */
export function changeMessages(sql: SqlStorage, changes: readonly Change[]): ChangeMessage[] {
  const entries = entriesById(
    sql,
    changes.flatMap((c) => [...(WITH_ENTRY.has(c.kind) ? [c.ino] : []), ...(IN_FOLDER.has(c.kind) && c.parent !== 0 ? [c.parent] : [])]),
  );
  return changes.map((c) => ({
    seq: BigInt(c.seq),
    id: BigInt(c.ino),
    parent: BigInt(c.parent),
    kind: c.kind,
    entry: pushedEntry(c, entries),
    folder: pushedFolder(c, entries),
  }));
}

/** The Changes message for `changes`. */
function changesMessage(changes: ChangeMessage[]): Uint8Array {
  return toBinary(ServerMessageSchema, create(ServerMessageSchema, { kind: { case: "changes", value: { changes } } }));
}

/** Sends `ws` a Changes message for `changes`, if there are any. */
export function sendChanges(ws: WebSocket, changes: ChangeMessage[]): void {
  if (changes.length === 0) {
    return;
  }
  try {
    ws.send(changesMessage(changes));
  } catch {
    // The WebSocket is closing; its close handler ends its Session.
  }
}

/** Sends `ws` the changes after `seq` up to `to`, or returns `false` if the log no longer holds them all. */
export function sendSlice(sql: SqlStorage, ws: WebSocket, seq: number, to: number): boolean {
  const changes = changesBetween(sql, seq, to);
  if (changes === null) {
    return false;
  }
  sendChanges(ws, changeMessages(sql, changes));
  return true;
}

/** The Usage fields for a Session whose Volume size is `size`, with `used` bytes used. */
export function usage(size: number | null, used: number): { size?: bigint; used: bigint } {
  return size === null ? { used: BigInt(used) } : { size: BigInt(size), used: BigInt(used) };
}

/** The kinds of change in which a file leaves its name, which `tunnels` records (history.ts). A folder's are the same, and only cost an alarm that finds nothing. */
const LEAVES_NAME: ReadonlySet<ChangeKind> = new Set([ChangeKind.RENAMED_FROM, ChangeKind.UNLINKED]);

/** The kinds of change pushed with the file's entry, when it still has a name. */
const WITH_ENTRY: ReadonlySet<ChangeKind> = new Set([
  ChangeKind.CREATED,
  ChangeKind.INFO,
  ChangeKind.RENAMED_TO,
  ChangeKind.CONTENT,
]);

/**
 * The entry to push with a change: the file as it is now, so other Sessions
 * can update their caches rather than ask again. There's none for a removal,
 * or for a file without a name by now. `entries` holds those read for this
 * push.
 */
function pushedEntry(change: Change, entries: ReadonlyMap<number, Entry>): EntryMessage | undefined {
  const entry = WITH_ENTRY.has(change.kind) ? entries.get(change.ino) : undefined;
  return entry === undefined || entry.name === "" ? undefined : toMessage(entry);
}

/** The kinds of change that add a name to their folder or take one from it, which moves its times. */
const IN_FOLDER: ReadonlySet<ChangeKind> = new Set([
  ChangeKind.CREATED,
  ChangeKind.RENAMED_FROM,
  ChangeKind.RENAMED_TO,
  ChangeKind.UNLINKED,
]);

/**
 * The folder to push with a change that added a name to it or took one
 * from it, as it is now (#406). `entries` holds those read for this push.
 */
function pushedFolder(change: Change, entries: ReadonlyMap<number, Entry>): EntryMessage | undefined {
  const folder = IN_FOLDER.has(change.kind) ? entries.get(change.parent) : undefined;
  return folder?.kind === Kind.FOLDER ? toMessage(folder) : undefined;
}

/**
 * The folders the changes after `since` added a name to or took one from,
 * as they are now, for the reply to the call that made them: the Session
 * isn't pushed its own changes (#406). A call that changed nothing reads
 * no rows.
 */
export function changedFolders(sql: SqlStorage, since: number): EntryMessage[] {
  if (lastSeq(sql) === since) {
    return [];
  }
  const parents = new Set(changesSince(sql, since).flatMap((c) => (IN_FOLDER.has(c.kind) && c.parent !== 0 ? [c.parent] : [])));
  return [...parents].flatMap((parent) => {
    const folder = folderEntry(sql, parent);
    return folder === null ? [] : [toMessage(folder)];
  });
}

/** Converts a file or folder's {@link Entry} to its message. */
export function toMessage(entry: Entry): EntryMessage {
  return create(EntrySchema, {
    id: BigInt(entry.id),
    parent: BigInt(entry.parent),
    name: entry.name,
    kind: entry.kind,
    size: BigInt(entry.size),
    generation: BigInt(entry.generation),
    attributes: entry.attributes,
    createdNs: entry.createdNs,
    writtenNs: entry.writtenNs,
    changedNs: entry.changedNs,
    deletePending: entry.deletePending,
  });
}
