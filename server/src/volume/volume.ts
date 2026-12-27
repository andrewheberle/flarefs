import { ChangeKind, Code, Disposition, Kind, Want } from "../gen/flarefs/v1/flarefs_pb";
import { recordHistoryChange } from "./changes";
import {
  MADE_BY,
  arrive,
  canReinstate,
  capture,
  depart,
  deletedFolders,
  deletedHistory,
  departFolder,
  departing,
  folderDeletedAt,
  folderReturned,
  forgetNamesLeft,
  heldBesides,
  leave,
  lineageOf,
  pathOf,
  recordNameLeft,
  reinstate,
  returned,
  sessionBy,
  settle,
  UNKNOWN,
  tunneled,
  type ChangedBy,
  type Departure,
  type FolderRecord,
} from "./history";
import { MAX_PATH_LENGTH, nameKey, nameProblem } from "./names";
import {
  addHandle,
  checkShare,
  checkWriter,
  hasHandles,
  keepDeparted,
  keepNameLeft,
  otherDeniesDelete,
  otherHasHandle,
  otherHasHandleInside,
  releaseHandle,
  releaseSessionHandles,
  replaceDeparted,
  requireHandle,
  type Creation,
  type Released,
} from "./handles";
import { Refusal } from "./refusal";
import { ALL, DELETE, WRITE, effectiveAccess, registers } from "./share";
import { addUsed } from "./usage";

/**
 * The Volume's file-system rules, over its SQLite storage. Each function is
 * synchronous, so it runs without interleaving; callers that change anything
 * run it in a transaction, so a refusal part-way leaves nothing behind.
 */

/** The root folder's ID. */
export const ROOT = 1;

/** A file or folder. Times are nanoseconds since the Unix epoch. */
export interface Entry {
  readonly id: number;
  /** 0 for the root, and for a file whose name a POSIX delete removed. */
  readonly parent: number;
  /** Empty for the root, and for a file whose name a POSIX delete removed. */
  readonly name: string;
  readonly kind: Kind.FILE | Kind.FOLDER;
  readonly size: number;
  readonly generation: number;
  readonly attributes: number;
  readonly createdNs: bigint;
  readonly writtenNs: bigint;
  readonly changedNs: bigint;
  /** Marked by a classic delete, to be removed when its last Handle is released. */
  readonly deletePending: boolean;
}

/** Windows attributes a client can set: read-only, hidden, system, archive, temporary, not content indexed. */
export const SETTABLE_ATTRIBUTES = 0x1 | 0x2 | 0x4 | 0x20 | 0x100 | 0x2000;

/** FILE_ATTRIBUTE_ARCHIVE, set on files when they're created or written, as on NTFS. */
export const ARCHIVE = 0x20;

/**
 * FILE_ATTRIBUTE_READONLY. As on NTFS, it stops classic opens that write,
 * overwrite or supersede a file, classic deletes, and replacing renames.
 */
const READONLY = 0x1;

const FILE = 1;
const FOLDER = 2;

/** Selects an {@link Entry}'s columns, from `inodes i` joined to its `dirents d`. */
const ENTRY_COLUMNS = `i.ino, d.parent, d.name, i.type, i.size, i.generation, i.win_attrs,
  CAST(i.btime_ns AS TEXT) AS btime, CAST(i.mtime_ns AS TEXT) AS mtime,
  CAST(i.ctime_ns AS TEXT) AS ctime, i.delete_pending`;

/** The result of {@link lookup}. */
export interface LookupResult {
  readonly entry: Entry;
  /** The IDs of the folders on the path, starting with the root. */
  readonly folders: readonly number[];
}

/**
 * Resolves `path`, one name per level below the root.
 *
 * @throws {@link Refusal} if a name is invalid, a folder on the path is
 * missing or a file, or the last name is missing.
 */
export function lookup(sql: SqlStorage, path: readonly string[]): LookupResult {
  checkPath(path);
  const parent = resolveFolders(sql, path.slice(0, -1));
  const last = path.at(-1);
  if (last === undefined) {
    return { entry: entryById(sql, ROOT), folders: [] };
  }
  const entry = child(sql, parent.id, last);
  if (entry === null) {
    throw new Refusal(Code.NOT_FOUND, `"${last}" doesn't exist`);
  }
  return { entry, folders: parent.folders };
}

/**
 * Lists a folder, ordered by name key.
 *
 * @throws {@link Refusal} if `folder` doesn't exist or is a file.
 */
export function readDir(sql: SqlStorage, folder: number): Entry[] {
  const entry = entryById(sql, folder);
  if (entry.kind !== Kind.FOLDER) {
    throw new Refusal(Code.NOT_A_FOLDER, `${String(folder)} is a file`);
  }
  return sql
    .exec(
      `SELECT ${ENTRY_COLUMNS} FROM dirents d JOIN inodes i ON i.ino = d.ino
       WHERE d.parent = ? ORDER BY d.name_key`,
      folder,
    )
    .toArray()
    .map(toEntry);
}

/** What {@link open} is asked to do. */
export interface OpenRequest {
  /** The Session opening, which will hold the Handle. */
  readonly session: string;
  readonly path: readonly string[];
  readonly disposition: Disposition;
  readonly want: Want;
  /** For a create, overwrite or supersede. Bits outside {@link SETTABLE_ATTRIBUTES} are dropped. */
  readonly attributes: number;
  /** Read, write and delete as share.ts's bits, before what the disposition adds. */
  readonly access: number;
  /** The Handle's Share mode, in the same bits. */
  readonly share: number;
  /** An open from Linux or macOS, whose Handle shares everything. */
  readonly posix: boolean;
  /**
   * Refuses to create anything, for anyone but an Editor (ADR 0053): a missing name is
   * then {@link Code.ACCESS_DENIED} where it would have been made.
   */
  readonly existingOnly?: boolean;
}

