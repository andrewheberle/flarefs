import { fromBinary } from "@bufbuild/protobuf";
import { env } from "cloudflare:workers";
import { runInDurableObject } from "cloudflare:test";
import { afterEach, describe, expect, it, vi } from "vitest";
import { ExportPageSchema, ExportedRecordSchema, type ExportPage, type ExportedHistory, type ExportedRecord } from "../src/gen/flarefs/v1/export_pb";
import { Disposition, Want } from "../src/gen/flarefs/v1/flarefs_pb";
import { changesSince, lastSeq, reachesBack, recordHistoryChange } from "../src/volume/changes";
import { chunkKey, recordChunk } from "../src/volume/chunks";
import { restore } from "../src/volume/content";
import { EXPORT_KEPT_NS, EXPORT_LIMITS, exportPage, type ExportFrom, type ExportLimits, type PlainRecord } from "../src/volume/export";
import { moveExtents, pagesNamed, readExtents, removeExtents, type Extent } from "../src/volume/extents";
import { Phase } from "../src/volume/gc";
import { DELETED_KEPT_NS, NAMES_LEFT_KEPT_NS, expireBatch, expireFolders, expireNamesLeft } from "../src/volume/history";
import { VolumeObject } from "../src/volume/object";
import { PageSweep } from "../src/volume/pages";
import { putSettings } from "../src/volume/settings";
import { Refusal } from "../src/volume/refusal";
import { ALL, DELETE, READ, WRITE } from "../src/volume/share";
import { sweepBatch, type SweepStore } from "../src/volume/sweep";
import { ROOT, open, posixRename, release, restoreFolder, setDelete, setInfo, unlink, type OpenResult } from "../src/volume/volume";
import { serveSealedChunk } from "../src/backup";
import { issueKey } from "./key";
import { listOf, plain, randomFrom, writeOldExtents } from "./lists";
import { commit } from "./referencing";
import { cipherOf, sealOf } from "./sealed";
import { send } from "./web";

const NS_PER_SECOND = 1_000_000_000n;
const HOUR = 3_600n * NS_PER_SECOND;
const DAY = 24n * HOUR;
const NOW = 1_800_000_000n * NS_PER_SECOND;
const ONE_PAGE: ExportLimits = { records: 100_000, bytes: 1 << 30, changes: 100_000, generations: 100_000 };

afterEach(() => {
  vi.restoreAllMocks();
});

function inVolume<T>(fn: (sql: SqlStorage, storage: DurableObjectStorage) => T): Promise<T> {
  const stub = env.VOLUMES.get(env.VOLUMES.newUniqueId());
  return runInDurableObject(stub, (_, { storage }) => fn(storage.sql, storage));
}

/** Opens `path` in Session "a" for everything, sharing everything. */
function openAt(sql: SqlStorage, path: readonly string[], now: bigint, disposition = Disposition.OPEN_IF, want = Want.FILE): OpenResult {
  return open(sql, { session: "a", path: [...path], disposition, want, attributes: 0, access: READ | WRITE | DELETE, share: ALL, posix: false }, now);
}

/** Commits `extents`, whose chunks the Volume has, to a file open in Session "a". */
function save(sql: SqlStorage, file: { readonly id: number; readonly handle: number }, extents: readonly Extent[], now: bigint): void {
  const { generation } = sql.exec<{ generation: number }>("SELECT generation FROM inodes WHERE ino = ?", file.id).one();
  const size = extents.reduce((n, e) => n + e.length, 0);
  commit(sql, { session: "a", id: file.id, handle: file.handle, baseGeneration: generation, size, extents }, now);
}

/** Creates `path`, saves `extents` to it and closes it. */
function write(sql: SqlStorage, path: readonly string[], extents: readonly Extent[], now: bigint): number {
  const { entry, handle } = openAt(sql, path, now);
  save(sql, { id: entry.id, handle }, extents, now);
  release(sql, "a", handle, now);
  return entry.id;
}

function store(sql: SqlStorage, extents: readonly Extent[]): void {
  for (const { sha256, length } of extents) {
    recordChunk(sql, sha256.toHex(), length, NOW, true);
  }
}

