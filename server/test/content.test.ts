import { env } from "cloudflare:workers";
import { runInDurableObject } from "cloudflare:test";
import { describe, expect, it, vi } from "vitest";
import { ChangeKind, Code, Disposition, Want, type Reply } from "../src/gen/flarefs/v1/flarefs_pb";
import { ChunkState, MAX_CHUNK_LENGTH, markLost, recordChunk } from "../src/volume/chunks";
import { MAX_EXTENTS, awaitedChunks, getExtents, missingChunks, restore, type CommitRequest } from "../src/volume/content";
import { MAX_PAGE_EXTENTS, MIN_PAGE_EXTENTS, type Extent } from "../src/volume/extents";
import { Refusal } from "../src/volume/refusal";
import { ALL, DELETE, READ, WRITE } from "../src/volume/share";
import { MAX_LOST_PUSHED } from "../src/volume/sweep";
import {
  open,
  posixRename,
  release,
  rename,
  setDelete,
  setInfo,
  unlink,
  type Entry,
} from "../src/volume/volume";
import { connect, hello, type TestClient } from "./client";
import { commit } from "./referencing";

const NOW = 1_800_000_000_000_000_000n;
const LATER = NOW + 1_000n;
const ARCHIVE = 0x20;
const READONLY = 0x1;
const HIDDEN = 0x2;
const TEMPORARY = 0x100;
const NOT_INDEXED = 0x2000;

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

function toHex(bytes: Uint8Array): string {
  return Array.from(bytes, (b) => b.toString(16).padStart(2, "0")).join("");
}

/** A made-up SHA-256, different for each `n` and `salt`. */
function hashOf(n: number, salt = 0): Uint8Array {
  const hash = new Uint8Array(32);
  const view = new DataView(hash.buffer);
  view.setUint32(0, n);
  view.setUint32(4, salt);
  return hash;
}

/**
 * `count` extents of distinct chunks, which the Volume has unless `recorded`
 * is false, in the {@link ChunkState} `state`.
 */
function chunks(
  sql: SqlStorage,
  count: number,
  {
    length = 1000,
    salt = 0,
    recorded = true,
    state = ChunkState.LIVE,
  }: { length?: number; salt?: number; recorded?: boolean; state?: ChunkState } = {},
): Extent[] {
  const extents: Extent[] = [];
  for (let n = 0; n < count; n++) {
    const sha256 = hashOf(n, salt);
    if (recorded) {
      recordChunk(sql, toHex(sha256), length, NOW, true);
      sql.exec("UPDATE chunks SET state = ? WHERE hash = ?", state, sha256.slice().buffer);
    }
    extents.push({ sha256, length });
  }
  return extents;
}

/** The first of `extents`, which must have one. */
function first(extents: readonly Extent[]): Extent {
  const [extent] = extents;
  if (extent === undefined) {
    throw new Error("no extents");
  }
  return extent;
}

/** An open file, as {@link writable} returns it. */
interface OpenFile {
  readonly entry: Entry;
  readonly handle: number;
}

/** Creates a file and opens it for writing in Session `session`. */
function writable(sql: SqlStorage, path: string[], session = "a"): OpenFile {
  return open(
    sql,
    { session, path, disposition: Disposition.OPEN_IF, want: Want.FILE, attributes: 0, access: READ | WRITE | DELETE, share: ALL, posix: false },
    NOW,
  );
}

function commitOf(
  file: OpenFile,
  extents: readonly Extent[],
  overrides: Partial<CommitRequest> = {},
): CommitRequest {
  return {
    session: "a",
    id: file.entry.id,
    handle: file.handle,
    baseGeneration: file.entry.generation,
    size: extents.reduce((sum, e) => sum + e.length, 0),
    extents,
    ...overrides,
  };
}

/** How many of file `ino`'s Generations have their extents stored. */
function storedCount(sql: SqlStorage, ino: number): number {
  return sql.exec<{ n: number }>("SELECT COUNT(*) AS n FROM generations WHERE ino = ?", ino).one().n;
}