/** The result of {@link open}. */
export interface OpenResult {
  readonly entry: Entry;
  readonly created: boolean;
  /** The Handle registered, or 0 if the open doesn't register one. */
  readonly handle: number;
}

/**
 * Opens or creates the file or folder at `path`, applying the disposition as
 * Windows does, and registers the open's Handle (ADR 0010). An overwrite or
 * supersede replaces the attributes and truncates the file to its next
 * Generation, as NTFS does. A refused open changes nothing.
 *
 * @throws {@link Refusal} if the path or request is invalid, the disposition
 * and the entry's existence or kind conflict, a classic open would write an
 * existing read-only file, or another Session's Handle on the entry conflicts
 * with the open.
 */
export function open(sql: SqlStorage, request: OpenRequest, now: bigint): OpenResult {
  const { path, disposition, want } = request;
  checkPath(path);
  const overwrites =
    disposition === Disposition.OVERWRITE ||
    disposition === Disposition.OVERWRITE_IF ||
    disposition === Disposition.SUPERSEDE;
  if (disposition === Disposition.UNSPECIFIED) {
    throw new Refusal(Code.INVALID_ARGUMENT, "Open needs a disposition");
  }
  if (want === Want.FOLDER && overwrites) {
    throw new Refusal(Code.INVALID_ARGUMENT, "a folder can't be overwritten or superseded");
  }

  const shareAccess = {
    access: effectiveAccess(request.access, disposition),
    share: request.posix ? ALL : request.share & ALL,
  };
  const register = registers(shareAccess);
  const handleOn = (ino: number, made: Creation | null): number =>
    register ? addHandle(sql, request.session, ino, shareAccess, made) : 0;

  const parent = resolveFolders(sql, path.slice(0, -1));
  const name = path.at(-1);
  const existing = name === undefined ? entryById(sql, ROOT) : child(sql, parent.id, name);

  if (existing !== null) {
    if (existing.deletePending) {
      throw new Refusal(Code.DELETE_PENDING, `"${existing.name}" is Delete pending`);
    }
    if (disposition === Disposition.CREATE) {
      throw new Refusal(Code.EXISTS, `"${name ?? ""}" already exists`);
    }
    checkWant(existing, want);
    if (overwrites && existing.kind === Kind.FOLDER) {
      throw new Refusal(Code.IS_A_FOLDER, "a folder can't be overwritten or superseded");
    }
    // NTFS ignores the attribute on folders, and POSIX opens leave it to the
    // client's permission check, as Linux does.
    if (
      !request.posix &&
      existing.kind === Kind.FILE &&
      (existing.attributes & READONLY) !== 0 &&
      (overwrites || (request.access & WRITE) !== 0)
    ) {
      throw new Refusal(Code.ACCESS_DENIED, `"${existing.name}" is read-only`);
    }
    // Before any change, so a Sharing violation leaves the file as it was.
    if (register) {
      checkShare(sql, request.session, existing.id, shareAccess);
    }
    // One Session at a time writes a file (ADR 0043), whatever the Share
    // modes allow: an overwrite or supersede writes it too.
    if ((shareAccess.access & WRITE) !== 0 || overwrites) {
      checkWriter(sql, request.session, existing, "opened for writing");
    }
    const entry = overwrites ? overwrite(sql, request.session, existing, request.attributes, now) : existing;
    return { entry, created: false, handle: handleOn(entry.id, null) };
  }

  if (disposition === Disposition.OPEN || disposition === Disposition.OVERWRITE) {
    throw new Refusal(Code.NOT_FOUND, `"${name ?? ""}" doesn't exist`);
  }
  // Only the root has no name, and it always exists.
  if (name === undefined) {
    throw new Error("the root is missing");
  }
  if (request.existingOnly === true) {
    throw new Refusal(Code.ACCESS_DENIED, "only an Editor can create anything on the Volume");
  }
  checkNotDeletePending(sql, parent.id);
  const kind = want === Want.FOLDER ? Kind.FOLDER : Kind.FILE;
  const { entry, departed } = create(sql, request.session, parent.id, name, kind, request.attributes, now);
  return { entry, created: true, handle: handleOn(entry.id, { departed, namesLeft: null }) };
}

/** What {@link restoreFolder} makes: the deleted folder with an ID, at its path, or the folders missing from a path. */
export type FolderToRestore =
  | { readonly kind: "deleted"; readonly id: number }
  | { readonly kind: "missing"; readonly path: readonly string[] };

/** A folder {@link restoreFolder} made. */
export interface RestoredFolder {
  readonly entry: Entry;
  /** The ID of the deleted folder whose attributes and times it has, or `null` if no delete was recorded at its path. */
  readonly from: number | null;
}

/**
 * Makes a deleted folder again, with any missing above it, or the folders
 * missing from a path (ADR 0022). Each whose delete is recorded gets the
 * attributes and the created and written times it had, and its record goes.
 * The rest are plain new ones. A folder that's there isn't changed.
 *
 * @returns The folders it made, the highest first.
 * @throws {@link Refusal} if no delete of the folder is recorded, anything
 * has its name ({@link Code.EXISTS}), or as {@link open} does for a folder on
 * the way.
 */
