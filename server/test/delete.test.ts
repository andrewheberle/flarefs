import { env } from "cloudflare:workers";
import { runInDurableObject } from "cloudflare:test";
import { describe, expect, it } from "vitest";
import { ChangeKind, Code, Disposition, Want } from "../src/gen/flarefs/v1/flarefs_pb";
import { requireHandle } from "../src/volume/handles";
import { Refusal } from "../src/volume/refusal";
import { closeSession } from "../src/volume/sessions";
import { ALL, DELETE, READ, WRITE } from "../src/volume/share";
import {
  ROOT,
  entryById,
  lookup,
  open,
  posixRename,
  readDir,
  release,
  rename,
  setDelete,
  setInfo,
  unlink,
  type Entry,
  type OpenResult,
} from "../src/volume/volume";

const NOW = 1_800_000_000_000_000_000n;
const LATER = NOW + 1_000n;

function inVolume<T>(fn: (sql: SqlStorage) => T): Promise<T> {
  const stub = env.VOLUMES.get(env.VOLUMES.newUniqueId());
  return runInDurableObject(stub, (_, state) => fn(state.storage.sql));
}

/** Runs `fn`, returning the code it's refused with, or "ok". */
function codeOf(fn: () => unknown): Code | "ok" {
  try {
    fn();
  } catch (err) {
    if (err instanceof Refusal) {
      return err.code;
    }
    throw err;
  }
  return "ok";
}

interface Opener {
  readonly session?: string;
  readonly access?: number;
  readonly share?: number;
  readonly want?: Want;
  readonly posix?: boolean;
}

/** Opens `path`, creating it if need be: by default for delete, sharing everything, from Session "a". */
function openAt(sql: SqlStorage, path: string[], o: Opener = {}): OpenResult {
  return open(
    sql,
    {
      session: o.session ?? "a",
      path,
      disposition: Disposition.OPEN_IF,
      want: o.want ?? Want.UNSPECIFIED,
      attributes: 0,
      access: o.access ?? DELETE,
      share: o.share ?? ALL,
      posix: o.posix ?? false,
    },
    NOW,
  );
}

function folderAt(sql: SqlStorage, path: string[]): Entry {
  return openAt(sql, path, { want: Want.FOLDER, access: 0 }).entry;
}

function exists(sql: SqlStorage, id: number): boolean {
  return codeOf(() => entryById(sql, id)) === "ok";
}

function changeKinds(sql: SqlStorage, since: number): { ino: number; parent: number | null; kind: number }[] {
  return sql
    .exec<{ ino: number; parent: number | null; kind: number }>(
      "SELECT ino, parent, kind FROM changes WHERE seq > ? ORDER BY seq",
      since,
    )
    .toArray();
}

function lastSeq(sql: SqlStorage): number {
  return sql.exec<{ seq: number | null }>("SELECT max(seq) AS seq FROM changes").one().seq ?? 0;
}

/** FILE_ATTRIBUTE_READONLY. */
const READONLY = 0x1;

/** Office's open of a document for editing: read and write, denying write and delete. */
const EDIT = { access: READ | WRITE, share: READ };

/**
 * Handles that deny delete without writing, so that only their Share mode can
 * refuse a delete or a replace, and not the one-writer rule (ADR 0043). The
 * folder's asks for delete access, as the client registers no other kind on a
 * folder it has cached (ADR 0006).
 */
const DENYING_DELETE = [
  { name: "a file", isFolder: false, want: Want.FILE, held: { access: READ, share: READ | WRITE } },
  { name: "an empty folder", isFolder: true, want: Want.FOLDER, held: { access: DELETE, share: READ | WRITE } },
];