/** 1 if file `ino`'s `generation` has extents stored, or 0. */
function currentStored(sql: SqlStorage, ino: number, generation: number): number {
  return sql
    .exec<{ n: number }>("SELECT COUNT(*) AS n FROM generations WHERE ino = ? AND generation = ?", ino, generation)
    .one().n;
}

/** The extents as plain values, since storage hands back new arrays. */
function plain(extents: readonly Extent[]): { hash: string; length: number }[] {
  return extents.map((e) => ({ hash: toHex(e.sha256), length: e.length }));
}

describe("commit", () => {
  it("gives the file an overwrite's attributes with the content, in one change (ADR 0010)", async () => {
    const result = await inVolume((sql) => {
      const file = writable(sql, ["a"]);
      setInfo(sql, { id: file.entry.id, attributes: READONLY | TEMPORARY }, NOW);
      const changes = (): { kind: number }[] =>
        sql.exec<{ kind: number }>("SELECT kind FROM changes WHERE ino = ? ORDER BY seq", file.entry.id).toArray();
      const before = changes().length;
      const DIRECTORY = 0x10;
      const overwritten = commit(sql, commitOf(file, chunks(sql, 1), { attributes: HIDDEN | NOT_INDEXED | DIRECTORY }), LATER);
      const added = changes().slice(before);
      const next = { ...file, entry: overwritten };
      const kept = commit(sql, commitOf(next, chunks(sql, 2)), LATER);
      const cleared = commit(sql, commitOf({ ...file, entry: kept }, [], { attributes: 0 }), LATER);
      return { overwritten, added, kept, cleared };
    });
    // Those the file had are replaced, a bit that can't be set is dropped, and ARCHIVE is always set.
    expect(result.overwritten).toMatchObject({ attributes: HIDDEN | NOT_INDEXED | ARCHIVE, size: 1000, generation: 1 });
    expect(result.added).toEqual([{ kind: ChangeKind.CONTENT }]);
    expect(result.kept.attributes).toBe(HIDDEN | NOT_INDEXED | ARCHIVE);
    expect(result.cleared).toMatchObject({ attributes: ARCHIVE, size: 0, generation: 3 });
  });

  it.each([0, 1, MIN_PAGE_EXTENTS, MIN_PAGE_EXTENTS + 1, MAX_PAGE_EXTENTS + 1])(
    "stores %i extents, and getExtents returns them",
    async (count) => {
      const result = await inVolume((sql) => {
        const file = writable(sql, ["f"]);
        const extents = chunks(sql, count);
        const entry = commit(sql, commitOf(file, extents), LATER);
        return { extents, entry, content: getExtents(sql, file.entry.id), stored: storedCount(sql, file.entry.id) };
      });
      expect(result.entry).toMatchObject({ size: count * 1000, generation: 1 });
      expect(result.content.generation).toBe(1);
      expect(result.content.size).toBe(count * 1000);
      expect(plain(result.content.extents)).toEqual(plain(result.extents));
      expect(result.stored).toBe(count === 0 ? 0 : 1);
    },
  );

  it("commits about 20,000 extents, as ADR 0009 needs", async () => {
    const result = await inVolume((sql) => {
      const file = writable(sql, ["disk.vhdx"]);
      const extents = chunks(sql, 20_000, { length: MAX_CHUNK_LENGTH });
      commit(sql, commitOf(file, extents), LATER);
      return { extents, content: getExtents(sql, file.entry.id), stored: storedCount(sql, file.entry.id) };
    });
    expect(result.content.size).toBe(20_000 * MAX_CHUNK_LENGTH);
    expect(plain(result.content.extents)).toEqual(plain(result.extents));
    expect(result.stored).toBe(1);
  });

  it("sets the size, the next Generation, the times and the archive attribute, and records the change", async () => {
    const result = await inVolume((sql) => {
      const file = writable(sql, ["f"]);
      sql.exec("UPDATE inodes SET win_attrs = 0 WHERE ino = ?", file.entry.id);
      const first = commit(sql, commitOf(file, chunks(sql, 2)), LATER);
      const second = commit(
        sql,
        commitOf(file, chunks(sql, 1, { salt: 1 }), {
          baseGeneration: 1,
          writtenNs: 5n,
          changedNs: 6n,
          createdNs: 4n,
        }),
        LATER,
      );
      const change = sql
        .exec<{ ino: number; kind: number }>("SELECT ino, kind FROM changes ORDER BY seq DESC LIMIT 1")
        .one();
      return { first, second, change, created: file.entry.createdNs, stored: storedCount(sql, file.entry.id) };
    });
    expect(result.first).toMatchObject({ size: 2000, generation: 1, writtenNs: LATER, changedNs: LATER });
    // The creation time stays unless given.
    expect(result.first.createdNs).toBe(result.created);
    expect(result.first.attributes & ARCHIVE).toBe(ARCHIVE);
    expect(result.second).toMatchObject({ size: 1000, generation: 2, writtenNs: 5n, changedNs: 6n, createdNs: 4n });
    expect(result.change).toEqual({ ino: result.second.id, kind: ChangeKind.CONTENT });
    // The first Commit's extents stay, for the file's history.
    expect(result.stored).toBe(2);
  });

  it.each([
    { name: "a stale base Generation", code: Code.STALE_GENERATION, make: (sql: SqlStorage, f: OpenFile) => commitOf(f, chunks(sql, 1), { baseGeneration: 7 }) },
    { name: "a chunk the Volume doesn't have", code: Code.MISSING_CHUNK, make: (sql: SqlStorage, f: OpenFile) => commitOf(f, chunks(sql, 1, { recorded: false })) },
    { name: "a condemned chunk", code: Code.MISSING_CHUNK, make: (sql: SqlStorage, f: OpenFile) => commitOf(f, chunks(sql, 1, { state: ChunkState.CONDEMNED })) },
    { name: "a chunk being deleted", code: Code.MISSING_CHUNK, make: (sql: SqlStorage, f: OpenFile) => commitOf(f, chunks(sql, 1, { state: ChunkState.DELETING })) },
    { name: "a chunk of the wrong length", code: Code.MISSING_CHUNK, make: (sql: SqlStorage, f: OpenFile) => commitOf(f, [{ sha256: chunks(sql, 1)[0]?.sha256 ?? new Uint8Array(), length: 999 }]) },
    { name: "a size that isn't the extents' sum", code: Code.INVALID_ARGUMENT, make: (sql: SqlStorage, f: OpenFile) => commitOf(f, chunks(sql, 2), { size: 1999 }) },
    { name: "an extent over 4 MiB", code: Code.INVALID_ARGUMENT, make: (sql: SqlStorage, f: OpenFile) => commitOf(f, chunks(sql, 1, { length: MAX_CHUNK_LENGTH + 1, recorded: false })) },
    { name: "an empty extent", code: Code.INVALID_ARGUMENT, make: (sql: SqlStorage, f: OpenFile) => commitOf(f, [{ sha256: hashOf(1), length: 0 }]) },
    { name: "a hash that isn't 32 bytes", code: Code.INVALID_ARGUMENT, make: (sql: SqlStorage, f: OpenFile) => commitOf(f, [{ sha256: new Uint8Array(31), length: 10 }]) },
    { name: "too many extents", code: Code.INVALID_ARGUMENT, make: (sql: SqlStorage, f: OpenFile) => commitOf(f, new Array<Extent>(MAX_EXTENTS + 1).fill({ sha256: hashOf(1), length: 1 })) },
    { name: "a folder", code: Code.IS_A_FOLDER, make: (sql: SqlStorage, f: OpenFile) => commitOf(f, [], { id: 1 }) },
    { name: "a missing file", code: Code.NOT_FOUND, make: (sql: SqlStorage, f: OpenFile) => commitOf(f, [], { id: 999 }) },
    { name: "another Session's Handle", code: Code.NO_HANDLE, make: (sql: SqlStorage, f: OpenFile) => commitOf(f, [], { session: "b" }) },
    {
      name: "a Handle without write access",
      code: Code.ACCESS_DENIED,
      make: (sql: SqlStorage, f: OpenFile) => {
        const reader = open(
          sql,
          { session: "a", path: ["f"], disposition: Disposition.OPEN, want: Want.FILE, attributes: 0, access: READ | DELETE, share: ALL, posix: false },
          NOW,
        );
        return commitOf(f, [], { handle: reader.handle });
      },
    },
  ])("refuses $name, changing nothing", async ({ code, make }) => {
    const result = await inVolume((sql) => {
      const file = writable(sql, ["f"]);
      commit(sql, commitOf(file, chunks(sql, 3, { salt: 9 })), NOW);
      const before = getExtents(sql, file.entry.id);
      const refused = codeOf(() => commit(sql, make(sql, { ...file, entry: { ...file.entry, generation: 1 } }), LATER));
      return { refused, before, after: getExtents(sql, file.entry.id) };
    });
    expect(result.refused).toBe(code);
    expect(result.after.generation).toBe(result.before.generation);
    expect(plain(result.after.extents)).toEqual(plain(result.before.extents));
  });

  it("says in its refusal how many chunks are missing or of the wrong length, each once, without their hashes", async () => {
    const detail = await inVolume((sql) => {
      const file = writable(sql, ["f"]);
      const missing = chunks(sql, 7, { recorded: false });
      const wrong = chunks(sql, 6, { salt: 9 }).map((e) => ({ ...e, length: e.length + 1 }));
      try {
        commit(sql, commitOf(file, [...missing, ...missing, ...wrong, ...wrong]), NOW);
      } catch (err) {
        return err instanceof Refusal ? err.message : String(err);
      }
      return "committed";
    });
    expect(detail).toBe(
      "the Volume lacks 7 of the chunks, and the length given is wrong for 6 of the chunks",
    );
  });

  it("commits to a file that's Delete pending, or has lost its name, through a Handle still held", async () => {
    const result = await inVolume((sql) => {
      const pending = writable(sql, ["pending"]);
      setDelete(sql, { session: "a", id: pending.entry.id, handle: pending.handle, deletePending: true }, NOW);
      const nameless = writable(sql, ["nameless"]);
      unlink(sql, { session: "a", folder: 1, name: "nameless", isFolder: false }, NOW);
      return [
        codeOf(() => commit(sql, commitOf(pending, chunks(sql, 1)), LATER)),
        codeOf(() => commit(sql, commitOf(nameless, chunks(sql, 1)), LATER)),
        getExtents(sql, nameless.entry.id).generation,
      ];
    });
    expect(result).toEqual(["none", "none", 1]);
  });
});

