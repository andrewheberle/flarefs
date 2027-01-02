import { createHash } from "node:crypto";
import { fromBinary, type DescField, type DescMessage } from "@bufbuild/protobuf";
import { env } from "cloudflare:workers";
import { runInDurableObject } from "cloudflare:test";
import { ExportedRecordSchema, type ExportedHistory, type ExportedNamesLeft } from "../src/gen/flarefs/v1/export_pb";
import { Kind } from "../src/gen/flarefs/v1/flarefs_pb";
import { exportPage, type ExportFrom, type ExportLimits, type PlainRecord } from "../src/volume/export";
import { moveExtents } from "../src/volume/extents";
import { HOUR_NS, NAMES_LEFT_KEPT_NS, pathKey } from "../src/volume/history";
import { nameKey } from "../src/volume/names";

/**
 * Rebuilds a Volume's tables from its export, to compare with the Volume's
 * own. {@link undecided} finds each table, column, and kind or field of a
 * record that's neither rebuilt here nor in {@link LEFT_OUT}. It also runs the
 * exports that tests rebuild from, and keeps their records as a Backup does.
 */

/**
 * What isn't compared, each with why: a table, a column as "table.column", or
 * a field of a record as "ExportedEntry.name". The kinds of record are the
 * fields of ExportedRecord. A table here is left out with every column it has
 * or gains. Add to it only what a Backup has no use for:
 * anything else belongs in the export.
 */
export const LEFT_OUT: Readonly<Record<string, string>> = {
  sessions: "a connection, which ends",
  handles: "belong to a Session, which ends",
  "inodes.delete_pending": "only matters while a Handle is open",
  "inodes.deleting_principal": "only matters while a Handle is open",
  "inodes.deleting_device": "only matters while a Handle is open",
  "inodes.deleting_machine": "only matters while a Handle is open",
  changes: "a log, for clients and exports to catch up from",
  tunnels: "kept for an hour or two",
  joined_lineages: "kept for an hour or two",
  "inodes.renamed": "only says that `tunnels` may have rows for the file",
  gc: "the progress of background work",
  sweeping: "the progress of background work",
  migration: "the progress of background work",
  extent_move: "the progress of background work",
  "pages.run": "the progress of background work",
  chunks: "the hashes and lengths are in the extent lists, and the rest describes the bucket",
  volume_key: "sent with each page, outside the records",
  device_keys: "belong to this Volume's Devices",
  device_settings: "belong to this Volume's Devices, and may hold credentials (ADR 0029)",
  revoked_grants: "belong to this Volume's sign-ins",
  incarnation: "belongs to this object",
  rollback: "belongs to this object",
  rollbacks_begun: "belongs to this object",
  schema_version: "belongs to this object",
  sqlite_sequence: "belongs to this object",
  usage: "the sum of the files' sizes",
  "dirents.name_key": "worked out from the name",
  "departed.path_key": "worked out from the path",
  "departed_folders.path_key": "worked out from the path",
  extent_pages: "the old format of extent lists, which are exported in the new one",
};

/** The columns {@link rebuild} writes, by table. */
const REBUILT = {
  inodes: [
    "ino", "type", "size", "generation", "btime_ns", "mtime_ns", "ctime_ns", "win_attrs", "lineage", "machine", "became_ns", "principal", "device",
  ],
  dirents: ["parent", "name", "ino"],
  history: [
    "lineage", "ino", "generation", "size", "btime_ns", "mtime_ns", "ctime_ns", "superseded_ns", "machine", "parent", "name", "win_attrs", "became_ns",
    "principal", "device",
  ],
  departed: ["lineage", "ino", "path", "deleted_ns", "principal", "device", "machine"],
  departed_folders: ["ino", "path", "win_attrs", "btime_ns", "mtime_ns", "deleted_ns", "principal", "device", "machine"],
  names_left: ["left_ns", "ino", "parent", "name", "principal", "device", "machine"],
  generations: ["ino", "generation", "paged", "extents"],
  pages: ["hash", "extents"],
} as const;

/**
 * The fields {@link rebuild} reads, by message. Nothing but this list says so,
 * so add a field only once it's read.
 */