export function restoreFolder(sql: SqlStorage, session: string, folder: FolderToRestore, now: bigint): RestoredFolder[] {
  const path = folder.kind === "missing" ? folder.path : deletedFolders(sql, [folder.id]).get(folder.id)?.path;
  if (path === undefined) {
    throw new Refusal(Code.NOT_FOUND, "no delete of a folder with that ID is recorded");
  }
  checkPath(path);
  const made: { readonly id: number; readonly record: FolderRecord | null }[] = [];
  for (let depth = 1; depth <= path.length; depth++) {
    const at = path.slice(0, depth);
    const record = folderDeletedAt(sql, at);
    const last = depth === path.length;
    const { entry, created } = open(
      sql,
      {
        session,
        path: at,
        disposition: folder.kind === "deleted" && last ? Disposition.CREATE : Disposition.OPEN_IF,
        want: Want.FOLDER,
        attributes: record?.attributes ?? 0,
        access: 0, // So it registers no Handle.
        share: ALL,
        posix: false,
      },
      now,
    );
    if (created) {
      made.push({ id: entry.id, record });
    }
  }
  // Only once they're all made, as making one moves the written time of the folder it's in.
  for (const { id: ino, record } of made) {
    if (record !== null) {
      sql.exec(
        "UPDATE inodes SET btime_ns = CAST(? AS INTEGER), mtime_ns = CAST(? AS INTEGER) WHERE ino = ?",
        record.createdNs.toString(),
        record.writtenNs.toString(),
        ino,
      );
      folderReturned(sql, record, now);
    }
  }
  return made.map(({ id: ino, record }) => ({ entry: entryById(sql, ino), from: record?.id ?? null }));
}

/** What {@link setInfo} is asked to change. Unset fields don't change. */
export interface SetInfoRequest {
  readonly id: number;
  readonly attributes?: number;
  readonly createdNs?: bigint;
  readonly writtenNs?: bigint;
  /** Set to `now` unless given. */
  readonly changedNs?: bigint;
}

/**
 * Changes an entry's attributes or times. Times given are stored as given
 * (Phase 2 grilling): only the change time is stamped, and only when not given.
 *
 * @throws {@link Refusal} if the entry doesn't exist.
 */
export function setInfo(sql: SqlStorage, request: SetInfoRequest, now: bigint): Entry {
  const entry = entryById(sql, request.id);
  const attributes =
    request.attributes === undefined ? entry.attributes : request.attributes & SETTABLE_ATTRIBUTES;
  sql.exec(
    `UPDATE inodes SET win_attrs = ?, btime_ns = CAST(? AS INTEGER),
       mtime_ns = CAST(? AS INTEGER), ctime_ns = CAST(? AS INTEGER)
     WHERE ino = ?`,
    attributes,
    (request.createdNs ?? entry.createdNs).toString(),
    (request.writtenNs ?? entry.writtenNs).toString(),
    (request.changedNs ?? now).toString(),
    entry.id,
  );
  recordChange(sql, entry.id, entry.parent, ChangeKind.INFO, now);
  return entryById(sql, entry.id);
}

/** What {@link setDelete} is asked to do. */
export interface SetDeleteRequest {
  readonly session: string;
  readonly id: number;
  /** The Handle the change is made through, which needs delete access. */
  readonly handle: number;
  /** True to mark, false to unmark. */
  readonly deletePending: boolean;
}

/**
 * Marks a file or an empty folder Delete pending, or unmarks it: a classic
 * delete (ADR 0007). It's removed when its last Handle in any Session is
 * released; see {@link release}.
 *
 * @throws {@link Refusal} if the entry is the root, has no name, is
 * read-only, or is a folder with entries, or the Handle isn't the Session's
 * or lacks delete.
 */
export function setDelete(sql: SqlStorage, request: SetDeleteRequest, now: bigint): Entry {
  if (request.id === ROOT) {
    throw new Refusal(Code.INVALID_ARGUMENT, "the root can't be deleted");
  }
  const entry = named(sql, request.id);
  requireHandle(sql, { session: request.session, handle: request.handle, ino: entry.id, access: DELETE });
  // Unmarking is always allowed, so an entry made read-only while marked can be kept.
  if (request.deletePending && (entry.attributes & READONLY) !== 0) {
    throw new Refusal(Code.CANNOT_DELETE, `"${entry.name}" is read-only`);
  }
  if (request.deletePending && entry.kind === Kind.FOLDER && !isEmpty(sql, entry.id)) {
    throw new Refusal(Code.NOT_EMPTY, `"${entry.name}" has entries`);
  }
  if (entry.deletePending === request.deletePending) {
    return entry;
  }
  // Marked, the file would go when its writer closes it, with what was
  // written (ADR 0043).
  if (request.deletePending) {
    checkWriter(sql, request.session, entry, "deleted");
  }
  // Who marked it is who deletes it, whichever Session's Handle goes last.
  const by = request.deletePending ? sessionBy(sql, request.session) : UNKNOWN;
  sql.exec(
    `UPDATE inodes SET delete_pending = ?, deleting_principal = ?, deleting_device = ?, deleting_machine = ?
     WHERE ino = ?`,
    request.deletePending ? 1 : 0,
    by.principal,
    by.device,
    by.machine,
    entry.id,
  );
  recordChange(sql, entry.id, entry.parent, ChangeKind.INFO, now);
  return entryById(sql, entry.id);
}

