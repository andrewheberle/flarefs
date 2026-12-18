import { env } from "cloudflare:workers";
import { runInDurableObject } from "cloudflare:test";
import { describe, expect, it, vi } from "vitest";
import { Code, Disposition, Want } from "../src/gen/flarefs/v1/flarefs_pb";
import { ChunkState, markLost, recordChunk } from "../src/volume/chunks";
import { MAX_EXTENTS, awaitedChunks, checkCommit, commit, givenBy, type CommitRequest, type Delta } from "../src/volume/content";
import { cutPages, openBase, readExtents, spliceExtents, writeExtents, writeSpliced, type Extent, type Splice } from "../src/volume/extents";
import { LIMITS, runBatch, startRun, type Mark } from "../src/volume/gc";
import { Refusal } from "../src/volume/refusal";
import { ALL, READ, WRITE } from "../src/volume/share";
import { MAX_LOST_PUSHED } from "../src/volume/sweep";
import { open } from "../src/volume/volume";
import { extentOf, listOf, plain, randomFrom, writeOldExtents } from "./lists";

const NOW = 1_800_000_000_000_000_000n;

function inVolume<T>(fn: (sql: SqlStorage) => T): Promise<T> {
  return runInDurableObject(env.VOLUMES.get(env.VOLUMES.newUniqueId()), (_, state) => fn(state.storage.sql));
}

function rowsOf(sql: SqlStorage, ino: number, generation: number): unknown {
  const row = sql
    .exec<{ paged: number; extents: ArrayBuffer }>("SELECT paged, extents FROM generations WHERE ino = ? AND generation = ?", ino, generation)
    .toArray()[0];
  return row === undefined ? null : { paged: row.paged, extents: new Uint8Array(row.extents).toHex() };
}

/** `list` with `splices` applied, worked out the plain way. */
function applied(list: readonly Extent[], splices: readonly Splice[]): Extent[] {
  return splices.reduceRight<Extent[]>((result, { at, remove, insert }) => result.toSpliced(at, remove, ...insert), [...list]);
}

const sizeOf = (extents: readonly Extent[]): number => extents.reduce((n, e) => n + e.length, 0);

/** Splices at random places in a list of `length` extents, at its start, its end and page boundaries included. */
function randomSplices(random: (n: number) => number, length: number, ends: readonly number[], fresh: number): Splice[] {
  const splices: Splice[] = [];
  let at = 0;
  let n = fresh;
  for (let i = random(6); i >= 0 && at <= length; i--) {
    const boundary = ends.filter((end) => end >= at);
    at = random(3) === 0 && boundary.length > 0 ? (boundary[random(boundary.length)] ?? at) : at + random(length - at + 1);
    const remove = Math.min(random(4) === 0 ? random(6000) : random(3), length - at);
    const added = random(5) === 0 ? random(3000) : random(3);
    if (remove + added > 0) {
      splices.push({ at, remove, insert: listOf(n, n + added) });
      n += added;
    }
    at += remove;
  }
  return splices;
}

