import { env } from "cloudflare:workers";
import { runInDurableObject } from "cloudflare:test";
import { describe, expect, it, vi } from "vitest";
import { ChangeKind, Code, Disposition, Want, type Reply } from "../src/gen/flarefs/v1/flarefs_pb";
import { recordChunk } from "../src/volume/chunks";
import { getKeptExtents, type CommitRequest } from "../src/volume/content";
import { readExtents, type Extent } from "../src/volume/extents";
import { DELETED_KEPT_NS, KEEP_NEWEST, expireBatch, expired } from "../src/volume/history";
import { ALL, DELETE, READ, WRITE } from "../src/volume/share";
import { ROOT, open, release, unlink, type OpenResult } from "../src/volume/volume";
import { connect, hello, type TestClient } from "./client";
import { commit } from "./referencing";

const NS_PER_SECOND = 1_000_000_000n;
const NS_PER_HOUR = 3_600n * NS_PER_SECOND;
const NS_PER_DAY = 24n * NS_PER_HOUR;
const NS_PER_WEEK = 7n * NS_PER_DAY;
const NOW = 1_800_000_000n * NS_PER_SECOND;

/** The start of the hour, day or week (counted from the Unix epoch) `n` of them before {@link NOW}'s. */
function startOf(unit: bigint, n: bigint): bigint {
  return (NOW / unit - n) * unit;
}

/** `n` times, each a minute apart, within the hour before `now`, newest first: enough to fill the newest kept. */
function recent(n = KEEP_NEWEST, now = NOW): bigint[] {
  return Array.from({ length: n }, (_, i) => now - BigInt(i + 1) * 60n * NS_PER_SECOND);
}

