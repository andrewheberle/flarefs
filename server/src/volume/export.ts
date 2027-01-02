import { create, toBinary, type MessageInitShape } from "@bufbuild/protobuf";
import { ExportedRecordSchema } from "../gen/flarefs/v1/export_pb";
import { ChangeKind, Kind } from "../gen/flarefs/v1/flarefs_pb";
import { HISTORY_CHANGED, NAMES_REMOVED, holdsAll, latestSeq } from "./changes";
import { chunksNamed, storedList } from "./extents";
import { HOUR_NS, NAMES_LEFT_KEPT_NS, byFields, deletedFolders, foldersAfter, listNamesLeft, type FolderRecord } from "./history";
import { incarnation } from "./incarnation";
import { CHANGES_KEPT_NS } from "./sweep";

/**
 * The export a Backup reads (ADR 0028): the Volume's metadata as records,
 * which the Worker seals (backup.ts) and the Backup keeps by their keys.
 * An entry is a file or folder, and a history a file's earlier Generations:
 * a snapshot holds those, and the record of each deleted folder. So it does the one record of which hours' names
 * left the Volume keeps, which needs the records of those names, a few for
 * a busy hour. A long history takes several records too, so that each is
 * bounded, and its first needs the rest. Extent lists and their pages never
 * change, and are only there for as long as another record needs them, as
 * are names once they expire.
 *
 * A full export reads each table a page at a time, while calls go on between
 * the pages. It then reads the `changes` log from where it was at the start,
 * and gives again whatever each change touched, until a page reaches the
 * log's end. Every record is then as it was at that moment, as a call changes
 * a record and logs it in one transaction. An export of what changed since
 * an earlier one only reads the log, the hours names have been left in
 * since, which aren't logged unless names are removed from one before they
 * expire, and which hours are kept. After a burst of renames, the names of
 * the last hours may not all fit, and the first export to begin once those
 * hours have ended gives the rest.
 *
 * Nothing is kept between pages: each page's cursor says where the next goes
 * on. So an export costs rows read, and writes none. The Worker seals the
 * cursors too, as they say things a Backup's holder shouldn't learn.
 */

/** A record, before it's sealed. */
export interface PlainRecord {
  /** Names the record in its Volume. */
  readonly label: string;
  /** An encoded ExportedRecord, or `null` if the record is gone. */
  readonly value: Uint8Array<ArrayBuffer> | null;
  readonly root: boolean;
  /** The labels of the records it needs. */
  readonly needs: readonly string[];
  /** The SHA-256s of the chunks it needs, end to end. */
  readonly chunks: Uint8Array<ArrayBuffer>;
}

/** What {@link exportPage} returns: a page, or why there's none. */
export type Exported =
  | {
      readonly kind: "page";
      readonly records: readonly PlainRecord[];
      readonly cursor: string;
      readonly finished: boolean;
      /** What the last page had no room for, if anything. */
      readonly leftOut: NamesLeftOut | null;
    }
  /** The cursor or the earlier export is too old, or from before a Rollback: only a full export will do. */
  | { readonly kind: "start over" }
  | { readonly kind: "malformed" };

/** The names left that an export's last page had no room for. */
export interface NamesLeftOut {
  /** How many records they take. */
  readonly parts: number;
  readonly names: number;
}

/** Where an export starts: a new full one, after an earlier one that finished, or where the last page left off. */
export type ExportFrom =
  | { readonly kind: "full" }
  | { readonly kind: "since"; readonly finished: string }
  | { readonly kind: "cursor"; readonly cursor: string };

/** How much one page may hold. Tests lower the limits. */
export interface ExportLimits {
  /** The most records, past those of the last thing read. */
  readonly records: number;
  /** The most bytes of records, past the last one. An RPC carries at most 32 MiB. */
  readonly bytes: number;
  /** The most rows of `changes` gathered into one set. */
  readonly changes: number;
  /** The most Generations one record of a history holds. It must stay the same throughout an export. */
  readonly generations: number;
}

export const EXPORT_LIMITS: ExportLimits = { records: 2_000, bytes: 4 * 1024 * 1024, changes: 1_000, generations: 1_000 };

/**
 * How old an export may be for another to start from it, or to go on: a day
 * less than the `changes` log goes back, so an export isn't cut short by
 * trimming while it runs.
 */
export const EXPORT_KEPT_NS = CHANGES_KEPT_NS - 24n * 60n * 60n * 1_000_000_000n;

/**
 * How far the object's clock may go back, as when it moves to another
 * machine: Generations superseded this long before an export are given by
 * the next one too.
 */
const CLOCK_MARGIN_NS = 60n * 60n * 1_000_000_000n;

/** The moment an export began, which the next one starts from. */
interface Start {
  /** The Volume's Incarnation, in hex. */
  readonly incarnation: string;
  /** Nanoseconds since the epoch, on the object's clock. */
  readonly ns: string;
  /** The garbage collection run in progress, or the last, which marks the extent pages written since (extents.ts). */
  readonly run: number;
}

