import { env } from "cloudflare:workers";
import { runInDurableObject } from "cloudflare:test";
import { describe, expect, it } from "vitest";
import {
  MAX_PAGE_EXTENTS,
  MIN_PAGE_EXTENTS,
  copyExtents,
  cutPages,
  readExtents,
  readHeldChunks,
  readPackedExtents,
  removeExtents,
  writeExtents,
  type Extent,
} from "../src/volume/extents";
import { extentOf, listOf, plain, randomFrom, writeOldExtents } from "./lists";

/** Runs `fn` against a new Volume's storage, which the object has already migrated. */
function inVolume<T>(fn: (sql: SqlStorage) => T | Promise<T>): Promise<T> {
  return runInDurableObject(env.VOLUMES.get(env.VOLUMES.newUniqueId()), (_, state) => fn(state.storage.sql));
}

function count(sql: SqlStorage, table: "generations" | "pages" | "extent_pages"): number {
  return sql.exec<{ n: number }>(`SELECT COUNT(*) AS n FROM ${table}`).one().n;
}

/** An edit to a list: `remove` extents at `at` replaced by `insert`. */
interface Edit {
  readonly at: number;
  readonly remove: number;
  readonly insert: readonly Extent[];
}

/** A random edit to a list of `length` extents, inserting chunks numbered from `fresh`. */
function randomEdit(random: (n: number) => number, length: number, fresh: number): Edit {
  const at = random(length + 1);
  return { at, remove: Math.min(random(4), length - at), insert: listOf(fresh, fresh + random(4)) };
}

describe("cutPages", () => {
  it.each([
    { name: "nothing", extents: [], ends: [] },
    { name: "a short list as one page", extents: listOf(0, 3), ends: [3] },
    {
      name: "a list with no boundary at the most extents a page holds",
      extents: Array.from({ length: MAX_PAGE_EXTENTS + 1 }, () => ({ sha256: new Uint8Array(32).fill(1), length: 1 })),
      ends: [MAX_PAGE_EXTENTS, MAX_PAGE_EXTENTS + 1],
    },
    {
      name: "a list of nothing but boundaries at the fewest",
      extents: Array.from({ length: MIN_PAGE_EXTENTS + 1 }, () => ({ sha256: new Uint8Array(32), length: 1 })),
      ends: [MIN_PAGE_EXTENTS, MIN_PAGE_EXTENTS + 1],
    },
  ])("cuts $name", ({ extents, ends }) => {
    expect(cutPages(extents)).toEqual(ends);
  });

  it("keeps the boundaries before a random edit, and every one after they meet again", () => {
    const random = randomFrom(383);
    let list = listOf(0, 20_000);
    let changed = 0;
    const edits = 100;
    for (let n = 0; n < edits; n++) {
      const { at, remove, insert } = randomEdit(random, list.length, 1_000_000 + n * 10);
      const edited = list.toSpliced(at, remove, ...insert);
      const before = cutPages(list);
      const after = cutPages(edited);
      for (const [i, end] of after.entries()) {
        const size = end - (after[i - 1] ?? 0);
        expect(size).toBeLessThanOrEqual(MAX_PAGE_EXTENTS);
        if (i < after.length - 1) {
          expect(size).toBeGreaterThanOrEqual(MIN_PAGE_EXTENTS);
        }
      }
      expect(after.at(-1)).toBe(edited.length);
      // The last page's end isn't a boundary: it's where the list ends.
      expect(after.slice(0, -1).filter((end) => end <= at)).toEqual(before.slice(0, -1).filter((end) => end <= at));
      const shift = insert.length - remove;
      const old = new Set(before.filter((end) => end >= at + remove).map((end) => end + shift));
      const meet = after.findIndex((end) => end >= at + insert.length && old.has(end));
      expect(meet).toBeGreaterThanOrEqual(0);
      expect(after.slice(meet)).toEqual([...old].filter((end) => end >= (after[meet] ?? 0)));
      changed += meet + 1 - after.filter((end) => end <= at).length;
      list = edited;
    }
    expect(changed / edits).toBeLessThan(2);
  });
});

