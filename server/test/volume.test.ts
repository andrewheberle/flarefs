import { env } from "cloudflare:workers";
import { runInDurableObject } from "cloudflare:test";
import { describe, expect, it } from "vitest";
import { ChangeKind, Code, Disposition, Kind, Want } from "../src/gen/flarefs/v1/flarefs_pb";
import { MAX_NAME_LENGTH } from "../src/volume/names";
import {
  ROOT,
  entryById,
  lookup,
  open,
  readDir,
  setInfo,
  type OpenRequest,
} from "../src/volume/volume";
import { Refusal } from "../src/volume/refusal";
import { ALL, DELETE, READ, WRITE } from "../src/volume/share";

const NOW = 1_800_000_000_000_000_000n;
const LATER = NOW + 1_000n;
const ARCHIVE = 0x20;

/** Runs `fn` against a new Volume's storage, which the object has already migrated. */
function inVolume<T>(fn: (sql: SqlStorage) => T): Promise<T> {
  const stub = env.VOLUMES.get(env.VOLUMES.newUniqueId());
  return runInDurableObject(stub, (_, state) => fn(state.storage.sql));
}

function codeOf(fn: () => unknown): Code | "none" {
  try {
    fn();
  } catch (err) {
    if (err instanceof Refusal) {
      return err.code;
    }
    throw err;
  }
  return "none";
}

function request(
  path: string[],
  disposition: Disposition,
  want = Want.UNSPECIFIED,
  attributes = 0,
): OpenRequest {
  // An open that registers no Handle, so these tests are about the namespace alone.
  return { session: "s", path, disposition, want, attributes, access: 0, share: 0, posix: false };
}

function changes(sql: SqlStorage): { ino: number; parent: number | null; kind: number; at: string }[] {
  return sql
    .exec<{ ino: number; parent: number | null; kind: number; at: string }>(
      "SELECT ino, parent, kind, CAST(at_ns AS TEXT) AS at FROM changes ORDER BY seq",
    )
    .toArray();
}

