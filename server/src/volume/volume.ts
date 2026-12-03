import { Code, Disposition, Kind, Want } from "../gen/flarefs/v1/flarefs_pb";
import { MAX_PATH_LENGTH, nameKey, nameProblem } from "./names";
import { addHandle, checkShare } from "./handles";
import { Refusal } from "./refusal";
import { ALL, effectiveAccess, registers } from "./share";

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
  /** 0 for the root. */
  readonly parent: number;
  /** Empty for the root. */
  readonly name: string;
  readonly kind: Kind.FILE | Kind.FOLDER;
  readonly size: number;
  readonly generation: number;
  readonly attributes: number;
  readonly createdNs: bigint;
  readonly writtenNs: bigint;
  readonly changedNs: bigint;
}

/** What a row of `changes` records; pushed to other Sessions from #62. */
export const ChangeKind = {
  /** The entry was created. */
  CREATED: 1,
  /** Its attributes or times changed. */
  INFO: 2,
} as const;

/** Windows attributes a client can set: read-only, hidden, system, archive, temporary, not content indexed. */
export const SETTABLE_ATTRIBUTES = 0x1 | 0x2 | 0x4 | 0x20 | 0x100 | 0x2000;

/** FILE_ATTRIBUTE_ARCHIVE, set on files when they're created or written, as on NTFS. */
const ARCHIVE = 0x20;

const FILE = 1;
const FOLDER = 2;

/** Selects an {@link Entry}'s columns, from `inodes i` joined to its `dirents d`. */
const ENTRY_COLUMNS = `i.ino, d.parent, d.name, i.type, i.size, i.generation, i.win_attrs,
  CAST(i.btime_ns AS TEXT) AS btime, CAST(i.mtime_ns AS TEXT) AS mtime,
  CAST(i.ctime_ns AS TEXT) AS ctime`;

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
 * supersede replaces the attributes here; the content is replaced when the
 * client Commits. A refused open changes nothing.
 *
 * @throws {@link Refusal} if the path or request is invalid, the disposition
 * and the entry's existence or kind conflict, or another Session's Handle on
 * the entry conflicts with the open.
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
  const handleOn = (ino: number): number =>
    register ? addHandle(sql, request.session, ino, shareAccess) : 0;

  const parent = resolveFolders(sql, path.slice(0, -1));
  const name = path.at(-1);
  const existing = name === undefined ? entryById(sql, ROOT) : child(sql, parent.id, name);

  if (existing !== null) {
    if (disposition === Disposition.CREATE) {
      throw new Refusal(Code.EXISTS, `"${name ?? ""}" already exists`);
    }
    checkWant(existing, want);
    if (overwrites && existing.kind === Kind.FOLDER) {
      throw new Refusal(Code.IS_A_FOLDER, "a folder can't be overwritten or superseded");
    }
    // Before any change, so a Sharing violation leaves the file as it was.
    if (register) {
      checkShare(sql, request.session, existing.id, shareAccess);
    }
    const entry = overwrites ? overwrite(sql, existing, request.attributes, now) : existing;
    return { entry, created: false, handle: handleOn(entry.id) };
  }

  if (disposition === Disposition.OPEN || disposition === Disposition.OVERWRITE) {
    throw new Refusal(Code.NOT_FOUND, `"${name ?? ""}" doesn't exist`);
  }
  // Only the root has no name, and it always exists.
  if (name === undefined) {
    throw new Error("the root is missing");
  }
  const kind = want === Want.FOLDER ? Kind.FOLDER : Kind.FILE;
  const entry = create(sql, parent.id, name, kind, request.attributes, now);
  return { entry, created: true, handle: handleOn(entry.id) };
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

/**
 * Returns the entry with ID `id`.
 *
 * @throws {@link Refusal} if there's none.
 */
export function entryById(sql: SqlStorage, id: number): Entry {
  const row = sql
    .exec(`SELECT ${ENTRY_COLUMNS} FROM inodes i LEFT JOIN dirents d ON d.ino = i.ino WHERE i.ino = ?`, id)
    .toArray()[0];
  if (row === undefined) {
    throw new Refusal(Code.NOT_FOUND, `no file or folder has ID ${String(id)}`);
  }
  return toEntry(row);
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

function checkWant(entry: Entry, want: Want): void {
  if (want === Want.FILE && entry.kind === Kind.FOLDER) {
    throw new Refusal(Code.IS_A_FOLDER, `"${entry.name}" is a folder`);
  }
  if (want === Want.FOLDER && entry.kind === Kind.FILE) {
    throw new Refusal(Code.NOT_A_FOLDER, `"${entry.name}" is a file`);
  }
}

function create(
  sql: SqlStorage,
  parent: number,
  name: string,
  kind: Kind.FILE | Kind.FOLDER,
  attributes: number,
  now: bigint,
): Entry {
  const time = now.toString();
  const attrs = (attributes & SETTABLE_ATTRIBUTES) | (kind === Kind.FILE ? ARCHIVE : 0);
  const row = sql
    .exec<{ ino: number }>(
      `INSERT INTO inodes (type, win_attrs, btime_ns, mtime_ns, ctime_ns)
       VALUES (?, ?, CAST(? AS INTEGER), CAST(? AS INTEGER), CAST(? AS INTEGER))
       RETURNING ino`,
      kind === Kind.FOLDER ? FOLDER : FILE,
      attrs,
      time,
      time,
      time,
    )
    .one();
  sql.exec(
    "INSERT INTO dirents (parent, name_key, name, ino) VALUES (?, ?, ?, ?)",
    parent,
    nameKey(name),
    name,
    row.ino,
  );
  // A folder's write and change times move when its entries do, as on NTFS.
  sql.exec(
    "UPDATE inodes SET mtime_ns = CAST(? AS INTEGER), ctime_ns = CAST(? AS INTEGER) WHERE ino = ?",
    time,
    time,
    parent,
  );
  recordChange(sql, row.ino, parent, ChangeKind.CREATED, now);
  return entryById(sql, row.ino);
}

/** Applies an overwrite's or supersede's attributes; the content follows at the Commit. */
function overwrite(sql: SqlStorage, entry: Entry, attributes: number, now: bigint): Entry {
  const time = now.toString();
  sql.exec(
    `UPDATE inodes SET win_attrs = ?, mtime_ns = CAST(? AS INTEGER), ctime_ns = CAST(? AS INTEGER)
     WHERE ino = ?`,
    (attributes & SETTABLE_ATTRIBUTES) | ARCHIVE,
    time,
    time,
    entry.id,
  );
  recordChange(sql, entry.id, entry.parent, ChangeKind.INFO, now);
  return entryById(sql, entry.id);
}

function recordChange(
  sql: SqlStorage,
  ino: number,
  parent: number,
  kind: (typeof ChangeKind)[keyof typeof ChangeKind],
  now: bigint,
): void {
  sql.exec(
    "INSERT INTO changes (ino, parent, kind, at_ns) VALUES (?, ?, ?, CAST(? AS INTEGER))",
    ino,
    parent === 0 ? null : parent,
    kind,
    now.toString(),
  );
}

/** Reads a row selected with {@link ENTRY_COLUMNS}, checking what storage returned. */
function toEntry(row: Record<string, SqlStorageValue>): Entry {
  const { ino, parent, name, type, size, generation, win_attrs, btime, mtime, ctime } = row;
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
    typeof ctime !== "string"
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
  };
}
