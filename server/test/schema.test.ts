import { env } from "cloudflare:workers";
import { evictDurableObject, runInDurableObject } from "cloudflare:test";
import { describe, expect, it } from "vitest";
import { Disposition, Want } from "../src/gen/flarefs/v1/flarefs_pb";
import { deletedFiles } from "../src/volume/content";
import { keptGeneration, lineageOf, tunneledFrom, type Deleted } from "../src/volume/history";
import { MIGRATIONS, migrate, type Migration } from "../src/volume/schema";
import { ALL } from "../src/volume/share";
import { open, posixRename, release, setDelete, unlink } from "../src/volume/volume";

// Two test steps after the real ones, which the object has already applied
// when it started. They're applied only to objects that are never restarted,
// since a restart runs the real MIGRATIONS, which would rightly refuse storage
// these steps had moved on.
const EXTRA: readonly Migration[] = [
  (sql) => sql.exec("CREATE TABLE things (n INTEGER NOT NULL)"),
  (sql) => sql.exec("INSERT INTO things (n) VALUES (1)"),
];
const STEPS: readonly Migration[] = [...MIGRATIONS, ...EXTRA];
const FIRST_EXTRA: readonly Migration[] = STEPS.slice(0, MIGRATIONS.length + 1);

function storedVersion(storage: DurableObjectStorage): number | undefined {
  return storage.sql.exec<{ version: number }>("SELECT version FROM schema_version").toArray()[0]
    ?.version;
}

describe("migrate", () => {
  it("applies each step once", async () => {
    const stub = env.VOLUMES.get(env.VOLUMES.idFromName("migrate-once"));
    const result = await runInDurableObject(stub, (_, state) => ({
      applied: [migrate(state.storage, STEPS), migrate(state.storage, STEPS)],
      things: state.storage.sql.exec("SELECT n FROM things").toArray().length,
    }));
    expect(result).toEqual({ applied: [2, 0], things: 1 });
  });

  it("applies only the steps added since the last run", async () => {
    const stub = env.VOLUMES.get(env.VOLUMES.idFromName("migrate-added"));
    const applied = await runInDurableObject(stub, (_, state) => [
      migrate(state.storage, FIRST_EXTRA),
      migrate(state.storage, STEPS),
    ]);
    expect(applied).toEqual([1, 1]);
  });

  it("refuses storage newer than the code", async () => {
    const stub = env.VOLUMES.get(env.VOLUMES.idFromName("migrate-newer"));
    await runInDurableObject(stub, (_, state) => {
      migrate(state.storage, STEPS);
      expect(() => migrate(state.storage, FIRST_EXTRA)).toThrow(/newer than this code/);
    });
  });
});

describe("step 20, shared extent pages", () => {
  it("keeps the phase of a garbage collection run in progress, and admits the new one", async () => {
    const stub = env.VOLUMES.get(env.VOLUMES.newUniqueId());
    const phases = await runInDurableObject(stub, async (_, { storage }) => {
      await storage.deleteAll();
      migrate(storage, MIGRATIONS.slice(0, 19));
      storage.sql.exec("UPDATE gc SET started_ns = 1, phase = 2");
      migrate(storage, MIGRATIONS);
      const phase = (): number => storage.sql.exec<{ phase: number }>("SELECT phase FROM gc").one().phase;
      const kept = phase();
      storage.sql.exec("UPDATE gc SET phase = 4");
      return [kept, phase()];
    });
    expect(phases).toEqual([2, 4]);
  });
});

describe("step 26, attributes in Generation history", () => {
  it("keeps the history from before it, with no attributes, which a restore reads as none recorded", async () => {
    const stub = env.VOLUMES.get(env.VOLUMES.newUniqueId());
    const result = await runInDurableObject(stub, async (_, { storage }) => {
      await storage.deleteAll();
      migrate(storage, MIGRATIONS.slice(0, 25));
      storage.sql.exec(
        `INSERT INTO history (lineage, ino, generation, size, btime_ns, mtime_ns, ctime_ns, superseded_ns, machine, parent, name)
         VALUES (7, 7, 1, 100, 1, 2, 3, 4, NULL, 1, 'doc')`,
      );
      const applied = migrate(storage, MIGRATIONS);
      return { applied, kept: keptGeneration(storage.sql, 7, 7, 1) };
    });
    expect(result).toMatchObject({ applied: MIGRATIONS.length - 25, kept: { size: 100, createdNs: 1n, writtenNs: 2n, attributes: null } });
  });
});