describe("commit over a base Generation", () => {
  /** Marks the chunk `extent` names lost, as a download that found its object missing would. */
  function lose(sql: SqlStorage, extent: Extent | undefined): void {
    expect(markLost(sql, toHex(extent?.sha256 ?? new Uint8Array()), LATER, LATER)).toBe(true);
  }

  it.each<{ name: string; make: (sql: SqlStorage, base: readonly Extent[]) => Extent[]; code: Code | "none" }>([
    { name: "lands with one chunk changed", make: (sql, base) => base.with(1, first(chunks(sql, 1, { salt: 1 }))), code: "none" },
    { name: "lands with chunks repeated, moved and dropped", make: (_, base) => [...base.slice(5), ...base.slice(5), ...base.slice(0, 2)], code: "none" },
    { name: "is refused for a new chunk that's missing", make: (sql, base) => base.with(1, first(chunks(sql, 1, { salt: 1, recorded: false }))), code: Code.MISSING_CHUNK },
    { name: "is refused for a new chunk that's condemned", make: (sql, base) => base.with(1, first(chunks(sql, 1, { salt: 1, state: ChunkState.CONDEMNED }))), code: Code.MISSING_CHUNK },
    { name: "is refused for a chunk of the base given another length", make: (_, base) => base.map((e, i) => (i === 1 ? { ...e, length: 999 } : e)), code: Code.MISSING_CHUNK },
    {
      name: "is refused for a chunk of the base that's lost",
      make: (sql, base) => {
        lose(sql, base[1]);
        return [...base];
      },
      code: Code.MISSING_CHUNK,
    },
    {
      name: "lands when the base's lost chunk isn't in it",
      make: (sql, base) => {
        lose(sql, base[1]);
        return base.toSpliced(1, 1);
      },
      code: "none",
    },
    {
      name: "is refused for a lost chunk of the base when more are lost than are listed",
      make: (sql, base) => {
        for (const extent of chunks(sql, MAX_LOST_PUSHED, { salt: 2 })) {
          lose(sql, extent);
        }
        lose(sql, base[1]);
        return [...base];
      },
      code: Code.MISSING_CHUNK,
    },
  ])("$name", async ({ make, code }) => {
    const result = await inVolume((sql) => {
      const file = writable(sql, ["f"]);
      const base = chunks(sql, MAX_PAGE_EXTENTS + 10);
      const entry = commit(sql, commitOf(file, base), NOW);
      const extents = make(sql, base);
      const refused = codeOf(() => commit(sql, commitOf({ ...file, entry }, extents), LATER));
      return { refused, extents, base, after: getExtents(sql, file.entry.id) };
    });
    expect(result.refused).toBe(code);
    expect(result.after.generation).toBe(code === "none" ? 2 : 1);
    expect(plain(result.after.extents)).toEqual(plain(code === "none" ? result.extents : result.base));
  });

  it.each<{ name: string; overrides: Partial<CommitRequest>; readsPages: boolean }>([
    { name: "reads the base's pages for the Handle that may write it", overrides: {}, readsPages: true },
    { name: "doesn't for another Session's Handle", overrides: { session: "b" }, readsPages: false },
    { name: "doesn't for a Handle that isn't open", overrides: { handle: 999 }, readsPages: false },
    { name: "doesn't for a Generation that isn't current", overrides: { baseGeneration: 1 }, readsPages: false },
    { name: "doesn't for a missing file", overrides: { id: 999 }, readsPages: false },
    { name: "doesn't for a Commit of no extents", overrides: { extents: [], size: 0 }, readsPages: false },
  ])("to find what a held Commit waits for, $name", async ({ overrides, readsPages }) => {
    const result = await inVolume((sql) => {
      const file = writable(sql, ["f"]);
      const base = chunks(sql, 3);
      const entry = commit(sql, commitOf(file, base), NOW);
      const current = commit(sql, commitOf({ ...file, entry }, base), NOW);
      const missing = chunks(sql, 1, { salt: 1, recorded: false });
      const request = commitOf({ ...file, entry: current }, [...base, ...missing], overrides);
      const exec = vi.spyOn(sql, "exec");
      try {
        const awaited = awaitedChunks(sql, request);
        return { awaited: [...awaited], pages: exec.mock.calls.some(([query]) => query.includes("FROM generations")) };
      } finally {
        exec.mockRestore();
      }
    });
    expect(result.pages).toBe(readsPages);
    expect(result.awaited).toEqual(overrides.extents === undefined ? [toHex(hashOf(0, 1))] : []);
  });

  it("clears unreferenced_since from a new chunk", async () => {
    const since = await inVolume((sql) => {
      const file = writable(sql, ["f"]);
      const base = chunks(sql, 2);
      const entry = commit(sql, commitOf(file, base), NOW);
      const added = chunks(sql, 1, { salt: 1 });
      sql.exec("UPDATE chunks SET unreferenced_since = 1 WHERE hash = ?", hashOf(0, 1).buffer);
      commit(sql, commitOf({ ...file, entry }, [...base, ...added]), LATER);
      return sql.exec("SELECT unreferenced_since AS since FROM chunks WHERE hash = ?", hashOf(0, 1).buffer).one().since;
    });
    expect(since).toBeNull();
  });
});

