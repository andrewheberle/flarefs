import { create, toBinary } from "@bufbuild/protobuf";
import { env } from "cloudflare:workers";
import { runInDurableObject } from "cloudflare:test";
import { describe, expect, it, vi } from "vitest";
import { Disposition, ServerMessageSchema, Want, type GetExtentsResult, type OpenResult } from "../src/gen/flarefs/v1/flarefs_pb";
import { recordChunk } from "../src/volume/chunks";
import { getExtentsSince, type ContentSince } from "../src/volume/content";
import { cutPages, openBase, readExtents, splicesBetween, writeExtents, type Extent } from "../src/volume/extents";
import { connect, hello, toVolume } from "./client";
import { applied, extentOf, listOf, plain, randomFrom, randomSplices, writeOldExtents } from "./lists";

/** A file's extents since a Generation the client holds (ADR 0039). */

function inVolume<T>(fn: (sql: SqlStorage) => T): Promise<T> {
  return runInDurableObject(env.VOLUMES.get(env.VOLUMES.newUniqueId()), (_, state) => fn(state.storage.sql));
}

/** `list` with other chunks in `places` places, each as long as the one it replaces, as writes in place leave it. */
function rewritten(random: (n: number) => number, list: readonly Extent[], places: number, fresh: number): Extent[] {
  const result = [...list];
  for (let n = 0; n < places; n++) {
    const at = random(list.length);
    result[at] = { ...extentOf(fresh + n), length: list[at]?.length ?? 1 };
  }
  return result;
}

describe("splicesBetween", () => {
  it.each([
    { name: "many pages", length: 12_000 },
    { name: "one page", length: 60 },
  ])("gives splices from each Generation to each other of a file of $name", async ({ length }) => {
    await inVolume((sql) => {
      const random = randomFrom(387 + length);
      const lists = [listOf(0, length)];
      for (let n = 1; n < 12; n++) {
        const last = lists.at(-1) ?? [];
        // In place, and at the end, as most changes to a large file are.
        const changed = rewritten(random, last, 1 + random(3), 1_000_000 * n);
        lists.push(random(3) === 0 ? [...changed, ...listOf(500_000 + n, 500_001 + n + random(4))] : changed.slice(0, changed.length - random(3)));
      }
      // Somewhere the content after a change moves.
      lists.push(applied(lists.at(-1) ?? [], randomSplices(random, lists.at(-1)?.length ?? 0, cutPages(lists.at(-1) ?? []), 90_000_000)));
      for (const [i, list] of lists.entries()) {
        writeExtents(sql, 10, i + 1, list);
      }
      let given = 0;
      for (const [i, before] of lists.entries()) {
        for (const [j, after] of lists.entries()) {
          const splices = splicesBetween(openBase(sql, 10, i + 1), openBase(sql, 10, j + 1));
          if (splices === null) {
            continue;
          }
          given++;
          expect(plain(applied(before, splices))).toEqual(plain(after));
          expect(splices.reduce((n, { insert }) => n + 1 + insert.length, 0)).toBeLessThan(Math.max(after.length, 1));
          // In order and apart, as a delta's are.
          expect(splices.every(({ at, remove }, n) => at + remove < (splices[n + 1]?.at ?? Infinity))).toBe(true);
        }
      }
      // All but those to and from the one that moved, at least.
      expect(given).toBeGreaterThanOrEqual((lists.length - 1) ** 2);
    });
  });

  it("compares a Generation stored before ADR 0039", async () => {
    await inVolume((sql) => {
      const before = listOf(0, 3000);
      const after = before.with(1500, { ...extentOf(9000), length: before[1500]?.length ?? 1 });
      writeOldExtents(sql, 10, 1, before);
      writeExtents(sql, 10, 2, after);
      expect(splicesBetween(openBase(sql, 10, 1), openBase(sql, 10, 2))).toMatchObject([{ at: 1500, remove: 1, insert: [{}] }]);
    });
  });

  it("reads a page that's in the lists many times once", async () => {
    await inVolume((sql) => {
      // One chunk repeated, as a disk image's zeros are, whose hash ends a page. Then an insert at the start moves it.
      const repeated = (n: number, length: number): Extent[] => new Array<Extent>(length).fill(extentOf(n));
      let n = 1;
      while (cutPages(repeated(n, 65)).length < 2) {
        n++;
      }
      const before = repeated(n, 6400);
      const after = [extentOf(0), ...before];
      writeVersions(sql, [before, after]);
      const exec = vi.spyOn(sql, "exec");
      expect(getExtentsSince(sql, 10, 1)).toMatchObject({ kind: "whole" });
      const read = exec.mock.calls.filter(([query]) => query.includes("FROM pages")).map(([, hash]) => new Uint8Array(hash as ArrayBuffer).toHex()); // The query's one binding is the page's hash.
      exec.mockRestore();
      // Once to compare, and again for the whole list.
      const distinct = new Set(read).size;
      expect(distinct).toBe(3);
      expect(read.length).toBeLessThanOrEqual(2 * distinct);
    });
  });

  it("reads only the pages that differ", async () => {
    await inVolume((sql) => {
      const before = listOf(0, 12_000);
      writeExtents(sql, 10, 1, before);
      writeExtents(sql, 10, 2, before.with(6000, { ...extentOf(90_000), length: before[6000]?.length ?? 1 }), 1);
      const exec = vi.spyOn(sql, "exec");
      expect(splicesBetween(openBase(sql, 10, 1), openBase(sql, 10, 2))).toHaveLength(1);
      const reads = exec.mock.calls.filter(([query]) => query.includes("FROM pages")).length;
      exec.mockRestore();
      expect(cutPages(before).length).toBeGreaterThan(5);
      expect(reads).toBe(2);
    });
  });
});