/** What a Backup does with an export: it keeps the newest of each record by its key, and looks inside none. */
class Destination {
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

/** A Volume's metadata as a restore would see it, to compare. Times are text, and so are extents. */
interface Contents {
  readonly entries: Record<string, unknown>;
  readonly histories: Record<string, unknown>;
  /** Each Generation that a file has or a history keeps. */
  readonly lists: Record<string, readonly string[]>;
  /** The SHA-256s of every chunk they name. */
  readonly chunks: readonly string[];
  /** The names files left, oldest first. */
  readonly names: readonly (readonly string[])[];
  /** The deleted folders, by ID. */
  readonly folders: Record<string, readonly string[]>;
}

/** Reads what a Backup holds, opening its records. */
function contentsOf(records: readonly PlainRecord[]): Contents {
  const opened = records.map((r) => (r.value === null ? undefined : fromBinary(ExportedRecordSchema, r.value).kind));
  const pages = new Map<string, Uint8Array>();
  records.forEach(({ label }, i) => {
    const kind = opened[i];
    if (kind?.case === "page") {
      pages.set(label.replace("page ", ""), kind.value.extents);
    }
  });
  const entries: Contents["entries"] = {};
  const histories: Contents["histories"] = {};
  const parts = new Map<string, ExportedHistory[]>();
  const lists: Record<string, readonly string[]> = {};
  const names: string[][] = [];
  const folders: Record<string, readonly string[]> = {};
  for (const kind of opened) {
    switch (kind?.case) {
      case "entry": {
        const e = kind.value;
        entries[String(e.id)] = [
          e.parent, e.name, e.kind, e.size, e.generation, e.attributes, e.createdNs, e.writtenNs, e.changedNs, e.lineage, e.machine ?? null,
          e.becameNs ?? null, e.principal ?? null, e.device ?? null,
        ].map(String);
        break;
      }
      case "namesLeft":
        names.push(...kind.value.names.map((n) => [n.leftNs, n.fileId, n.parent, n.name, n.principal ?? null, n.device ?? null, n.machine ?? null].map(String)));
        break;
      case "deletedFolder": {
        const f = kind.value;
        folders[String(f.id)] = [f.path, f.attributes, f.createdNs, f.writtenNs, f.deletedNs, f.principal ?? null, f.device ?? null, f.machine ?? null].map(String);
        break;
      }
      case "history":
        parts.set(String(kind.value.lineage), [...(parts.get(String(kind.value.lineage)) ?? []), kind.value]);
        break;
      case "extents": {
        const { fileId, generation, list } = kind.value;
        const packed = list.case === "index" ? pagesNamed(list.value.slice().buffer).map((h) => pages.get(h.toHex()) ?? new Uint8Array(0)) : [list.value ?? new Uint8Array(0)];
        lists[`${String(fileId)} ${String(generation)}`] = packed.flatMap(unpack);
        break;
      }
      case "page":
      case "namesKept":
      case undefined:
        break;
    }
  }
  for (const [lineage, held] of parts) {
    held.sort((a, b) => a.part - b.part);
    // Each says how many there are, and they're all there.
    expect(held.map((r) => [r.part, r.parts])).toEqual(held.map((_, i) => [i, held.length]));
    const deleted = held[0]?.deleted;
    histories[lineage] = {
      generations: held.flatMap((r) =>
        r.generations.map((g) =>
          [
            g.fileId, g.generation, g.size, g.createdNs, g.writtenNs, g.changedNs, g.supersededNs, g.machine ?? null, g.parent, g.name, g.attributes ?? null,
            g.becameNs ?? null, g.principal ?? null, g.device ?? null,
          ].map(String),
        ),
      ),
      deleted:
        deleted === undefined
          ? null
          : [deleted.id, deleted.path, deleted.deletedNs, deleted.principal ?? null, deleted.device ?? null, deleted.machine ?? null].map(String),
    };
  }
  const chunks = new Set(records.flatMap((r) => Array.from({ length: r.chunks.length / 32 }, (_, i) => r.chunks.slice(i * 32, i * 32 + 32).toHex())));
  names.sort((a, b) => compareNames(a, b));
  return { entries, histories, lists, chunks: [...chunks].sort(), names, folders };
}

/** Orders names left by when, then by file, as their table's key does. */
function compareNames(a: readonly string[], b: readonly string[]): number {
  const [x, y] = [BigInt(a[0] ?? "0") - BigInt(b[0] ?? "0"), BigInt(a[1] ?? "0") - BigInt(b[1] ?? "0")];
  return x !== 0n ? (x < 0n ? -1 : 1) : y < 0n ? -1 : y > 0n ? 1 : 0;
}

/** Packed extents as {@link plain} gives them, by the format export.proto describes. */
function unpack(packed: Uint8Array): string[] {
  const view = new DataView(packed.buffer, packed.byteOffset, packed.byteLength);
  return Array.from({ length: packed.length / 36 }, (_, i) => `${packed.slice(i * 36 + 4, i * 36 + 36).toHex()} ${String(view.getUint32(i * 36, true))}`);
}

/** A query's rows, each as its values in order. */
function rowsOf(sql: SqlStorage, query: string): (string | number | null)[][] {
  return [...sql.exec<Record<string, string | number | null>>(query).raw<(string | number | null)[]>()];
}

/** Reads the same from the Volume's own tables, with the names left that haven't expired by `now`, if given. */
function contentsIn(sql: SqlStorage, now?: bigint): Contents {
  const entries: Contents["entries"] = {};
  const lists: Record<string, readonly string[]> = {};
  const list = (ino: unknown, generation: unknown): void => {
    lists[`${String(ino)} ${String(generation)}`] = plain(readExtents(sql, Number(ino), Number(generation)));
  };
  for (const row of rowsOf(
    sql,
    `SELECT i.ino, COALESCE(d.parent, 0), COALESCE(d.name, ''), i.type, i.size, i.generation, i.win_attrs, CAST(i.btime_ns AS TEXT), CAST(i.mtime_ns AS TEXT),
       CAST(i.ctime_ns AS TEXT), CASE i.type WHEN 1 THEN COALESCE(i.lineage, i.ino) ELSE 0 END, i.machine,
       CAST(i.became_ns AS TEXT), i.principal, i.device
     FROM inodes i LEFT JOIN dirents d ON d.ino = i.ino`,
  )) {
    entries[String(row[0])] = row.slice(1).map(String);
    if (row[3] === 1 && Number(row[4]) > 0) {
      list(row[0], row[5]);
    }
  }
  const generations = new Map<string, string[][]>();
  for (const row of rowsOf(
    sql,
    `SELECT lineage, ino, generation, size, CAST(btime_ns AS TEXT), CAST(mtime_ns AS TEXT), CAST(ctime_ns AS TEXT), CAST(superseded_ns AS TEXT), machine,
       COALESCE(parent, 0), COALESCE(name, ''), win_attrs, CAST(became_ns AS TEXT), principal, device
     FROM history ORDER BY lineage, ino, generation`,
  )) {
    generations.set(String(row[0]), [...(generations.get(String(row[0])) ?? []), row.slice(1).map(String)]);
    // An empty Generation has no extent list.
    if (Number(row[3]) > 0) {
      list(row[1], row[2]);
    }
  }
  const deleted = new Map(
    rowsOf(sql, "SELECT lineage, ino, path, CAST(deleted_ns AS TEXT), principal, device, machine FROM departed").map((row) => [
      String(row[0]),
      row.slice(1).map(String),
    ]),
  );
  const histories: Contents["histories"] = {};
  for (const lineage of new Set([...generations.keys(), ...deleted.keys()])) {
    histories[lineage] = { generations: generations.get(lineage) ?? [], deleted: deleted.get(lineage) ?? null };
  }
  const chunks = new Set(Object.values(lists).flatMap((l) => l.map((e) => e.slice(0, 64))));
  const kept = now === undefined ? 0n : now - NAMES_LEFT_KEPT_NS;
  const names = rowsOf(
    sql,
    `SELECT CAST(left_ns AS TEXT), ino, parent, name, principal, device, machine FROM names_left
     WHERE left_ns >= CAST(${kept.toString()} AS INTEGER) ORDER BY left_ns, ino`,
  ).map((row) => row.map(String));
  const folders = Object.fromEntries(
    rowsOf(
      sql,
      `SELECT ino, path, win_attrs, CAST(btime_ns AS TEXT), CAST(mtime_ns AS TEXT), CAST(deleted_ns AS TEXT), principal, device, machine
       FROM departed_folders`,
    ).map((row) => [String(row[0]), row.slice(1).map(String)]),
  );
  return { entries, histories, lists, chunks: [...chunks].sort(), names, folders };
}

/** Runs an export to its end into `destination`, calling `between` after each page but the last, and returns what it ended with. */
function exportAll(sql: SqlStorage, destination: Destination, from: ExportFrom, now: () => bigint, limits = ONE_PAGE, between: () => void = () => undefined): string {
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

const FULL: ExportFrom = { kind: "full" };

describe("an export", () => {
  it("gives a new Volume's root, and then nothing", async () => {
    await inVolume((sql) => {
      const destination = new Destination();
      const finished = exportAll(sql, destination, FULL, () => NOW);
      // Every export ends with which hours' names left are kept.
      expect(destination.pages).toEqual([["entry 1", "names kept"]]);
      exportAll(sql, destination, { kind: "since", finished }, () => NOW + HOUR);
      expect(destination.pages[1]).toEqual(["names kept"]);
    });
  });

  it("holds no Device settings, whose headers may be credentials (ADR 0029)", async () => {
    await inVolume((sql) => {
      putSettings(sql, null, { endpoint: "https://otlp.example.com", headers: { Authorization: "Basic settings-secret" } });
      const destination = new Destination();
      exportAll(sql, destination, FULL, () => NOW);
      expect(destination.pages).toEqual([["entry 1", "names kept"]]);
      const text = destination.prune().map((r) => (r.value === null ? "" : new TextDecoder().decode(r.value)));
      expect(text.join("")).not.toContain("settings-secret");
    });
  });

  it("gives only what changed since an earlier one, and the one page of a large file that did", async () => {
    await inVolume((sql) => {
      const list = listOf(0, 8_000);
      const changed = listOf(9_000, 9_001);
      store(sql, [...list, ...changed]);
      const large = write(sql, ["large"], list, NOW);
      write(sql, ["other"], list.slice(0, 2), NOW);
      const destination = new Destination();
      const finished = exportAll(sql, destination, FULL, () => NOW + HOUR);
      // A run since, so what's written from now on is told from what was there.
      sql.exec("UPDATE gc SET run = run + 1");
      exportAll(sql, destination, { kind: "since", finished }, () => NOW + 2n * HOUR);
      const second = exportAll(sql, destination, { kind: "since", finished }, () => NOW + 2n * HOUR);

      const file = openAt(sql, ["large"], NOW + 3n * HOUR);
      save(sql, { id: large, handle: file.handle }, list.with(4_000, changed[0] ?? { sha256: new Uint8Array(32), length: 1 }), NOW + 3n * HOUR);
      exportAll(sql, destination, { kind: "since", finished: second }, () => NOW + 4n * HOUR);
      const given = destination.pages.at(-1) ?? [];
      expect(given.filter((l) => !l.startsWith("page ")).sort()).toEqual(
        [`entry ${String(ROOT)}`, `entry ${String(large)}`, `extents ${String(large)} 1`, `extents ${String(large)} 2`, `history ${String(large)}`, "names kept"].sort(),
      );
      const pages = given.filter((l) => l.startsWith("page "));
      expect(pages.length).toBeGreaterThan(0);
      expect(pages.length).toBeLessThan(3);
      expect(contentsOf(destination.prune())).toEqual(contentsIn(sql));
    });
  });

  it("says when a file, and its history, are gone", async () => {
    await inVolume((sql) => {
      const list = listOf(0, 2);
      store(sql, list);
      const id = write(sql, ["doc"], list, NOW);
      const destination = new Destination();
      const first = exportAll(sql, destination, FULL, () => NOW + HOUR);
      unlink(sql, { session: "a", folder: ROOT, name: "doc", isFolder: false }, NOW + 2n * HOUR);
      const second = exportAll(sql, destination, { kind: "since", finished: first }, () => NOW + 3n * HOUR);
      expect(contentsOf(destination.prune())).toEqual(contentsIn(sql));
      // Its history goes 30 days later, in a garbage collection run, which makes no other change.
      const later = NOW + 3n * HOUR + EXPORT_KEPT_NS;
      expireBatch(sql, 0, later + 48n * HOUR, { expiryLineages: 10, expiryRows: 10 });
      exportAll(sql, destination, { kind: "since", finished: second }, () => later);
      expect(destination.pages.at(-1)).toContain(`history ${String(id)}`);
      expect(destination.prune().map((r) => r.label)).toEqual(["entry 1", "names kept"]);
      expect(contentsOf(destination.prune())).toEqual(contentsIn(sql));
    });
  });

  it("gives a deleted empty file's history, which needs no extent list, with each Generation's attributes", async () => {
    await inVolume((sql) => {
      const list = listOf(0, 2);
      store(sql, list);
      const destination = new Destination();
      const first = exportAll(sql, destination, FULL, () => NOW);
      const empty = openAt(sql, ["marker"], NOW + HOUR);
      setInfo(sql, { id: empty.entry.id, attributes: 0x2 }, NOW + HOUR);
      release(sql, "a", empty.handle, NOW + HOUR);
      const doc = write(sql, ["doc"], list, NOW + HOUR);
      setInfo(sql, { id: doc, attributes: 0x1 | 0x20 }, NOW + HOUR);
      unlink(sql, { session: "a", folder: ROOT, name: "marker", isFolder: false }, NOW + 2n * HOUR);
      unlink(sql, { session: "a", folder: ROOT, name: "doc", isFolder: false }, NOW + 2n * HOUR);
      exportAll(sql, destination, { kind: "since", finished: first }, () => NOW + 3n * HOUR);
      const since = contentsOf(destination.prune());
      const full = new Destination();
      exportAll(sql, full, FULL, () => NOW + 3n * HOUR);
      expect(since).toEqual(contentsIn(sql));
      expect(contentsOf(full.prune())).toEqual(contentsIn(sql));
      // The ID, Generation and size, times, machine, parent and name, the attributes, and when it became the content and who made it.
      // expect.any is typed any; as unknown keeps it from spreading.
      const time = expect.any(String) as unknown;
      expect(since.histories[String(empty.entry.id)]).toMatchObject({
        generations: [[String(empty.entry.id), "0", "0", time, time, time, time, "null", time, "marker", "2", time, "null", "null"]],
      });
      expect(since.histories[String(doc)]).toMatchObject({
        generations: [[String(doc), "1", "3", time, time, time, time, "null", time, "doc", "33", time, "null", "null"]],
      });
    });
  });

  it("has nothing of a file deleted without being saved, nor once an earlier one took it while it was open", async () => {
    await inVolume((sql) => {
      const list = listOf(0, 1);
      store(sql, list);
      const doc = write(sql, ["doc"], list, NOW);
      unlink(sql, { session: "a", folder: ROOT, name: "doc", isFolder: false }, NOW);
      // One takes over the deleted file's history, and one loses its name while it's open.
      const taken = openAt(sql, ["doc"], NOW + NS_PER_SECOND);
      const temp = openAt(sql, ["temp"], NOW);
      posixRename(sql, { session: "a", folder: ROOT, name: "temp", toFolder: ROOT, toName: "temp2" }, NOW);
      unlink(sql, { session: "a", folder: ROOT, name: "temp2", isFolder: false }, NOW);
      const destination = new Destination();
      const finished = exportAll(sql, destination, FULL, () => NOW + 3n * HOUR);
      const early = contentsOf(destination.prune());
      expect(early).toEqual(contentsIn(sql));
      expect(early.names).toHaveLength(1);
      expect(early.histories).toHaveProperty(String(temp.entry.id));

      setDelete(sql, { session: "a", id: taken.entry.id, handle: taken.handle, deletePending: true }, NOW + 4n * HOUR);
      release(sql, "a", taken.handle, NOW + 4n * HOUR);
      release(sql, "a", temp.handle, NOW + 4n * HOUR);
      // Another name left in the same hour stays, so the hour's record is still needed.
      sql.exec("INSERT INTO names_left (left_ns, ino, parent, name) VALUES (CAST(? AS INTEGER), 1000, 1, 'other')", NOW.toString());
      exportAll(sql, destination, { kind: "since", finished }, () => NOW + 5n * HOUR);
      const full = new Destination();
      exportAll(sql, full, FULL, () => NOW + 5n * HOUR);
      for (const held of [contentsOf(destination.prune()), contentsOf(full.prune())]) {
        expect(held).toEqual(contentsIn(sql));
        expect(Object.keys(held.histories)).toEqual([String(doc)]);
        expect(held.histories[String(doc)]).toMatchObject({ deleted: [String(doc), "doc", String(NOW), "null", "null", "null"] });
        expect(held.names.map((n) => n[3])).toEqual(["other"]);
      }
    });
  });

  it("gives when and who for each Generation and delete, and the names files left, and only what changed of those since", async () => {
    await inVolume((sql) => {
      const list = listOf(0, 2);
      store(sql, list);
      sql.exec("INSERT INTO sessions (session, principal, machine, connected, device) VALUES ('a', 'ana@example.com', 'desk-1', 1, 'device-1')");
      write(sql, ["doc"], list.slice(0, 1), NOW);
      write(sql, ["doc"], list.slice(1), NOW + HOUR);
      posixRename(sql, { session: "a", folder: ROOT, name: "doc", toFolder: ROOT, toName: "renamed" }, NOW + HOUR);
      write(sql, ["gone"], list.slice(0, 1), NOW + HOUR);
      unlink(sql, { session: "a", folder: ROOT, name: "gone", isFolder: false }, NOW + HOUR);
      const destination = new Destination();
      const finished = exportAll(sql, destination, FULL, () => NOW + 3n * HOUR);
      const full = contentsOf(destination.prune());
      expect(full).toEqual(contentsIn(sql));
      expect(full.names).toEqual([[String(NOW + HOUR), "2", "1", "doc", "ana@example.com", "device-1", "desk-1"]]);
      expect(Object.values(full.histories).map((h) => (h as { deleted: unknown }).deleted)).toContainEqual([
        expect.any(String),
        "gone",
        String(NOW + HOUR),
        "ana@example.com",
        "device-1",
        "desk-1",
      ]);

      // Only the hour names were left in since is given again, then the first hour's expire.
      posixRename(sql, { session: "a", folder: ROOT, name: "renamed", toFolder: ROOT, toName: "again" }, NOW + 2n * HOUR);
      exportAll(sql, destination, { kind: "since", finished }, () => NOW + 4n * HOUR);
      expect(destination.pages.at(-1)?.filter((l) => l.startsWith("names"))).toEqual(["names left 500002 0", "names kept"]);
      expect(contentsOf(destination.prune())).toEqual(contentsIn(sql));
      // An export since one that old starts over, and the Backup's copy of an expired hour goes.
      exportAll(sql, destination, FULL, () => NOW + 2n * HOUR + NAMES_LEFT_KEPT_NS);
      expect(contentsOf(destination.prune()).names.map((n) => n[3])).toEqual(["renamed"]);
    });
  });

  it("gives each deleted folder, and says when its record is replaced, or goes as the folder is restored or 30 days pass", async () => {
    await inVolume((sql) => {
      sql.exec("INSERT INTO sessions (session, principal, machine, connected, device) VALUES ('a', 'ana@example.com', 'desk-1', 1, 'device-1')");
      const makeAndDelete = (name: string, now: bigint): string => {
        const { entry } = open(
          sql,
          { session: "a", path: [name], disposition: Disposition.CREATE, want: Want.FOLDER, attributes: 0x2, access: 0, share: ALL, posix: false },
          now,
        );
        unlink(sql, { session: "a", folder: ROOT, name, isFolder: true }, now + HOUR);
        return String(entry.id);
      };
      const [kept, replaced, restored] = [makeAndDelete("kept", NOW), makeAndDelete("again", NOW), makeAndDelete("back", NOW)];
      const destination = new Destination();
      const foldersHeld = (): Contents["folders"] => contentsOf(destination.prune()).folders;
      // A page at a time, so it goes on part way through the table.
      let finished = exportAll(sql, destination, FULL, () => NOW + HOUR, { ...ONE_PAGE, records: 1 });
      expect(Object.keys(foldersHeld()).sort()).toEqual([kept, replaced, restored].sort());
      expect(foldersHeld()[kept]).toEqual(["kept", "2", String(NOW), String(NOW), String(NOW + HOUR), "ana@example.com", "device-1", "desk-1"]);

      const newer = makeAndDelete("AGAIN", NOW + DAY);
      restoreFolder(sql, "a", { kind: "deleted", id: Number(restored) }, NOW + DAY);
      finished = exportAll(sql, destination, { kind: "since", finished }, () => NOW + 2n * DAY);
      expect(Object.keys(foldersHeld()).sort()).toEqual([kept, newer].sort());

      // One that old by the end would start over, so there's another in between.
      finished = exportAll(sql, destination, { kind: "since", finished }, () => NOW + 20n * DAY);
      expect(Object.keys(foldersHeld())).toContain(kept);
      const late = NOW + HOUR + DELETED_KEPT_NS;
      expect(expireFolders(sql, late, 100, late)).toBe(1);
      exportAll(sql, destination, { kind: "since", finished }, () => late);
      expect(contentsOf(destination.prune())).toEqual(contentsIn(sql, late));
      expect(Object.keys(foldersHeld())).toEqual([newer]);
    });
  });

  it("gives the oldest hour's names again at its end, once garbage collection has expired some of them part way", async () => {
    await inVolume((sql) => {
      // The oldest hour kept: 1,001 names, so two records.
      const start = NOW + NAMES_LEFT_KEPT_NS;
      sql.exec(
        `WITH RECURSIVE n (i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < 1001)
         INSERT INTO names_left (left_ns, ino, parent, name) SELECT CAST(? AS INTEGER) + i, 1000 + i, 1, 'x' FROM n`,
        NOW.toString(),
      );
      const destination = new Destination();
      let now = start;
      let trimmed = false;
      exportAll(sql, destination, FULL, () => now, { ...ONE_PAGE, records: 1 }, () => {
        if (!trimmed && destination.pages.at(-1)?.some((l) => l.startsWith("names left"))) {
          // A run started a moment after the export did expires the first.
          now = start + 2n;
          expect(expireNamesLeft(sql, now - NAMES_LEFT_KEPT_NS, 100)).toBe(1);
          trimmed = true;
        }
      });
      expect(trimmed).toBe(true);
      expect(contentsOf(destination.prune()).names).toEqual(contentsIn(sql, start).names);
    });
  });

  describe("with more names left than its last page may give", () => {
    // 8 records of about 0.8 MB each, so 5 fit in 4 MiB.
    const BURST = 8_000;

    /** Leaves `count` of the longest names, `apart` from one another, the first at `from`. */
    function leaveNames(sql: SqlStorage, from: bigint, apart: bigint, count = BURST): void {
      sql.exec(
        `WITH RECURSIVE n (i) AS (SELECT 0 UNION ALL SELECT i + 1 FROM n WHERE i < ? - 1)
         INSERT INTO names_left (left_ns, ino, parent, name) SELECT CAST(? AS INTEGER) + i * CAST(? AS INTEGER), 1000 + i, 1, ? FROM n`,
        count,
        from.toString(),
        apart.toString(),
        "文".repeat(255),
      );
    }

    /** The last page of an export, run to its end into `destination`. */
    function lastPage(sql: SqlStorage, destination: Destination, from: ExportFrom, now: () => bigint, limits = ONE_PAGE, between?: () => void): { cursor: string; names: PlainRecord[]; needs: readonly string[]; hours: bigint[]; leftOut: unknown } {
      let at = from;
      for (;;) {
        const page = exportPage(sql, at, now(), limits);
        if (page.kind !== "page") {
          throw new Error(`the export answered ${page.kind}`);
        }
        destination.add(page.records);
        if (!page.finished) {
          between?.();
          at = { kind: "cursor", cursor: page.cursor };
          continue;
        }
        const index = page.records.find((r) => r.label === "names kept");
        const kind = index?.value ? fromBinary(ExportedRecordSchema, index.value).kind : undefined;
        return {
          cursor: page.cursor,
          names: page.records.filter((r) => r.label.startsWith("names left ")),
          needs: index?.needs ?? [],
          hours: kind?.case === "namesKept" ? kind.value.hours : [],
          leftOut: page.leftOut,
        };
      }
    }

    const sizeOf = (records: readonly PlainRecord[]): number => records.reduce((n, r) => n + (r.value?.byteLength ?? 0), 0);

    it.each([
      // All in the first seconds of an hour that's still open only by the clock's margin.
      { when: "long before it began", began: HOUR + HOUR / 2n },
      { when: "as it began", began: 60n * NS_PER_SECOND },
    ])("gives those that fit, and the next export the rest, if they were left $when", async ({ began }) => {
      await inVolume((sql) => {
        leaveNames(sql, NOW, 1n);
        const destination = new Destination();
        const first = lastPage(sql, destination, FULL, () => NOW + began);
        expect(first.names.map((r) => r.label)).toEqual([0, 1, 2, 3, 4].map((part) => `names left 500000 ${String(part)}`));
        expect(sizeOf(first.names)).toBeLessThanOrEqual(4 * 1024 * 1024);
        expect(first.needs).toEqual(first.names.map((r) => r.label));
        expect(first.hours).toEqual([500_000n]);
        expect(first.leftOut).toEqual({ parts: 3, names: 3_000 });
        expect(contentsOf(destination.prune()).names).toEqual(contentsIn(sql).names.slice(0, 5_000));

        // While the hour is open the rest are still left out, and then they're given.
        const second = lastPage(sql, destination, { kind: "since", finished: first.cursor }, () => NOW + began + 1n);
        expect(second.leftOut).toEqual({ parts: 3, names: 3_000 });
        const third = lastPage(sql, destination, { kind: "since", finished: second.cursor }, () => NOW + DAY);
        expect(third.leftOut).toBeNull();
        expect(contentsOf(destination.prune())).toEqual(contentsIn(sql));
      });
    });

    it("leaves out an hour that none fit of, and gives it with the next export", async () => {
      await inVolume((sql) => {
        leaveNames(sql, NOW, 1n);
        leaveNames(sql, NOW + HOUR, 1n, 1_500);
        const destination = new Destination();
        const first = lastPage(sql, destination, FULL, () => NOW + HOUR + HOUR / 2n);
        expect(first.hours).toEqual([500_000n]);
        expect(first.leftOut).toEqual({ parts: 5, names: 4_500 });
        destination.prune();
        // A page at a time, so it goes on part way through the hours.
        lastPage(sql, destination, { kind: "since", finished: first.cursor }, () => NOW + DAY, { ...ONE_PAGE, records: 1 });
        expect(contentsOf(destination.prune())).toEqual(contentsIn(sql));
      });
    });

    it("gives those that fit of an hour that's expiring, and the next export those still kept", async () => {
      await inVolume((sql) => {
        leaveNames(sql, NOW, HOUR / 8_000n);
        leaveNames(sql, NOW + NAMES_LEFT_KEPT_NS, 1n, 1);
        const start = NOW + NAMES_LEFT_KEPT_NS + 60n * NS_PER_SECOND;
        let now = start;
        const destination = new Destination();
        const first = lastPage(sql, destination, FULL, () => now, { ...ONE_PAGE, records: 1 }, () => {
          now += NS_PER_SECOND;
          expireNamesLeft(sql, now - NAMES_LEFT_KEPT_NS, BURST);
        });
        expect(sizeOf(first.names)).toBeLessThanOrEqual(4 * 1024 * 1024);
        // The name just left goes in first, as it's kept for longest.
        expect(first.names.map((r) => r.label)).toEqual(["names left 500720 0", ...[0, 1, 2, 3, 4].map((part) => `names left 500000 ${String(part)}`)]);
        expect(first.leftOut).toMatchObject({ parts: 3 });
        destination.prune();

        const next = now + 600n * NS_PER_SECOND;
        lastPage(sql, destination, { kind: "since", finished: first.cursor }, () => next);
        expect(contentsOf(destination.prune())).toEqual(contentsIn(sql, next));
      });
    });

    it("leaves none out of an ordinary one, and gives an hour that ended before the last export only once", async () => {
      await inVolume((sql) => {
        leaveNames(sql, NOW, 1n, 1_000);
        const destination = new Destination();
        const first = lastPage(sql, destination, FULL, () => NOW + HOUR + HOUR / 2n);
        expect(first.leftOut).toBeNull();
        lastPage(sql, destination, { kind: "since", finished: first.cursor }, () => NOW + DAY);
        expect(destination.pages).toEqual([["entry 1", "names left 500000 0", "names kept"], ["names kept"]]);
        expect(contentsOf(destination.prune())).toEqual(contentsIn(sql));
      });
    });

    it("logs how many were left out, and no names", async () => {
      const warn = vi.spyOn(console, "warn").mockImplementation(() => undefined);
      const volume = "names-left-out";
      await runInDurableObject(env.VOLUMES.get(env.VOLUMES.idFromName(volume)), async (instance: VolumeObject, { storage }) => {
        const now = BigInt(Date.now()) * 1_000_000n;
        leaveNames(storage.sql, now, 1n, 1_000);
        await instance.exportPage(FULL);
        expect(warn).not.toHaveBeenCalled();
        leaveNames(storage.sql, now + 1_000n, 1n, BURST - 1_000);
        await instance.exportPage(FULL);
        // The hour may turn between the two, but all of them are left in one.
        expect(warn.mock.calls).toEqual([[{ message: "left names out of a Backup", volume, parts: 3, names: 3_000 }]]);
      });
    });
  });

  it("starts over once an earlier one is too old for the changes log, or the Volume was rolled back", async () => {
    await inVolume((sql) => {
      const finished = exportAll(sql, new Destination(), FULL, () => NOW);
      const since: ExportFrom = { kind: "since", finished };
      expect(exportPage(sql, since, NOW + EXPORT_KEPT_NS, ONE_PAGE).kind).toBe("page");
      expect(exportPage(sql, since, NOW + EXPORT_KEPT_NS + 1n, ONE_PAGE).kind).toBe("start over");
      // An export goes by when it began itself, not the one before it.
      const next = exportAll(sql, new Destination(), since, () => NOW + EXPORT_KEPT_NS);
      expect(exportPage(sql, { kind: "since", finished: next }, NOW + 2n * EXPORT_KEPT_NS, ONE_PAGE).kind).toBe("page");
      sql.exec("UPDATE incarnation SET value = randomblob(16)");
      expect(exportPage(sql, { kind: "since", finished: next }, NOW + EXPORT_KEPT_NS, ONE_PAGE).kind).toBe("start over");
      expect(exportPage(sql, { kind: "cursor", cursor: next }, NOW + EXPORT_KEPT_NS, ONE_PAGE).kind).toBe("start over");
    });
  });

  it.each([1, 2, 3, 4, 5, 6])("misses no extent list that moves to the new format after page %i", async (moveAfter) => {
    await inVolume((sql) => {
      const list = listOf(0, 4);
      store(sql, list);
      const old = write(sql, ["old"], list.slice(0, 2), NOW);
      write(sql, ["new"], list.slice(2), NOW);
      const extents = readExtents(sql, old, 1);
      removeExtents(sql, old, 1);
      writeOldExtents(sql, old, 1, extents);
      const destination = new Destination();
      let page = 0;
      exportAll(sql, destination, FULL, () => NOW, { ...ONE_PAGE, records: 1 }, () => {
        if (++page === moveAfter) {
          moveExtents(sql, old, 1);
        }
      });
      expect(contentsOf(destination.prune())).toEqual(contentsIn(sql));
    });
  });

  it("gives Generations superseded since, though the object's clock has gone back", async () => {
    await inVolume((sql) => {
      const list = listOf(0, 3);
      store(sql, list);
      const { entry, handle } = openAt(sql, ["doc"], NOW);
      const file = { id: entry.id, handle };
      const destination = new Destination();
      const finished = exportAll(sql, destination, FULL, () => NOW + 60n * NS_PER_SECOND);
      for (const extent of list) {
        save(sql, file, [extent], NOW);
      }
      exportAll(sql, destination, { kind: "since", finished }, () => NOW + HOUR);
      expect(contentsOf(destination.prune())).toEqual(contentsIn(sql));
    });
  });

  it("starts over if the log has lost any change it needs, at either end or between", async () => {
    await inVolume((sql) => {
      const finished = exportAll(sql, new Destination(), FULL, () => NOW);
      const since: ExportFrom = { kind: "since", finished };
      for (const name of ["a", "b", "c", "d"]) {
        openAt(sql, [name], NOW);
      }
      const first = exportPage(sql, since, NOW, { ...ONE_PAGE, records: 1 });
      const cursor: ExportFrom = { kind: "cursor", cursor: first.kind === "page" ? first.cursor : "" };
      const all = sql.exec<{ seq: number }>("SELECT seq FROM changes ORDER BY seq").toArray().map((r) => r.seq);
      sql.exec("CREATE TABLE kept AS SELECT * FROM changes");
      const without = (from: ExportFrom, gone: readonly number[]): string => {
        for (const seq of gone) {
          sql.exec("DELETE FROM changes WHERE seq = ?", seq);
        }
        const answer = exportPage(sql, from, NOW, ONE_PAGE).kind;
        sql.exec("INSERT OR IGNORE INTO changes SELECT * FROM kept");
        return answer;
      };
      for (const from of [since, cursor]) {
        expect(without(from, [])).toBe("page");
        for (const seq of all) {
          expect(without(from, [seq])).toBe("start over");
        }
        expect(without(from, all)).toBe("start over");
      }
    });
  });

  it("hears of what a garbage collection run expires days after it started", async () => {
    const stub = env.VOLUMES.get(env.VOLUMES.newUniqueId());
    await runInDurableObject(stub, async (_, { storage }) => {
      const { sql } = storage;
      const list = listOf(0, 2);
      store(sql, list);
      write(sql, ["doc"], list, NOW - 40n * DAY);
      unlink(sql, { session: "a", folder: ROOT, name: "doc", isFolder: false }, NOW - 35n * DAY);
      const none: SweepStore = new Proxy({} as SweepStore, { // Trimming uses nothing of R2, so none of it is there.
        get: (): never => {
          throw new Error("trimming used R2");
        },
      });
      const run = async (started: bigint, now: bigint): Promise<void> => {
        sql.exec("UPDATE gc SET run = run + 1, started_ns = CAST(? AS INTEGER), phase = ?, history_after = NULL", started.toString(), Phase.TRIM);
        await sweepBatch(none, storage, null, () => now);
      };
      const destination = new Destination();
      const finished = exportAll(sql, destination, FULL, () => NOW + 3n * DAY);
      // This run started before the export, but couldn't go on until after it.
      await run(NOW, NOW + 4n * DAY);
      expect(sql.exec("SELECT 1 FROM history").toArray()).toEqual([]);
      // A later one trims what was logged by the first day.
      await run(NOW + 31n * DAY, NOW + 31n * DAY);
      exportAll(sql, destination, { kind: "since", finished }, () => NOW + 31n * DAY);
      expect(contentsOf(destination.prune())).toEqual(contentsIn(sql));
      expect(contentsOf(destination.prune()).histories).toEqual({});
    });
  });

  it("splits a long history into records of a bounded size, and drops those it no longer takes", async () => {
    await inVolume((sql) => {
      const id = openAt(sql, ["doc"], NOW).entry.id;
      const long = "文".repeat(255);
      // Empty, so none has an extent list.
      sql.exec(
        `WITH RECURSIVE n (g) AS (SELECT 1 UNION ALL SELECT g + 1 FROM n WHERE g < 5000)
         INSERT INTO history (lineage, ino, generation, size, btime_ns, mtime_ns, ctime_ns, superseded_ns, machine, parent, name)
         SELECT ?, ?, g, 0, 1, 1, 1, CAST(? AS INTEGER), ?, 1, ? FROM n`,
        id,
        id,
        NOW.toString(),
        long,
        long,
      );
      const parts = (records: readonly PlainRecord[]): [string, boolean][] => records.filter((r) => r.label.startsWith("history ")).map((r) => [r.label, r.root]);
      const given: [string, boolean][] = [];
      let from: ExportFrom = FULL;
      for (let finished = false; !finished; ) {
        const page = exportPage(sql, from, NOW, EXPORT_LIMITS);
        if (page.kind !== "page") {
          throw new Error(page.kind);
        }
        const sizes = page.records.map((r) => r.value?.byteLength ?? 0);
        expect(Math.max(...sizes)).toBeLessThan(2 * 1024 * 1024);
        expect(sizes.reduce((n, size) => n + size, 0)).toBeLessThan(EXPORT_LIMITS.bytes + 2 * 1024 * 1024);
        given.push(...parts(page.records));
        finished = page.finished;
        from = finished ? { kind: "since", finished: page.cursor } : { kind: "cursor", cursor: page.cursor };
      }
      expect(given).toHaveLength(5);
      sql.exec("DELETE FROM history WHERE generation > 2500");
      recordHistoryChange(sql, id, id, NOW);
      const next = exportPage(sql, from, NOW, EXPORT_LIMITS);
      const h = `history ${String(id)}`;
      expect(next.kind === "page" ? parts(next.records) : next.kind).toEqual([[h, true], [`${h} 1`, false], [`${h} 2`, false]]);
    });
  });

  it("refuses to start from an export that didn't finish, or from anything else", async () => {
    await inVolume((sql) => {
      openAt(sql, ["a"], NOW);
      const page = exportPage(sql, FULL, NOW, { ...ONE_PAGE, records: 1 });
      const cursor = page.kind === "page" ? page.cursor : "";
      expect(exportPage(sql, { kind: "since", finished: cursor }, NOW, ONE_PAGE).kind).toBe("malformed");
      const bad = [
        "", "!", btoa("{"), btoa("null"), btoa("{}"),
        ...[{ seq: -1 }, { table: { name: "chunks", after: [] } }, { table: { name: "entries", after: ["x"] } }, { table: { name: "pages", after: [1] } }, { set: { to: 1 } }, { since: null }, { start: {} }].map((patch) =>
          btoa(JSON.stringify({ ...(JSON.parse(atob(cursor)) as object), ...patch })),
        ),
      ];
      for (const text of bad) {
        expect(exportPage(sql, { kind: "cursor", cursor: text }, NOW, ONE_PAGE).kind).toBe("malformed");
      }
    });
  });

  it("writes nothing", async () => {
    await inVolume((sql) => {
      const list = listOf(0, 3_000);
      store(sql, list);
      write(sql, ["large"], list, NOW);
      const before = sql.databaseSize;
      const changes = sql.exec<{ n: number }>("SELECT total_changes() AS n").one().n;
      exportAll(sql, new Destination(), FULL, () => NOW, { records: 2, bytes: 1, changes: 1, generations: 1 });
      expect(sql.exec<{ n: number }>("SELECT total_changes() AS n").one().n).toBe(changes);
      expect(sql.databaseSize).toBe(before);
    });
  });

  // Each seed plays calls, garbage collection and the move of old extent
  // lists between the pages of exports, each following the last, at page
  // sizes that stop in the middle of everything.
  it.each(Array.from({ length: 12 }, (_, seed) => ({ seed })))("is consistent while the Volume changes (seed $seed)", { timeout: 30_000 }, async ({ seed }) => {
    await inVolume((sql, storage) => {
      const random = randomFrom(seed);
      const pick = <T>(items: readonly T[]): T | undefined => items[random(items.length)];
      const pool = listOf(0, 7_000);
      store(sql, pool);
      let now = NOW;
      let held: { readonly id: number; readonly handle: number }[] = [];
      const names = ["a", "b", "c", "d"];
      const folders = [ROOT, openAt(sql, ["f"], now, Disposition.OPEN_IF, Want.FOLDER).entry.id];
      // Folders that are made, deleted and restored, with nothing in them.
      const empty = ["g", "h", "i"];
      const pathOf = (): string[] => (random(3) === 0 ? ["f", pick(names) ?? "a"] : [pick(names) ?? "a"]);
      const content = (): Extent[] => {
        const from = random(1_000);
        return random(4) === 0 ? pool.slice(0, 5_000).with(random(5_000), pool[5_000 + random(2_000)] ?? { sha256: new Uint8Array(32), length: 1 }) : pool.slice(from, from + 1 + random(3));
      };
      // Some files are from before ADR 0039.
      for (const name of names) {
        const id = write(sql, [name], content(), now);
        const extents = readExtents(sql, id, 1);
        removeExtents(sql, id, 1);
        writeOldExtents(sql, id, 1, extents);
      }

      const acts: (() => void)[] = [
        (): void => {
          const { entry, handle } = openAt(sql, pathOf(), now, random(3) === 0 ? Disposition.OVERWRITE_IF : Disposition.OPEN_IF);
          held.push({ id: entry.id, handle });
          save(sql, { id: entry.id, handle }, content(), now);
        },
        (): void => {
          const file = pick(held); // Perhaps one that has lost its name.
          if (file !== undefined) {
            save(sql, file, content(), now);
          }
        },
        (): void => {
          const file = pick(held);
          held = held.filter((h) => h !== file);
          if (file !== undefined) {
            release(sql, "a", file.handle, now);
          }
        },
        (): void => void unlink(sql, { session: "a", folder: pick(folders) ?? ROOT, name: pick(names) ?? "a", isFolder: false }, now),
        (): void =>
          void posixRename(sql, { session: "a", folder: pick(folders) ?? ROOT, name: pick(names) ?? "a", toFolder: pick(folders) ?? ROOT, toName: pick(names) ?? "a" }, now),
        (): void => {
          const file = pick(held);
          if (file !== undefined) {
            setDelete(sql, { session: "a", id: file.id, handle: file.handle, deletePending: true }, now);
          }
        },
        (): void => void openAt(sql, [pick(empty) ?? "g"], now, Disposition.OPEN_IF, Want.FOLDER),
        (): void => {
          // Never saved, unless it's picked later.
          const { entry, handle } = openAt(sql, pathOf(), now);
          held.push({ id: entry.id, handle });
        },
        (): void => void unlink(sql, { session: "a", folder: ROOT, name: pick(empty) ?? "g", isFolder: true }, now),
        (): void => {
          const id = pick(sql.exec<{ ino: number }>("SELECT ino FROM departed_folders").toArray())?.ino;
          if (id !== undefined) {
            restoreFolder(sql, "a", { kind: "deleted", id }, now);
          }
        },
        (): void => void expireFolders(sql, now, 1 + random(3), now),
        (): void => void setInfo(sql, { id: pick(held)?.id ?? ROOT, attributes: random(2) * 2 }, now),
        (): void => {
          const from = pick(sql.exec<{ lineage: number; ino: number; generation: number }>("SELECT lineage, ino, generation FROM history").toArray());
          const deleted = sql.exec<{ ino: number; path: string }>("SELECT ino, path FROM departed WHERE lineage = ?", from?.lineage ?? 0).toArray()[0];
          if (from !== undefined) {
            const { entry, handle } = openAt(sql, deleted?.path.split("/") ?? pathOf(), now);
            held.push({ id: entry.id, handle });
            const { generation } = sql.exec<{ generation: number }>("SELECT generation FROM inodes WHERE ino = ?", entry.id).one();
            restore(sql, { session: "a", id: entry.id, handle, baseGeneration: generation, historyId: deleted?.ino ?? entry.id, fromId: from.ino, fromGeneration: from.generation }, now);
          }
        },
        (): void => {
          sql.exec("UPDATE gc SET run = run + 1");
          for (let after: number | null = 0; after !== null; ) {
            ({ after } = expireBatch(sql, after, now, { expiryLineages: 3, expiryRows: 20 }));
          }
          const pages = new PageSweep(sql.exec<{ run: number }>("SELECT run FROM gc").one().run, 1 << 16);
          while (!pages.batch(sql, { pageGenerations: 100, pageNames: 1_000, pageRows: 100, pagePrefixes: 1 << 16 }).done);
        },
        (): void => {
          const old = pick(sql.exec<{ ino: number; generation: number }>("SELECT DISTINCT ino, generation FROM extent_pages").toArray());
          if (old !== undefined) {
            moveExtents(sql, old.ino, old.generation);
          }
        },
      ];
      const act = (): void => {
        now += BigInt(random(40)) * NS_PER_SECOND * (random(3) === 0 ? 600n : 1n);
        const before = held;
        held = [...held];
        try {
          storage.transactionSync(() => {
            pick(acts)?.();
          });
        } catch (err) {
          if (!(err instanceof Refusal)) {
            throw err;
          }
          held = before; // As the call was rolled back.
        }
      };

      const destination = new Destination();
      let from: ExportFrom = FULL;
      for (let i = 0; i < 6; i++) {
        const limits: ExportLimits = { records: 1 + random(6), bytes: random(2) === 0 ? 1 : 300_000, changes: 1 + random(8), generations: 1 + random(3) };
        let left = 60; // So it ends.
        const started = now;
        const finished = exportAll(sql, destination, from, () => now, limits, () => {
          for (let n = random(3); n > 0 && left > 0; n--, left--) {
            act();
          }
        });
        // Names left before 30 days before it began have expired.
        expect(contentsOf(destination.prune())).toEqual(contentsIn(sql, started));
        for (let n = random(25); n > 0; n--) {
          act();
        }
        now += BigInt(random(5 * 24)) * HOUR;
        from = { kind: "since", finished };
      }
    });
  });
});

describe("a change to a history alone", () => {
  it("is logged, but Sessions aren't told, and don't take it for a gap in the log", async () => {
    await inVolume((sql) => {
      const list = listOf(0, 2);
      store(sql, list);
      const { entry, handle } = openAt(sql, ["doc"], NOW);
      unlink(sql, { session: "a", folder: ROOT, name: "doc", isFolder: false }, NOW);
      save(sql, { id: entry.id, handle }, list, NOW);
      const since = lastSeq(sql);
      release(sql, "a", handle, NOW);
      expect(lastSeq(sql)).toBe(since + 1);
      expect(changesSince(sql, since)).toEqual([]);
      expect(reachesBack(sql, since)).toBe(true);
      sql.exec("DELETE FROM changes WHERE seq = ?", since + 1);
      openAt(sql, ["next"], NOW);
      expect(reachesBack(sql, since)).toBe(false);
    });
  });
});

const ORIGIN = "https://flarefs.test";
const VOLUME = "exported";

/** The tests' Worker, with a Volume both accounts may use, and one neither may. */
function backupEnv(): Env {
  const volumes = [
    { id: VOLUME, label: "Exported", users: ["svc:export-backup", "svc:export-client"] },
    { id: "unlisted", label: "Unlisted", users: ["*"] },
  ];
  // The generated Env types FLAREFS_VOLUMES as wrangler.jsonc's value; the Worker validates it.
  return { ...env, FLAREFS_VOLUMES: volumes } as unknown as Env;
}

function request(
  key: string,
  path: string,
  init: { readonly method?: string; readonly body?: string; readonly headers?: Readonly<Record<string, string>> } = {},
  volume = VOLUME,
): Promise<Response> {
  return send(new Request(`${ORIGIN}/v1/volumes/${volume}/${path}`, { ...init, headers: { ...init.headers, Authorization: `Bearer ${key}` } }), backupEnv());
}

/** The tests' bucket, except that every object read from it has `bytes`. */
function bucketReading(bytes: Uint8Array<ArrayBuffer>): R2Bucket {
  const get = async (name: string): Promise<unknown> => {
    const stored = await env.CHUNKS.get(name);
    await stored?.body.cancel();
    return stored === null ? null : { checksums: stored.checksums, size: bytes.byteLength, body: new Response(bytes).body, arrayBuffer: () => Promise.resolve(bytes.slice().buffer) };
  };
  // The route only calls `get`, and only uses what's above of what it returns.
  return { get } as unknown as R2Bucket;
}

const object = (): DurableObjectStub<VolumeObject> => env.VOLUMES.get(env.VOLUMES.idFromName(VOLUME));

/** Reads a whole export through the Worker. */
async function readExport(key: string, query = ""): Promise<{ pages: ExportPage[]; bytes: Uint8Array[]; finished: string }> {
  const pages: ExportPage[] = [];
  const bytes: Uint8Array[] = [];
  for (let next = query; ; ) {
    const response = await request(key, `backup/export${next}`);
    expect(response.status).toBe(200);
    expect(response.headers.get("Cache-Control")).toBe("no-store");
    const body = new Uint8Array(await response.arrayBuffer());
    const page = fromBinary(ExportPageSchema, body);
    pages.push(page);
    bytes.push(body);
    if (page.progress.case === "finished") {
      return { pages, bytes, finished: page.progress.value };
    }
    next = `?cursor=${encodeURIComponent(page.progress.value ?? "")}`;
  }
}

/** Whether `bytes` hold `part` anywhere. */
function holds(bytes: Uint8Array, part: Uint8Array): boolean {
  return bytes.toHex().includes(part.toHex());
}

describe("the backup routes", () => {
  it("give a backup key the export and its chunks, sealed, and nothing that can be read", async () => {
    const log = vi.spyOn(console, "log").mockImplementation(() => undefined);
    const { key } = await issueKey("export-backup", ["backup"]);
    const content = new TextEncoder().encode("the quarterly figures, which nobody else may read");
    const sha256 = new Uint8Array(await crypto.subtle.digest("SHA-256", content));
    const upload = await sealOf(await cipherOf(VOLUME), { hash: sha256.toHex(), bytes: content });
    await object().storeSealedChunk(VOLUME, sha256.toHex(), upload, (await object().chunkKey()).id, { principal: "tests@example.com", grant: null, device: null });
    const id = await runInDurableObject(object(), (instance: VolumeObject, { storage }) => {
      instance.exportLimits = { records: 1, bytes: 1, changes: 1, generations: 1 };
      return write(storage.sql, ["secret-name.xlsx"], [{ sha256, length: content.length }], BigInt(Date.now()) * 1_000_000n);
    });

    const { pages, bytes, finished } = await readExport(key);
    expect(pages.length).toBeGreaterThan(2);
    for (const body of bytes) {
      expect(holds(body, new TextEncoder().encode("secret-name"))).toBe(false);
      expect(holds(body, sha256)).toBe(false);
    }
    const cipher = await cipherOf(VOLUME);
    // Nor does a cursor, which says where the export is in the tables.
    const cursorName = await cipher.recordName("cursor");
    for (const { progress } of pages) {
      const token = Uint8Array.fromBase64(progress.value ?? "", { alphabet: "base64url" });
      expect(holds(token, new TextEncoder().encode("incarnation"))).toBe(false);
      const position = await cipher.openRecord(cursorName, token);
      expect(new TextDecoder().decode(position ?? new Uint8Array(0))).not.toBe("");
    }
    const opened: ExportedRecord["kind"][] = [];
    const names = new Set<string>();
    for (const record of pages.flatMap((p) => p.records)) {
      const plaintext = await cipher.openRecord(record.key.slice(), record.sealed.slice());
      expect(plaintext).not.toBeNull();
      // Sealed for its own key, so one can't be passed off as another.
      expect(await cipher.openRecord(new Uint8Array(16), record.sealed.slice())).toBeNull();
      opened.push(fromBinary(ExportedRecordSchema, plaintext ?? new Uint8Array(0)).kind);
      if (record.chunks.length > 0) {
        names.add(record.chunks.toHex());
      }
    }
    expect(opened.flatMap((k) => (k.case === "entry" ? [k.value.name] : []))).toContain("secret-name.xlsx");
    expect(pages[0]?.key?.id).toBe(cipher.id);
    expect(pages[0]?.key?.wrapped.length).toBe(12 + 32 + 16);

    // The entry names its extent list by the key that has.
    const listKey = await cipher.recordName(`extents ${String(id)} 1`);
    const records = pages.flatMap((p) => p.records);
    expect(records.some((r) => r.root && r.records.toHex() === listKey.toHex())).toBe(true);
    expect(records.find((r) => r.key.toHex() === listKey.toHex())?.root).toBe(false);

    const [name = ""] = names;
    expect(names.size).toBe(1);
    const chunk = await request(key, `backup/chunks/${name}`);
    expect(chunk.status).toBe(200);
    expect(chunk.headers.get("Cache-Control")).toBe("no-store");
    const sealed = await chunk.arrayBuffer();
    expect(holds(new Uint8Array(sealed), content)).toBe(false);
    const stored = new Uint8Array(await crypto.subtle.digest("SHA-256", sealed));
    expect(chunk.headers.get("Repr-Digest")).toBe(`sha-256=:${stored.toBase64()}:`);
    expect(await cipher.open(sha256.toHex(), sealed)).toEqual(content);

    // Nothing has changed since, but which hours' names left are kept.
    const since = await readExport(key, `?from=${finished}`);
    const namesKept = await cipher.recordName("names kept");
    expect(since.pages.flatMap((p) => p.records).map((r) => r.key.toHex())).toEqual([namesKept.toHex()]);
    expect(log).toHaveBeenCalledWith({ message: "exported a Volume", volume: VOLUME, principal: "svc:export-backup" });
  });

  it.each([
    { what: "a Session", path: "session", init: { headers: { Upgrade: "websocket" } } },
    { what: "a chunk's content", path: `chunks/${"0".repeat(64)}`, init: {} },
    { what: "an upload", path: `chunks/${"0".repeat(64)}`, init: { method: "PUT", body: "x" } },
    { what: "a download", path: "files/1", init: {} },
    { what: "anything else under backup", path: "backup", init: {} },
  ])("refuse a backup key $what", async ({ path, init }) => {
    const { key } = await issueKey("export-backup", ["backup"]);
    expect((await request(key, path, init)).status).toBe(401);
  });

  it("refuse a backup key the MCP server and the operator's routes", async () => {
    const { key } = await issueKey("export-backup", ["backup"]);
    const headers = { Authorization: `Bearer ${key}` };
    expect((await send(new Request(`${ORIGIN}/mcp`, { method: "POST", headers, body: "{}" }), backupEnv())).status).toBe(401);
    expect((await send(new Request(`${ORIGIN}/v1/admin/service-accounts`, { headers }), backupEnv())).status).toBe(401);
  });

  it.each(["backup/export", `backup/chunks/${"0".repeat(64)}`])("refuse %s without a backup key, to change anything, or on a Volume that doesn't list the account", async (path) => {
    const client = await issueKey("export-client", ["client", "mcp"]);
    expect((await request(client.key, path)).status).toBe(401);
    expect((await request("some-oauth-token", path)).status).toBe(401);
    const { key } = await issueKey("export-backup", ["backup"]);
    expect((await request(key, path, { method: "POST" })).status).toBe(405);
    expect((await request(key, path, {}, "unlisted")).status).toBe(404);
  });

  it("say what's wrong with a request", async () => {
    const { key } = await issueKey("export-backup", ["backup"]);
    const status = async (path: string): Promise<number> => (await request(key, path)).status;
    expect(await status("backup/export?cursor=x")).toBe(400);
    expect(await status("backup/export?cursor=x&from=y")).toBe(400);
    expect(await status("backup/chunks/nope")).toBe(400);
    expect(await status(`backup/chunks/${"0".repeat(64)}`)).toBe(404);
    const { finished } = await readExport(key);
    // One sealed with another key, as if from before the Volume had this one.
    const forged = (finished.startsWith("B") ? "C" : "B") + finished.slice(1, -8) + "AAAAAAAA";
    expect(await status(`backup/export?from=${forged}`)).toBe(410);
    expect(await status(`backup/export?from=${btoa(JSON.stringify({ start: {}, since: {}, seq: 0, table: null, set: null }))}`)).not.toBe(200);
    expect(await status(`backup/export?from=${finished}`)).toBe(200);
    await runInDurableObject(object(), (_, { storage }) => storage.sql.exec("UPDATE incarnation SET value = randomblob(16)"));
    expect(await status(`backup/export?from=${finished}`)).toBe(410);
  });

  // The first byte is a sealed chunk's, or not.
  it.each([0x50, 1])("never give a chunk stored in plaintext, even if it's damaged (first byte %i)", async (first) => {
    const { key } = await issueKey("export-backup", ["backup"]);
    const content = new TextEncoder().encode("a chunk from before chunks were sealed, kept after its migration");
    content[0] = first;
    const sha256 = await crypto.subtle.digest("SHA-256", content);
    const name = new Uint8Array(sha256).toHex();
    await env.CHUNKS.put(chunkKey(VOLUME, name), content, { sha256 });
    expect((await request(key, `backup/chunks/${name}`)).status).toBe(404);

    // Damage changes the bytes, and not the checksum R2 keeps from the put.
    const damaged = content.with(-1, 0);
    const answer = await serveSealedChunk(new Request(ORIGIN), bucketReading(damaged), VOLUME, name);
    expect(answer.status).toBe(404);
    expect(await answer.text()).toBe("No such chunk");
  });

  it("never give an object that R2 has no checksum for, or that isn't sealed", async () => {
    const { key } = await issueKey("export-backup", ["backup"]);
    const name = "ab".repeat(32);
    const sealed = new Uint8Array(64).fill(1);
    await env.CHUNKS.put(chunkKey(VOLUME, name), sealed);
    expect((await request(key, `backup/chunks/${name}`)).status).toBe(404);
    const put = async (bytes: Uint8Array<ArrayBuffer>): Promise<number> => {
      await env.CHUNKS.put(chunkKey(VOLUME, name), bytes, { sha256: await crypto.subtle.digest("SHA-256", bytes) });
      return (await request(key, `backup/chunks/${name}`)).status;
    };
    expect(await put(sealed)).toBe(200);
    expect(await put(sealed.with(0, 2))).toBe(404);
    expect(await put(sealed.slice(0, 29))).toBe(404);
  });

  it("answer 503 when the Volume can't be read", async () => {
    const error = vi.spyOn(console, "error").mockImplementation(() => undefined);
    const { key } = await issueKey("export-backup", ["backup"]);
    vi.spyOn(VolumeObject.prototype, "exportPage").mockRejectedValue(new Error("overloaded"));
    expect((await request(key, "backup/export")).status).toBe(503);
    expect(error).toHaveBeenCalledWith({ message: "exporting a Volume", volume: VOLUME, error: "overloaded" });
  });
});