describe("open", () => {
  // Each disposition against an existing file and a missing name, as Windows defines them.
  it.each([
    { disposition: Disposition.SUPERSEDE, exists: true, outcome: "overwritten" },
    { disposition: Disposition.SUPERSEDE, exists: false, outcome: "created" },
    { disposition: Disposition.OPEN, exists: true, outcome: "opened" },
    { disposition: Disposition.OPEN, exists: false, outcome: Code.NOT_FOUND },
    { disposition: Disposition.CREATE, exists: true, outcome: Code.EXISTS },
    { disposition: Disposition.CREATE, exists: false, outcome: "created" },
    { disposition: Disposition.OPEN_IF, exists: true, outcome: "opened" },
    { disposition: Disposition.OPEN_IF, exists: false, outcome: "created" },
    { disposition: Disposition.OVERWRITE, exists: true, outcome: "overwritten" },
    { disposition: Disposition.OVERWRITE, exists: false, outcome: Code.NOT_FOUND },
    { disposition: Disposition.OVERWRITE_IF, exists: true, outcome: "overwritten" },
    { disposition: Disposition.OVERWRITE_IF, exists: false, outcome: "created" },
    { disposition: Disposition.UNSPECIFIED, exists: true, outcome: Code.INVALID_ARGUMENT },
    { disposition: Disposition.UNSPECIFIED, exists: false, outcome: Code.INVALID_ARGUMENT },
  ])(
    "$disposition on a file that exists: $exists gives $outcome",
    async ({ disposition, exists, outcome }) => {
      const result = await inVolume((sql) => {
        const before = exists
          ? open(sql, request(["a.txt"], Disposition.CREATE, Want.FILE, 0x2), NOW).entry
          : null;
        try {
          const opened = open(sql, request(["a.txt"], disposition, Want.UNSPECIFIED, 0x1), LATER);
          return { before, opened, files: readDir(sql, ROOT).length };
        } catch (err) {
          if (err instanceof Refusal) {
            return { before, code: err.code, files: readDir(sql, ROOT).length };
          }
          throw err;
        }
      });

      if (typeof outcome !== "string") {
        expect(result).toMatchObject({ code: outcome, files: exists ? 1 : 0 });
        return;
      }
      const { before, opened } = result;
      expect(result.files).toBe(1);
      expect(opened?.created).toBe(outcome === "created");
      expect(opened?.entry).toMatchObject({ name: "a.txt", kind: Kind.FILE, parent: ROOT });
      switch (outcome) {
        case "created":
          expect(opened?.entry).toMatchObject({ attributes: 0x1 | ARCHIVE, createdNs: LATER });
          break;
        case "opened":
          expect(opened?.entry).toEqual(before);
          break;
        case "overwritten":
          // The attributes are replaced, and the file is written now.
          expect(opened?.entry).toMatchObject({
            id: before?.id,
            attributes: 0x1 | ARCHIVE,
            createdNs: NOW,
            writtenNs: LATER,
            changedNs: LATER,
          });
          break;
      }
    },
  );

  it.each([
    { name: "opens a folder", path: ["d"], disposition: Disposition.OPEN, want: Want.FOLDER, outcome: "opened" },
    { name: "opens a folder as either", path: ["d"], disposition: Disposition.OPEN, want: Want.UNSPECIFIED, outcome: "opened" },
    { name: "refuses a folder as a file", path: ["d"], disposition: Disposition.OPEN, want: Want.FILE, outcome: Code.IS_A_FOLDER },
    { name: "refuses a file as a folder", path: ["f"], disposition: Disposition.OPEN, want: Want.FOLDER, outcome: Code.NOT_A_FOLDER },
    { name: "refuses to create a folder that exists", path: ["d"], disposition: Disposition.CREATE, want: Want.FOLDER, outcome: Code.EXISTS },
    { name: "creates a folder", path: ["e"], disposition: Disposition.CREATE, want: Want.FOLDER, outcome: "created" },
    { name: "creates a folder if missing", path: ["e"], disposition: Disposition.OPEN_IF, want: Want.FOLDER, outcome: "created" },
    { name: "refuses to open a missing folder", path: ["e"], disposition: Disposition.OPEN, want: Want.FOLDER, outcome: Code.NOT_FOUND },
    ...[Disposition.SUPERSEDE, Disposition.OVERWRITE, Disposition.OVERWRITE_IF].flatMap((disposition) => [
      { name: `refuses ${String(disposition)} for a wanted folder`, path: ["e"], disposition, want: Want.FOLDER, outcome: Code.INVALID_ARGUMENT },
      { name: `refuses ${String(disposition)} of a folder`, path: ["d"], disposition, want: Want.UNSPECIFIED, outcome: Code.IS_A_FOLDER },
    ]),
    { name: "opens a file in a folder", path: ["d", "g"], disposition: Disposition.OPEN, want: Want.FILE, outcome: "opened" },
    { name: "refuses a missing folder on the path", path: ["x", "g"], disposition: Disposition.OPEN_IF, want: Want.FILE, outcome: Code.PATH_NOT_FOUND },
    { name: "refuses a file on the path", path: ["f", "g"], disposition: Disposition.OPEN_IF, want: Want.FILE, outcome: Code.PATH_NOT_FOUND },
    { name: "refuses an invalid name", path: ["d", "a:b"], disposition: Disposition.OPEN_IF, want: Want.FILE, outcome: Code.INVALID_NAME },
    { name: "refuses a reserved name", path: ["CON.txt"], disposition: Disposition.CREATE, want: Want.FILE, outcome: Code.INVALID_NAME },
    { name: "opens the root", path: [], disposition: Disposition.OPEN, want: Want.FOLDER, outcome: "opened" },
    { name: "opens the root if it exists", path: [], disposition: Disposition.OPEN_IF, want: Want.UNSPECIFIED, outcome: "opened" },
    { name: "refuses to create the root", path: [], disposition: Disposition.CREATE, want: Want.FOLDER, outcome: Code.EXISTS },
    { name: "refuses the root as a file", path: [], disposition: Disposition.OPEN, want: Want.FILE, outcome: Code.IS_A_FOLDER },
    { name: "refuses to overwrite the root", path: [], disposition: Disposition.OVERWRITE_IF, want: Want.UNSPECIFIED, outcome: Code.IS_A_FOLDER },
  ])("$name", async ({ path, disposition, want, outcome }) => {
    const result = await inVolume((sql) => {
      open(sql, request(["d"], Disposition.CREATE, Want.FOLDER), NOW);
      open(sql, request(["d", "g"], Disposition.CREATE, Want.FILE), NOW);
      open(sql, request(["f"], Disposition.CREATE, Want.FILE), NOW);
      const before = changes(sql).length;
      try {
        const opened = open(sql, request(path, disposition, want), LATER);
        return { opened, changes: changes(sql).length - before };
      } catch (err) {
        if (err instanceof Refusal) {
          return { code: err.code, changes: changes(sql).length - before };
        }
        throw err;
      }
    });
    if (typeof outcome !== "string") {
      expect(result).toEqual({ code: outcome, changes: 0 });
      return;
    }
    expect(result.opened?.created).toBe(outcome === "created");
    expect(result.changes).toBe(outcome === "created" ? 1 : 0);
  });

  it("creates a folder without the archive attribute, and a file with it", async () => {
    const [folder, file] = await inVolume((sql) => [
      open(sql, request(["d"], Disposition.CREATE, Want.FOLDER, 0x2), NOW).entry,
      open(sql, request(["f"], Disposition.CREATE, Want.UNSPECIFIED, 0x2), NOW).entry,
    ]);
    expect(folder).toMatchObject({ kind: Kind.FOLDER, attributes: 0x2 });
    expect(file).toMatchObject({ kind: Kind.FILE, attributes: 0x2 | ARCHIVE });
  });

  it("keeps only the attributes a client can set", async () => {
    // Directory, device, sparse, reparse point and compressed are the server's to say.
    const entry = await inVolume(
      (sql) => open(sql, request(["f"], Disposition.CREATE, Want.FILE, 0xffffffff), NOW).entry,
    );
    expect(entry.attributes).toBe(0x1 | 0x2 | 0x4 | 0x20 | 0x100 | 0x2000);
  });

  it("records a change and touches the parent folder when it creates", async () => {
    const result = await inVolume((sql) => {
      const d = open(sql, request(["d"], Disposition.CREATE, Want.FOLDER), NOW).entry;
      const f = open(sql, request(["d", "f"], Disposition.CREATE, Want.FILE), LATER).entry;
      return { d, f, folder: entryById(sql, d.id), changes: changes(sql) };
    });
    expect(result.folder).toMatchObject({ createdNs: NOW, writtenNs: LATER, changedNs: LATER });
    expect(result.changes).toEqual([
      { ino: result.d.id, parent: ROOT, kind: ChangeKind.CREATED, at: NOW.toString() },
      { ino: result.f.id, parent: result.d.id, kind: ChangeKind.CREATED, at: LATER.toString() },
    ]);
  });

  it("records a change to the content when it overwrites", async () => {
    const result = await inVolume((sql) => {
      const f = open(sql, request(["f"], Disposition.CREATE), NOW).entry;
      open(sql, request(["f"], Disposition.OVERWRITE), LATER);
      return { f, changes: changes(sql) };
    });
    expect(result.changes.at(-1)).toEqual({
      ino: result.f.id,
      parent: ROOT,
      kind: ChangeKind.CONTENT,
      at: LATER.toString(),
    });
  });
});