describe("spliceExtents", () => {
  it.each([
    { name: "many pages", length: 12_000 },
    { name: "one page", length: 50 },
    { name: "nothing", length: 0 },
  ])("stores what writing the whole list would, for random splices of a base of $name", async ({ length }) => {
    await inVolume((sql) => {
      const random = randomFrom(385 + length);
      let list = listOf(0, length);
      let generation = 1;
      writeExtents(sql, 10, generation, list);
      for (let n = 0; n < 60; n++) {
        const splices = randomSplices(random, list.length, cutPages(list), 1_000_000 * (n + 1));
        const expected = applied(list, splices);
        const spliced = spliceExtents(openBase(sql, 10, generation), splices);
        expect([spliced.count, spliced.bytes]).toEqual([expected.length, sizeOf(expected)]);
        generation++;
        writeSpliced(sql, 10, generation, spliced);
        writeExtents(sql, 11, generation, expected);
        // Its row names the same pages, so the content is the same.
        expect(rowsOf(sql, 10, generation)).toEqual(rowsOf(sql, 11, generation));
        // Keeps the list from drifting far from its first size.
        list = expected.length > 2 * length + 500 ? expected.slice(0, length) : expected;
        if (list !== expected) {
          generation++;
          writeExtents(sql, 10, generation, list);
        }
      }
      expect(plain(readExtents(sql, 10, generation))).toEqual(plain(list));
    });
  });

  it("splices a base stored before ADR 0039", async () => {
    await inVolume((sql) => {
      const list = listOf(0, 3000);
      writeOldExtents(sql, 10, 1, list);
      const splices = [{ at: 1500, remove: 1, insert: listOf(9000, 9002) }];
      writeSpliced(sql, 10, 2, spliceExtents(openBase(sql, 10, 1), splices));
      expect(plain(readExtents(sql, 10, 2))).toEqual(plain(applied(list, splices)));
    });
  });

  it("keeps a base's page alone, when the rest is removed", async () => {
    await inVolume((sql) => {
      const list = listOf(0, 12_000);
      const [end = 0] = cutPages(list);
      writeExtents(sql, 10, 1, list);
      const spliced = spliceExtents(openBase(sql, 10, 1), [{ at: end, remove: list.length - end, insert: [] }]);
      expect(spliced.pages.map((page) => page.kind)).toEqual(["kept"]);
      writeSpliced(sql, 10, 2, spliced);
      expect(plain(readExtents(sql, 10, 2))).toEqual(plain(list.slice(0, end)));
    });
  });

  it("reads and writes only the pages around a splice", async () => {
    await inVolume((sql) => {
      writeExtents(sql, 10, 1, listOf(0, 12_000));
      const exec = vi.spyOn(sql, "exec");
      const spliced = spliceExtents(openBase(sql, 10, 1), [
        { at: 6000, remove: 1, insert: listOf(20_000, 20_001) },
        { at: 6002, remove: 1, insert: [] },
      ]);
      const reads = exec.mock.calls.filter(([query]) => query.includes("FROM pages")).length;
      exec.mockRestore();
      expect(reads).toBeLessThanOrEqual(2);
      expect(spliced.pages.filter((page) => page.kind === "new").length).toBeLessThanOrEqual(3);
      expect(spliced.pages.filter((page) => page.kind === "kept").length).toBeGreaterThan(5);
    });
  });
});

/** A file of `base`, committed whole as its first Generation, and every chunk up to `chunks` recorded. */
function committed(sql: SqlStorage, base: readonly Extent[], chunks: number): { id: number; request: (delta: Delta, size: number) => CommitRequest } {
  for (const { sha256, length } of listOf(0, chunks)) {
    recordChunk(sql, sha256.toHex(), length, 1n, true);
  }
  const file = open(
    sql,
    { session: "a", path: ["f"], disposition: Disposition.CREATE, want: Want.FILE, attributes: 0, access: READ | WRITE, share: ALL, posix: false },
    NOW,
  );
  const { id } = file.entry;
  commit(sql, { session: "a", id, handle: file.handle, baseGeneration: 0, size: sizeOf(base), extents: base }, NOW);
  return { id, request: (delta, size) => ({ session: "a", id, handle: file.handle, baseGeneration: 1, size, extents: [], delta }) };
}

function refusalOf(fn: () => unknown): { code: Code; message: string } | null {
  try {
    fn();
    return null;
  } catch (err) {
    if (err instanceof Refusal) {
      return { code: err.code, message: err.message };
    }
    throw err;
  }
}