/** What {@link rename} is asked to do. */
export interface RenameRequest {
  readonly session: string;
  readonly id: number;
  /** The Handle the rename is made through, which needs delete access. */
  readonly handle: number;
  /** The new path from the root. */
  readonly to: readonly string[];
  /** Whether to replace a file at the new path. */
  readonly replace: boolean;
}

/**
 * A classic rename (ADR 0007): moves a file or folder, which keeps its ID, to
 * a new path. A file there is replaced only if asked, and never while it's
 * read-only or another Session has a Handle on it. A folder is never replaced, nor replaces
 * anything, and isn't moved while another Session has a Handle on anything
 * inside it.
 *
 * @returns The moved entry, and the ID of the file it replaced, or `null`.
 * @throws {@link Refusal} if any of those rules, or the Handle check, refuses.
 */
export function rename(
  sql: SqlStorage,
  request: RenameRequest,
  now: bigint,
): { readonly moved: Entry; readonly replaced: number | null } {
  const { session, to } = request;
  checkPath(to);
  if (request.id === ROOT) {
    throw new Refusal(Code.INVALID_ARGUMENT, "the root can't be renamed");
  }
  const source = named(sql, request.id);
  requireHandle(sql, { session, handle: request.handle, ino: source.id, access: DELETE });
  const name = to.at(-1);
  if (name === undefined) {
    throw new Refusal(Code.INVALID_ARGUMENT, "nothing can be renamed onto the root");
  }
  const folder = resolveFolders(sql, to.slice(0, -1)).id;
  const target = checkMove(sql, source, folder, name);
  if (target !== null) {
    if (!request.replace) {
      throw new Refusal(Code.EXISTS, `"${target.name}" already exists`);
    }
    if (target.kind === Kind.FOLDER || source.kind === Kind.FOLDER) {
      throw new Refusal(Code.ACCESS_DENIED, "a classic rename never replaces a folder, nor replaces with one");
    }
    if (target.deletePending) {
      throw new Refusal(Code.DELETE_PENDING, `"${target.name}" is Delete pending`);
    }
    if ((target.attributes & READONLY) !== 0) {
      throw new Refusal(Code.ACCESS_DENIED, `"${target.name}" is read-only`);
    }
    if (otherHasHandle(sql, session, target.id)) {
      throw new Refusal(Code.ACCESS_DENIED, `another Session has "${target.name}" open`);
    }
  }
  if (source.kind === Kind.FOLDER && otherHasHandleInside(sql, session, source.id)) {
    throw new Refusal(Code.ACCESS_DENIED, `another Session has something inside "${source.name}" open`);
  }
  const gone = target === null ? null : removeName(sql, target, now, false, sessionBy(sql, session));
  const moved = move(sql, session, source, folder, name, now);
  // After the move, as the file moved onto the name can inherit its history.
  depart(sql, gone, now);
  return { moved, replaced: target?.id ?? null };
}

/** What {@link posixRename} is asked to do. */
export interface PosixRenameRequest {
  readonly session: string;
  readonly folder: number;
  readonly name: string;
  readonly toFolder: number;
  readonly toName: string;
}

/**
 * A POSIX rename (ADR 0007), by name: replaces a file with a file, or an
 * empty folder with a folder, unless another Session's Handle on either
 * entry denies delete. Handles inside a moved folder don't stop it.
 *
 * @returns The moved entry, and the ID of the one it replaced, or `null`.
 * @throws {@link Refusal} if any of those rules refuses.
 */
export function posixRename(
  sql: SqlStorage,
  request: PosixRenameRequest,
  now: bigint,
): { readonly moved: Entry; readonly replaced: number | null } {
  const { session } = request;
  checkPath([request.name]);
  checkPath([request.toName]);
  const source = childOf(sql, request.folder, request.name);
  if (otherDeniesDelete(sql, session, source.id)) {
    throw new Refusal(Code.SHARING_VIOLATION, `another Session's open of "${source.name}" denies delete`);
  }
  const target = checkMove(sql, source, request.toFolder, request.toName);
  if (target !== null) {
    if (source.kind === Kind.FOLDER && target.kind === Kind.FILE) {
      throw new Refusal(Code.NOT_A_FOLDER, `"${target.name}" is a file`);
    }
    if (source.kind === Kind.FILE && target.kind === Kind.FOLDER) {
      throw new Refusal(Code.IS_A_FOLDER, `"${target.name}" is a folder`);
    }
    if (target.kind === Kind.FOLDER && !isEmpty(sql, target.id)) {
      throw new Refusal(Code.NOT_EMPTY, `"${target.name}" has entries`);
    }
    if (otherDeniesDelete(sql, session, target.id)) {
      throw new Refusal(Code.SHARING_VIOLATION, `another Session's open of "${target.name}" denies delete`);
    }
    checkWriter(sql, session, target, "replaced");
  }
  const gone = target === null ? null : removeName(sql, target, now, false, sessionBy(sql, session));
  const moved = move(sql, session, source, request.toFolder, request.toName, now);
  depart(sql, gone, now);
  return { moved, replaced: target?.id ?? null };
}

/** What {@link unlink} is asked to do. */
export interface UnlinkRequest {
  readonly session: string;
  readonly folder: number;
  readonly name: string;
  /** True for an empty folder (rmdir), false for a file (unlink). */
  readonly isFolder: boolean;
}

/**
 * A POSIX delete (ADR 0007): removes the name at once, unless another
 * Session's Handle on the entry denies delete. A file whose name has gone
 * stays, by its ID, while any Handle refers to it.
 *
 * @returns The ID of the entry it removed.
 * @throws {@link Refusal} if the name is missing, the wrong kind, a folder
 * with entries, or another Session's Handle denies delete.
 */