/** The tables a full export reads, in order. Lists in the old format come before the new, which move.ts moves them to. */
const TABLES = ["entries", "histories", "old lists", "lists", "pages", "deleted folders", "names left"] as const;
/**
 * What an export reads before the log: {@link TABLES} for a full one, and
 * for one since another, only the hours names have been left in since.
 * Either reads only the hours that ended before it began, by
 * {@link CLOCK_MARGIN_NS}, as names can still be left in the rest, and
 * gives those with its last page (see {@link lastNames}).
 */
type Table = (typeof TABLES)[number] | "names since";

/** The most names one record of an hour's names left holds. It must stay the same from one export to the next, as the record of which hours are kept names their records by it. */
export const NAMES_PER_RECORD = 1_000;

/**
 * The most bytes of names left an export's last page gives, beside what
 * {@link ExportLimits} lets it hold: an RPC carries at most 32 MiB. One
 * record of the longest names takes under half of it, so the first always fits.
 */
const LAST_NAMES_BYTES = 4 * 1024 * 1024;

/** Where an export has got to. */
interface Position {
  readonly start: Start;
  /** What the export this one follows began with: extent lists and pages from before it have been given. */
  readonly since: Pick<Start, "ns" | "run">;
  /** Up to where the `changes` log has been read. */
  readonly seq: number;
  /** The table being read, and the key of the last row given; `null` once they've all been read. */
  readonly table: { readonly name: Table; readonly after: readonly (number | string)[] } | null;
  /**
   * The set of changes being given, up to `to`; `null` between sets. `thing`
   * is which of the files, folders and histories they touched comes next,
   * and `given` how many of its records have been given.
   */
  readonly set: { readonly to: number; readonly thing: number; readonly given: number } | null;
}

/**
 * Returns the next page of an export, or the first from where `from` says.
 * It runs in one synchronous step, so what it reads is all from one moment.
 */
export function exportPage(sql: SqlStorage, from: ExportFrom, now: bigint, limits: ExportLimits): Exported {
  const current: Start = { incarnation: incarnation(sql).toHex(), ns: now.toString(), run: gcRun(sql) };
  let at: Position;
  if (from.kind === "full") {
    at = { start: current, since: current, seq: latestSeq(sql), table: { name: TABLES[0], after: [] }, set: null };
  } else {
    const read = decode(from.kind === "since" ? from.finished : from.cursor);
    // An export that finished is a position with nothing left to give.
    if (read === null || (from.kind === "since" && (read.table !== null || read.set !== null))) {
      return { kind: "malformed" };
    }
    const since = from.kind === "since" ? read.start : read.since;
    if (read.start.incarnation !== current.incarnation || now - BigInt(since.ns) > EXPORT_KEPT_NS) {
      return { kind: "start over" };
    }
    at = from.kind === "cursor" ? read : { start: current, since, seq: read.seq, table: { name: "names since", after: [] }, set: null };
  }

  const page = new PageOf(limits);
  while (at.table !== null && !page.full) {
    at = readTable(sql, at, at.table, page, limits);
  }
  let finished = false;
  let leftOut: NamesLeftOut | null = null;
  while (at.table === null && !page.full) {
    const to = at.set?.to ?? nextSet(sql, at.seq, limits.changes);
    if (!holdsAll(sql, at.seq, to ?? latestSeq(sql))) {
      return { kind: "start over" }; // Trimmed, so what they touched isn't known.
    }
    if (to === null) {
      finished = true;
      // Past the limits, but only by LAST_NAMES_BYTES and the record of the hours kept.
      const last = lastNames(sql, at, now);
      for (const record of last.records) {
        page.add(record);
      }
      leftOut = last.leftOut;
      break;
    }
    at = readChanges(sql, at, to, page, limits);
  }
  return { kind: "page", records: page.records, cursor: encode(at), finished, leftOut };
}

/** The records of a page so far. */
class PageOf {
  readonly records: PlainRecord[] = [];
  private bytes = 0;

  constructor(private readonly limits: ExportLimits) {}

  get full(): boolean {
    return this.records.length >= this.limits.records || this.bytes >= this.limits.bytes;
  }

  add(record: PlainRecord): void {
    this.records.push(record);
    this.bytes += (record.value?.byteLength ?? 0) + record.chunks.byteLength + record.needs.length * 16 + 64;
  }
}

/** Gives the rows of a table after the last one given, until the page is full or they end. */
function readTable(sql: SqlStorage, at: Position, { name, after }: NonNullable<Position["table"]>, page: PageOf, limits: ExportLimits): Position {
  let last = after;
  for (const { key, records } of rowsOf(sql, at, name, after, limits)) {
    if (page.full) {
      return { ...at, table: { name, after: last } };
    }
    for (const record of records()) {
      page.add(record);
    }
    last = key;
  }
  const next = name === "names since" ? undefined : TABLES[TABLES.indexOf(name) + 1];
  return { ...at, table: next === undefined ? null : { name: next, after: [] } };
}