describe("SetDelete", () => {
  it("marks a file Delete pending, refusing new opens in every Session", async () => {
    const result = await inVolume((sql) => {
      const f = openAt(sql, ["f"]);
      const marked = setDelete(sql, { session: "a", id: f.entry.id, handle: f.handle, deletePending: true }, LATER);
      return {
        marked,
        looked: lookup(sql, ["f"]).entry,
        listed: readDir(sql, ROOT).map((e) => e.name),
        other: codeOf(() => openAt(sql, ["f"], { session: "b", access: READ | WRITE })),
        same: codeOf(() => openAt(sql, ["f"], { access: READ | WRITE })),
        create: codeOf(() =>
          open(sql, { session: "b", path: ["F"], disposition: Disposition.CREATE, want: Want.FILE, attributes: 0, access: 0, share: ALL, posix: false }, LATER),
        ),
      };
    });
    expect(result.marked.deletePending).toBe(true);
    expect(result.looked.deletePending).toBe(true);
    expect(result.listed).toEqual(["f"]);
    expect(result).toMatchObject({
      other: Code.DELETE_PENDING,
      same: Code.DELETE_PENDING,
      create: Code.DELETE_PENDING,
    });
  });

  it("removes the file when its last Handle in any Session is released", async () => {
    const result = await inVolume((sql) => {
      const a = openAt(sql, ["f"]);
      // Reading: an open for writing would refuse the mark (ADR 0043).
      const b = openAt(sql, ["f"], { session: "b", access: READ, share: READ | DELETE });
      setDelete(sql, { session: "a", id: a.entry.id, handle: a.handle, deletePending: true }, NOW);
      const seq = lastSeq(sql);
      release(sql, "a", a.handle, LATER);
      const afterA = exists(sql, a.entry.id);
      release(sql, "b", b.handle, LATER);
      return {
        afterA,
        afterB: exists(sql, a.entry.id),
        names: readDir(sql, ROOT).length,
        changes: changeKinds(sql, seq),
        id: a.entry.id,
      };
    });
    expect(result).toMatchObject({ afterA: true, afterB: false, names: 0 });
    expect(result.changes).toEqual([{ ino: result.id, parent: ROOT, kind: ChangeKind.UNLINKED }]);
  });

  it("removes the file when the last Session holding it ends", async () => {
    const result = await inVolume((sql) => {
      const a = openAt(sql, ["f"]);
      setDelete(sql, { session: "a", id: a.entry.id, handle: a.handle, deletePending: true }, NOW);
      closeSession(sql, "a", LATER);
      return exists(sql, a.entry.id);
    });
    expect(result).toBe(false);
  });

  it("makes the file openable again when unmarked", async () => {
    const result = await inVolume((sql) => {
      const a = openAt(sql, ["f"]);
      setDelete(sql, { session: "a", id: a.entry.id, handle: a.handle, deletePending: true }, NOW);
      const unmarked = setDelete(sql, { session: "a", id: a.entry.id, handle: a.handle, deletePending: false }, NOW);
      const reopened = codeOf(() => openAt(sql, ["f"], { session: "b", access: READ }));
      release(sql, "a", a.handle, LATER);
      return { unmarked, reopened, kept: exists(sql, a.entry.id) };
    });
    expect(result).toMatchObject({ unmarked: { deletePending: false }, reopened: "ok", kept: true });
  });

  it("marks an empty folder, which then takes no entries, and goes with its last Handle", async () => {
    const result = await inVolume((sql) => {
      const d = openAt(sql, ["d"], { want: Want.FOLDER });
      setDelete(sql, { session: "a", id: d.entry.id, handle: d.handle, deletePending: true }, NOW);
      const inside = codeOf(() => openAt(sql, ["d", "x"], { session: "b" }));
      const g = openAt(sql, ["g"]);
      const movedIn = codeOf(() =>
        rename(sql, { session: "a", id: g.entry.id, handle: g.handle, to: ["d", "g"], replace: false }, NOW),
      );
      release(sql, "a", d.handle, LATER);
      return { inside, movedIn, kept: exists(sql, d.entry.id) };
    });
    expect(result).toEqual({ inside: Code.DELETE_PENDING, movedIn: Code.DELETE_PENDING, kept: false });
  });

  it.each([
    { name: "a folder with entries", code: Code.NOT_EMPTY },
    { name: "the root", code: Code.INVALID_ARGUMENT },
    { name: "a Handle without delete access", code: Code.ACCESS_DENIED },
    { name: "another Session's Handle", code: Code.NO_HANDLE },
  ])("refuses $name", async ({ name, code }) => {
    const result = await inVolume((sql) => {
      const target = (() => {
        switch (name) {
          case "a folder with entries": {
            const d = openAt(sql, ["d"], { want: Want.FOLDER });
            openAt(sql, ["d", "x"], { access: 0 });
            return { session: "a", id: d.entry.id, handle: d.handle };
          }
          case "the root": {
            const r = openAt(sql, [], { want: Want.FOLDER });
            return { session: "a", id: ROOT, handle: r.handle };
          }
          case "a Handle without delete access": {
            const f = openAt(sql, ["f"], { access: WRITE });
            return { session: "a", id: f.entry.id, handle: f.handle };
          }
          default: {
            const f = openAt(sql, ["f"]);
            return { session: "b", id: f.entry.id, handle: f.handle };
          }
        }
      })();
      return codeOf(() => setDelete(sql, { ...target, deletePending: true }, NOW));
    });
    expect(result).toBe(code);
  });
});