export function unlink(sql: SqlStorage, request: UnlinkRequest, now: bigint): number {
  checkPath([request.name]);
  const entry = childOf(sql, request.folder, request.name);
  if (request.isFolder) {
    if (entry.kind !== Kind.FOLDER) {
      throw new Refusal(Code.NOT_A_FOLDER, `"${entry.name}" is a file`);
    }
    if (!isEmpty(sql, entry.id)) {
      throw new Refusal(Code.NOT_EMPTY, `"${entry.name}" has entries`);
    }
  } else if (entry.kind === Kind.FOLDER) {
    throw new Refusal(Code.IS_A_FOLDER, `"${entry.name}" is a folder`);
  }
  if (otherDeniesDelete(sql, request.session, entry.id)) {
    throw new Refusal(Code.SHARING_VIOLATION, `another Session's open of "${entry.name}" denies delete`);
  }
  checkWriter(sql, request.session, entry, "deleted");
  depart(sql, removeName(sql, entry, now, true, sessionBy(sql, request.session)), now);
  return entry.id;
}

/**
 * Releases a Handle that `session` holds, removing its file if that was the
 * last Handle on a file that's Delete pending or has lost its name. Releasing
 * a Handle the Session doesn't hold does nothing.
 */
export function release(sql: SqlStorage, session: string, handle: number, now: bigint): void {
  const released = releaseHandle(sql, session, handle);
  if (released !== null) {
    collect(sql, released, now);
  }
}

/** Releases all of a Session's Handles, as {@link release} does each one. */
export function releaseSession(sql: SqlStorage, session: string, now: bigint): void {
  for (const released of releaseSessionHandles(sql, session)) {
    collect(sql, released, now);
  }
}

/**
 * Returns the entry with ID `id`.
 *
 * @throws {@link Refusal} if there's none.
 */
export function entryById(sql: SqlStorage, id: number): Entry {
  const entry = findById(sql, id);
  if (entry === null) {
    throw new Refusal(Code.NOT_FOUND, `no file or folder has ID ${String(id)}`);
  }
  return entry;
}

/**
 * Returns the entry with ID `id`, or null if there's none or it has no name:
 * the root, or a file a POSIX delete left without one.
 */
export function namedEntry(sql: SqlStorage, id: number): Entry | null {
  const entry = findById(sql, id);
  return entry === null || entry.name === "" ? null : entry;
}

/**
 * Returns the folder with ID `id`, the root included, or null if there's
 * none: the folder whose names a change moved, whose times move with them.
 */
export function folderEntry(sql: SqlStorage, id: number): Entry | null {
  const entry = findById(sql, id);
  return entry?.kind === Kind.FOLDER ? entry : null;
}

/**
 * Returns the entries with the IDs `ids`, by ID, read with one query. One
 * there's none for is left out. The root and a file without a name are
 * among them, with an empty name.
 */
export function entriesById(sql: SqlStorage, ids: Iterable<number>): Map<number, Entry> {
  const distinct = [...new Set(ids)];
  const [first] = distinct;
  if (first === undefined) {
    return new Map();
  }
  if (distinct.length === 1) {
    // As for a push of one Commit: SQLite counts each ID it takes from a
    // list as a row read.
    const entry = findById(sql, first);
    return new Map(entry === null ? [] : [[first, entry]]);
  }
  const rows = sql.exec(
    `SELECT ${ENTRY_COLUMNS} FROM json_each(?) j CROSS JOIN inodes i ON i.ino = j.value LEFT JOIN dirents d ON d.ino = i.ino`,
    JSON.stringify(distinct),
  );
  return new Map(rows.toArray().map(toEntry).map((entry) => [entry.id, entry]));
}

function findById(sql: SqlStorage, id: number): Entry | null {
  const row = sql
    .exec(`SELECT ${ENTRY_COLUMNS} FROM inodes i LEFT JOIN dirents d ON d.ino = i.ino WHERE i.ino = ?`, id)
    .toArray()[0];
  return row === undefined ? null : toEntry(row);
}

function checkPath(path: readonly string[]): void {
  let length = 0;
  for (const name of path) {
    const problem = nameProblem(name);
    if (problem !== null) {
      throw new Refusal(Code.INVALID_NAME, problem);
    }
    length += name.length + 1;
  }
  if (length > MAX_PATH_LENGTH) {
    throw new Refusal(Code.INVALID_NAME, `a path can't be longer than ${String(MAX_PATH_LENGTH)} characters`);
  }
}

/** Walks `names` from the root, each of which must be a folder. */
function resolveFolders(
  sql: SqlStorage,
  names: readonly string[],
): { id: number; folders: number[] } {
  const folders = [ROOT];
  let id = ROOT;
  for (const name of names) {
    const entry = child(sql, id, name);
    if (entry?.kind !== Kind.FOLDER) {
      throw new Refusal(Code.PATH_NOT_FOUND, `"${name}" isn't a folder on the path`);
    }
    id = entry.id;
    folders.push(id);
  }
  return { id, folders };
}

function child(sql: SqlStorage, parent: number, name: string): Entry | null {
  const row = sql
    .exec(
      `SELECT ${ENTRY_COLUMNS} FROM dirents d JOIN inodes i ON i.ino = d.ino
       WHERE d.parent = ? AND d.name_key = ?`,
      parent,
      nameKey(name),
    )
    .toArray()[0];
  return row === undefined ? null : toEntry(row);
}