describe("names in a folder", () => {
  it("are compared without case, and kept as created", async () => {
    const result = await inVolume((sql) => {
      const created = open(sql, request(["Report.TXT"], Disposition.CREATE), NOW).entry;
      return {
        created,
        found: lookup(sql, ["REPORT.txt"]).entry,
        again: codeOf(() => open(sql, request(["report.txt"], Disposition.CREATE), NOW)),
      };
    });
    expect(result.found).toEqual(result.created);
    expect(result.found.name).toBe("Report.TXT");
    expect(result.again).toBe(Code.EXISTS);
  });

  it("are compared in NFC", async () => {
    const again = await inVolume((sql) => {
      open(sql, request(["café"], Disposition.CREATE), NOW);
      return codeOf(() => open(sql, request(["CAFÉ"], Disposition.CREATE), NOW));
    });
    expect(again).toBe(Code.EXISTS);
  });

  it("tell Straße and STRASSE apart, as NTFS does", async () => {
    const names = await inVolume((sql) => {
      open(sql, request(["Straße"], Disposition.CREATE), NOW);
      open(sql, request(["STRASSE"], Disposition.CREATE), NOW);
      return readDir(sql, ROOT).map((e) => e.name);
    });
    expect(names).toHaveLength(2);
  });
});

describe("lookup", () => {
  it("resolves a path, listing the folders on it", async () => {
    const result = await inVolume((sql) => {
      const a = open(sql, request(["a"], Disposition.CREATE, Want.FOLDER), NOW).entry;
      const b = open(sql, request(["a", "b"], Disposition.CREATE, Want.FOLDER), NOW).entry;
      const c = open(sql, request(["a", "b", "c.txt"], Disposition.CREATE), NOW).entry;
      return { a, b, c, found: lookup(sql, ["A", "B", "C.TXT"]) };
    });
    expect(result.found).toEqual({ entry: result.c, folders: [ROOT, result.a.id, result.b.id] });
  });

  it("resolves the root", async () => {
    const result = await inVolume((sql) => lookup(sql, []));
    expect(result.entry).toMatchObject({ id: ROOT, parent: 0, name: "", kind: Kind.FOLDER });
  });

  it.each([
    { name: "a missing last name", path: ["a", "nope"], code: Code.NOT_FOUND },
    { name: "a missing folder", path: ["nope", "x"], code: Code.PATH_NOT_FOUND },
    { name: "a file as a folder", path: ["a", "f", "x"], code: Code.PATH_NOT_FOUND },
    { name: "an invalid name", path: ["a", "f?"], code: Code.INVALID_NAME },
    {
      name: "a path that's too long",
      path: Array.from({ length: 129 }, () => "a".repeat(MAX_NAME_LENGTH)),
      code: Code.INVALID_NAME,
    },
  ])("refuses $name", async ({ path, code }) => {
    const result = await inVolume((sql) => {
      open(sql, request(["a"], Disposition.CREATE, Want.FOLDER), NOW);
      open(sql, request(["a", "f"], Disposition.CREATE, Want.FILE), NOW);
      return codeOf(() => lookup(sql, path));
    });
    expect(result).toBe(code);
  });
});