describe("step 28, deleted folders", () => {
  it("records the delete of a folder made before it, and has none from then", async () => {
    const stub = env.VOLUMES.get(env.VOLUMES.newUniqueId());
    const result = await runInDurableObject(stub, async (_, { storage }) => {
      const { sql } = storage;
      await storage.deleteAll();
      migrate(storage, MIGRATIONS.slice(0, 27));
      sql.exec("INSERT INTO inodes (ino, type, btime_ns, mtime_ns, ctime_ns, win_attrs) VALUES (7, 2, 1, 2, 3, 2)");
      sql.exec("INSERT INTO dirents (parent, name_key, name, ino) VALUES (1, 'OLD', 'old', 7)");
      const applied = migrate(storage, MIGRATIONS);
      const listed = (): Deleted[] => deletedFiles(sql, { prefix: [], limit: 0, afterDeletedNs: 0n, afterId: 0, folders: true }).files;
      const before = listed();
      unlink(sql, { session: "a", folder: 1, name: "old", isFolder: true }, 4n);
      return { applied, before, after: listed() };
    });
    expect(result).toMatchObject({
      applied: MIGRATIONS.length - 27,
      before: [],
      after: [{ kind: "folder", id: 7, path: ["old"], attributes: 2, createdNs: 1n, writtenNs: 2n, deletedNs: 4n }],
    });
  });
});

describe("step 29, files deleted without being saved", () => {
  it("records the delete of a file that was open during the upgrade, and not of one created after it", async () => {
    const stub = env.VOLUMES.get(env.VOLUMES.newUniqueId());
    const result = await runInDurableObject(stub, async (_, { storage }) => {
      const { sql } = storage;
      await storage.deleteAll();
      migrate(storage, MIGRATIONS.slice(0, 28));
      sql.exec("INSERT INTO inodes (ino, type, btime_ns, mtime_ns, ctime_ns) VALUES (7, 1, 1, 2, 3)");
      sql.exec("INSERT INTO dirents (parent, name_key, name, ino) VALUES (1, 'OLD', 'old', 7)");
      sql.exec("INSERT INTO handles (handle, session, ino, access, share) VALUES (5, 'a', 7, 7, 7)");
      const applied = migrate(storage, MIGRATIONS);
      const made = open(
        sql,
        { session: "a", path: ["new"], disposition: Disposition.CREATE, want: Want.FILE, attributes: 0, access: ALL, share: ALL, posix: false },
        4n,
      );
      for (const { id, handle } of [{ id: 7, handle: 5 }, { id: made.entry.id, handle: made.handle }]) {
        setDelete(sql, { session: "a", id, handle, deletePending: true }, 5n);
        release(sql, "a", handle, 6n);
      }
      return { applied, listed: deletedFiles(sql, { prefix: [], limit: 0, afterDeletedNs: 0n, afterId: 0 }).files.map((f) => f.path) };
    });
    expect(result).toEqual({ applied: MIGRATIONS.length - 28, listed: [["old"]] });
  });
});