describe("restore of a Generation of many pages", () => {
  /** A file whose first Generation, of many pages, its second replaced with a chunk of its own. */
  function replaced(sql: SqlStorage): { file: OpenFile; first: Extent[]; request: Parameters<typeof restore>[1] } {
    const file = writable(sql, ["f"]);
    const first = chunks(sql, MAX_PAGE_EXTENTS + 10);
    const entry = commit(sql, commitOf(file, first), NOW);
    commit(sql, commitOf({ ...file, entry }, chunks(sql, 1, { salt: 1 })), NOW);
    const { id } = file.entry;
    return { file, first, request: { session: "a", id, handle: file.handle, baseGeneration: 2, historyId: id, fromId: id, fromGeneration: 1 } };
  }

  it("shares its pages, writing none", async () => {
    await inVolume((sql) => {
      const { file, first, request } = replaced(sql);
      const exec = vi.spyOn(sql, "exec");
      const { entry } = restore(sql, request, LATER);
      const queries = exec.mock.calls.map(([query]) => query);
      exec.mockRestore();
      expect(entry).toMatchObject({ generation: 3, size: first.length * 1000 });
      expect(plain(getExtents(sql, file.entry.id).extents)).toEqual(plain(first));
      expect(queries.filter((query) => /\b(FROM|INTO) pages\b/.test(query))).toEqual([]);
    });
  });

  it.each([
    { name: "a chunk of it is lost", others: 0, inIt: true, code: Code.MISSING_CHUNK },
    { name: "a chunk of it is lost, and more are than are listed", others: MAX_LOST_PUSHED, inIt: true, code: Code.MISSING_CHUNK },
    { name: "only other chunks are lost", others: 2, inIt: false, code: "none" as const },
  ])("answers $code when $name", async ({ others, inIt, code }) => {
    await inVolume((sql) => {
      const { file, first, request } = replaced(sql);
      for (const extent of [...chunks(sql, others, { salt: 2 }), ...(inIt ? first.slice(5, 6) : [])]) {
        expect(markLost(sql, toHex(extent.sha256), LATER, LATER)).toBe(true);
      }
      expect(codeOf(() => restore(sql, request, LATER))).toBe(code);
      expect(getExtents(sql, file.entry.id).generation).toBe(code === "none" ? 3 : 2);
    });
  });
});