const READ_FIELDS: Readonly<Record<string, readonly string[]>> = {
  ExportedRecord: ["entry", "history", "extents", "page", "names_left", "names_kept", "deleted_folder"],
  ExportedEntry: [
    "id", "parent", "name", "kind", "size", "generation", "attributes", "created_ns", "written_ns", "changed_ns", "lineage", "machine", "became_ns",
    "principal", "device",
  ],
  ExportedHistory: ["lineage", "generations", "deleted", "part", "parts"],
  ExportedGeneration: [
    "file_id", "generation", "size", "created_ns", "written_ns", "changed_ns", "superseded_ns", "machine", "parent", "name", "attributes", "became_ns",
    "principal", "device",
  ],
  ExportedDeletion: ["id", "path", "deleted_ns", "principal", "device", "machine"],
  ExportedDeletedFolder: ["id", "path", "deleted_ns", "attributes", "created_ns", "written_ns", "principal", "device", "machine"],
  ExportedNamesKept: ["hours"],
  ExportedNamesLeft: ["hour", "names", "part"],
  ExportedNameLeft: ["file_id", "parent", "name", "left_ns", "principal", "device", "machine"],
  ExportedExtents: ["file_id", "generation", "extents", "index"],
  ExportedPage: ["extents"],
};

/**
 * Columns that store the same thing in two ways, and the expression that
 * makes them one: a file's lineage is empty when it's the file's own ID, and
 * a missing parent or name is exported as 0 or empty text.
 */
const STORED_TWO_WAYS: Readonly<Record<string, string>> = {
  "inodes.lineage": "NULLIF(lineage, ino)",
  "history.parent": "NULLIF(parent, 0)",
  "history.name": "NULLIF(name, '')",
};

/** A Volume's tables, without what's in {@link LEFT_OUT}. Each row has its values by column, as SQL literals, which keep 64-bit integers exact. */
export type Tables = Readonly<Record<string, readonly Readonly<Record<string, string>>[]>>;

/** A column of a table, and its default as an SQL literal, if it has one. */
export interface Column {
  readonly name: string;
  readonly fallback: string | null;
}

/** The tables `sql` has, with their columns. */
function schemaOf(sql: SqlStorage): Map<string, Column[]> {
  // Those starting _cf_ are the platform's own, which SQL can't read.
  const tables = sql.exec<{ name: string }>("SELECT name FROM sqlite_schema WHERE type = 'table' AND substr(name, 1, 4) <> '_cf_' ORDER BY name").toArray();
  return new Map(
    tables.map(({ name }) => [
      name,
      sql
        .exec<{ name: string; dflt_value: string | null }>(`PRAGMA table_info("${name}")`)
        .toArray()
        .map((c) => ({ name: c.name, fallback: c.dflt_value })),
    ]),
  );
}

/** The tables and columns of `sql` that are compared: all but those in {@link LEFT_OUT}. */
export function compared(sql: SqlStorage): Map<string, Column[]> {
  return new Map(
    [...schemaOf(sql)].filter(([table]) => !(table in LEFT_OUT)).map(([table, columns]) => [table, columns.filter((c) => !(`${table}.${c.name}` in LEFT_OUT))]),
  );
}

/** The names of the fields of `message`, and of every message it can hold, as "ExportedEntry.name". */
function fieldsOf(message: DescMessage, seen = new Set<DescMessage>()): string[] {
  if (seen.has(message)) {
    return [];
  }
  seen.add(message);
  return message.fields.flatMap((field: DescField) => [`${message.name}.${field.name}`, ...(field.message === undefined ? [] : fieldsOf(field.message, seen))]);
}

/**
 * Says what has to be decided before an export can be compared with the
 * Volume of `sql`: each table, column, kind of record or field that's
 * neither rebuilt nor in `leftOut`, or is in both, and each that's named here
 * but no longer exists. Empty if there's nothing. The columns of a table in
 * `leftOut` are left out with it.
 */