/** Returns the entry with ID `id`, refusing one whose name a POSIX delete removed. */
function named(sql: SqlStorage, id: number): Entry {
  const entry = entryById(sql, id);
  if (entry.id !== ROOT && entry.parent === 0) {
    throw new Refusal(Code.NOT_FOUND, `${String(id)} no longer has a name`);
  }
  return entry;
}

/** Returns the entry named `name` in folder `folder`. */
function childOf(sql: SqlStorage, folder: number, name: string): Entry {
  const parent = entryById(sql, folder);
  if (parent.kind !== Kind.FOLDER) {
    throw new Refusal(Code.NOT_A_FOLDER, `${String(folder)} is a file`);
  }
  const entry = child(sql, folder, name);
  if (entry === null) {
    throw new Refusal(Code.NOT_FOUND, `"${name}" doesn't exist`);
  }
  return entry;
}

function isEmpty(sql: SqlStorage, folder: number): boolean {
  return sql.exec("SELECT 1 FROM dirents WHERE parent = ? LIMIT 1", folder).toArray().length === 0;
}

/** Refuses to add entries to a folder that's Delete pending, so it stays empty until it goes. */
function checkNotDeletePending(sql: SqlStorage, folder: number): void {
  const entry = entryById(sql, folder);
  if (entry.deletePending) {
    throw new Refusal(Code.DELETE_PENDING, `"${entry.name}" is Delete pending`);
  }
}

/**
 * The checks every rename shares: the new folder exists and can take
 * entries, and a folder isn't moved inside itself.
 *
 * @returns The entry the rename would replace, or `null` if there's none.
 */
function checkMove(sql: SqlStorage, source: Entry, folder: number, name: string): Entry | null {
  const destination = entryById(sql, folder);
  if (destination.kind !== Kind.FOLDER) {
    throw new Refusal(Code.NOT_A_FOLDER, `${String(folder)} is a file`);
  }
  checkNotDeletePending(sql, folder);
  if (source.kind === Kind.FOLDER && ancestors(sql, folder).has(source.id)) {
    throw new Refusal(Code.INVALID_ARGUMENT, `"${source.name}" can't move inside itself`);
  }
  const existing = child(sql, folder, name);
  // A rename onto its own name, perhaps in another case, replaces nothing.
  return existing === null || existing.id === source.id ? null : existing;
}

/** The IDs of `folder` and every folder above it. */
function ancestors(sql: SqlStorage, folder: number): Set<number> {
  const rows = sql
    .exec<{ ino: number }>(
      `WITH RECURSIVE up(ino) AS (
         SELECT ?
         UNION
         SELECT d.parent FROM dirents d JOIN up ON d.ino = up.ino
       )
       SELECT ino FROM up`,
      folder,
    )
    .toArray();
  return new Set(rows.map((row) => row.ino));
}

/** Gives `source` its new name, as Session `session` asked, in the same transaction as the checks before it. */
function move(sql: SqlStorage, session: string, source: Entry, folder: number, name: string, now: bigint): Entry {
  // A file keeps its history as it moves, and takes over the history of a
  // file that left its new name moments ago (history.ts). A change of case
  // leaves the name as it was. The name a file leaves is kept, but a
  // folder's files keep theirs as it moves, so nothing is kept for them.
  const newName = source.kind === Kind.FILE && (source.parent !== folder || nameKey(source.name) !== nameKey(name));
  if (newName) {
    recordNameLeft(sql, session, source.id, source.parent, source.name, now);
    if (source.generation === 0) {
      keepNameLeft(sql, source.id, now);
    }
  }
  sql.exec("DELETE FROM dirents WHERE ino = ?", source.id);
  sql.exec(
    "INSERT INTO dirents (parent, name_key, name, ino) VALUES (?, ?, ?, ?)",
    folder,
    nameKey(name),
    name,
    source.id,
  );
  if (newName) {
    const inherited = arrive(sql, source.id, folder, name, now);
    leave(sql, source.id, source.parent, source.name, now, inherited?.leftTo);
    // Put back if the file is deleted without being saved, so never for one that has been.
    if (inherited !== null && inherited.departed !== null && source.generation === 0) {
      keepDeparted(sql, source.id, inherited.departed);
    }
  }
  sql.exec(
    "UPDATE inodes SET ctime_ns = CAST(? AS INTEGER), renamed = renamed OR ? WHERE ino = ?",
    now.toString(),
    newName ? 1 : 0,
    source.id,
  );
  touchFolder(sql, source.parent, now);
  touchFolder(sql, folder, now);
  recordChange(sql, source.id, source.parent, ChangeKind.RENAMED_FROM, now);
  recordChange(sql, source.id, folder, ChangeKind.RENAMED_TO, now);
  return entryById(sql, source.id);
}

/**
 * Removes an entry's name. The file stays, by its ID, while any Handle refers
 * to it, and goes with the last one; see {@link collect}. A file's current
 * Generation joins its history, and a file taking the name moments later
 * inherits that history (history.ts). When `deleted`, as for a delete rather
 * than a rename onto the name, an empty file whose history holds nothing
 * joins it too, if it goes now, so the delete is recorded, as made `by`. So
 * is a folder's, here, as nothing can take over what it had. A file that
 * `unsaved` describes is one {@link collect} found to be unsaved.
 *
 * @returns Where a file was, for the caller to record its delete with
 * {@link depart} once nothing else in the call can give its history a
 * name, or `null` for a folder.
 */