describe("step 30, names left without reading the rest", () => {
  it("still leads to a history from a deleted file that shared it, and left the name its first file had", async () => {
    const stub = env.VOLUMES.get(env.VOLUMES.newUniqueId());
    const lineage = await runInDurableObject(stub, async (_, { storage }) => {
      const { sql } = storage;
      await storage.deleteAll();
      migrate(storage, MIGRATIONS.slice(0, 29));
      // File 7 was renamed from "first" to "second", then file 9 took "first" and its history, and was deleted.
      sql.exec("INSERT INTO inodes (ino, type, btime_ns, mtime_ns, ctime_ns) VALUES (7, 1, 1, 2, 3), (8, 1, 1, 2, 3)");
      sql.exec("INSERT INTO dirents (parent, name_key, name, ino) VALUES (1, 'SECOND', 'second', 7), (1, 'DOC', 'doc', 8)");
      sql.exec("INSERT INTO tunnels (parent, name_key, lineage, left_ns, ino) VALUES (1, 'FIRST', 7, 3, 9)");
      migrate(storage, MIGRATIONS);
      posixRename(sql, { session: "a", folder: 1, name: "second", toFolder: 1, toName: "doc" }, 4n);
      return tunneledFrom(sql, 9);
    });
    expect(lineage).toBe(8);
  });

  it("still passes on the history of a file renamed before it, once that has joined another's", async () => {
    const stub = env.VOLUMES.get(env.VOLUMES.newUniqueId());
    const result = await runInDurableObject(stub, async (_, { storage }) => {
      const { sql } = storage;
      await storage.deleteAll();
      migrate(storage, MIGRATIONS.slice(0, 29));
      // File 7 was just renamed from "first" to "second", and file 8 is "doc".
      sql.exec("INSERT INTO inodes (ino, type, btime_ns, mtime_ns, ctime_ns) VALUES (7, 1, 1, 2, 3), (8, 1, 1, 2, 3)");
      sql.exec("INSERT INTO dirents (parent, name_key, name, ino) VALUES (1, 'SECOND', 'second', 7), (1, 'DOC', 'doc', 8)");
      sql.exec("INSERT INTO tunnels (parent, name_key, lineage, left_ns, ino) VALUES (1, 'FIRST', 7, 3, 7)");
      const applied = migrate(storage, MIGRATIONS);
      posixRename(sql, { session: "a", folder: 1, name: "second", toFolder: 1, toName: "doc" }, 4n);
      const made = open(
        sql,
        { session: "a", path: ["first"], disposition: Disposition.CREATE, want: Want.FILE, attributes: 0, access: ALL, share: ALL, posix: false },
        5n,
      );
      return { applied, lineage: lineageOf(sql, made.entry.id) };
    });
    expect(result).toEqual({ applied: MIGRATIONS.length - 29, lineage: 8 });
  });
});

describe("step 31, every Rollback begun", () => {
  it.each<{ name: string; begun: string | null; expected: string[] }>([
    { name: "keeps the one begun before it", begun: "a", expected: ["a"] },
    { name: "has none if none had begun", begun: null, expected: [] },
  ])("$name", async ({ begun, expected }) => {
    const stub = env.VOLUMES.get(env.VOLUMES.newUniqueId());
    const result = await runInDurableObject(stub, async (_, { storage }) => {
      await storage.deleteAll();
      const { sql } = storage;
      migrate(storage, MIGRATIONS.slice(0, 30));
      sql.exec("UPDATE rollback SET begun = ?, finished = 'f'", begun);
      const applied = migrate(storage, MIGRATIONS);
      return {
        applied,
        begun: sql.exec<{ attempt: string }>("SELECT attempt FROM rollbacks_begun").toArray().map((row) => row.attempt),
        rollback: sql.exec("SELECT * FROM rollback").toArray(),
      };
    });
    expect(result).toEqual({ applied: MIGRATIONS.length - 30, begun: expected, rollback: [{ only: 1, finished: "f" }] });
  });
});

describe("a Volume's object", () => {
  it("is at the latest schema when it starts, and still after a restart", async () => {
    const stub = env.VOLUMES.get(env.VOLUMES.idFromName("restart"));
    expect(await runInDurableObject(stub, (_, state) => storedVersion(state.storage))).toBe(
      MIGRATIONS.length,
    );
    await evictDurableObject(stub);
    expect(await runInDurableObject(stub, (_, state) => storedVersion(state.storage))).toBe(
      MIGRATIONS.length,
    );
  });
});