describe("getExtents", () => {
  it("returns an empty new file at Generation 0", async () => {
    const content = await inVolume((sql) => getExtents(sql, writable(sql, ["f"]).entry.id));
    expect(content).toMatchObject({ generation: 0, size: 0, extents: [] });
  });

  it.each([
    { name: "a folder", id: 1, code: Code.IS_A_FOLDER },
    { name: "a missing file", id: 999, code: Code.NOT_FOUND },
  ])("refuses $name", async ({ id, code }) => {
    expect(await inVolume((sql) => codeOf(() => getExtents(sql, id)))).toBe(code);
  });
});

describe("missingChunks", () => {
  it("returns the hashes the Volume lacks, in the order asked, a repeated one each time", async () => {
    const missing = await inVolume((sql) => {
      const [have] = chunks(sql, 1);
      return missingChunks(sql, [hashOf(5, 1), have?.sha256 ?? new Uint8Array(32), hashOf(3, 1), hashOf(5, 1)]);
    });
    expect(missing.map(toHex)).toEqual([toHex(hashOf(5, 1)), toHex(hashOf(3, 1)), toHex(hashOf(5, 1))]);
  });

  it("counts condemned and deleting chunks as missing (ADR 0022)", async () => {
    const missing = await inVolume((sql) => {
      const [live] = chunks(sql, 1, { salt: 1 });
      const [condemned] = chunks(sql, 1, { salt: 2, state: ChunkState.CONDEMNED });
      const [deleting] = chunks(sql, 1, { salt: 3, state: ChunkState.DELETING });
      return missingChunks(sql, [live, condemned, deleting].map((e) => e?.sha256 ?? new Uint8Array(32)));
    });
    expect(missing.map(toHex)).toEqual([toHex(hashOf(0, 2)), toHex(hashOf(0, 3))]);
  });

  it.each([
    { name: "a hash that isn't 32 bytes", hashes: [new Uint8Array(33)] },
    { name: "too many hashes", hashes: new Array<Uint8Array>(MAX_EXTENTS + 1).fill(new Uint8Array(32)) },
  ])("refuses $name", async ({ hashes }) => {
    expect(await inVolume((sql) => codeOf(() => missingChunks(sql, hashes)))).toBe(Code.INVALID_ARGUMENT);
  });
});