/** A row of a table, and the records it makes. */
interface TableRow {
  readonly key: readonly (number | string)[];
  readonly records: () => Iterable<PlainRecord>;
}

/** The rows of `table` after the one whose key is `after`, read as they're asked for. */
function* rowsOf(
  sql: SqlStorage,
  at: Position,
  table: Table,
  after: readonly (number | string)[],
  limits: ExportLimits,
): Generator<TableRow> {
  const [first = 0, second = 0] = after;
  // Names left before then have expired, whether or not garbage collection has removed them yet.
  const kept = BigInt(at.start.ns) - NAMES_LEFT_KEPT_NS;
  switch (table) {
    case "names left":
    case "names since": {
      if (after.length > 0 && typeof first === "number") {
        const parts = namesParts(sql, first, kept);
        for (let part = Number(second) + 1; part < parts; part++) {
          yield { key: [first, part], records: () => [namesRecord(sql, first, kept, part)] };
        }
      }
      const next = after.length > 0 ? BigInt(Number(first) + 1) * HOUR_NS : 0n;
      const settled = settledHour(at.start) * HOUR_NS;
      // The last page of the one before may have left out names of the first
      // hour still open then, even if all were left before the margin. Its
      // first record always fitted, so an hour of one has nothing to give again.
      const firstOpen = settledHour(at.since);
      const sinceNs = table === "names since" && namesParts(sql, Number(firstOpen), kept) > 1 ? firstOpen * HOUR_NS : BigInt(at.since.ns) - CLOCK_MARGIN_NS;
      // An export since another gives the hours names have been left in
      // since it began, and the hour the oldest kept are in, as those
      // before them have expired since, and its records' parts have moved.
      // The hours before it have none left, and the record of the hours
      // kept no longer needs theirs.
      const ranges: (readonly [bigint, bigint])[] =
        table === "names left"
          ? [[kept, settled]]
          : [
              [kept, (kept / HOUR_NS + 1n) * HOUR_NS],
              [sinceNs, settled],
            ];
      const hours = new Set<number>();
      for (const [from, to] of ranges) {
        for (const hour of hoursOfNames(sql, from > next ? from : next, to)) {
          hours.add(hour);
        }
      }
      for (const hour of [...hours].sort((a, b) => a - b)) {
        const parts = namesParts(sql, hour, kept);
        for (let part = 0; part < parts; part++) {
          yield { key: [hour, part], records: () => [namesRecord(sql, hour, kept, part)] };
        }
      }
      return;
    }
    case "entries":
      for (const { ino } of sql.exec<{ ino: number }>("SELECT ino FROM inodes WHERE ino > ? ORDER BY ino", first)) {
        yield { key: [ino], records: () => [entryRecord(sql, ino)] };
      }
      return;
    case "histories": {
      // Some histories are only a delete's record, and most have none. Each
      // query reads in the order of its table's key.
      const partsOf = function* (lineage: number, from: number): Generator<TableRow> {
        const parts = historyParts(sql, lineage, limits);
        for (let part = from; part < parts; part++) {
          yield { key: [lineage, part], records: () => [historyRecord(sql, lineage, part, parts, limits)] };
        }
      };
      if (after.length > 0 && typeof first === "number") {
        yield* partsOf(first, Number(second) + 1); // The rest of the last one given.
      }
      const kept = sql.exec<{ lineage: number }>("SELECT DISTINCT lineage FROM history WHERE lineage > ? ORDER BY lineage", first);
      const deleted = sql.exec<{ lineage: number }>("SELECT lineage FROM departed WHERE lineage > ? ORDER BY lineage", first);
      for (const lineage of merged(kept, deleted)) {
        yield* partsOf(lineage, 0);
      }
      return;
    }
    case "old lists":
    case "lists": {
      const from = table === "lists" ? "generations" : "extent_pages";
      const rows = sql.exec<{ ino: number; generation: number }>(
        `SELECT DISTINCT ino, generation FROM ${from} WHERE (ino, generation) > (?, ?) ORDER BY ino, generation`,
        first,
        second,
      );
      for (const { ino, generation } of rows) {
        // The pages of a list in the old format aren't in `pages` yet.
        yield { key: [ino, generation], records: () => listRecords(sql, ino, generation, () => table === "old lists") };
      }
      return;
    }
    case "pages": {
      const start = typeof first === "string" ? Uint8Array.fromHex(first) : new Uint8Array(0);
      const rows = sql.exec<{ hash: ArrayBuffer; extents: ArrayBuffer }>("SELECT hash, extents FROM pages WHERE hash > ? ORDER BY hash", start.buffer);
      for (const { hash, extents } of rows) {
        const name = new Uint8Array(hash).toHex();
        yield { key: [name], records: () => [pageRecord(name, new Uint8Array(extents))] };
      }
      return;
    }
    case "deleted folders":
      for (const folder of foldersAfter(sql, Number(first))) {
        yield { key: [folder.id], records: () => [folderRecord(folder.id, folder)] };
      }
      return;
    default: {
      const unhandled: never = table;
      throw new Error(`unhandled table ${String(unhandled)}`);
    }
  }
}