describe("the retention schedule", () => {
  it.each([
    {
      name: "keeps every Generation superseded in the last day",
      times: Array.from({ length: 40 }, (_, i) => NOW - BigInt(i + 1) * 30n * 60n * NS_PER_SECOND / 2n),
      kept: 40,
    },
    {
      name: "keeps the newest in each hour for 7 days",
      times: [
        ...recent(),
        startOf(NS_PER_HOUR, 48n) + 50n * 60n * NS_PER_SECOND,
        startOf(NS_PER_HOUR, 48n) + 20n * 60n * NS_PER_SECOND,
        startOf(NS_PER_HOUR, 48n) + 10n * 60n * NS_PER_SECOND,
        startOf(NS_PER_HOUR, 49n) + 10n * 60n * NS_PER_SECOND,
        // A third hour, as two in a row can fall in different spans of two hours.
        startOf(NS_PER_HOUR, 50n) + 10n * 60n * NS_PER_SECOND,
      ],
      expired: [11, 12],
    },
    {
      name: "keeps the newest in each day from 7 to 30 days",
      times: [
        ...recent(),
        startOf(NS_PER_DAY, 10n) + 20n * NS_PER_HOUR,
        startOf(NS_PER_DAY, 10n) + 3n * NS_PER_HOUR,
        startOf(NS_PER_DAY, 11n) + 3n * NS_PER_HOUR,
      ],
      expired: [11],
    },
    {
      name: "keeps the newest in each week from 30 to 180 days",
      times: [
        ...recent(),
        startOf(NS_PER_WEEK, 10n) + 5n * NS_PER_DAY,
        startOf(NS_PER_WEEK, 10n) + NS_PER_DAY,
        startOf(NS_PER_WEEK, 11n) + NS_PER_DAY,
        // A third week, as with the hours.
        startOf(NS_PER_WEEK, 12n) + NS_PER_DAY,
      ],
      expired: [11],
    },
    {
      name: "keeps nothing past 180 days beyond the newest 10",
      times: [...recent(), NOW - 181n * NS_PER_DAY, NOW - 400n * NS_PER_DAY],
      expired: [10, 11],
    },
  ])("$name", ({ times, kept, expired: want }) => {
    const gone = expired(times, NOW, null);
    if (kept !== undefined) {
      expect(gone.filter((g) => !g)).toHaveLength(kept);
    }
    if (want !== undefined) {
      expect(gone.flatMap((g, i) => (g ? [i] : []))).toEqual(want);
    }
  });

  // 3 days and half an hour on, so that each step but the last ends partway
  // through an hour, a day or a week of the next.
  const midway = NOW + 3n * NS_PER_DAY + 30n * 60n * NS_PER_SECOND;

  it.each([
    { name: "every Generation until a day", days: 1n, apart: 10n * 60n * NS_PER_SECOND },
    { name: "one an hour until 7 days", days: 7n, apart: NS_PER_HOUR },
    { name: "one a day until 30 days", days: 30n, apart: NS_PER_DAY },
    { name: "one a week until 180 days", days: 180n, apart: NS_PER_WEEK },
  ])("keeps $name, and not past it", ({ days, apart }) => {
    // The step keeps the two inside its end. The next, if there is one,
    // keeps only the newest of the three, as they share its hour, day or week.
    const end = midway - days * NS_PER_DAY;
    const times = [...recent(KEEP_NEWEST, midway), end + apart, end + 60n * NS_PER_SECOND, end - apart];
    expect(expired(times, midway, null).slice(KEEP_NEWEST)).toEqual([false, false, true]);
  });

  it("keeps the newest 10 Generations whatever their age", () => {
    const times = Array.from({ length: 12 }, (_, i) => NOW - BigInt(400 + i) * NS_PER_DAY);
    expect(expired(times, NOW, null)).toEqual([...Array<boolean>(10).fill(false), true, true]);
  });

  it("keeps the same Generations at each daily run as it would from every save", () => {
    // A save every 25 minutes over the last 40 days, newest first.
    const times = Array.from({ length: 40 * 24 * 60 / 25 }, (_, i) => NOW - BigInt(i) * 25n * 60n * NS_PER_SECOND);
    const keep = (from: bigint[], at: bigint): bigint[] => {
      const gone = expired(from, at, null);
      return from.filter((_, i) => !(gone[i] ?? false));
    };
    let thinned = times;
    for (let day = 0n; day <= 200n; day++) {
      const at = NOW + day * NS_PER_DAY + 3n * NS_PER_HOUR;
      thinned = keep(thinned, at);
      expect(thinned).toEqual(keep(times, at));
    }
    expect(thinned).toHaveLength(KEEP_NEWEST);
  });

  it.each([
    { name: "a day before its 30 days are up, keeps a deleted file's history as the schedule says", after: DELETED_KEPT_NS - NS_PER_DAY, all: false },
    { name: "30 days after the delete, expires all of a deleted file's history", after: DELETED_KEPT_NS, all: true },
  ])("$name", ({ after, all }) => {
    const deleted = NOW - after;
    const times = [deleted, deleted - NS_PER_HOUR, deleted - 2n * NS_PER_HOUR];
    expect(expired(times, NOW, deleted)).toEqual(times.map(() => all));
  });
});

function inVolume<T>(fn: (sql: SqlStorage) => T): Promise<T> {
  const stub = env.VOLUMES.get(env.VOLUMES.newUniqueId());
  return runInDurableObject(stub, (_, state) => fn(state.storage.sql));
}

function toHex(bytes: Uint8Array): string {
  return Array.from(bytes, (b) => b.toString(16).padStart(2, "0")).join("");
}

/** A made-up chunk the Volume has, different for each `n`. */
function chunk(sql: SqlStorage, n: number, salt = 0): Extent {
  const sha256 = new Uint8Array(32);
  new DataView(sha256.buffer).setUint32(0, n);
  new DataView(sha256.buffer).setUint32(4, salt);
  recordChunk(sql, toHex(sha256), 100, NOW, true);
  return { sha256, length: 100 };
}