describe("truncating at Open", () => {
  it.each([Disposition.OVERWRITE, Disposition.OVERWRITE_IF, Disposition.SUPERSEDE])(
    "%i leaves an empty file at its next Generation, which the next Commit is based on",
    async (disposition) => {
      const result = await inVolume((sql) => {
        const file = writable(sql, ["f"]);
        const committed = commit(sql, commitOf(file, chunks(sql, 3)), NOW);
        const reopened = open(
          sql,
          { session: "a", path: ["f"], disposition, want: Want.FILE, attributes: 0, access: READ | WRITE | DELETE, share: ALL, posix: false },
          LATER,
        );
        const content = getExtents(sql, file.entry.id);
        const stored = currentStored(sql, file.entry.id, reopened.entry.generation);
        const stale = codeOf(() => commit(sql, commitOf({ ...file, entry: committed }, chunks(sql, 1, { salt: 2 })), LATER));
        const fresh = commit(sql, commitOf(reopened, chunks(sql, 1, { salt: 3 })), LATER);
        return { reopened: reopened.entry, content, stored, stale, fresh };
      });
      expect(result.reopened).toMatchObject({ size: 0, generation: 2 });
      expect(result.content).toMatchObject({ generation: 2, size: 0, extents: [] });
      expect(result.stored).toBe(0);
      expect(result.stale).toBe(Code.STALE_GENERATION);
      expect(result.fresh).toMatchObject({ size: 1000, generation: 3 });
    },
  );
});