describe("read-only entries", () => {
  it.each([
    { name: "file", want: Want.FILE },
    { name: "folder", want: Want.FOLDER },
  ])("can't be marked Delete pending: a $name", async ({ want }) => {
    const result = await inVolume((sql) => {
      const e = openAt(sql, ["e"], { want });
      setInfo(sql, { id: e.entry.id, attributes: READONLY }, NOW);
      return {
        code: codeOf(() => setDelete(sql, { session: "a", id: e.entry.id, handle: e.handle, deletePending: true }, NOW)),
        entry: entryById(sql, e.entry.id),
      };
    });
    expect(result.code).toBe(Code.CANNOT_DELETE);
    expect(result.entry.deletePending).toBe(false);
  });

  it("can be unmarked, if made read-only once marked", async () => {
    const result = await inVolume((sql) => {
      const f = openAt(sql, ["f"]);
      setDelete(sql, { session: "a", id: f.entry.id, handle: f.handle, deletePending: true }, NOW);
      setInfo(sql, { id: f.entry.id, attributes: READONLY }, NOW);
      return setDelete(sql, { session: "a", id: f.entry.id, handle: f.handle, deletePending: false }, NOW);
    });
    expect(result.deletePending).toBe(false);
  });

  it("can't be replaced by a classic rename, but can be renamed", async () => {
    const result = await inVolume((sql) => {
      const f = openAt(sql, ["f"]);
      const g = openAt(sql, ["g"]);
      setInfo(sql, { id: g.entry.id, attributes: READONLY }, NOW);
      return {
        replace: codeOf(() => rename(sql, { session: "a", id: f.entry.id, handle: f.handle, to: ["g"], replace: true }, NOW)),
        renamed: rename(sql, { session: "a", id: g.entry.id, handle: g.handle, to: ["h"], replace: false }, NOW).moved,
      };
    });
    expect(result.replace).toBe(Code.ACCESS_DENIED);
    expect(result.renamed).toMatchObject({ name: "h", attributes: READONLY });
  });

  it("can be removed by a POSIX delete, as Linux allows", async () => {
    const result = await inVolume((sql) => {
      const f = openAt(sql, ["f"], { access: 0 }).entry;
      setInfo(sql, { id: f.id, attributes: READONLY }, NOW);
      return codeOf(() => {
        unlink(sql, { session: "a", folder: ROOT, name: "f", isFolder: false }, NOW);
      });
    });
    expect(result).toBe("ok");
  });
});

