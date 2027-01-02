import { env } from "cloudflare:workers";
import { evictDurableObject, runInDurableObject } from "cloudflare:test";
import { afterEach, describe, expect, it, vi } from "vitest";
import { recordChunk } from "../src/volume/chunks";
import { readExtents, removeExtents, writeExtents, type Extent } from "../src/volume/extents";
import { RUN_INTERVAL_NS, runBatch, startRun, type Mark } from "../src/volume/gc";
import type { VolumeObject } from "../src/volume/object";
import { PageSweep, type PageLimits } from "../src/volume/pages";
import { SWEEP_LIMITS } from "../src/volume/sweep";
import { runAlarm } from "./alarm";
import { listOf, plain, writeOldExtents } from "./lists";

const NOW = 1_800_000_000_000_000_000n;

/** A Volume object of its own, named, as a run's later phases need. */
function fresh(): DurableObjectStub<VolumeObject> {
  return env.VOLUMES.get(env.VOLUMES.idFromName(`pages-${crypto.randomUUID()}`));
}

function inVolume<T>(fn: (sql: SqlStorage) => T): Promise<T> {
  return runInDurableObject(fresh(), (_, state) => fn(state.storage.sql));
}

function pageCount(sql: SqlStorage): number {
  return sql.exec<{ n: number }>("SELECT COUNT(*) AS n FROM pages").one().n;
}

/** Starts a run, and returns the collection of its pages. */
function startSweep(sql: SqlStorage, limits: PageLimits = SWEEP_LIMITS): PageSweep {
  startRun(sql, NOW);
  return new PageSweep(sql.exec<{ run: number }>("SELECT run FROM gc").one().run, limits.pagePrefixes);
}

/** Runs `sweep` to its end, and returns how many pages it deleted. */
function finish(sql: SqlStorage, sweep: PageSweep, limits: PageLimits = SWEEP_LIMITS): number {
  let deleted = 0;
  for (;;) {
    const batch = sweep.batch(sql, limits);
    deleted += batch.deleted;
    if (batch.done) {
      return deleted;
    }
  }
}

/** One Generation, or one page, a batch. */
const ONE: PageLimits = { pageGenerations: 1, pageNames: 1, pageRows: 1, pagePrefixes: SWEEP_LIMITS.pagePrefixes };

describe("collecting extent pages", () => {
  it.each([
    { name: "in one batch", limits: SWEEP_LIMITS },
    { name: "over many batches", limits: ONE },
    { name: "over many slices", limits: { ...SWEEP_LIMITS, pagePrefixes: 2 } },
    { name: "over many batches of many slices", limits: { ...ONE, pagePrefixes: 2 } },
  ])("deletes the pages no Generation names, and keeps those another still does, $name", async ({ limits }) => {
    await inVolume((sql) => {
      const list = listOf(0, 10_000);
      const edited = list.with(5000, ...listOf(20_000, 20_001) as [Extent]);
      writeExtents(sql, 10, 1, list);
      const pages = pageCount(sql);
      writeExtents(sql, 10, 2, edited, 1);
      writeExtents(sql, 11, 1, listOf(30_000, 40_000));
      const all = pageCount(sql);
      removeExtents(sql, 10, 1);
      removeExtents(sql, 11, 1);
      expect(finish(sql, startSweep(sql, limits), limits)).toBe(all - pages);
      expect(pageCount(sql)).toBe(pages);
      expect(plain(readExtents(sql, 10, 2))).toEqual(plain(edited));
      expect(finish(sql, startSweep(sql, limits), limits)).toBe(0);
    });
  });

  it("holds no more names than a slice may, reading the indexes again for each slice", async () => {
    await inVolume((sql) => {
      writeExtents(sql, 10, 1, listOf(0, 20_000));
      const pages = pageCount(sql);
      const limits = { ...SWEEP_LIMITS, pagePrefixes: 4 };
      const sweep = startSweep(sql, limits);
      const exec = vi.spyOn(sql, "exec");
      expect(finish(sql, sweep, limits)).toBe(0);
      const reads = exec.mock.calls.filter(([query]) => query.includes("FROM generations")).length;
      exec.mockRestore();
      expect(reads).toBeGreaterThanOrEqual(pages / 4);
    });
  });

  it("keeps the pages of a Commit that lands during it, new or stored with nothing naming them", async () => {
    await inVolume((sql) => {
      const dropped = listOf(0, 10_000);
      writeExtents(sql, 20, 1, dropped);
      removeExtents(sql, 20, 1);
      writeExtents(sql, 30, 1, listOf(50_000, 60_000));
      writeExtents(sql, 31, 1, listOf(60_000, 70_000));
      const sweep = startSweep(sql);
      // Past file 30, so it won't read the rows files 10 and 11 get now.
      expect(sweep.batch(sql, ONE)).toEqual({ deleted: 0, done: false });
      const added = listOf(80_000, 90_000);
      writeExtents(sql, 10, 1, added);
      writeExtents(sql, 11, 1, dropped);
      // And another over the first, sharing its pages.
      writeExtents(sql, 10, 2, added.slice(0, -1), 1);
      expect(finish(sql, sweep, ONE)).toBe(0);
      expect(plain(readExtents(sql, 10, 1))).toEqual(plain(added));
      expect(plain(readExtents(sql, 10, 2))).toEqual(plain(added.slice(0, -1)));
      expect(plain(readExtents(sql, 11, 1))).toEqual(plain(dropped));
    });
  });
});