describe("removing a file", () => {
  it.each([
    {
      name: "a classic delete",
      remove: (sql: SqlStorage, f: OpenFile) => {
        setDelete(sql, { session: "a", id: f.entry.id, handle: f.handle, deletePending: true }, LATER);
        release(sql, "a", f.handle, LATER);
      },
    },
    {
      name: "a POSIX delete, once its last Handle goes",
      remove: (sql: SqlStorage, f: OpenFile) => {
        unlink(sql, { session: "a", folder: 1, name: "f", isFolder: false }, LATER);
        release(sql, "a", f.handle, LATER);
      },
    },
    {
      name: "a classic rename that replaces it",
      remove: (sql: SqlStorage, f: OpenFile) => {
        release(sql, "a", f.handle, LATER);
        const other = writable(sql, ["g"]);
        rename(sql, { session: "a", id: other.entry.id, handle: other.handle, to: ["f"], replace: true }, LATER);
      },
    },
    {
      name: "a POSIX rename that replaces it",
      remove: (sql: SqlStorage, f: OpenFile) => {
        release(sql, "a", f.handle, LATER);
        writable(sql, ["g"]);
        posixRename(sql, { session: "a", folder: 1, name: "g", toFolder: 1, toName: "f" }, LATER);
      },
    },
  ])("keeps its extents after $name, for its history", async ({ remove }) => {
    const result = await inVolume((sql) => {
      const file = writable(sql, ["f"]);
      commit(sql, commitOf(file, chunks(sql, MIN_PAGE_EXTENTS + 1)), NOW);
      const before = storedCount(sql, file.entry.id);
      remove(sql, file);
      return { before, after: storedCount(sql, file.entry.id) };
    });
    expect(result).toEqual({ before: 1, after: 1 });
  });
});