describe("classic Rename", () => {
  it("moves a file, which keeps its ID, and records it", async () => {
    const result = await inVolume((sql) => {
      const d = folderAt(sql, ["d"]);
      const f = openAt(sql, ["f.txt"]);
      const seq = lastSeq(sql);
      const { moved } = rename(sql, { session: "a", id: f.entry.id, handle: f.handle, to: ["D", "g.txt"], replace: false }, LATER);
      return {
        d,
        f: f.entry,
        moved,
        found: lookup(sql, ["d", "g.txt"]).entry.id,
        root: readDir(sql, ROOT).map((e) => e.name),
        folder: entryById(sql, d.id),
        changes: changeKinds(sql, seq),
      };
    });
    expect(result.moved).toMatchObject({ id: result.f.id, parent: result.d.id, name: "g.txt", changedNs: LATER });
    expect(result.found).toBe(result.f.id);
    expect(result.root).toEqual(["d"]);
    expect(result.folder).toMatchObject({ writtenNs: LATER, changedNs: LATER });
    expect(result.changes).toEqual([
      { ino: result.f.id, parent: ROOT, kind: ChangeKind.RENAMED_FROM },
      { ino: result.f.id, parent: result.d.id, kind: ChangeKind.RENAMED_TO },
    ]);
  });

  it("changes only the case of a name", async () => {
    const result = await inVolume((sql) => {
      const f = openAt(sql, ["report.txt"]);
      return { f: f.entry, moved: rename(sql, { session: "a", id: f.entry.id, handle: f.handle, to: ["REPORT.TXT"], replace: false }, NOW).moved };
    });
    expect(result.moved).toMatchObject({ id: result.f.id, name: "REPORT.TXT" });
  });

  it("replaces a file only when asked", async () => {
    const result = await inVolume((sql) => {
      const f = openAt(sql, ["f"]);
      const g = openAt(sql, ["g"], { access: 0 }).entry;
      const without = codeOf(() => rename(sql, { session: "a", id: f.entry.id, handle: f.handle, to: ["g"], replace: false }, NOW));
      const { moved, replaced } = rename(sql, { session: "a", id: f.entry.id, handle: f.handle, to: ["g"], replace: true }, NOW);
      return { without, moved, replaced, f: f.entry, g, replacedKept: exists(sql, g.id), names: readDir(sql, ROOT).map((e) => e.name) };
    });
    expect(result.without).toBe(Code.EXISTS);
    expect(result.moved).toMatchObject({ id: result.f.id, name: "g" });
    expect(result.replaced).toBe(result.g.id);
    expect(result.replacedKept).toBe(false);
    expect(result.names).toEqual(["g"]);
  });

  it("won't replace a file another Session has open, but will one its own Session has", async () => {
    const result = await inVolume((sql) => {
      const f = openAt(sql, ["f"]);
      const g = openAt(sql, ["g"], { session: "b", access: READ, share: READ | WRITE });
      const refused = codeOf(() => rename(sql, { session: "a", id: f.entry.id, handle: f.handle, to: ["g"], replace: true }, NOW));
      const h = openAt(sql, ["h"], { access: READ, share: READ | WRITE });
      rename(sql, { session: "a", id: f.entry.id, handle: f.handle, to: ["h"], replace: true }, NOW);
      // The replaced file stays, by its ID, while a's Handle on it is open.
      const kept = exists(sql, h.entry.id);
      release(sql, "a", h.handle, LATER);
      return { refused, g: g.entry.id, kept, gone: !exists(sql, h.entry.id) };
    });
    expect(result).toMatchObject({ refused: Code.ACCESS_DENIED, kept: true, gone: true });
  });

  it.each([
    { name: "a file onto a folder", from: ["f"], to: ["d"] },
    { name: "a folder onto a file", from: ["e"], to: ["f2"] },
    { name: "a folder onto a folder", from: ["e"], to: ["d"] },
  ])("never replaces with or onto a folder: $name", async ({ from, to }) => {
    const result = await inVolume((sql) => {
      folderAt(sql, ["d"]);
      openAt(sql, ["e"], { want: Want.FOLDER, access: 0 });
      openAt(sql, ["f2"], { access: 0 });
      const source = from[0] === "e" ? openAt(sql, ["e"], { want: Want.FOLDER }) : openAt(sql, ["f"]);
      return codeOf(() => rename(sql, { session: "a", id: source.entry.id, handle: source.handle, to, replace: true }, NOW));
    });
    expect(result).toBe(Code.ACCESS_DENIED);
  });

  it.each([
    { name: "a child of itself", to: ["d", "x"] },
    { name: "a grandchild of itself", to: ["d", "e", "x"] },
  ])("won't move a folder to $name", async ({ to }) => {
    const result = await inVolume((sql) => {
      const d = openAt(sql, ["d"], { want: Want.FOLDER });
      folderAt(sql, ["d", "e"]);
      return codeOf(() => rename(sql, { session: "a", id: d.entry.id, handle: d.handle, to, replace: false }, NOW));
    });
    expect(result).toBe(Code.INVALID_ARGUMENT);
  });

  it("won't move a folder with something deep inside it open in another Session", async () => {
    const result = await inVolume((sql) => {
      const d = openAt(sql, ["d"], { want: Want.FOLDER });
      folderAt(sql, ["d", "e"]);
      folderAt(sql, ["d", "e", "f"]);
      const doc = openAt(sql, ["d", "e", "f", "doc.docx"], { session: "b", ...EDIT });
      const refused = codeOf(() => rename(sql, { session: "a", id: d.entry.id, handle: d.handle, to: ["d2"], replace: false }, NOW));
      release(sql, "b", doc.handle, NOW);
      const after = codeOf(() => rename(sql, { session: "a", id: d.entry.id, handle: d.handle, to: ["d2"], replace: false }, NOW));
      return { refused, after };
    });
    expect(result).toEqual({ refused: Code.ACCESS_DENIED, after: "ok" });
  });

  it("moves a folder with something inside it open in its own Session", async () => {
    const result = await inVolume((sql) => {
      const d = openAt(sql, ["d"], { want: Want.FOLDER });
      openAt(sql, ["d", "doc.docx"], EDIT);
      return codeOf(() => rename(sql, { session: "a", id: d.entry.id, handle: d.handle, to: ["d2"], replace: false }, NOW));
    });
    expect(result).toBe("ok");
  });

  it.each([
    { name: "the root", code: Code.INVALID_ARGUMENT },
    { name: "onto the root", code: Code.INVALID_ARGUMENT },
    { name: "into a missing folder", code: Code.PATH_NOT_FOUND },
    { name: "onto a Delete pending file", code: Code.DELETE_PENDING },
    { name: "through a Handle without delete", code: Code.ACCESS_DENIED },
    { name: "through another Session's Handle", code: Code.NO_HANDLE },
    { name: "to an invalid name", code: Code.INVALID_NAME },
  ])("refuses $name", async ({ name, code }) => {
    const result = await inVolume((sql) => {
      const f = openAt(sql, ["f"]);
      const base = { session: "a", id: f.entry.id, handle: f.handle, to: ["g"], replace: true };
      switch (name) {
        case "the root": {
          const r = openAt(sql, [], { want: Want.FOLDER });
          return codeOf(() => rename(sql, { ...base, id: ROOT, handle: r.handle }, NOW));
        }
        case "onto the root":
          return codeOf(() => rename(sql, { ...base, to: [] }, NOW));
        case "into a missing folder":
          return codeOf(() => rename(sql, { ...base, to: ["nope", "g"] }, NOW));
        case "onto a Delete pending file": {
          const g = openAt(sql, ["g"]);
          setDelete(sql, { session: "a", id: g.entry.id, handle: g.handle, deletePending: true }, NOW);
          return codeOf(() => rename(sql, base, NOW));
        }
        case "through a Handle without delete": {
          const w = openAt(sql, ["f"], { access: WRITE });
          return codeOf(() => rename(sql, { ...base, handle: w.handle }, NOW));
        }
        case "through another Session's Handle":
          return codeOf(() => rename(sql, { ...base, session: "b" }, NOW));
        default:
          return codeOf(() => rename(sql, { ...base, to: ["a?b"] }, NOW));
      }
    });
    expect(result).toBe(code);
  });
});