/** Makes `lists` the Generations from 1 of a file whose ID is 10. */
function writeVersions(sql: SqlStorage, lists: readonly (readonly Extent[])[]): void {
  const size = (lists.at(-1) ?? []).reduce((n, e) => n + e.length, 0);
  sql.exec("INSERT INTO inodes (ino, type, size, generation, btime_ns, mtime_ns, ctime_ns) VALUES (10, 1, ?, ?, 0, 0, 0)", size, lists.length);
  for (const [i, extents] of lists.entries()) {
    writeExtents(sql, 10, i + 1, extents, i === 0 ? null : i);
  }
}

describe("GetExtents since a Generation", () => {
  const BASE = listOf(0, 12_000);
  const CHANGED = BASE.with(6000, { ...extentOf(12_000), length: BASE[6000]?.length ?? 1 });
  const sizeOf = (extents: readonly Extent[]): bigint => BigInt(extents.reduce((n, e) => n + e.length, 0));

  /** A file whose Generations from 1 are `lists`, and a function that asks for its extents. */
  async function fileOf(lists: readonly (readonly Extent[])[]): Promise<{
    ask: (sinceGeneration: bigint) => Promise<GetExtentsResult>;
    inObject: (fn: (sql: SqlStorage, ino: number) => void) => Promise<void>;
  }> {
    const volume = `since-${crypto.randomUUID()}`;
    const stub = env.VOLUMES.get(env.VOLUMES.idFromName(volume));
    const client = await connect({}, toVolume(volume));
    await client.call(hello());
    await runInDurableObject(stub, (_, { storage }) => {
      for (const { sha256, length } of lists.flat()) {
        recordChunk(storage.sql, sha256.toHex(), length, 1n, true);
      }
    });
    const { result } = await client.call({
      case: "open",
      value: { path: ["f"], disposition: Disposition.CREATE, access: { read: true, write: true }, share: { read: true, write: true, delete: true } },
    });
    if (result.case !== "open") {
      throw new Error(`expected open, got ${String(result.case)}`);
    }
    const id = result.value.entry?.id ?? 0n;
    for (const [i, extents] of lists.entries()) {
      const reply = await client.call({
        case: "commit",
        value: { id, handle: result.value.handle, baseGeneration: BigInt(i), size: sizeOf(extents), extents: [...extents] },
      });
      expect(reply.result.case).toBe("commit");
    }
    return {
      ask: async (sinceGeneration) => {
        const reply = await client.call({ case: "getExtents", value: { id, sinceGeneration } });
        if (reply.result.case !== "getExtents") {
          throw new Error(`expected getExtents, got ${String(reply.result.case)}`);
        }
        return reply.result.value;
      },
      inObject: (fn) =>
        runInDurableObject(stub, (_, { storage }) => {
          fn(storage.sql, Number(id));
        }),
    };
  }

  it("gives what changed, in a message that doesn't grow with the file", async () => {
    const { ask } = await fileOf([BASE, CHANGED]);
    const since = await ask(1n);
    expect(since).toMatchObject({ generation: 2n, size: sizeOf(CHANGED), extents: [], delta: { extents: 12_000 } });
    expect(plain(applied(BASE, since.delta?.splices ?? []))).toEqual(plain(CHANGED));
    const message = create(ServerMessageSchema, { kind: { case: "reply", value: { id: 1n, result: { case: "getExtents", value: since } } } });
    // With when the Generation became the content, and who made it.
    expect(toBinary(ServerMessageSchema, message).byteLength).toBeLessThan(150);
  });

  it("costs its budget for a 5 GiB file with one chunk changed", async () => {
    const base = listOf(0, 20_000);
    const changed = base.with(10_000, { ...extentOf(20_000), length: base[10_000]?.length ?? 1 });
    await inVolume((sql) => {
      writeVersions(sql, [base, changed]);
      const cost = (since: number): { rowsRead: number; content: ContentSince } => {
        const cursors: SqlStorageCursor<Record<string, SqlStorageValue>>[] = [];
        const exec = sql.exec.bind(sql);
        const spy = vi.spyOn(sql, "exec").mockImplementation((query: string, ...bindings: unknown[]) => {
          const cursor = exec(query, ...bindings);
          cursors.push(cursor);
          return cursor;
        });
        const content = getExtentsSince(sql, 10, since);
        spy.mockRestore();
        return { rowsRead: cursors.reduce((n, cursor) => n + cursor.rowsRead, 0), content };
      };
      // Each reads the file's row again, for when its Generation became its content and who made it.
      expect(cost(0)).toMatchObject({ rowsRead: 21, content: { kind: "whole" } });
      expect(cost(1)).toMatchObject({ rowsRead: 6, content: { kind: "delta" } });
      expect(cost(2)).toMatchObject({ rowsRead: 3, content: { kind: "delta", delta: { splices: [] } } });
    });
  });

  it("gives no splices since the current Generation", async () => {
    const { ask } = await fileOf([BASE]);
    expect(await ask(1n)).toMatchObject({ generation: 1n, extents: [], delta: { splices: [], extents: 12_000 } });
  });

  it("gives the whole list unless asked, or if the changes are no smaller", async () => {
    const { ask } = await fileOf([BASE, listOf(20_000, 21_000)]);
    for (const since of [0n, 1n]) {
      const whole = await ask(since);
      expect(whole.delta).toBeUndefined();
      expect(plain(whole.extents)).toEqual(plain(listOf(20_000, 21_000)));
    }
  });

  it("gives the whole list since a Generation that isn't kept, or never was", async () => {
    const { ask, inObject } = await fileOf([BASE, CHANGED]);
    await inObject((sql, ino) => {
      sql.exec("DELETE FROM generations WHERE ino = ? AND generation = 1", ino);
    });
    for (const since of [1n, 7n]) {
      const whole = await ask(since);
      expect(whole.delta).toBeUndefined();
      expect(plain(whole.extents)).toEqual(plain(CHANGED));
    }
    await inObject((sql, ino) => {
      expect(plain(readExtents(sql, ino, 2))).toEqual(plain(CHANGED));
    });
  });

  it("gives an emptied file's list, which is empty, whole", async () => {
    const { ask } = await fileOf([BASE, []]);
    const whole = await ask(1n);
    expect(whole).toMatchObject({ generation: 2n, size: 0n, extents: [] });
    expect(whole.delta).toBeUndefined();
  });
});