describe("content over the WebSocket", () => {
  async function session(machine: string): Promise<TestClient> {
    const client = await connect();
    await client.call(hello(machine));
    return client;
  }

  /** The reply's result, which must be a `kind`. */
  function resultOf<C extends NonNullable<Reply["result"]["case"]>>(
    reply: Reply,
    kind: C,
  ): Extract<Reply["result"], { case: C }> {
    const { result } = reply;
    if (result.case !== kind) {
      throw new Error(`expected ${kind}, got ${JSON.stringify(result)}`);
    }
    // Narrowed by the check above; TypeScript can't carry it through the generic.
    return result as Extract<Reply["result"], { case: C }>;
  }

  it("asks which chunks are missing, Commits, reads the extents back, and pushes the change", async () => {
    const a = await connect();
    expect(resultOf(await a.call(hello("A")), "hello").value.acceptsCommitAttributes).toBe(true);
    const b = await session("B");
    const salt = Math.floor(Math.random() * 2 ** 32);
    const extents = [0, 1].map((n) => ({ sha256: hashOf(n, salt), length: 100 }));
    const name = `t-${crypto.randomUUID()}`;
    const opened = resultOf(
      await a.call({
        case: "open",
        value: { path: [name], disposition: Disposition.CREATE, access: { read: true, write: true }, share: { read: true, write: true, delete: true } },
      }),
      "open",
    ).value;
    const id = opened.entry?.id ?? 0n;

    const missing = resultOf(await a.call({ case: "missingChunks", value: { hashes: extents.map((e) => e.sha256) } }), "missingChunks").value;
    expect(missing.missing.map(toHex)).toEqual(extents.map((e) => toHex(e.sha256)));
    await runInDurableObject(env.VOLUMES.get(env.VOLUMES.idFromName("dev")), (_, state) => {
      for (const e of extents) {
        recordChunk(state.storage.sql, toHex(e.sha256), e.length, NOW, true);
      }
    });

    const entry = resultOf(
      await a.call({ case: "commit", value: { id, handle: opened.handle, baseGeneration: 0n, size: 200n, extents } }),
      "commit",
    ).value;
    expect(entry).toMatchObject({ id, size: 200n, generation: 1n });

    const content = resultOf(await b.call({ case: "getExtents", value: { id } }), "getExtents").value;
    expect(content.generation).toBe(1n);
    expect(content.size).toBe(200n);
    expect(content.extents.map((e) => ({ hash: toHex(e.sha256), length: e.length }))).toEqual(
      extents.map((e) => ({ hash: toHex(e.sha256), length: e.length })),
    );

    const HIDDEN_ARCHIVE = HIDDEN | ARCHIVE;
    const overwritten = await a.call({ case: "commit", value: { id, handle: opened.handle, baseGeneration: 1n, size: 0n, attributes: HIDDEN } });
    expect(resultOf(overwritten, "commit").value).toMatchObject({ generation: 2n, size: 0n, attributes: HIDDEN_ARCHIVE });

    const stale = await a.call({ case: "commit", value: { id, handle: opened.handle, baseGeneration: 0n, size: 0n } });
    expect(resultOf(stale, "error").value.code).toBe(Code.STALE_GENERATION);

    await vi.waitFor(() => {
      expect(b.pushed.filter((c) => c.id === id).map((c) => c.kind)).toEqual([ChangeKind.CREATED, ChangeKind.CONTENT, ChangeKind.CONTENT]);
    });
    expect(b.pushed.findLast((c) => c.id === id)?.entry?.attributes).toBe(HIDDEN_ARCHIVE);
    a.close();
    b.close();
  });
});