export function undecided(sql: SqlStorage, record: DescMessage = ExportedRecordSchema, leftOut: Readonly<Record<string, string>> = LEFT_OUT): string[] {
  const schema = schemaOf(sql);
  const columns = [...schema].flatMap(([table, cs]) => (table in leftOut ? [] : cs.map((c) => `${table}.${c.name}`)));
  const fields = fieldsOf(record);
  const rebuilt = new Set(Object.entries(REBUILT).flatMap(([table, cs]) => [table, ...cs.map((c) => `${table}.${c}`)]));
  const read = new Set(Object.entries(READ_FIELDS).flatMap(([message, fs]) => fs.map((f) => `${message}.${f}`)));

  const problems: string[] = [];
  const decide = (what: string, name: string, how: string): void => {
    problems.push(`${what} ${name} is new to test/rebuild.ts. Decide whether a Backup needs it: if so, ${how}, and if not, add it to LEFT_OUT with the reason`);
  };
  for (const table of schema.keys()) {
    if (!(table in leftOut) && !rebuilt.has(table)) {
      decide("table", table, "have the export carry it and rebuild() write it");
    }
  }
  for (const column of columns) {
    // A new table's own line covers its columns.
    if (!(column in leftOut) && !rebuilt.has(column) && rebuilt.has(column.slice(0, column.indexOf(".")))) {
      decide("column", column, "have the export carry it and rebuild() write it");
    }
  }
  for (const field of fields) {
    if (!(field in leftOut) && !read.has(field)) {
      decide(field.startsWith(`${record.name}.`) ? "record kind" : "record field", field, "have rebuild() read it");
    }
  }
  const existing = new Set([...schema.keys(), ...[...schema].flatMap(([table, cs]) => cs.map((c) => `${table}.${c.name}`)), ...fields]);
  for (const name of [...Object.keys(leftOut), ...rebuilt, ...read]) {
    if (!existing.has(name)) {
      problems.push(`${name} no longer exists: remove it from test/rebuild.ts`);
    }
  }
  for (const name of Object.keys(leftOut)) {
    if (rebuilt.has(name) || read.has(name)) {
      problems.push(`${name} is in LEFT_OUT, but rebuild() has it too: remove one`);
    }
  }
  return problems;
}

/** Reads the tables of `sql`, as they are. */
function readTables(sql: SqlStorage): Record<string, Record<string, string>[]> {
  const tables: Record<string, Record<string, string>[]> = {};
  for (const [table, columns] of compared(sql)) {
    const values = columns.map(({ name }) => `quote(${STORED_TWO_WAYS[`${table}.${name}`] ?? `"${name}"`}) AS "${name}"`);
    const order = columns.map(({ name }) => `t."${name}"`);
    tables[table] = sql.exec<Record<string, string>>(`SELECT ${values.join(", ")} FROM "${table}" t ORDER BY ${order.join(", ")}`).toArray();
  }
  return tables;
}

/**
 * Reads the Volume's own tables, as an export that began at `now` should
 * rebuild them: with its extent lists in the new format, and without the
 * pages that no list names, which await garbage collection, or the names
 * left that had expired by `now`, if it's given. It changes nothing.
 */
export function tablesOf(storage: DurableObjectStorage, now?: bigint): Tables {
  const { sql } = storage;
  const undo = new Error("undo");
  let tables: Tables = {};
  try {
    storage.transactionSync(() => {
      for (const { ino, generation } of sql.exec<{ ino: number; generation: number }>("SELECT DISTINCT ino, generation FROM extent_pages").toArray()) {
        moveExtents(sql, ino, generation);
      }
      if (now !== undefined) {
        sql.exec("DELETE FROM names_left WHERE left_ns < CAST(? AS INTEGER)", (now - NAMES_LEFT_KEPT_NS).toString());
      }
      const named = new Set(
        sql
          .exec<{ extents: ArrayBuffer }>("SELECT extents FROM generations WHERE paged = 1")
          .toArray()
          .flatMap(({ extents }) => hashesIn(new Uint8Array(extents), INDEX_ENTRY, 0)),
      );
      for (const { hash } of sql.exec<{ hash: ArrayBuffer }>("SELECT hash FROM pages").toArray()) {
        if (!named.has(new Uint8Array(hash).toHex())) {
          sql.exec("DELETE FROM pages WHERE hash = ?", hash);
        }
      }
      tables = readTables(sql);
      throw undo;
    });
  } catch (err) {
    if (err !== undo) {
      throw err;
    }
  }
  return tables;
}

/** The bytes of an extent, and of a page's entry in an index, as export.proto describes them. */
const EXTENT = 36;
const INDEX_ENTRY = 44;

/** The SHA-256s in `packed`, in hex, each once: one in every `size` bytes, `at` bytes in. */
function hashesIn(packed: Uint8Array, size: number, at: number): string[] {
  return [...new Set(Array.from({ length: packed.length / size }, (_, i) => packed.slice(i * size + at, i * size + at + 32).toHex()))];
}

/** A value to store. A `bigint` is stored exactly. */
type Value = string | number | bigint | Uint8Array<ArrayBuffer> | null;

/**
 * Inserts a row with a value for each column of {@link REBUILT}. `filled`
 * has those of columns in {@link LEFT_OUT} that can't be empty.
 */
function insert<T extends keyof typeof REBUILT>(
  sql: SqlStorage,
  table: T,
  row: Readonly<Record<(typeof REBUILT)[T][number], Value>>,
  filled: Readonly<Record<string, Value>> = {},
): void {
  const values = Object.entries<Value>({ ...row, ...filled });
  sql.exec(
    `INSERT INTO ${table} (${values.map(([column]) => column).join(", ")}) VALUES (${values.map(([, v]) => (typeof v === "bigint" ? "CAST(? AS INTEGER)" : "?")).join(", ")})`,
    ...values.map(([, v]) => (typeof v === "bigint" ? v.toString() : v instanceof Uint8Array ? v.slice().buffer : v)),
  );
}