/** The first hour names may still be left in, as an export began at `start`: those before have ended. */
function settledHour(start: Pick<Start, "ns">): bigint {
  return (BigInt(start.ns) - CLOCK_MARGIN_NS) / HOUR_NS;
}

/** The hours with names left from `from` up to `to`, in order. */
function hoursOfNames(sql: SqlStorage, from: bigint, to: bigint): number[] {
  return sql
    .exec<{ hour: number }>(
      `SELECT DISTINCT left_ns / ${HOUR_NS.toString()} AS hour FROM names_left
       WHERE left_ns >= CAST(? AS INTEGER) AND left_ns < CAST(? AS INTEGER) ORDER BY hour`,
      from.toString(),
      to.toString(),
    )
    .toArray()
    .map((row) => row.hour);
}

/**
 * What an export gives with its last page, in one step with it: the names
 * left in the hours names may still be left in as it began, and the record
 * of which hours are kept, which needs those and the hours the export gave
 * before, or an earlier one did. Every export gives it, so the Backup's
 * snapshot drops the names that have expired since the last.
 *
 * It gives the records that fit in {@link LAST_NAMES_BYTES}, and the record
 * of the hours kept needs only those, so a snapshot never needs one it lacks.
 * The first export to begin once an hour has ended gives the rest of it, as
 * it gives every hour that was open when the one before it began.
 */
function lastNames(sql: SqlStorage, at: Position, now: bigint): { readonly records: readonly PlainRecord[]; readonly leftOut: NamesLeftOut | null } {
  const kept = BigInt(at.start.ns) - NAMES_LEFT_KEPT_NS;
  const settled = settledHour(at.start) * HOUR_NS;
  // The hours still open go in first, the oldest before the others. The next
  // export gives the oldest again only if it has names from late in the hour,
  // or more than one record, so its first record mustn't be left out.
  const hours = new Set(hoursOfNames(sql, settled > kept ? settled : kept, BigInt(Number.MAX_SAFE_INTEGER) * HOUR_NS));
  // Garbage collection may have expired names left before then since the
  // export began, moving the records of the hours they were in after it gave
  // them, so it gives those hours again. Those before them have none left.
  // They go in last, as their names have under an hour left. The next export
  // gives those still kept by then.
  const expired = now - NAMES_LEFT_KEPT_NS;
  for (const hour of expired > kept ? hoursOfNames(sql, kept, (expired / HOUR_NS + 1n) * HOUR_NS) : []) {
    hours.add(hour);
  }
  const records: PlainRecord[] = [];
  /** How many records of each hour were given. */
  const given = new Map<number, number>();
  let bytes = 0;
  let full = false;
  const leftOut = { parts: 0, names: 0 };
  for (const hour of hours) {
    const names = namesCount(sql, hour, kept);
    const parts = Math.ceil(names / NAMES_PER_RECORD);
    let part = 0;
    // Once one doesn't fit, no more are read.
    while (part < parts && !full) {
      const record = namesRecord(sql, hour, kept, part);
      const size = record.value?.byteLength ?? 0;
      if (bytes + size > LAST_NAMES_BYTES) {
        full = true;
      } else {
        bytes += size;
        records.push(record);
        part++;
      }
    }
    given.set(hour, part);
    leftOut.parts += parts - part;
    leftOut.names += Math.max(0, names - part * NAMES_PER_RECORD);
  }
  records.push(namesKeptRecord(sql, kept, given));
  return { records, leftOut: leftOut.parts === 0 ? null : leftOut };
}

/** Every record of the names left in `hour` since `kept`. */
function* hourRecords(sql: SqlStorage, hour: number, kept: bigint): Generator<PlainRecord> {
  const parts = namesParts(sql, hour, kept);
  for (let part = 0; part < parts; part++) {
    yield namesRecord(sql, hour, kept, part);
  }
}

/** How many records the names left in `hour` since `kept` take. */
function namesParts(sql: SqlStorage, hour: number, kept: bigint): number {
  return Math.ceil(namesCount(sql, hour, kept) / NAMES_PER_RECORD);
}

/** How many names were left in `hour` since `kept`. */
function namesCount(sql: SqlStorage, hour: number, kept: bigint): number {
  const [from, to] = hourBounds(hour, kept);
  return sql
    .exec<{ n: number }>(
      "SELECT COUNT(*) AS n FROM names_left WHERE left_ns >= CAST(? AS INTEGER) AND left_ns < CAST(? AS INTEGER)",
      from.toString(),
      to.toString(),
    )
    .one().n;
}

/** Where the names left in `hour` since `kept` start, and where they end. */
function hourBounds(hour: number, kept: bigint): readonly [bigint, bigint] {
  const start = BigInt(hour) * HOUR_NS;
  return [start > kept ? start : kept, start + HOUR_NS];
}

/**
 * Record `part`, from 0, of those the names left in `hour` since `kept`
 * take (see {@link namesParts}), as they are now. The record of which
 * hours are kept needs it, as long as it's kept.
 */