describe("readDir", () => {
  it("lists a folder ordered by name key", async () => {
    const names = await inVolume((sql) => {
      for (const name of ["b", "A", "c", "B2"]) {
        open(sql, request([name], Disposition.CREATE), NOW);
      }
      return readDir(sql, ROOT).map((e) => e.name);
    });
    expect(names).toEqual(["A", "b", "B2", "c"]);
  });

  it("lists only the folder's own entries", async () => {
    const names = await inVolume((sql) => {
      const d = open(sql, request(["d"], Disposition.CREATE, Want.FOLDER), NOW).entry;
      open(sql, request(["d", "inner"], Disposition.CREATE), NOW);
      open(sql, request(["outer"], Disposition.CREATE), NOW);
      return readDir(sql, d.id).map((e) => e.name);
    });
    expect(names).toEqual(["inner"]);
  });

  it.each([
    { name: "a file", code: Code.NOT_A_FOLDER },
    { name: "a missing ID", code: Code.NOT_FOUND },
  ])("refuses $name", async ({ code }) => {
    const result = await inVolume((sql) => {
      const f = open(sql, request(["f"], Disposition.CREATE), NOW).entry;
      return codeOf(() => readDir(sql, code === Code.NOT_FOUND ? 999 : f.id));
    });
    expect(result).toBe(code);
  });
});

