import { clone, create, createFileRegistry, type DescMessage } from "@bufbuild/protobuf";
import { FieldDescriptorProto_Label, FieldDescriptorProto_Type, FieldDescriptorProtoSchema, FileDescriptorProtoSchema } from "@bufbuild/protobuf/wkt";
import { env } from "cloudflare:workers";
import { runInDurableObject } from "cloudflare:test";
import { describe, expect, it } from "vitest";
import { file_flarefs_v1_export } from "../src/gen/flarefs/v1/export_pb";
import { Disposition, Want } from "../src/gen/flarefs/v1/flarefs_pb";
import { recordChunk } from "../src/volume/chunks";
import { readExtents, removeExtents, type Extent } from "../src/volume/extents";
import { ALL, DELETE, READ, WRITE } from "../src/volume/share";
import { ROOT, open, posixRename, release, setInfo, unlink } from "../src/volume/volume";
import { listOf, writeOldExtents } from "./lists";
import { Destination, FULL, LEFT_OUT, ONE_PAGE, compared, exportAll, rebuild, tablesOf, undecided } from "./rebuild";
import { commit } from "./referencing";

const SECOND = 1_000_000_000n;
const NOW = 1_800_000_000n * SECOND;

function inVolume<T>(fn: (sql: SqlStorage, storage: DurableObjectStorage) => T | Promise<T>): Promise<T> {
  return runInDurableObject(env.VOLUMES.get(env.VOLUMES.newUniqueId()), (_, { storage }) => fn(storage.sql, storage));
}

/**
 * Fills a Volume with something of everything an export carries, each time a
 * moment after the last, so no two are the same.
 */
function fill(sql: SqlStorage): void {
  let now = NOW;
  const tick = (): bigint => (now += SECOND);
  sql.exec("INSERT INTO sessions (session, principal, machine, connected, device) VALUES ('a', 'ana@example.com', 'desk-1', 1, 'device-1')");
  const list = listOf(0, 5_000);
  for (const { sha256, length } of list) {
    recordChunk(sql, sha256.toHex(), length, NOW, true);
  }
  const openAt = (path: string[], want = Want.FILE): { id: number; handle: number } => {
    const { entry, handle } = open(
      sql,
      { session: "a", path, disposition: Disposition.OPEN_IF, want, attributes: 0, access: READ | WRITE | DELETE, share: ALL, posix: false },
      tick(),
    );
    return { id: entry.id, handle };
  };
  const save = (file: { id: number; handle: number }, extents: readonly Extent[]): void => {
    const { generation } = sql.exec<{ generation: number }>("SELECT generation FROM inodes WHERE ino = ?", file.id).one();
    commit(sql, { session: "a", ...file, baseGeneration: generation, size: extents.reduce((n, e) => n + e.length, 0), extents }, tick());
  };
  /** Gives a file or folder attributes, and times that are all different. */
  const describeAs = (id: number, attributes: number): void => {
    setInfo(sql, { id, attributes, createdNs: tick() - 100n * SECOND, writtenNs: tick() - 50n * SECOND }, tick());
  };
  const write = (path: string[], ...saves: (readonly Extent[])[]): number => {
    const file = openAt(path);
    for (const extents of saves) {
      save(file, extents);
      describeAs(file.id, 0x2);
    }
    release(sql, "a", file.handle, tick());
    return file.id;
  };
  const remove = (name: string, isFolder = false): void => {
    unlink(sql, { session: "a", folder: ROOT, name, isFolder }, tick());
  };

  const folder = openAt(["folder"], Want.FOLDER).id;
  // Two lists of several pages, most of them shared, and a history of several records.
  write(["folder", "large"], list, list.slice(0, 4_900), list.slice(0, 3), list.slice(0, 2));

  const old = write(["old"], list.slice(0, 4_000));
  const extents = readExtents(sql, old, 1);
  removeExtents(sql, old, 1);
  writeOldExtents(sql, old, 1, extents);

  write(["deleted"], list.slice(4, 6), list.slice(6, 9));
  remove("deleted");

  const gone = openAt(["gone"], Want.FOLDER).id;
  describeAs(gone, 0x2);
  remove("gone", true);

  write(["before"], list.slice(10, 12));
  posixRename(sql, { session: "a", folder: ROOT, name: "before", toFolder: folder, toName: "after" }, tick());

  // A file that takes over the history of the one it replaces.
  write(["replaced"], list.slice(12, 14));
  remove("replaced");
  write(["replaced"], list.slice(14, 17));

  // One that has lost its name, but is still open and being saved.
  const unnamed = openAt(["unnamed"]);
  save(unnamed, list.slice(20, 22));
  remove("unnamed");
  save(unnamed, list.slice(22, 25));
}