function namesRecord(sql: SqlStorage, hour: number, kept: bigint, part: number): PlainRecord {
  const [from, to] = hourBounds(hour, kept);
  const names = listNamesLeft(sql, from, to, part * NAMES_PER_RECORD, NAMES_PER_RECORD);
  return {
    label: namesLabel(hour, part),
    value: encodeRecord({
      case: "namesLeft",
      value: {
        hour: BigInt(hour),
        part,
        names: names.map((n) => ({
          fileId: BigInt(n.id),
          parent: BigInt(n.parent),
          name: n.name,
          leftNs: n.leftNs,
          ...byFields(n.by),
        })),
      },
    }),
    root: false,
    needs: [],
    chunks: NO_CHUNKS,
  };
}

/**
 * The record of which hours' names left since `kept` the Volume keeps, which
 * needs each of their records. Of an hour in `given`, it needs only as many
 * as that says, and leaves out the hour if that's none.
 */
function namesKeptRecord(sql: SqlStorage, kept: bigint, given: ReadonlyMap<number, number>): PlainRecord {
  const hours = sql
    .exec<{ hour: number; n: number }>(
      `SELECT left_ns / ${HOUR_NS.toString()} AS hour, COUNT(*) AS n FROM names_left WHERE left_ns >= CAST(? AS INTEGER)
       GROUP BY hour ORDER BY hour`,
      kept.toString(),
    )
    .toArray()
    .map(({ hour, n }) => ({ hour, parts: given.get(hour) ?? Math.ceil(n / NAMES_PER_RECORD) }))
    .filter(({ parts }) => parts > 0);
  return {
    label: NAMES_KEPT_LABEL,
    value: encodeRecord({ case: "namesKept", value: { hours: hours.map(({ hour }) => BigInt(hour)) } }),
    root: true,
    needs: hours.flatMap(({ hour, parts }) => Array.from({ length: parts }, (_, part) => namesLabel(hour, part))),
    chunks: NO_CHUNKS,
  };
}


/** The lineages of both queries, each in ascending order, in that order and each once. */
function* merged(a: Iterable<{ lineage: number }>, b: Iterable<{ lineage: number }>): Generator<number> {
  const [as, bs] = [a[Symbol.iterator](), b[Symbol.iterator]()];
  let [x, y] = [as.next(), bs.next()];
  while (x.done !== true || y.done !== true) {
    const [left, right] = [x.done === true ? Infinity : x.value.lineage, y.done === true ? Infinity : y.value.lineage];
    yield Math.min(left, right);
    if (left <= right) {
      x = as.next();
    }
    if (right <= left) {
      y = bs.next();
    }
  }
}

/** The last of the next set of changes after `seq`, or `null` if there are none. */
function nextSet(sql: SqlStorage, seq: number, limit: number): number | null {
  return sql
    .exec<{ last: number | null }>("SELECT MAX(seq) AS last FROM (SELECT seq FROM changes WHERE seq > ? ORDER BY seq LIMIT ?)", seq, limit)
    .one().last;
}

/**
 * Gives what the changes after the last set, up to `to`, touched, as it is
 * now. If the page fills part-way through one of those things, the next page
 * passes over as many of its records as were given. Should the thing have
 * changed since, that's logged after `to`, so a later set gives it again,
 * whatever was passed over. Nothing else moves, as which things the changes
 * touched, and their order, are fixed.
 */
function readChanges(sql: SqlStorage, at: Position, to: number, page: PageOf, limits: ExportLimits): Position {
  const pages = new Set<string>();
  const things = touched(sql, at.seq, to, BigInt(at.start.ns) - NAMES_LEFT_KEPT_NS, limits);
  for (let thing = at.set?.thing ?? 0; thing < things.length; thing++) {
    const before = thing === at.set?.thing ? at.set.given : 0;
    let given = 0;
    for (const record of things[thing]?.(at.since, pages) ?? []) {
      if (given >= before) {
        if (page.full) {
          return { ...at, set: { to, thing, given } };
        }
        page.add(record);
      }
      given++;
    }
  }
  return { ...at, seq: to, set: null };
}

/**
 * Makes the records of a file, folder or history, with the extent lists and
 * pages it may have gained since an export. It leaves out the pages in
 * `pages`, and adds those it gives.
 */
type Touched = (since: Position["since"], pages: Set<string>) => Iterable<PlainRecord>;

/** The kind of a name that went, as the `changes` table has it. */
const UNLINKED: number = ChangeKind.UNLINKED;