/** Who did something, as a record has it. */
interface By {
  readonly principal?: string;
  readonly device?: string;
  readonly machine?: string;
}

function by({ principal, device, machine }: By): { principal: string | null; device: string | null; machine: string | null } {
  return { principal: principal ?? null, device: device ?? null, machine: machine ?? null };
}

/**
 * Turns `records`, those a Backup's snapshot holds, back into rows, in an
 * empty Volume of their own, and returns its tables. It goes only by what
 * export.proto says of them.
 *
 * @throws if the records don't agree with one another.
 */
export function rebuild(records: readonly PlainRecord[]): Promise<Tables> {
  return runInDurableObject(env.VOLUMES.get(env.VOLUMES.newUniqueId()), (_, { storage }) =>
    storage.transactionSync(() => {
      storage.sql.exec("DELETE FROM inodes"); // A new Volume's root.
      writeRecords(storage.sql, records);
      return readTables(storage.sql);
    }),
  );
}

function writeRecords(sql: SqlStorage, records: readonly PlainRecord[]): void {
  const histories = new Map<bigint, ExportedHistory[]>();
  const namesLeft = new Map<bigint, ExportedNamesLeft[]>();
  let hoursKept: readonly bigint[] = [];
  for (const { label, value, chunks } of records) {
    if (value === null) {
      throw new Error(`${label} is gone, so a snapshot has no record of it`);
    }
    const { kind } = fromBinary(ExportedRecordSchema, value);
    let named: string[] = [];
    switch (kind.case) {
      case "entry": {
        const e = kind.value;
        if (e.kind !== Kind.FILE && e.kind !== Kind.FOLDER) {
          throw new Error(`${label} is neither a file nor a folder`);
        }
        insert(sql, "inodes", {
          ino: e.id,
          type: e.kind === Kind.FILE ? 1 : 2,
          size: e.size,
          generation: e.generation,
          btime_ns: e.createdNs,
          mtime_ns: e.writtenNs,
          ctime_ns: e.changedNs,
          win_attrs: e.attributes,
          lineage: e.kind === Kind.FOLDER && e.lineage === 0n ? null : e.lineage,
          became_ns: e.becameNs ?? null,
          ...by(e),
        });
        if (e.parent !== 0n) {
          insert(sql, "dirents", { parent: e.parent, name: e.name, ino: e.id }, { name_key: nameKey(e.name) });
        } else {
          mustAgree(`the name of ${label}, which is in no folder`, e.name, "");
        }
        break;
      }
      case "history":
        histories.set(kind.value.lineage, [...(histories.get(kind.value.lineage) ?? []), kind.value]);
        break;
      case "extents": {
        const { fileId, generation, list } = kind.value;
        if (list.case === undefined) {
          throw new Error(`${label} has no list`);
        }
        insert(sql, "generations", { ino: fileId, generation, paged: list.case === "index" ? 1 : 0, extents: list.value.slice() });
        named = list.case === "index" ? [] : hashesIn(list.value, EXTENT, 4);
        break;
      }
      case "page": {
        const { extents } = kind.value;
        insert(sql, "pages", { hash: new Uint8Array(createHash("sha256").update(extents).digest()), extents: extents.slice() }, { run: 0 });
        named = hashesIn(extents, EXTENT, 4);
        break;
      }
      case "namesLeft":
        namesLeft.set(kind.value.hour, [...(namesLeft.get(kind.value.hour) ?? []), kind.value]);
        break;
      case "namesKept":
        hoursKept = kind.value.hours;
        break;
      case "deletedFolder": {
        const f = kind.value;
        insert(
          sql,
          "departed_folders",
          { ino: f.id, path: f.path, win_attrs: f.attributes, btime_ns: f.createdNs, mtime_ns: f.writtenNs, deleted_ns: f.deletedNs, ...by(f) },
          { path_key: pathKey(f.path.split("/")) },
        );
        break;
      }
      case undefined:
        throw new Error(`${label} is of a kind this doesn't know`);
      default: {
        const unhandled: never = kind;
        throw new Error(`unhandled record ${String(unhandled)}`);
      }
    }
    // A Backup copies the chunks a record lists, as it can't look inside.
    mustAgree(`the chunks ${label} lists`, hashesIn(chunks, 32, 0).sort(), named.sort());
  }
  for (const [lineage, held] of histories) {
    writeHistory(sql, lineage, held);
  }
  mustAgree("the hours with names left", [...namesLeft.keys()].sort(), [...hoursKept].sort());
  for (const [hour, held] of namesLeft) {
    mustAgree(`the parts of hour ${String(hour)}`, held.map((r) => r.part).sort((a, b) => a - b), held.map((_, i) => i));
    for (const n of held.flatMap((r) => r.names)) {
      mustAgree("the hour a name was left in", n.leftNs / HOUR_NS, hour);
      insert(sql, "names_left", { left_ns: n.leftNs, ino: n.fileId, parent: n.parent, name: n.name, ...by(n) });
    }
  }
}