function removeName(
  sql: SqlStorage,
  entry: Entry,
  now: bigint,
  deleted: boolean,
  by: ChangedBy,
  unsaved: Unsaved | null = null,
): Departure | null {
  let departure: Departure | null = null;
  const held = hasHandles(sql, entry.id);
  if (entry.kind === Kind.FILE) {
    // A file a Handle keeps is captured as it goes, by then perhaps with content.
    capture(sql, entry.id, now, deleted && !held && unsaved === null);
    // When an earlier file's record is put back, it's that file that last left the name
    // it had, so what a file taking that name inherits isn't replaced.
    if ((unsaved?.departed ?? null) === null) {
      leave(sql, entry.id, entry.parent, entry.name, now);
    }
    departure = departing(sql, entry.id, by);
  } else if (deleted) {
    const { id, attributes, createdNs, writtenNs } = entry;
    departFolder(sql, { id, path: pathOf(sql, id), attributes, createdNs, writtenNs, deletedNs: now, deletedBy: by });
  }
  sql.exec("DELETE FROM dirents WHERE ino = ?", entry.id);
  touchFolder(sql, entry.parent, now);
  recordChange(sql, entry.id, entry.parent, ChangeKind.UNLINKED, now);
  if (!held) {
    removeInode(sql, entry.id);
  }
  return departure;
}

/** A deleted file that was never saved, and whose last Handle to close is the one that created it. */
interface Unsaved {
  /** The record to put back of the deleted file whose history it took over with its name, or `null`. */
  readonly departed: string | null;
}

/**
 * Returns what to do about `entry`, which is about to go with its last
 * Handle, if its delete isn't to be recorded, or `null` if it is (ADR 0022):
 * only a file still at Generation 0 whose last Handle is the one that
 * created it leaves nothing. Its history may still hold what another file
 * saved, which is recorded as deleted as for any other file. The delete is
 * recorded too if the history it took over holds nothing by now: the file
 * that had it closed since, perhaps saved but empty, and its record had gone.
 */
function unsavedFile(sql: SqlStorage, entry: Entry, created: Creation | null): Unsaved | null {
  if (created === null || entry.kind !== Kind.FILE || entry.generation !== 0) {
    return null;
  }
  const { departed } = created;
  if (departed === null) {
    return { departed: null };
  }
  const lineage = lineageOf(sql, entry.id);
  if (!heldBesides(sql, lineage, entry.id)) {
    return null;
  }
  return { departed: canReinstate(sql, departed, lineage, entry.id) ? departed : null };
}

/**
 * Removes a file once no Handle refers to it, the last having just been
 * released, if it's Delete pending or has lost its name.
 */
function collect(sql: SqlStorage, { ino, created }: Released, now: bigint): void {
  if (hasHandles(sql, ino)) {
    return;
  }
  const entry = findById(sql, ino);
  if (entry === null) {
    return;
  }
  const nameless = entry.id !== ROOT && entry.parent === 0;
  if (!nameless && !entry.deletePending) {
    return;
  }
  const unsaved = unsavedFile(sql, entry, created);
  if (unsaved !== null && created !== null && created.namesLeft !== null) {
    forgetNamesLeft(sql, entry.id, created.namesLeft, now);
  }
  const earlier = unsaved?.departed ?? null;
  // A file that lost its name, even one Delete pending too, had its delete
  // recorded as it lost it.
  if (nameless) {
    // A Commit since the file lost its name may have left a Generation its
    // history doesn't have yet. If it stayed empty and its own delete was
    // recorded, rather than it being replaced by a rename, its empty
    // Generation is captured, so the delete stays recorded. One that was
    // never saved isn't, and settling drops the record of its delete.
    const lineage = lineageOf(sql, entry.id);
    capture(sql, entry.id, now, unsaved === null && deletedHistory(sql, entry.id) !== null);
    removeInode(sql, entry.id);
    if (earlier !== null) {
      reinstate(sql, earlier, entry.id);
    }
    // Another unsaved file may have taken over the record of this one's
    // delete with its name. It gets the one this took over instead, which is
    // checked again as that file goes.
    if (unsaved !== null && created !== null) {
      replaceDeparted(sql, lineage, entry.id, created.departed);
    }
    settle(sql, lineage);
    recordHistoryChange(sql, entry.id, lineage, now);
    return;
  }
  const departure = removeName(sql, entry, now, true, markedBy(sql, ino), unsaved);
  if (earlier !== null) {
    reinstate(sql, earlier, entry.id);
  } else {
    depart(sql, departure, now);
  }
}

/** Returns who marked file or folder `ino` Delete pending, as {@link setDelete} recorded it. */
function markedBy(sql: SqlStorage, ino: number): ChangedBy {
  return sql
    .exec<{ principal: string | null; device: string | null; machine: string | null }>(
      "SELECT deleting_principal AS principal, deleting_device AS device, deleting_machine AS machine FROM inodes WHERE ino = ?",
      ino,
    )
    .one();
}

/**
 * Removes a file or folder, and its size from the Used space. A file's
 * extent pages stay, for the Generations its history holds, which outlive it.
 */
function removeInode(sql: SqlStorage, ino: number): void {
  const removed = sql.exec<{ size: number }>("DELETE FROM inodes WHERE ino = ? RETURNING size", ino).toArray()[0];
  addUsed(sql, -(removed?.size ?? 0));
}