/** What the changes after `seq`, up to `to`, touched, in the order they first did, with the names left since `kept` in an hour that lost some. */
function touched(sql: SqlStorage, seq: number, to: number, kept: bigint, limits: ExportLimits): Touched[] {
  const things = new Map<string, Touched>();
  const entry = (ino: number): void => {
    things.set(entryLabel(ino), (since, pages) => entryRecords(sql, ino, since, pages));
  };
  const folders = new Set<number>();
  for (const { ino, parent, lineage, kind } of sql.exec<{ ino: number; parent: number | null; lineage: number | null; kind: number }>(
    "SELECT ino, parent, lineage, kind FROM changes WHERE seq > ? AND seq <= ? ORDER BY seq",
    seq,
    to,
  )) {
    if (kind === NAMES_REMOVED) {
      if (parent !== null) {
        things.set(namesLabel(parent, 0), () => hourRecords(sql, parent, kept));
      }
      continue;
    }
    // Without a lineage, it's a folder. It was deleted, or its record went.
    if (lineage === null && (kind === UNLINKED || kind === HISTORY_CHANGED)) {
      folders.add(ino);
      if (kind === HISTORY_CHANGED) {
        continue;
      }
    }
    entry(ino);
    if (parent !== null) {
      entry(parent); // Its times moved.
    }
    if (lineage !== null) {
      things.set(historyLabel(lineage), (since, pages) => historyRecords(sql, lineage, since, pages, limits));
    }
  }
  // Each look for records by ID reads them all, so there's one for the set.
  let deleted: Map<number, FolderRecord> | undefined;
  for (const ino of folders) {
    things.set(folderLabel(ino), () => {
      deleted ??= deletedFolders(sql, [...folders]);
      return [folderRecord(ino, deleted.get(ino))];
    });
  }
  return [...things.values()];
}

/** File or folder `ino`, and its content's extent list. */
function* entryRecords(sql: SqlStorage, ino: number, since: Position["since"], pages: Set<string>): Generator<PlainRecord> {
  yield entryRecord(sql, ino);
  const file = sql.exec<{ generation: number }>("SELECT generation FROM inodes WHERE ino = ? AND type = 1 AND size > 0", ino).toArray()[0];
  if (file !== undefined) {
    yield* newListRecords(sql, ino, file.generation, since, pages);
  }
}

/**
 * The history of `lineage`, and the extent lists of the Generations
 * superseded since. Any from before was given with the export that began
 * then, or an earlier one, as a file's content or in its history.
 */
function* historyRecords(
  sql: SqlStorage,
  lineage: number,
  since: Position["since"],
  pages: Set<string>,
  limits: ExportLimits,
): Generator<PlainRecord> {
  const parts = historyParts(sql, lineage, limits);
  for (let part = 0; part < parts; part++) {
    yield historyRecord(sql, lineage, part, parts, limits);
  }
  const rows = sql
    .exec<{ ino: number; generation: number }>(
      "SELECT ino, generation FROM history WHERE lineage = ? AND superseded_ns >= CAST(? AS INTEGER) ORDER BY ino, generation",
      lineage,
      (BigInt(since.ns) - CLOCK_MARGIN_NS).toString(),
    )
    .toArray();
  for (const { ino, generation } of rows) {
    yield* newListRecords(sql, ino, generation, since, pages);
  }
}

/** A Generation's extent list, and those of its pages written since that aren't in `pages`. */
function newListRecords(sql: SqlStorage, ino: number, generation: number, since: Position["since"], pages: Set<string>): Iterable<PlainRecord> {
  return listRecords(sql, ino, generation, (name) => {
    const fresh = !pages.has(name) && writtenSince(sql, name, since.run);
    pages.add(name);
    return fresh;
  });
}

/** Whether the extent page `name` may have been written in or after garbage collection run `run`, or isn't in `pages` yet. */
function writtenSince(sql: SqlStorage, name: string, run: number): boolean {
  const row = sql.exec<{ run: number }>("SELECT run FROM pages WHERE hash = ?", Uint8Array.fromHex(name).buffer).toArray()[0];
  return row === undefined || row.run >= run;
}

const NO_CHUNKS = new Uint8Array(0);

const entryLabel = (ino: number): string => `entry ${String(ino)}`;
const historyLabel = (lineage: number, part = 0): string => `history ${String(lineage)}${part === 0 ? "" : ` ${String(part)}`}`;
const folderLabel = (ino: number): string => `deleted folder ${String(ino)}`;
const listLabel = (ino: number, generation: number): string => `extents ${String(ino)} ${String(generation)}`;
const pageLabel = (hash: string): string => `page ${hash}`;
const namesLabel = (hour: number, part: number): string => `names left ${String(hour)} ${String(part)}`;
const NAMES_KEPT_LABEL = "names kept";