/** Writes the history of `lineage`, from every record of it. */
function writeHistory(sql: SqlStorage, lineage: bigint, held: readonly ExportedHistory[]): void {
  const parts = [...held].sort((a, b) => a.part - b.part);
  // Each says how many there are, and they're all there.
  mustAgree(`the parts of history ${String(lineage)}`, parts.map((r) => [r.part, r.parts]), parts.map((_, i) => [i, parts.length]));
  for (const g of parts.flatMap((r) => r.generations)) {
    insert(sql, "history", {
      lineage,
      ino: g.fileId,
      generation: g.generation,
      size: g.size,
      btime_ns: g.createdNs,
      mtime_ns: g.writtenNs,
      ctime_ns: g.changedNs,
      superseded_ns: g.supersededNs,
      parent: g.parent,
      name: g.name,
      win_attrs: g.attributes ?? null,
      became_ns: g.becameNs ?? null,
      ...by(g),
    });
  }
  const deleted = parts[0]?.deleted;
  if (deleted === undefined && parts.every((r) => r.generations.length === 0)) {
    throw new Error(`history ${String(lineage)} is empty, so its record should say it's gone`);
  }
  if (deleted !== undefined) {
    insert(sql, "departed", { lineage, ino: deleted.id, path: deleted.path, deleted_ns: deleted.deletedNs, ...by(deleted) }, { path_key: pathKey(deleted.path.split("/")) });
  }
}

/** Throws unless `got` and `want` are the same. */
function mustAgree(what: string, got: unknown, want: unknown): void {
  const [a, b] = [got, want].map((v) => JSON.stringify(v, (_, x: unknown) => (typeof x === "bigint" ? x.toString() : x)));
  if (a !== b) {
    throw new Error(`${what}: ${String(a)}, not ${String(b)}`);
  }
}

/** What a Backup does with an export: it keeps the newest of each record by its key, and looks inside none. */
export class Destination {
  private readonly records = new Map<string, PlainRecord>();
  /** The records each page had, by label. */
  readonly pages: string[][] = [];

  add(records: readonly PlainRecord[]): void {
    this.pages.push(records.map((r) => r.label));
    for (const record of records) {
      if (record.value === null) {
        this.records.delete(record.label);
      } else {
        this.records.set(record.label, record);
      }
    }
  }

  /** Drops every record no root needs, as pruning will, and returns the rest. */
  prune(): PlainRecord[] {
    const kept = new Set<string>();
    const keep = (record: PlainRecord): void => {
      if (!kept.has(record.label)) {
        kept.add(record.label);
        for (const label of record.needs) {
          const needed = this.records.get(label);
          if (needed === undefined) {
            throw new Error(`${record.label} needs ${label}, which the export never gave`);
          }
          keep(needed);
        }
      }
    };
    [...this.records.values()].filter((r) => r.root).forEach(keep);
    for (const label of this.records.keys()) {
      if (!kept.has(label)) {
        this.records.delete(label);
      }
    }
    return [...this.records.values()];
  }
}

/** Limits that one page is always within. */
export const ONE_PAGE: ExportLimits = { records: 100_000, bytes: 1 << 30, changes: 100_000, generations: 100_000 };

/** Runs an export to its end into `destination`, calling `between` after each page but the last, and returns what it ended with. */
export function exportAll(sql: SqlStorage, destination: Destination, from: ExportFrom, now: () => bigint, limits: ExportLimits = ONE_PAGE, between: () => void = () => undefined): string {
  let at = from;
  for (;;) {
    const page = exportPage(sql, at, now(), limits);
    if (page.kind !== "page") {
      throw new Error(`the export answered ${page.kind}`);
    }
    destination.add(page.records);
    if (page.finished) {
      return page.cursor;
    }
    between();
    at = { kind: "cursor", cursor: page.cursor };
  }
}

export const FULL: ExportFrom = { kind: "full" };