/** export.proto's ExportedRecord, once `message` has another field, called `name`. */
function recordWith(message: string, name: string): DescMessage {
  const file = clone(FileDescriptorProtoSchema, file_flarefs_v1_export.proto);
  const changed = file.messageType.find((m) => m.name === message);
  changed?.field.push(
    create(FieldDescriptorProtoSchema, {
      name,
      number: 1_000,
      type: FieldDescriptorProto_Type.STRING,
      label: FieldDescriptorProto_Label.OPTIONAL,
      // The kinds of record are in ExportedRecord's oneof, its first.
      ...(message === "ExportedRecord" ? { oneofIndex: 0 } : {}),
    }),
  );
  const record = createFileRegistry(file, (path) => file_flarefs_v1_export.dependencies.find((d) => d.proto.name === path)).getMessage("flarefs.v1.ExportedRecord");
  if (changed === undefined || record === undefined) {
    throw new Error(`export.proto has no ${message}, or no ExportedRecord`);
  }
  return record;
}

/** What `undecided` says of a name it doesn't know. */
const isNew = (what: string): unknown[] => [expect.stringMatching(new RegExp(`^${what} is new to test/rebuild.ts\\. Decide whether a Backup needs it: .* add it to LEFT_OUT with the reason$`))];
const isGone = (name: string): string => `${name} no longer exists: remove it from test/rebuild.ts`;

describe("a Volume's tables", () => {
  it("can be rebuilt from its full export", async () => {
    await inVolume(async (sql, storage) => {
      fill(sql);
      const destination = new Destination();
      exportAll(sql, destination, FULL, () => NOW + 3_600n * SECOND, { ...ONE_PAGE, generations: 2 });
      expect(destination.pages.flat().filter((label) => /^history \d+ 1$/.test(label))).not.toEqual([]);
      expect(await rebuild(destination.prune())).toEqual(tablesOf(storage));
    });
  });

  it("all have something to lose in that test", async () => {
    await inVolume((sql, storage) => {
      fill(sql);
      expect(sql.exec("SELECT 1 FROM extent_pages").toArray()).not.toEqual([]);
      const tables = tablesOf(storage);
      // What a column is without a value, or what a record's field is.
      const empty = ["NULL", "0", "''", "X''"];
      const unused = [...compared(sql)].flatMap(([table, columns]) =>
        columns.filter((c) => !tables[table]?.some((row) => ![...empty, c.fallback].includes(row[c.name] ?? "NULL"))).map((c) => `${table}.${c.name}`),
      );
      expect(unused, "have fill() give each of these a value other than its default").toEqual([]);
    });
  });
});

describe("the check for what nobody has decided about", () => {
  it("finds nothing today", async () => {
    await inVolume((sql) => {
      expect(undecided(sql)).toEqual([]);
    });
  });

  it("finds a new table, until it's left out", async () => {
    await inVolume((sql) => {
      sql.exec("CREATE TABLE tags (ino INTEGER PRIMARY KEY, tag TEXT NOT NULL)");
      expect(undecided(sql)).toEqual(isNew("table tags"));
      expect(undecided(sql, undefined, { ...LEFT_OUT, tags: "a test's" })).toEqual([]);
    });
  });

  it("finds a new column, until it's left out", async () => {
    await inVolume((sql) => {
      sql.exec("ALTER TABLE history ADD COLUMN note TEXT");
      expect(undecided(sql)).toEqual(isNew("column history.note"));
      expect(undecided(sql, undefined, { ...LEFT_OUT, "history.note": "a test's" })).toEqual([]);
    });
  });

  it.each([
    { what: "record kind", message: "ExportedRecord" },
    { what: "record field", message: "ExportedGeneration" },
  ])("finds a new $what, until it's left out", async ({ what, message }) => {
    await inVolume((sql) => {
      const record = recordWith(message, "note");
      expect(undecided(sql, record)).toEqual(isNew(`${what} ${message}.note`));
      expect(undecided(sql, record, { ...LEFT_OUT, [`${message}.note`]: "a test's" })).toEqual([]);
    });
  });

  it("finds what's left out but no longer exists, or is rebuilt as well", async () => {
    await inVolume((sql) => {
      expect(undecided(sql, undefined, { ...LEFT_OUT, tags: "a test's", "inodes.tag": "a test's", "ExportedEntry.tag": "a test's" })).toEqual(
        ["tags", "inodes.tag", "ExportedEntry.tag"].map(isGone),
      );
      expect(undecided(sql, undefined, { ...LEFT_OUT, "inodes.size": "a test's" })).toEqual(["inodes.size is in LEFT_OUT, but rebuild() has it too: remove one"]);
      sql.exec("DROP TABLE tunnels");
      sql.exec("ALTER TABLE inodes DROP COLUMN renamed");
      sql.exec("ALTER TABLE departed DROP COLUMN machine");
      expect(undecided(sql)).toEqual(["tunnels", "inodes.renamed", "departed.machine"].map(isGone));
    });
  });
});