/** File or folder `ino` as it is now, or that it's gone. A file open without a name is kept, as its content joins its history later. */
function entryRecord(sql: SqlStorage, ino: number): PlainRecord {
  const row = sql
    .exec<{
      type: number;
      size: number;
      generation: number;
      btime: string;
      mtime: string;
      ctime: string;
      win_attrs: number;
      lineage: number;
      machine: string | null;
      became: string | null;
      principal: string | null;
      device: string | null;
      parent: number | null;
      name: string | null;
    }>(
      `SELECT i.type, i.size, i.generation, CAST(i.btime_ns AS TEXT) AS btime, CAST(i.mtime_ns AS TEXT) AS mtime,
         CAST(i.ctime_ns AS TEXT) AS ctime, i.win_attrs, COALESCE(i.lineage, i.ino) AS lineage, i.machine,
         CAST(i.became_ns AS TEXT) AS became, i.principal, i.device, d.parent, d.name
       FROM inodes i LEFT JOIN dirents d ON d.ino = i.ino WHERE i.ino = ?`,
      ino,
    )
    .toArray()[0];
  if (row === undefined) {
    return { label: entryLabel(ino), value: null, root: true, needs: [], chunks: NO_CHUNKS };
  }
  const file = row.type === 1;
  return {
    label: entryLabel(ino),
    value: encodeRecord({
      case: "entry",
      value: {
        id: BigInt(ino),
        parent: BigInt(row.parent ?? 0),
        name: row.name ?? "",
        kind: file ? Kind.FILE : Kind.FOLDER,
        size: BigInt(row.size),
        generation: BigInt(row.generation),
        attributes: row.win_attrs,
        createdNs: BigInt(row.btime),
        writtenNs: BigInt(row.mtime),
        changedNs: BigInt(row.ctime),
        lineage: BigInt(file ? row.lineage : 0),
        ...byFields(row),
        ...(row.became === null ? {} : { becameNs: BigInt(row.became) }),
      },
    }),
    root: true,
    needs: file && row.size > 0 ? [listLabel(ino, row.generation)] : [],
    chunks: NO_CHUNKS,
  };
}

/** The record of deleted folder `ino`, or that it's gone. */
function folderRecord(ino: number, folder: FolderRecord | undefined): PlainRecord {
  return {
    label: folderLabel(ino),
    value:
      folder === undefined
        ? null
        : encodeRecord({
            case: "deletedFolder",
            value: {
              id: BigInt(ino),
              path: folder.path.join("/"),
              deletedNs: folder.deletedNs,
              attributes: folder.attributes,
              createdNs: folder.createdNs,
              writtenNs: folder.writtenNs,
              ...byFields(folder.deletedBy),
            },
          }),
    root: true,
    needs: [],
    chunks: NO_CHUNKS,
  };
}

/** How many records the history of `lineage` takes: at least one, which says it's gone if it is. */
function historyParts(sql: SqlStorage, lineage: number, limits: ExportLimits): number {
  const { n } = sql.exec<{ n: number }>("SELECT COUNT(*) AS n FROM history WHERE lineage = ?", lineage).one();
  return Math.max(1, Math.ceil(n / limits.generations));
}

/**
 * Record `part`, from 0, of the `parts` the history of `lineage` takes (see
 * {@link historyParts}), as it is now, or that it's gone. Only the first is a root, and it needs the others, so those a
 * history no longer takes are dropped without being told of.
 */
function historyRecord(sql: SqlStorage, lineage: number, part: number, parts: number, limits: ExportLimits): PlainRecord {
  const generations = sql
    .exec<{
      ino: number;
      generation: number;
      size: number;
      btime: string;
      mtime: string;
      ctime: string;
      superseded: string;
      machine: string | null;
      became: string | null;
      principal: string | null;
      device: string | null;
      parent: number | null;
      name: string | null;
      win_attrs: number | null;
    }>(
      `SELECT ino, generation, size, CAST(btime_ns AS TEXT) AS btime, CAST(mtime_ns AS TEXT) AS mtime, CAST(ctime_ns AS TEXT) AS ctime,
         CAST(superseded_ns AS TEXT) AS superseded, machine, CAST(became_ns AS TEXT) AS became, principal, device, parent, name, win_attrs
       FROM history WHERE lineage = ? ORDER BY ino, generation LIMIT ? OFFSET ?`,
      lineage,
      limits.generations,
      part * limits.generations,
    )
    .toArray();
  const deleted = sql
    .exec<{ ino: number; path: string; deleted: string; principal: string | null; device: string | null; machine: string | null }>(
      "SELECT ino, path, CAST(deleted_ns AS TEXT) AS deleted, principal, device, machine FROM departed WHERE lineage = ?",
      lineage,
    )
    .toArray()[0];
  if (generations.length === 0 && deleted === undefined) {
    return { label: historyLabel(lineage), value: null, root: true, needs: [], chunks: NO_CHUNKS };
  }
  const rest = part === 0 ? Array.from({ length: parts - 1 }, (_, i) => historyLabel(lineage, i + 1)) : [];
  return {
    label: historyLabel(lineage, part),
    value: encodeRecord({
      case: "history",
      value: {
        lineage: BigInt(lineage),
        part,
        parts,
        generations: generations.map((g) => ({
          fileId: BigInt(g.ino),
          generation: BigInt(g.generation),
          size: BigInt(g.size),
          createdNs: BigInt(g.btime),
          writtenNs: BigInt(g.mtime),
          changedNs: BigInt(g.ctime),
          supersededNs: BigInt(g.superseded),
          ...byFields(g),
          ...(g.became === null ? {} : { becameNs: BigInt(g.became) }),
          parent: BigInt(g.parent ?? 0),
          name: g.name ?? "",
          ...(g.win_attrs === null ? {} : { attributes: g.win_attrs }),
        })),
        ...(deleted === undefined
          ? {}
          : { deleted: { id: BigInt(deleted.ino), path: deleted.path, deletedNs: BigInt(deleted.deleted), ...byFields(deleted) } }),
      },
    }),
    root: part === 0,
    // An empty Generation, as a deleted empty file's is, has no extent list.
    needs: [...rest, ...generations.filter((g) => g.size > 0).map((g) => listLabel(g.ino, g.generation))],
    chunks: NO_CHUNKS,
  };
}