/** Opens `name` in the root in Session "a" for read, write and delete, creating it if need be. */
function openAt(sql: SqlStorage, name: string, now: bigint): OpenResult {
  return open(
    sql,
    {
      session: "a",
      path: [name],
      disposition: Disposition.OPEN_IF,
      want: Want.FILE,
      attributes: 0,
      access: READ | WRITE | DELETE,
      share: ALL,
      posix: false,
    },
    now,
  );
}

/** Commits chunk `n` to the open file as its next Generation, at `now`. */
function save(sql: SqlStorage, file: OpenResult, n: number, now: bigint): void {
  const { generation } = sql.exec<{ generation: number }>("SELECT generation FROM inodes WHERE ino = ?", file.entry.id).one();
  const request: CommitRequest = {
    session: "a",
    id: file.entry.id,
    handle: file.handle,
    baseGeneration: generation,
    size: 100,
    extents: [chunk(sql, n)],
  };
  commit(sql, request, now);
}

/** The Generations history keeps for file `ino`, oldest first. */
function kept(sql: SqlStorage, ino: number): number[] {
  return sql
    .exec<{ generation: number }>("SELECT generation FROM history WHERE ino = ? ORDER BY generation", ino)
    .toArray()
    .map((r) => r.generation);
}

/** The Generations file `ino` has extents stored for, oldest first. */
function paged(sql: SqlStorage, ino: number): number[] {
  return sql
    .exec<{ generation: number }>("SELECT generation FROM generations WHERE ino = ? ORDER BY generation", ino)
    .toArray()
    .map((r) => r.generation);
}

/** Expires every history, as a run's last phase does, in batches of `lineages`, and returns how many Generations went. */
function expireAll(sql: SqlStorage, now: bigint, lineages = 4_096, rows = 16_384): number {
  let after: number | null = 0;
  let count = 0;
  while (after !== null) {
    const batch = expireBatch(sql, after, now, { expiryLineages: lineages, expiryRows: rows });
    count += batch.expired;
    after = batch.after;
  }
  return count;
}

describe("expiring Generation history", () => {
  it("removes expired Generations with their extents, and keeps the current Generation's", async () => {
    await inVolume((sql) => {
      const old = NOW - 400n * NS_PER_DAY;
      const file = openAt(sql, "a.txt", old);
      for (let n = 1; n <= 13; n++) {
        save(sql, file, n, old + BigInt(n) * NS_PER_SECOND);
      }
      const id = file.entry.id;
      expect(kept(sql, id)).toHaveLength(12);
      expect(expireAll(sql, NOW)).toBe(2);
      expect(kept(sql, id)).toEqual([3, 4, 5, 6, 7, 8, 9, 10, 11, 12]);
      expect(paged(sql, id)).toEqual([3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13]);
    });
  });

  it("expires a deleted file's history 30 days after the delete", async () => {
    await inVolume((sql) => {
      const deleted = NOW - DELETED_KEPT_NS;
      const file = openAt(sql, "b.txt", deleted - NS_PER_HOUR);
      save(sql, file, 1, deleted - NS_PER_HOUR);
      save(sql, file, 2, deleted - NS_PER_HOUR + NS_PER_SECOND);
      release(sql, "a", file.handle, deleted);
      unlink(sql, { session: "a", folder: ROOT, name: "b.txt", isFolder: false }, deleted);
      const id = file.entry.id;
      expect(kept(sql, id)).toEqual([1, 2]);

      expect(expireAll(sql, NOW - NS_PER_DAY)).toBe(0);
      expect(kept(sql, id)).toEqual([1, 2]);

      expect(expireAll(sql, NOW)).toBe(2);
      expect(kept(sql, id)).toEqual([]);
      expect(paged(sql, id)).toEqual([]);
    });
  });

  it("keeps the pages of a Generation that's still the current one of a file a POSIX delete left open", async () => {
    await inVolume((sql) => {
      const old = NOW - 400n * NS_PER_DAY;
      const file = openAt(sql, "c.txt", old);
      for (let n = 1; n <= 11; n++) {
        save(sql, file, n, old + BigInt(n) * NS_PER_SECOND);
      }
      unlink(sql, { session: "a", folder: ROOT, name: "c.txt", isFolder: false }, old + 20n * NS_PER_SECOND);
      const id = file.entry.id;
      // The delete, 400 days ago, was recorded, so all 11 Generations its
      // history keeps expire, though the file is still open.
      expect(expireAll(sql, NOW)).toBe(11);
      expect(kept(sql, id)).not.toContain(11);
      expect(readExtents(sql, id, 11)).toHaveLength(1);
    });
  });

  it("works through many histories in batches, a few at a time", async () => {
    await inVolume((sql) => {
      const old = NOW - 400n * NS_PER_DAY;
      const ids: number[] = [];
      for (const name of ["d1", "d2", "d3"]) {
        const file = openAt(sql, name, old);
        for (let n = 1; n <= 12; n++) {
          save(sql, file, n, old + BigInt(n) * NS_PER_SECOND);
        }
        ids.push(file.entry.id);
      }
      expect(expireAll(sql, NOW, 1, 1)).toBe(3);
      for (const id of ids) {
        expect(kept(sql, id)).toHaveLength(KEEP_NEWEST);
      }
    });
  });
});