/** Moves a folder's write and change times, as on NTFS when its entries change. */
function touchFolder(sql: SqlStorage, folder: number, now: bigint): void {
  const time = now.toString();
  sql.exec(
    "UPDATE inodes SET mtime_ns = CAST(? AS INTEGER), ctime_ns = CAST(? AS INTEGER) WHERE ino = ?",
    time,
    time,
    folder,
  );
}

function checkWant(entry: Entry, want: Want): void {
  if (want === Want.FILE && entry.kind === Kind.FOLDER) {
    throw new Refusal(Code.IS_A_FOLDER, `"${entry.name}" is a folder`);
  }
  if (want === Want.FOLDER && entry.kind === Kind.FILE) {
    throw new Refusal(Code.NOT_A_FOLDER, `"${entry.name}" is a file`);
  }
}

/**
 * Creates a file or folder. A file's first Generation, empty, is Session
 * `session`'s, from `now`, which its history records if it's deleted empty.
 *
 * @returns The entry, and the record of a deleted file whose history a file
 * takes over with its name, which goes (see {@link returned}), or `null`.
 */
function create(
  sql: SqlStorage,
  session: string,
  parent: number,
  name: string,
  kind: Kind.FILE | Kind.FOLDER,
  attributes: number,
  now: bigint,
): { readonly entry: Entry; readonly departed: string | null } {
  const time = now.toString();
  const attrs = (attributes & SETTABLE_ATTRIBUTES) | (kind === Kind.FILE ? ARCHIVE : 0);
  // A file taking a name another left moments ago inherits its history (history.ts).
  const file = kind === Kind.FILE;
  const lineage = file ? tunneled(sql, parent, name, now) : null;
  const by = file ? sessionBy(sql, session) : UNKNOWN;
  const departed = lineage === null ? null : returned(sql, lineage);
  const row = sql
    .exec<{ ino: number }>(
      `INSERT INTO inodes (type, win_attrs, btime_ns, mtime_ns, ctime_ns, lineage, became_ns, principal, device, machine)
       VALUES (?, ?, CAST(? AS INTEGER), CAST(? AS INTEGER), CAST(? AS INTEGER), ?, CAST(? AS INTEGER), ?, ?, ?)
       RETURNING ino`,
      kind === Kind.FOLDER ? FOLDER : FILE,
      attrs,
      time,
      time,
      time,
      lineage,
      file ? time : null,
      by.principal,
      by.device,
      by.machine,
    )
    .one();
  sql.exec(
    "INSERT INTO dirents (parent, name_key, name, ino) VALUES (?, ?, ?, ?)",
    parent,
    nameKey(name),
    name,
    row.ino,
  );
  touchFolder(sql, parent, now);
  recordChange(sql, row.ino, parent, ChangeKind.CREATED, now);
  return { entry: entryById(sql, row.ino), departed };
}

/**
 * Applies an overwrite's or supersede's attributes, and truncates the file:
 * its size becomes 0 and it moves to its next Generation, the base for the
 * client's next Commit. The content it had joins its history.
 */
function overwrite(sql: SqlStorage, session: string, entry: Entry, attributes: number, now: bigint): Entry {
  const time = now.toString();
  capture(sql, entry.id, now);
  addUsed(sql, -entry.size);
  sql.exec(
    `UPDATE inodes SET win_attrs = ?, size = 0, generation = generation + 1, ${MADE_BY},
       mtime_ns = CAST(? AS INTEGER), ctime_ns = CAST(? AS INTEGER)
     WHERE ino = ?`,
    (attributes & SETTABLE_ATTRIBUTES) | ARCHIVE,
    session,
    time,
    time,
    time,
    entry.id,
  );
  recordChange(sql, entry.id, entry.parent, ChangeKind.CONTENT, now);
  return entryById(sql, entry.id);
}

/** Appends a change to the `changes` log, to be pushed to the other Sessions, with a file's lineage for a Backup's export (export.ts). */
export function recordChange(
  sql: SqlStorage,
  ino: number,
  parent: number,
  kind: ChangeKind,
  now: bigint,
): void {
  sql.exec(
    `INSERT INTO changes (ino, parent, kind, at_ns, lineage)
     VALUES (?, ?, ?, CAST(? AS INTEGER), (SELECT COALESCE(lineage, ino) FROM inodes WHERE ino = ? AND type = ?))`,
    ino,
    parent === 0 ? null : parent,
    kind,
    now.toString(),
    ino,
    FILE,
  );
}

/** Reads a row selected with {@link ENTRY_COLUMNS}, checking what storage returned. */
function toEntry(row: Record<string, SqlStorageValue>): Entry {
  const { ino, parent, name, type, size, generation, win_attrs, btime, mtime, ctime, delete_pending } = row;
  if (
    typeof ino !== "number" ||
    (parent !== null && typeof parent !== "number") ||
    (name !== null && typeof name !== "string") ||
    (type !== FILE && type !== FOLDER) ||
    typeof size !== "number" ||
    typeof generation !== "number" ||
    typeof win_attrs !== "number" ||
    typeof btime !== "string" ||
    typeof mtime !== "string" ||
    typeof ctime !== "string" ||
    (delete_pending !== 0 && delete_pending !== 1)
  ) {
    throw new Error(`malformed inode row: ${JSON.stringify(row)}`);
  }
  return {
    id: ino,
    parent: parent ?? 0,
    name: name ?? "",
    kind: type === FOLDER ? Kind.FOLDER : Kind.FILE,
    size,
    generation,
    attributes: win_attrs,
    createdNs: BigInt(btime),
    writtenNs: BigInt(mtime),
    changedNs: BigInt(ctime),
    deletePending: delete_pending === 1,
  };
}