describe("a delta Commit", () => {
  const BASE = listOf(0, 12_000);
  const SPLICES = [{ at: 10, remove: 1, insert: listOf(12_000, 12_001) }];
  const RESULT = applied(BASE, SPLICES);

  it("has a base of many pages to work on", () => {
    expect(cutPages(BASE).length).toBeGreaterThan(5);
  });

  it("makes the next Generation, and one with no splices keeps the content", async () => {
    await inVolume((sql) => {
      const { id, request } = committed(sql, BASE, 12_001);
      const entry = commit(sql, request({ splices: SPLICES, extents: RESULT.length }, sizeOf(RESULT)), NOW);
      expect(entry).toMatchObject({ generation: 2, size: sizeOf(RESULT) });
      expect(plain(readExtents(sql, id, 2))).toEqual(plain(RESULT));
      expect(plain(readExtents(sql, id, 1))).toEqual(plain(BASE));
      const same = { ...request({ splices: [], extents: RESULT.length }, sizeOf(RESULT)), baseGeneration: 2 };
      expect(commit(sql, same, NOW)).toMatchObject({ generation: 3 });
      expect(plain(readExtents(sql, id, 3))).toEqual(plain(RESULT));
    });
  });

  const one = listOf(0, 1);
  it.each<{ name: string; splices: Splice[]; extents?: number; size?: number; full?: boolean; message: RegExp }>([
    { name: "carries extents too", splices: SPLICES, full: true, message: /not both/ },
    { name: "has splices out of order", splices: [{ at: 5, remove: 1, insert: [] }, { at: 2, remove: 1, insert: [] }], message: /ascending/ },
    { name: "has splices that overlap", splices: [{ at: 5, remove: 3, insert: [] }, { at: 7, remove: 1, insert: [] }], message: /overlap/ },
    { name: "has a splice that does nothing", splices: [{ at: 5, remove: 0, insert: [] }], message: /removes or inserts/ },
    { name: "has a splice past the base's end", splices: [{ at: 11_999, remove: 2, insert: [] }], message: /past the end/ },
    { name: "inserts past the base's end", splices: [{ at: 12_001, remove: 0, insert: one }], message: /past the end/ },
    { name: "gives another extent count", splices: SPLICES, extents: 11_999, message: /12000 extents, not 11999/ },
    { name: "gives another size", splices: SPLICES, size: 5, message: /not the size 5/ },
    { name: "makes too many extents", splices: SPLICES, extents: MAX_EXTENTS + 1, message: /at most 400000 extents/ },
    {
      name: "inserts too many extents",
      splices: [{ at: 0, remove: 0, insert: new Array<Extent>(MAX_EXTENTS).fill(extentOf(0)) }, { at: 0, remove: 0, insert: one }],
      message: /inserts at most/,
    },
    {
      name: "has too many splices",
      splices: Array.from({ length: MAX_EXTENTS + 1 }, (_, at) => ({ at, remove: 1, insert: [] })),
      message: /at most 400000 splices/,
    },
    { name: "inserts a malformed hash", splices: [{ at: 0, remove: 0, insert: [{ sha256: new Uint8Array(5), length: 1 }] }], message: /SHA-256/ },
    { name: "inserts an empty extent", splices: [{ at: 0, remove: 0, insert: [{ ...extentOf(0), length: 0 }] }], message: /an extent is/ },
  ])("is refused if it $name", async ({ splices, extents = RESULT.length, size = sizeOf(RESULT), full = false, message }) => {
    await inVolume((sql) => {
      const { id, request } = committed(sql, BASE, 12_001);
      const bad = { ...request({ splices, extents }, size), extents: full ? BASE : [] };
      const refusal = refusalOf(() => commit(sql, bad, NOW));
      expect(refusal?.code).toBe(Code.INVALID_ARGUMENT);
      expect(refusal?.message).toMatch(message);
      expect(sql.exec("SELECT 1 FROM generations WHERE ino = ?", id).toArray()).toHaveLength(1);
    });
  });

  it("is refused for its extent count before any page is read", async () => {
    await inVolume((sql) => {
      const { request } = committed(sql, BASE, 12_001);
      const exec = vi.spyOn(sql, "exec");
      expect(refusalOf(() => commit(sql, request({ splices: SPLICES, extents: 5 }, sizeOf(RESULT)), NOW))?.code).toBe(Code.INVALID_ARGUMENT);
      const reads = exec.mock.calls.filter(([query]) => query.includes("FROM pages")).length;
      exec.mockRestore();
      expect(reads).toBe(0);
    });
  });

  it("is refused if its base isn't current", async () => {
    await inVolume((sql) => {
      const { request } = committed(sql, BASE, 12_001);
      const stale = { ...request({ splices: SPLICES, extents: RESULT.length }, sizeOf(RESULT)), baseGeneration: 7 };
      expect(refusalOf(() => commit(sql, stale, NOW))?.code).toBe(Code.STALE_GENERATION);
    });
  });

  it.each([
    { name: "it inserts a missing chunk", recorded: 12_000, lost: [], code: Code.MISSING_CHUNK },
    { name: "it keeps a lost chunk of the base", recorded: 12_001, lost: [2000], code: Code.MISSING_CHUNK },
    { name: "it removes the base's lost chunk", recorded: 12_001, lost: [10], code: null },
    { name: "only another file's chunk is lost", recorded: 12_002, lost: [12_001], code: null },
    {
      name: "it keeps one of more lost chunks than are listed",
      recorded: 14_000,
      lost: [2000, ...Array.from({ length: MAX_LOST_PUSHED }, (_, i) => 12_500 + i)],
      code: Code.MISSING_CHUNK,
    },
    {
      name: "more other chunks are lost than are listed",
      recorded: 14_000,
      lost: Array.from({ length: MAX_LOST_PUSHED + 1 }, (_, i) => 12_500 + i),
      code: null,
    },
  ])("is refused, or lands, as a full one would when $name", async ({ recorded, lost, code }) => {
    await inVolume((sql) => {
      const { request } = committed(sql, BASE, recorded);
      for (const n of lost) {
        expect(markLost(sql, extentOf(n).sha256.toHex(), NOW, NOW)).toBe(true);
      }
      const delta = request({ splices: SPLICES, extents: RESULT.length }, sizeOf(RESULT));
      const full = { ...delta, extents: RESULT, delta: undefined };
      expect(awaitedChunks(sql, delta)).toEqual(awaitedChunks(sql, full));
      expect(refusalOf(() => commit(sql, delta, NOW))?.code ?? null).toBe(code);
    });
  });

  it("looks up only the chunks it inserts for a Handle that can't write, without reading the base", async () => {
    await inVolume((sql) => {
      const { request } = committed(sql, BASE, 12_000);
      const exec = vi.spyOn(sql, "exec");
      const waiting = awaitedChunks(sql, { ...request({ splices: SPLICES, extents: 12_000 }, sizeOf(RESULT)), session: "b" });
      const queries = exec.mock.calls.map(([query]) => query);
      exec.mockRestore();
      expect(waiting).toEqual(new Set([extentOf(12_000).sha256.toHex()]));
      expect(queries.filter((query) => /FROM (generations|pages|extent_pages)/.test(query))).toEqual([]);
    });
  });

  it("keeps every chunk of its content referenced when it lands during a garbage collection run's mark", async () => {
    await inVolume((sql) => {
      const { request } = committed(sql, BASE, 12_001);
      startRun(sql, NOW);
      let mark: Mark | null = null;
      // Until the run has read every page and is sweeping.
      for (let chunks = 0; chunks === 0; ) {
        const next = runBatch(sql, mark, NOW, { ...LIMITS, sweepChunks: 1 });
        mark = next.mark;
        chunks = next.batch.chunks;
      }
      const delta = request({ splices: SPLICES, extents: RESULT.length }, sizeOf(RESULT));
      checkCommit(delta);
      commit(sql, delta, NOW);
      mark?.note(givenBy(delta));
      for (let done = false; !done; ) {
        const next = runBatch(sql, mark, NOW);
        mark = next.mark;
        done = next.batch.report !== undefined;
      }
      const unreferenced = sql
        .exec<{ n: number }>("SELECT COUNT(*) AS n FROM chunks WHERE unreferenced_since IS NOT NULL AND state = ?", ChunkState.LIVE)
        .one().n;
      expect(unreferenced).toBe(0);
    });
  });
});