describe("POSIX Unlink", () => {
  it("removes a name at once", async () => {
    const result = await inVolume((sql) => {
      const f = openAt(sql, ["f"], { access: 0 }).entry;
      const removed = unlink(sql, { session: "a", folder: ROOT, name: "F", isFolder: false }, NOW);
      return { right: removed === f.id, gone: !exists(sql, f.id), names: readDir(sql, ROOT).length };
    });
    expect(result).toEqual({ right: true, gone: true, names: 0 });
  });

  it("keeps a file reachable through an open Handle, and removes it with the last one", async () => {
    const result = await inVolume((sql) => {
      const b = openAt(sql, ["f"], { session: "b", access: READ | WRITE, posix: true });
      // A program deleting a file it has open, as Linux allows; another
      // Session's delete is refused while it's open for writing (ADR 0043).
      unlink(sql, { session: "b", folder: ROOT, name: "f", isFolder: false }, NOW);
      const lookedUp = codeOf(() => lookup(sql, ["f"]));
      const kept = entryById(sql, b.entry.id);
      const usable = codeOf(() => { requireHandle(sql, { session: "b", handle: b.handle, ino: b.entry.id, access: WRITE }); });
      // The name is free for a new file at once.
      const recreated = openAt(sql, ["f"], { access: 0 }).entry.id;
      release(sql, "b", b.handle, LATER);
      return { lookedUp, kept, usable, recreated, id: b.entry.id, gone: !exists(sql, b.entry.id) };
    });
    expect(result).toMatchObject({ lookedUp: Code.NOT_FOUND, usable: "ok", gone: true });
    expect(result.kept).toMatchObject({ id: result.id, parent: 0, name: "" });
    expect(result.recreated).not.toBe(result.id);
  });

  it("is refused while another Session's Handle denies delete", async () => {
    const result = await inVolume((sql) => {
      openAt(sql, ["doc.docx"], { session: "b", ...EDIT });
      return {
        refused: codeOf(() => { unlink(sql, { session: "a", folder: ROOT, name: "doc.docx", isFolder: false }, NOW); }),
        names: readDir(sql, ROOT).length,
      };
    });
    expect(result).toEqual({ refused: Code.SHARING_VIOLATION, names: 1 });
  });

  it.each(DENYING_DELETE)("is refused while another Session's Handle on $name denies delete without writing", async ({ isFolder, want, held }) => {
    const result = await inVolume((sql) => {
      const { id } = openAt(sql, ["x"], { session: "b", want, ...held }).entry;
      const refused = codeOf(() => { unlink(sql, { session: "a", folder: ROOT, name: "x", isFolder }, NOW); });
      return { refused, kept: lookup(sql, ["x"]).entry.id === id };
    });
    expect(result).toEqual({ refused: Code.SHARING_VIOLATION, kept: true });
  });

  it.each([
    { name: "a folder with entries", path: "d", isFolder: true, code: Code.NOT_EMPTY },
    { name: "a file as a folder", path: "f", isFolder: true, code: Code.NOT_A_FOLDER },
    { name: "a folder as a file", path: "e", isFolder: false, code: Code.IS_A_FOLDER },
    { name: "a missing name", path: "nope", isFolder: false, code: Code.NOT_FOUND },
    { name: "an empty folder", path: "e", isFolder: true, code: "ok" },
  ])("handles $name", async ({ path, isFolder, code }) => {
    const result = await inVolume((sql) => {
      folderAt(sql, ["d"]);
      openAt(sql, ["d", "x"], { access: 0 });
      folderAt(sql, ["e"]);
      openAt(sql, ["f"], { access: 0 });
      return codeOf(() => { unlink(sql, { session: "a", folder: ROOT, name: path, isFolder }, NOW); });
    });
    expect(result).toBe(code);
  });
});