describe("extent lists", () => {
  it("reads back every Generation of a randomly edited file, writing only the pages each edit changed", async () => {
    await inVolume((sql) => {
      const random = randomFrom(39);
      const lists = [listOf(0, 10_000)];
      writeExtents(sql, 10, 1, lists[0] ?? []);
      const first = count(sql, "pages");
      expect(first).toBeGreaterThan(4);
      for (let n = 1; n <= 20; n++) {
        const list = lists.at(-1) ?? [];
        const { at, remove, insert } = randomEdit(random, list.length, 1_000_000 + n * 10);
        const edited = list.toSpliced(at, remove, ...insert);
        writeExtents(sql, 10, n + 1, edited, n);
        lists.push(edited);
      }
      expect(count(sql, "pages") - first).toBeLessThan(2 * 20);
      for (const [i, list] of lists.entries()) {
        expect(plain(readExtents(sql, 10, i + 1))).toEqual(plain(list));
      }
    });
  });

  it("names each page by the SHA-256 of its bytes, and stores one two files share once", async () => {
    await inVolume(async (sql) => {
      writeExtents(sql, 10, 1, listOf(0, 5000));
      const pages = count(sql, "pages");
      writeExtents(sql, 11, 1, listOf(0, 5000));
      expect(count(sql, "pages")).toBe(pages);
      for (const { hash, extents } of sql.exec<{ hash: ArrayBuffer; extents: ArrayBuffer }>("SELECT hash, extents FROM pages").toArray()) {
        expect(new Uint8Array(hash)).toEqual(new Uint8Array(await crypto.subtle.digest("SHA-256", extents)));
      }
    });
  });

  it("stores a list of one page in the Generation's row, and an empty one not at all", async () => {
    await inVolume((sql) => {
      writeExtents(sql, 10, 1, listOf(0, 3));
      writeExtents(sql, 10, 2, []);
      expect([count(sql, "generations"), count(sql, "pages")]).toEqual([1, 0]);
      expect(plain(readExtents(sql, 10, 1))).toEqual(plain(listOf(0, 3)));
      expect(readExtents(sql, 10, 2)).toEqual([]);
    });
  });

  it("stores the largest list a Commit carries, of one chunk whose hash ends a page, in few rows", async () => {
    await inVolume((sql) => {
      const zeros = new Array<Extent>(400_000).fill({ sha256: new Uint8Array(32), length: 1024 });
      writeExtents(sql, 10, 1, zeros);
      expect(count(sql, "pages")).toBe(1);
      const { length } = sql.exec<{ length: number }>("SELECT LENGTH(extents) AS length FROM generations").one();
      expect(length).toBeLessThan(300_000);
      const read = readExtents(sql, 10, 1);
      expect(read).toHaveLength(zeros.length);
      expect(plain(read.slice(-1))).toEqual(plain(zeros.slice(-1)));
    });
  });

  it("packs a Generation's list in either format, across its pages", async () => {
    await inVolume((sql) => {
      const list = listOf(0, 5000);
      writeExtents(sql, 10, 1, list);
      writeOldExtents(sql, 10, 2, list);
      writeExtents(sql, 10, 3, listOf(0, 3)); // In its own row.
      expect(count(sql, "pages")).toBeGreaterThan(1);
      for (const [generation, want] of [[1, list], [2, list], [3, listOf(0, 3)], [4, []]] as const) {
        const { hashes, lengths } = readPackedExtents(sql, 10, generation);
        expect(hashes.byteLength).toBe(lengths.length * 32);
        const read = Array.from(lengths, (length, i) => ({ sha256: hashes.subarray(i * 32, (i + 1) * 32), length }));
        expect(plain(read)).toEqual(plain(want));
      }
    });
  });

  it("looks up the chunks of a Generation in either format", async () => {
    await inVolume((sql) => {
      const list = listOf(0, 5000);
      writeExtents(sql, 10, 1, list);
      writeOldExtents(sql, 10, 2, list);
      for (const generation of [1, 2]) {
        const held = readHeldChunks(sql, 10, generation);
        expect(list.every((e) => held.lengthOf(e.sha256) === e.length)).toBe(true);
        expect(held.lengthOf(extentOf(5000).sha256)).toBeNull();
        held.forget(extentOf(4999).sha256);
        expect(held.lengthOf(extentOf(4999).sha256)).toBeNull();
        expect(held.lengthOf(extentOf(4998).sha256)).toBe(extentOf(4998).length);
      }
    });
  });

  it("reads, copies and removes a Generation stored before ADR 0039", async () => {
    await inVolume((sql) => {
      const list = listOf(0, 3000);
      writeOldExtents(sql, 10, 1, list);
      expect(plain(readExtents(sql, 10, 1))).toEqual(plain(list));
      copyExtents(sql, 10, 1, 11, 4);
      removeExtents(sql, 10, 1);
      expect(count(sql, "extent_pages")).toBe(0);
      expect(readExtents(sql, 10, 1)).toEqual([]);
      expect(plain(readExtents(sql, 11, 4))).toEqual(plain(list));
    });
  });

  it("copies a Generation by its row alone, sharing its pages", async () => {
    await inVolume((sql) => {
      const list = listOf(0, 5000);
      writeExtents(sql, 10, 1, list);
      const pages = count(sql, "pages");
      copyExtents(sql, 10, 1, 11, 4);
      expect(count(sql, "pages")).toBe(pages);
      expect(plain(readExtents(sql, 11, 4))).toEqual(plain(list));
    });
  });

  it("fails to read a Generation whose page is gone, rather than leave its extents out, without the page's hash", async () => {
    await inVolume((sql) => {
      writeExtents(sql, 10, 1, listOf(0, 5000));
      sql.exec("DELETE FROM pages WHERE hash = (SELECT hash FROM pages LIMIT 1)");
      expect(() => readExtents(sql, 10, 1)).toThrow(/^an extent page is named, but isn't stored$/);
    });
  });
});