describe("the mark over shared pages", () => {
  it("finds the chunks of every format referenced, reading a shared page once", async () => {
    await inVolume((sql) => {
      const lists = { paged: listOf(0, 5000), single: listOf(5000, 5010), old: listOf(6000, 8000), loose: listOf(9000, 9005) };
      for (const { sha256, length } of Object.values(lists).flat()) {
        recordChunk(sql, sha256.toHex(), length, 1n, true);
      }
      writeExtents(sql, 10, 1, lists.paged);
      writeExtents(sql, 11, 1, lists.paged);
      writeExtents(sql, 12, 1, lists.single);
      writeOldExtents(sql, 13, 1, lists.old);
      startRun(sql, NOW);
      let mark: Mark | null = null;
      let extents = 0;
      for (;;) {
        const next = runBatch(sql, mark, NOW);
        extents += next.batch.extents;
        if (next.batch.report !== undefined) {
          expect(next.batch.report).toMatchObject({ referenced: 7010, unreferenced: 5 });
          break;
        }
        mark = next.mark;
      }
      expect(extents).toBe(7010);
    });
  });
});

describe("collecting extent pages in a Volume's object", () => {
  afterEach(() => {
    vi.restoreAllMocks();
  });

  it.each([{ restart: false }, { restart: true }])("ends the run, over many alarms, and reports it (restart: $restart)", async ({ restart }) => {
    const log = vi.spyOn(console, "log").mockImplementation(() => undefined);
    const stub = fresh();
    const pages = await runInDurableObject(stub, (instance, state) => {
      const { sql } = state.storage;
      writeExtents(sql, 10, 1, listOf(0, 10_000));
      const dropped = pageCount(sql);
      removeExtents(sql, 10, 1);
      writeExtents(sql, 11, 1, listOf(20_000, 30_000));
      instance.background.limits.sweep = { ...SWEEP_LIMITS, pageRows: 2 };
      sql.exec("UPDATE gc SET finished_ns = CAST(? AS INTEGER)", (BigInt(Date.now()) * 1_000_000n - RUN_INTERVAL_NS - 1n).toString());
      return { dropped, kept: pageCount(sql) - dropped };
    });
    await stub.download(1);
    const collecting = (): Promise<boolean> =>
      runInDurableObject(stub, (_, state) => state.storage.sql.exec<{ phase: number }>("SELECT phase FROM gc").one().phase === 4);
    let restarted = false;
    while (await runAlarm(stub)) {
      if (restart && !restarted && (await collecting())) {
        await evictDurableObject(stub);
        restarted = true;
      }
    }
    expect(restarted).toBe(restart);
    expect(await runInDurableObject(stub, (_, state) => pageCount(state.storage.sql))).toBe(pages.kept);
    expect(log).toHaveBeenCalledWith(expect.objectContaining({ message: "garbage collection", pagesDeleted: pages.dropped }));
  });
});