describe("POSIX Rename", () => {
  it("replaces a file, which stays while a Handle on it is open", async () => {
    const result = await inVolume((sql) => {
      const f = openAt(sql, ["f"], { access: 0 }).entry;
      const g = openAt(sql, ["g"], { session: "b", access: READ | WRITE, posix: true });
      // By the Session writing it, as another's is refused (ADR 0043).
      const { moved, replaced } = posixRename(sql, { session: "b", folder: ROOT, name: "f", toFolder: ROOT, toName: "g" }, NOW);
      const kept = exists(sql, g.entry.id);
      release(sql, "b", g.handle, NOW);
      return { f, moved, right: replaced === g.entry.id, kept, gone: !exists(sql, g.entry.id) };
    });
    expect(result.moved).toMatchObject({ id: result.f.id, name: "g" });
    expect(result).toMatchObject({ right: true, kept: true, gone: true });
  });

  it.each([
    { name: "a new name", toName: "g" },
    { name: "its own name in another case", toName: "F" },
  ])("replaces nothing when it moves to $name", async ({ toName }) => {
    const replaced = await inVolume((sql) => {
      openAt(sql, ["f"], { access: 0 });
      return posixRename(sql, { session: "a", folder: ROOT, name: "f", toFolder: ROOT, toName }, NOW).replaced;
    });
    expect(replaced).toBeNull();
  });

  it.each([
    { name: "the source", open: "f" },
    { name: "the target", open: "g" },
  ])("is refused while another Session's Handle on $name denies delete", async ({ open: which }) => {
    const result = await inVolume((sql) => {
      openAt(sql, ["f"], { access: 0 });
      openAt(sql, ["g"], { access: 0 });
      openAt(sql, [which], { session: "b", ...EDIT });
      return codeOf(() => posixRename(sql, { session: "a", folder: ROOT, name: "f", toFolder: ROOT, toName: "g" }, NOW));
    });
    expect(result).toBe(Code.SHARING_VIOLATION);
  });

  it.each(DENYING_DELETE)("is refused while another Session's Handle on $name it would replace denies delete without writing", async ({ want, held }) => {
    const result = await inVolume((sql) => {
      const source = openAt(sql, ["x"], { want, access: 0 }).entry.id;
      const target = openAt(sql, ["y"], { session: "b", want, ...held }).entry.id;
      const refused = codeOf(() => posixRename(sql, { session: "a", folder: ROOT, name: "x", toFolder: ROOT, toName: "y" }, NOW));
      return {
        refused,
        sourceKept: lookup(sql, ["x"]).entry.id === source,
        targetKept: lookup(sql, ["y"]).entry.id === target,
      };
    });
    expect(result).toEqual({ refused: Code.SHARING_VIOLATION, sourceKept: true, targetKept: true });
  });

  it("moves a folder with a document open inside it", async () => {
    const result = await inVolume((sql) => {
      const d = folderAt(sql, ["d"]);
      openAt(sql, ["d", "doc.docx"], { session: "b", ...EDIT });
      return { d, moved: posixRename(sql, { session: "a", folder: ROOT, name: "d", toFolder: ROOT, toName: "d2" }, NOW).moved };
    });
    expect(result.moved).toMatchObject({ id: result.d.id, name: "d2" });
  });

  it.each([
    { name: "a folder onto an empty folder", from: "d", to: "e", code: "ok" },
    { name: "a folder onto a folder with entries", from: "e", to: "d", code: Code.NOT_EMPTY },
    { name: "a folder onto a file", from: "e", to: "f", code: Code.NOT_A_FOLDER },
    { name: "a file onto a folder", from: "f", to: "e", code: Code.IS_A_FOLDER },
    { name: "a folder into itself", from: "d", to: "d/x", code: Code.INVALID_ARGUMENT },
    { name: "a missing name", from: "nope", to: "x", code: Code.NOT_FOUND },
  ])("handles $name", async ({ from, to, code }) => {
    const result = await inVolume((sql) => {
      const d = folderAt(sql, ["d"]);
      openAt(sql, ["d", "x"], { access: 0 });
      folderAt(sql, ["e"]);
      openAt(sql, ["f"], { access: 0 });
      const [toFolder, toName] = to.includes("/") ? [d.id, "y"] : [ROOT, to];
      return codeOf(() => posixRename(sql, { session: "a", folder: ROOT, name: from, toFolder, toName }, NOW));
    });
    expect(result).toBe(code);
  });
});