/** A Generation's extent list, if it's still kept, and those of its pages that `wanted` says to give. */
function* listRecords(sql: SqlStorage, ino: number, generation: number, wanted: (page: string) => boolean): Generator<PlainRecord> {
  const list = storedList(sql, ino, generation);
  if (list === null) {
    return;
  }
  const named = list.pages.map((page) => ({ name: page.hash.toHex(), read: page.read }));
  yield {
    label: listLabel(ino, generation),
    value: encodeRecord({
      case: "extents",
      value: {
        fileId: BigInt(ino),
        generation: BigInt(generation),
        list: list.paged ? { case: "index", value: list.packed } : { case: "extents", value: list.packed },
      },
    }),
    root: false,
    needs: named.map(({ name }) => pageLabel(name)),
    chunks: list.paged ? NO_CHUNKS : chunksNamed(list.packed),
  };
  for (const { name, read } of named) {
    if (wanted(name)) {
      yield pageRecord(name, read());
    }
  }
}

function pageRecord(hash: string, extents: Uint8Array<ArrayBuffer>): PlainRecord {
  return { label: pageLabel(hash), value: encodeRecord({ case: "page", value: { extents } }), root: false, needs: [], chunks: chunksNamed(extents) };
}

function encodeRecord(kind: NonNullable<MessageInitShape<typeof ExportedRecordSchema>["kind"]>): Uint8Array<ArrayBuffer> {
  return toBinary(ExportedRecordSchema, create(ExportedRecordSchema, { kind }));
}

function gcRun(sql: SqlStorage): number {
  return sql.exec<{ run: number }>("SELECT run FROM gc").one().run;
}

function encode(at: Position): string {
  return btoa(JSON.stringify(at)).replaceAll("+", "-").replaceAll("/", "_").replaceAll("=", "");
}

/** Reads a position a client sent back, or returns `null` if it isn't one. */
function decode(text: string): Position | null {
  let value: unknown;
  try {
    value = JSON.parse(atob(text.replaceAll("-", "+").replaceAll("_", "/")));
  } catch {
    return null;
  }
  const start = field(value, "start");
  const since = field(value, "since");
  const seq = field(value, "seq");
  const table = field(value, "table");
  const set = field(value, "set");
  const id = field(start, "incarnation");
  const [startNs, startRun, sinceNs, sinceRun] = [field(start, "ns"), field(start, "run"), field(since, "ns"), field(since, "run")];
  if (typeof id !== "string" || !isTime(startNs) || !isCount(startRun) || !isTime(sinceNs) || !isCount(sinceRun) || !isCount(seq)) {
    return null;
  }
  const readTable = table === null ? null : tableFrom(table);
  const readSet = set === null ? null : setFrom(set);
  if (readTable === undefined || readSet === undefined) {
    return null;
  }
  return { start: { incarnation: id, ns: startNs, run: startRun }, since: { ns: sinceNs, run: sinceRun }, seq, table: readTable, set: readSet };
}

function tableFrom(value: unknown): Position["table"] | undefined {
  // A const assertion, not a cast: it keeps the literal's type for the union.
  const name = [...TABLES, "names since" as const].find((t) => t === field(value, "name"));
  const after = field(value, "after");
  if (name === undefined || !Array.isArray(after)) {
    return undefined;
  }
  const key: unknown[] = after;
  const valid = key.length === 0 || (name === "pages" ? key.length === 1 && isHash(key[0]) : key.length <= 2 && key.every(isCount));
  return valid ? { name, after: key.filter((k) => isCount(k) || isHash(k)) } : undefined;
}

function setFrom(value: unknown): Position["set"] | undefined {
  const [to, thing, given] = [field(value, "to"), field(value, "thing"), field(value, "given")];
  return isCount(to) && isCount(thing) && isCount(given) ? { to, thing, given } : undefined;
}

function field(value: unknown, name: string): unknown {
  return typeof value === "object" && value !== null ? (Reflect.get(value, name) as unknown) : undefined;
}

function isCount(value: unknown): value is number {
  return Number.isSafeInteger(value) && Number(value) >= 0;
}

function isTime(value: unknown): value is string {
  return typeof value === "string" && /^\d{1,19}$/.test(value);
}

function isHash(value: unknown): value is string {
  return typeof value === "string" && /^[0-9a-f]{64}$/.test(value);
}