describe("setInfo", () => {
  it("stores given times exactly, and stamps the change time", async () => {
    // Beyond 2^53, so a number would lose the low digits.
    const created = 1_234_567_890_123_456_789n;
    const written = 1_234_567_890_987_654_321n;
    const result = await inVolume((sql) => {
      const f = open(sql, request(["f"], Disposition.CREATE), NOW).entry;
      return {
        f,
        set: setInfo(sql, { id: f.id, createdNs: created, writtenNs: written }, LATER),
        changes: changes(sql),
      };
    });
    expect(result.set).toMatchObject({
      attributes: result.f.attributes,
      createdNs: created,
      writtenNs: written,
      changedNs: LATER,
    });
    expect(result.changes.at(-1)).toEqual({
      ino: result.f.id,
      parent: ROOT,
      kind: ChangeKind.INFO,
      at: LATER.toString(),
    });
  });

  it("stores a given change time", async () => {
    const set = await inVolume((sql) => {
      const f = open(sql, request(["f"], Disposition.CREATE), NOW).entry;
      return setInfo(sql, { id: f.id, changedNs: 5n }, LATER);
    });
    expect(set).toMatchObject({ createdNs: NOW, writtenNs: NOW, changedNs: 5n });
  });

  it("replaces the attributes, keeping only those a client can set", async () => {
    const set = await inVolume((sql) => {
      const f = open(sql, request(["f"], Disposition.CREATE), NOW).entry;
      return setInfo(sql, { id: f.id, attributes: 0x10 | 0x1 }, LATER);
    });
    expect(set.attributes).toBe(0x1);
  });

  it("changes the root", async () => {
    const set = await inVolume((sql) => setInfo(sql, { id: ROOT, attributes: 0x2 }, LATER));
    expect(set).toMatchObject({ id: ROOT, attributes: 0x2, changedNs: LATER });
  });

  it("refuses a missing ID", async () => {
    expect(await inVolume((sql) => codeOf(() => setInfo(sql, { id: 999 }, NOW)))).toBe(
      Code.NOT_FOUND,
    );
  });
});

describe("Open of a read-only file", () => {
  const READONLY = 0x1;

  it.each([
    { name: "reading", disposition: Disposition.OPEN, access: READ, posix: false, code: "none" },
    { name: "deleting", disposition: Disposition.OPEN, access: DELETE, posix: false, code: "none" },
    { name: "no access", disposition: Disposition.OPEN_IF, access: 0, posix: false, code: "none" },
    { name: "writing", disposition: Disposition.OPEN, access: WRITE, posix: false, code: Code.ACCESS_DENIED },
    { name: "writing, if it exists", disposition: Disposition.OPEN_IF, access: READ | WRITE, posix: false, code: Code.ACCESS_DENIED },
    { name: "overwriting", disposition: Disposition.OVERWRITE, access: 0, posix: false, code: Code.ACCESS_DENIED },
    { name: "overwriting, if it exists", disposition: Disposition.OVERWRITE_IF, access: 0, posix: false, code: Code.ACCESS_DENIED },
    { name: "superseding", disposition: Disposition.SUPERSEDE, access: 0, posix: false, code: Code.ACCESS_DENIED },
    { name: "writing from Linux", disposition: Disposition.OPEN, access: WRITE, posix: true, code: "none" },
  ])("allows $name: $code", async ({ disposition, access, posix, code }) => {
    const result = await inVolume((sql) => {
      const f = open(sql, request(["f"], Disposition.CREATE, Want.FILE, READONLY), NOW).entry;
      const seq = changes(sql).length;
      const outcome = codeOf(() =>
        open(sql, { ...request(["f"], disposition), access, share: ALL, posix }, LATER),
      );
      return {
        outcome,
        before: f,
        after: entryById(sql, f.id),
        changes: changes(sql).length - seq,
        handles: sql.exec("SELECT 1 FROM handles").toArray().length,
      };
    });
    expect(result.outcome).toBe(code);
    if (code !== "none") {
      // A refused overwrite leaves the file, its attributes and its Handles as they were.
      expect(result).toMatchObject({ after: result.before, changes: 0, handles: 0 });
    }
  });

  it("creates a read-only file opened for write", async () => {
    const result = await inVolume((sql) =>
      open(sql, { ...request(["f"], Disposition.CREATE, Want.FILE, READONLY), access: WRITE, share: ALL }, NOW),
    );
    expect(result).toMatchObject({ created: true, entry: { attributes: READONLY | ARCHIVE } });
    expect(result.handle).toBeGreaterThan(0);
  });

  it("opens a read-only folder for write, since NTFS ignores the attribute on folders", async () => {
    const result = await inVolume((sql) => {
      open(sql, request(["d"], Disposition.CREATE, Want.FOLDER, READONLY), NOW);
      return codeOf(() =>
        open(sql, { ...request(["d"], Disposition.OPEN, Want.FOLDER), access: WRITE, share: ALL }, NOW),
      );
    });
    expect(result).toBe("none");
  });
});