type ResultOf<C extends NonNullable<Reply["result"]["case"]>> = Extract<Reply["result"], { case: C }>["value"];

function resultOf<C extends NonNullable<Reply["result"]["case"]>>(reply: Reply, kind: C): ResultOf<C> {
  const { result } = reply;
  if (result.case !== kind) {
    throw new Error(`expected ${kind}, got ${JSON.stringify(result)}`);
  }
  // Narrowed by the check above; TypeScript can't carry it through the generic.
  return result.value as ResultOf<C>;
}

const SHARE_ALL = { read: true, write: true, delete: true };

/** Opens `name` in the dev Volume's root through `client`, creating it if `create`. */
async function openFile(
  client: TestClient,
  name: string,
  access: { read?: boolean; write?: boolean; delete?: boolean },
  create = false,
): Promise<ResultOf<"open">> {
  return resultOf(
    await client.call({
      case: "open",
      value: { path: [name], disposition: create ? Disposition.CREATE : Disposition.OPEN, access, share: SHARE_ALL },
    }),
    "open",
  );
}

/** Commits a new chunk, made from `n` and `salt`, to the file through `client`. */
async function commitChunk(client: TestClient, opened: ResultOf<"open">, base: bigint, n: number, salt: number): Promise<void> {
  const sha256 = await runInDurableObject(env.VOLUMES.get(env.VOLUMES.idFromName("dev")), (_, state) =>
    chunk(state.storage.sql, n, salt).sha256,
  );
  resultOf(
    await client.call({
      case: "commit",
      value: { id: opened.entry?.id ?? 0n, handle: opened.handle, baseGeneration: base, size: 100n, extents: [{ sha256, length: 100 }] },
    }),
    "commit",
  );
}

/** The first 4 bytes of the file's current content's one chunk: its `n`. */
async function contentOf(client: TestClient, id: bigint): Promise<number | undefined> {
  const { extents } = resultOf(await client.call({ case: "getExtents", value: { id } }), "getExtents");
  const first = extents[0];
  return first === undefined ? undefined : new DataView(first.sha256.buffer, first.sha256.byteOffset).getUint32(0);
}

/** Two Sessions on the dev Volume, and a file in it with Generations 1 (chunk 1) and 2 (chunk 2). */
async function withHistory(): Promise<{ a: TestClient; b: TestClient; name: string; id: bigint; opened: ResultOf<"open"> }> {
  const a = await connect();
  const b = await connect();
  await a.call(hello("machine-a"));
  await b.call(hello("machine-b"));
  const name = `r-${crypto.randomUUID()}`;
  const salt = Math.floor(Math.random() * 2 ** 32);
  const opened = await openFile(a, name, { read: true, write: true }, true);
  await commitChunk(a, opened, 0n, 1, salt);
  await commitChunk(a, opened, 1n, 2, salt);
  return { a, b, name, id: opened.entry?.id ?? 0n, opened };
}