describe("Open with the extents the client holds", () => {
  const BASE = listOf(0, 3000);
  const CHANGED = BASE.with(1500, { ...extentOf(3000), length: BASE[1500]?.length ?? 1 });
  const SHARE = { read: true, write: true, delete: true };

  interface Asked {
    path: string[];
    disposition: Disposition;
    want: Want;
    access: { read?: boolean; write?: boolean; delete?: boolean };
    extentsSince?: bigint;
  }

  /** A Volume with a file `f` whose last two Generations are `BASE` and `CHANGED`, and a folder `d`. */
  async function volumeOf(): Promise<(asked: Partial<Asked>) => Promise<OpenResult>> {
    const volume = `open-extents-${crypto.randomUUID()}`;
    const client = await connect({}, toVolume(volume));
    await client.call(hello());
    await runInDurableObject(env.VOLUMES.get(env.VOLUMES.idFromName(volume)), (_, { storage }) => {
      for (const { sha256, length } of [...BASE, ...CHANGED]) {
        recordChunk(storage.sql, sha256.toHex(), length, 1n, true);
      }
    });
    const open = async (asked: Partial<Asked>): Promise<OpenResult> => {
      const { result } = await client.call({
        case: "open",
        value: { path: ["f"], disposition: Disposition.OPEN, access: { read: true, write: true }, share: SHARE, ...asked },
      });
      if (result.case !== "open") {
        throw new Error(`expected open, got ${String(result.case)}`);
      }
      return result.value;
    };
    await open({ path: ["d"], disposition: Disposition.CREATE, want: Want.FOLDER, access: {} });
    const { entry, handle } = await open({ disposition: Disposition.CREATE });
    for (const [i, extents] of [BASE, CHANGED].entries()) {
      const { result } = await client.call({
        case: "commit",
        value: {
          id: entry?.id ?? 0n,
          handle,
          baseGeneration: (entry?.generation ?? 0n) + BigInt(i),
          size: BigInt(extents.reduce((n, e) => n + e.length, 0)),
          extents,
        },
      });
      expect(result.case).toBe("commit");
    }
    return open;
  }

  it("gives the whole list to a client that holds none, of the entry's Generation", async () => {
    const open = await volumeOf();
    const { entry, extents, handle } = await open({ extentsSince: 0n });
    expect(handle).not.toBe(0n);
    expect(extents).toMatchObject({ generation: entry?.generation, size: entry?.size });
    expect(extents?.delta).toBeUndefined();
    expect(plain(extents?.extents ?? [])).toEqual(plain(CHANGED));
  });

  it("gives what changed since the Generation the client holds", async () => {
    const open = await volumeOf();
    const generation = (await open({})).entry?.generation ?? 0n;
    const { extents } = await open({ extentsSince: generation - 1n });
    expect(extents).toMatchObject({ generation, extents: [], delta: { extents: 3000 } });
    expect(plain(applied(BASE, extents?.delta?.splices ?? []))).toEqual(plain(CHANGED));
    expect((await open({ extentsSince: generation })).extents).toMatchObject({ generation, delta: { splices: [], extents: 3000 } });
  });

  it.each<{ name: string; asked: Partial<Asked>; given: boolean }>([
    { name: "an open to read", asked: { access: { read: true } }, given: true },
    { name: "an open to write", asked: { access: { write: true } }, given: true },
    { name: "an open-if of a file that's there", asked: { disposition: Disposition.OPEN_IF }, given: true },
    { name: "a client that doesn't ask", asked: { extentsSince: undefined }, given: false },
    { name: "an open only to delete", asked: { access: { delete: true } }, given: false },
    { name: "an open for neither", asked: { access: {} }, given: false },
    { name: "a file it creates", asked: { path: ["new"], disposition: Disposition.OPEN_IF }, given: false },
    { name: "a folder", asked: { path: ["d"] }, given: false },
    { name: "an overwrite", asked: { disposition: Disposition.OVERWRITE }, given: false },
    { name: "an overwrite-if", asked: { disposition: Disposition.OVERWRITE_IF }, given: false },
    { name: "a supersede", asked: { disposition: Disposition.SUPERSEDE }, given: false },
  ])("for $name: $given", async ({ asked, given }) => {
    const open = await volumeOf();
    const { extents } = await open({ extentsSince: 0n, ...asked });
    expect(extents !== undefined).toBe(given);
  });

  it("refuses a Generation beyond any there can be", async () => {
    const open = await volumeOf();
    await expect(open({ extentsSince: 1n << 60n })).rejects.toThrow("expected open, got error");
  });
});