describe("listing and restoring Generations", () => {
  it("lists the Generations a file's history keeps, newest first", async () => {
    const { a, b, id } = await withHistory();
    const { generations } = resultOf(await b.call({ case: "listGenerations", value: { id } }), "listGenerations");
    expect(generations).toHaveLength(1);
    expect(generations[0]).toMatchObject({ id, generation: 1n, size: 100n, machine: "machine-a" });
    expect(generations[0]?.supersededNs).toBeGreaterThan(0n);
    a.close();
    b.close();
  });

  it("restores a Generation in place as the next one, puts the replaced content in history, and pushes CONTENT", async () => {
    const { a, b, id, opened } = await withHistory();
    const entry = resultOf(
      await a.call({
        case: "restore",
        value: { id, handle: opened.handle, baseGeneration: 2n, historyId: id, fromId: id, fromGeneration: 1n },
      }),
      "restore",
    );
    expect(entry).toMatchObject({ id, generation: 3n, size: 100n });
    expect(await contentOf(b, id)).toBe(1);
    const { generations } = resultOf(await b.call({ case: "listGenerations", value: { id } }), "listGenerations");
    expect(generations.map((g) => g.generation)).toEqual([2n, 1n]);
    await vi.waitFor(() => {
      expect(b.pushed.filter((c) => c.id === id && c.kind === ChangeKind.CONTENT)).toHaveLength(3);
    });
    a.close();
    b.close();
  });

  it("restores a Generation beside the file, into a new file, leaving the file as it was", async () => {
    const { a, b, name, id } = await withHistory();
    const beside = await openFile(a, `${name} (restored)`, { read: true, write: true }, true);
    const copy = beside.entry?.id ?? 0n;
    const entry = resultOf(
      await a.call({
        case: "restore",
        value: { id: copy, handle: beside.handle, baseGeneration: 0n, historyId: id, fromId: id, fromGeneration: 1n },
      }),
      "restore",
    );
    expect(entry).toMatchObject({ id: copy, name: `${name} (restored)`, generation: 1n, size: 100n });
    expect(await contentOf(b, copy)).toBe(1);
    expect(await contentOf(b, id)).toBe(2);
    a.close();
    b.close();
  });

  it.each([
    {
      name: "without write access",
      code: Code.ACCESS_DENIED,
      call: async (c: TestClient, f: string, id: bigint) => ({
        id,
        handle: (await openFile(c, f, { read: true, delete: true })).handle,
        baseGeneration: 2n,
        historyId: id,
        fromId: id,
        fromGeneration: 1n,
      }),
    },
    {
      name: "for a Generation the history doesn't keep",
      code: Code.NOT_FOUND,
      call: async (c: TestClient, f: string, id: bigint) => ({
        id,
        handle: (await openFile(c, f, { write: true })).handle,
        baseGeneration: 2n,
        historyId: id,
        fromId: id,
        fromGeneration: 2n,
      }),
    },
    {
      name: "based on a Generation that isn't current",
      code: Code.STALE_GENERATION,
      call: async (c: TestClient, f: string, id: bigint) => ({
        id,
        handle: (await openFile(c, f, { write: true })).handle,
        baseGeneration: 1n,
        historyId: id,
        fromId: id,
        fromGeneration: 1n,
      }),
    },
  ])("refuses a restore $name", async ({ code, call }) => {
    const { a, b, name, id, opened } = await withHistory();
    // Released, so b can open it for writing (ADR 0043).
    await a.call({ case: "release", value: { handle: opened.handle } });
    const value = await call(b, name, id);
    const reply = await b.call({ case: "restore", value });
    expect(resultOf(reply, "error").code).toBe(code);
    expect(await contentOf(b, id)).toBe(2);
    a.close();
    b.close();
  });

  it("refuses to open a file to restore in place while another Session has it open for writing", async () => {
    const { a, b, name } = await withHistory();
    // As `flarefs history --restore` opens it, to restore in place.
    const reply = await b.call({
      case: "open",
      value: { path: [name], disposition: Disposition.OPEN, access: { read: true, write: true }, share: { read: true } },
    });
    expect(resultOf(reply, "error").code).toBe(Code.SHARING_VIOLATION);
    a.close();
    b.close();
  });

  it("holds a file created to restore beside so no other Session can replace it, and removes it by its ID after a refusal", async () => {
    const { a, b, name, id } = await withHistory();
    const besideName = `${name} (restored)`;
    // As `flarefs history --restore --beside` opens it: write and delete, sharing only read.
    const beside = resultOf(
      await a.call({
        case: "open",
        value: { path: [besideName], disposition: Disposition.CREATE, access: { write: true, delete: true }, share: { read: true } },
      }),
      "open",
    );
    const copy = beside.entry?.id ?? 0n;
    const other = await openFile(b, `${name} (other)`, { read: true, write: true, delete: true }, true);

    const replace = await b.call({
      case: "rename",
      value: { id: other.entry?.id ?? 0n, handle: other.handle, to: [besideName], replace: true },
    });
    expect(resultOf(replace, "error").code).toBe(Code.ACCESS_DENIED);
    const posix = await b.call({ case: "posixRename", value: { folder: 1n, name: `${name} (other)`, toFolder: 1n, toName: besideName } });
    expect(resultOf(posix, "error").code).toBe(Code.SHARING_VIOLATION);
    const remove = await b.call({ case: "unlink", value: { folder: 1n, name: besideName } });
    expect(resultOf(remove, "error").code).toBe(Code.SHARING_VIOLATION);
    const write = await b.call({
      case: "open",
      value: { path: [besideName], disposition: Disposition.OPEN, access: { write: true }, share: SHARE_ALL },
    });
    expect(resultOf(write, "error").code).toBe(Code.SHARING_VIOLATION);

    const refused = await a.call({
      case: "restore",
      value: { id: copy, handle: beside.handle, baseGeneration: 0n, historyId: id, fromId: id, fromGeneration: 9n },
    });
    expect(resultOf(refused, "error").code).toBe(Code.NOT_FOUND);
    resultOf(await a.call({ case: "setDelete", value: { id: copy, handle: beside.handle, deletePending: true } }), "setDelete");
    resultOf(await a.call({ case: "release", value: { handle: beside.handle } }), "release");
    expect(resultOf(await a.call({ case: "lookup", value: { path: [besideName] } }), "error").code).toBe(Code.NOT_FOUND);
    expect(await contentOf(a, id)).toBe(2);
    a.close();
    b.close();
  });

  it("refuses to list the history of a folder or of a file that doesn't exist", async () => {
    const a = await connect();
    await a.call(hello());
    expect(resultOf(await a.call({ case: "listGenerations", value: { id: 1n } }), "error").code).toBe(Code.IS_A_FOLDER);
    expect(resultOf(await a.call({ case: "listGenerations", value: { id: 1n << 40n } }), "error").code).toBe(Code.NOT_FOUND);
    a.close();
  });
});

describe("reading an earlier Generation", () => {
  it("returns a kept Generation's size and extents, and refuses one the history doesn't keep", async () => {
    await inVolume((sql) => {
      const file = openAt(sql, "read.txt", NOW);
      save(sql, file, 1, NOW + NS_PER_SECOND);
      save(sql, file, 2, NOW + 2n * NS_PER_SECOND);
      const id = file.entry.id;
      const first = getKeptExtents(sql, id, id, 1);
      expect(first).toMatchObject({ generation: 1, size: 100 });
      expect(first.extents.map((e) => toHex(e.sha256))).toEqual([toHex(chunk(sql, 1).sha256)]);
      expect(() => getKeptExtents(sql, id, id, 2)).toThrow(expect.objectContaining({ code: Code.NOT_FOUND }));
    });
  });
});
