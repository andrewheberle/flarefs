import { env } from "cloudflare:workers";
import { runInDurableObject } from "cloudflare:test";
import { describe, expect, it } from "vitest";
import { Code, Disposition, Want, type Reply } from "../src/gen/flarefs/v1/flarefs_pb";
import { recordChunk } from "../src/volume/chunks";
import { commit, restore } from "../src/volume/content";
import { keptGeneration, lineageOf } from "../src/volume/history";
import type { Extent } from "../src/volume/extents";
import type { VolumeObject } from "../src/volume/object";
import { Refusal } from "../src/volume/refusal";
import { MIGRATIONS } from "../src/volume/schema";
import { closeSession, openSession } from "../src/volume/sessions";
import { ALL, DELETE, READ, WRITE } from "../src/volume/share";
import { addUsed, usedSpace, withinSize } from "../src/volume/usage";
import { open, posixRename, release, rename, setDelete, unlink, type OpenResult } from "../src/volume/volume";
import { connect, hello, toVolume, type TestClient } from "./client";

const NOW = 1_800_000_000_000_000_000n;

/** Runs `fn` against a new Volume's storage, which the object has already migrated. */
function inVolume<T>(fn: (sql: SqlStorage) => T): Promise<T> {
  const stub = env.VOLUMES.get(env.VOLUMES.newUniqueId());
  return runInDurableObject(stub, (_, state) => fn(state.storage.sql));
}

function toHex(bytes: Uint8Array): string {
  return Array.from(bytes, (b) => b.toString(16).padStart(2, "0")).join("");
}

/** A recorded chunk of `length` bytes, different for each `n`. */
function chunk(sql: SqlStorage, n: number, length: number): Extent {
  const sha256 = new Uint8Array(32);
  new DataView(sha256.buffer).setUint32(0, n);
  recordChunk(sql, toHex(sha256), length, NOW, true);
  return { sha256, length };
}

/** The sum of the live files' sizes, as the counter should hold it. */
function summed(sql: SqlStorage): number {
  return sql.exec<{ n: number }>("SELECT COALESCE(SUM(size), 0) AS n FROM inodes").one().n;
}

function openAt(sql: SqlStorage, session: string, path: string[], disposition = Disposition.OPEN_IF): OpenResult {
  return open(
    sql,
    { session, path, disposition, want: Want.FILE, attributes: 0, access: READ | WRITE | DELETE, share: ALL, posix: false },
    NOW,
  );
}

/** Commits one chunk of `length` bytes (none for 0) to an open file. */
function save(sql: SqlStorage, session: string, file: OpenResult, length: number, n = length): number {
  const extents = length === 0 ? [] : [chunk(sql, n, length)];
  const entry = commit(
    sql,
    { session, id: file.entry.id, handle: file.handle, baseGeneration: file.entry.generation, size: length, extents },
    NOW,
  );
  return entry.generation;
}

describe("Used space", () => {
  it("starts at 0, and the backfill sums the inodes' sizes", async () => {
    const result = await inVolume((sql) => {
      const fresh = usedSpace(sql);
      sql.exec("INSERT INTO inodes (type, size, btime_ns, mtime_ns, ctime_ns) VALUES (1, 300, 0, 0, 0), (1, 4000, 0, 0, 0)");
      sql.exec("DROP TABLE usage");
      const backfill = MIGRATIONS.at(-1);
      if (backfill === undefined) {
        throw new Error("no migrations");
      }
      backfill(sql);
      return { fresh, filled: usedSpace(sql) };
    });
    expect(result).toEqual({ fresh: 0, filled: 4300 });
  });

  it("follows every kind of size change, matching the inodes' sum", async () => {
    const steps = await inVolume((sql) => {
      const seen: Record<string, [number, number]> = {};
      const look = (step: string): void => {
        seen[step] = [usedSpace(sql), summed(sql)];
      };
      openSession(sql, { principal: "p", machine: "m" });
      const a = openAt(sql, "a", ["a"]);
      save(sql, "a", a, 1000);
      look("a Commit grows");
      const g = save(sql, "a", { ...a, entry: { ...a.entry, generation: 1 } }, 400, 1);
      look("a Commit shrinks");
      const lineage = lineageOf(sql, a.entry.id);
      if (keptGeneration(sql, lineage, a.entry.id, 1) === null) {
        throw new Error("Generation 1 isn't kept");
      }
      restore(
        sql,
        { session: "a", id: a.entry.id, handle: a.handle, baseGeneration: g, historyId: a.entry.id, fromId: a.entry.id, fromGeneration: 1 },
        NOW,
      );
      look("a restore");
      const over = openAt(sql, "a", ["a"], Disposition.OVERWRITE_IF);
      look("an overwrite at open");
      save(sql, "a", over, 700, 2);
      const b = openAt(sql, "b", ["b"]);
      save(sql, "b", b, 50, 3);
      release(sql, "b", b.handle, NOW);
      unlink(sql, { session: "x", folder: 1, name: "b", isFolder: false }, NOW);
      look("an unlink with no Handle");
      const c = openAt(sql, "c", ["c"]);
      save(sql, "c", c, 60, 4);
      unlink(sql, { session: "x", folder: 1, name: "c", isFolder: false }, NOW);
      look("an unlink with a Handle open");
      release(sql, "c", c.handle, NOW);
      look("its last Handle released");
      const d = openAt(sql, "d", ["d"]);
      save(sql, "d", d, 70, 5);
      setDelete(sql, { session: "d", id: d.entry.id, handle: d.handle, deletePending: true }, NOW);
      look("Delete pending");
      release(sql, "d", d.handle, NOW);
      look("Delete pending, released");
      release(sql, "a", a.handle, NOW);
      release(sql, "a", over.handle, NOW);
      const e = openAt(sql, "e", ["e"]);
      save(sql, "e", e, 80, 6);
      rename(sql, { session: "e", id: e.entry.id, handle: e.handle, to: ["a"], replace: true }, NOW);
      look("a rename replacing a file");
      const f = openAt(sql, "f", ["f"]);
      save(sql, "f", f, 90, 7);
      release(sql, "f", f.handle, NOW);
      openAt(sql, "f2", ["f2"]);
      posixRename(sql, { session: "x", folder: 1, name: "f", toFolder: 1, toName: "f2" }, NOW);
      look("a POSIX rename replacing a file");
      const h = openAt(sql, "s", ["h"]);
      save(sql, "s", h, 110, 8);
      unlink(sql, { session: "x", folder: 1, name: "h", isFolder: false }, NOW);
      closeSession(sql, "s", NOW);
      look("its Session closing");
      return seen;
    });
    for (const [step, [used, sum]] of Object.entries(steps)) {
      expect(used, step).toBe(sum);
    }
    expect(steps).toMatchObject({
      "a Commit grows": [1000, 1000],
      "a Commit shrinks": [400, 400],
      "a restore": [1000, 1000],
      "an overwrite at open": [0, 0],
      "an unlink with no Handle": [700, 700],
      "an unlink with a Handle open": [760, 760],
      "its last Handle released": [700, 700],
      "Delete pending": [770, 770],
      "Delete pending, released": [700, 700],
      "a rename replacing a file": [80, 80],
      "a POSIX rename replacing a file": [170, 170],
      "its Session closing": [170, 170],
    });
  });

  it("writes nothing for a change of nothing", async () => {
    const statements = await inVolume((sql) => {
      const seen: string[] = [];
      const spy = new Proxy(sql, {
        get(target, key): unknown {
          return key === "exec"
            ? (query: string, ...bindings: unknown[]) => {
                seen.push(query);
                return target.exec(query, ...bindings);
              }
            : Reflect.get(target, key);
        },
      });
      addUsed(spy, 0);
      addUsed(spy, 5);
      return seen.length;
    });
    expect(statements).toBe(1);
  });
});

describe("withinSize", () => {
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

  it.each([
    { what: "growth to the size", size: 1000, before: 0, delta: 1000, code: "none" },
    { what: "growth past the size", size: 1000, before: 0, delta: 1001, code: Code.NO_SPACE },
    { what: "growth over a size already passed", size: 1000, before: 2000, delta: 1, code: Code.NO_SPACE },
    { what: "a shrink that stays over the size", size: 1000, before: 2000, delta: -1, code: "none" },
    { what: "no change over the size", size: 1000, before: 2000, delta: 0, code: "none" },
    { what: "any growth without a size", size: null, before: 2000, delta: 1e12, code: "none" },
  ])("allows or refuses $what", async ({ size, before, delta, code }) => {
    const result = await inVolume((sql) => {
      addUsed(sql, before);
      return codeOf(() => {
        withinSize(sql, size, () => {
          addUsed(sql, delta);
        });
      });
    });
    expect(result).toBe(code);
  });
});

const stub = (id: string): DurableObjectStub<VolumeObject> => env.VOLUMES.get(env.VOLUMES.idFromName(id));

/** A Session on Volume `id`, with the Volume size `size` if given, after its Hello. */
async function session(id: string, size?: number): Promise<{ client: TestClient; hello: Reply }> {
  const client = await connect({}, toVolume(id, "Usage", size));
  return { client, hello: await client.call(hello()) };
}

/** Records chunks of the given lengths in Volume `id`, returning their extents. */
function chunksIn(id: string, lengths: readonly number[]): Promise<Extent[]> {
  return runInDurableObject(stub(id), (_, state) => lengths.map((length, n) => chunk(state.storage.sql, n + 1, length)));
}

/** Creates `name` and commits `extents` to it, returning the Commit's Reply. */
async function write(client: TestClient, name: string, extents: readonly Extent[]): Promise<Reply> {
  const opened = await client.call({
    case: "open",
    value: { path: [name], disposition: Disposition.OPEN_IF, access: { read: true, write: true }, share: { read: true, write: true, delete: true } },
  });
  if (opened.result.case !== "open") {
    throw new Error(`open: ${JSON.stringify(opened.result)}`);
  }
  const { entry, handle } = opened.result.value;
  return client.call({
    case: "commit",
    value: {
      id: entry?.id ?? 0n,
      handle,
      baseGeneration: entry?.generation ?? 0n,
      size: BigInt(extents.reduce((n, e) => n + e.length, 0)),
      extents: [...extents],
    },
  });
}

describe("a Volume with a size", () => {
  it("gives the size and Used space at Hello, and the Used space alone without one", async () => {
    const id = `usage-${crypto.randomUUID()}`;
    const sized = await session(id, 5000);
    const [extent] = await chunksIn(id, [1200]);
    await write(sized.client, "a", extent === undefined ? [] : [extent]);
    const unlimited = await session(id);
    expect(sized.hello.result).toMatchObject({ case: "hello", value: { size: 5000n, used: 0n } });
    expect(unlimited.hello.result.case).toBe("hello");
    expect(unlimited.hello.result.value).toMatchObject({ used: 1200n });
    expect(unlimited.hello.result.case === "hello" ? unlimited.hello.result.value.size : "no hello").toBeUndefined();
  });

  it("pushes Usage to every Session, the caller's too, each with its own size", async () => {
    const id = `usage-${crypto.randomUUID()}`;
    const writer = await session(id, 5000);
    const other = await session(id);
    const extents = await chunksIn(id, [1000, 500]);
    await write(writer.client, "a", extents);
    // A call after the push, so the other Session has had it.
    await other.client.call({ case: "readDir", value: { folder: 1n } });
    expect(writer.client.usage).toEqual([expect.objectContaining({ size: 5000n, used: 1500n })]);
    expect(other.client.usage).toHaveLength(1);
    expect(other.client.usage[0]?.used).toBe(1500n);
    expect(other.client.usage[0]?.size).toBeUndefined();
  });

  it("pushes no Usage for a call that leaves the Used space as it was", async () => {
    const id = `usage-${crypto.randomUUID()}`;
    const { client } = await session(id, 5000);
    await client.call({ case: "open", value: { path: ["empty"], disposition: Disposition.CREATE } });
    await client.call({ case: "readDir", value: { folder: 1n } });
    expect(client.usage).toEqual([]);
  });

  it("refuses a Commit past the size with CODE_NO_SPACE, leaving the file as it was", async () => {
    const id = `usage-${crypto.randomUUID()}`;
    const { client } = await session(id, 1000);
    const extents = await chunksIn(id, [600, 600]);
    const reply = await write(client, "big", extents);
    expect(reply.result).toMatchObject({ case: "error", value: { code: Code.NO_SPACE } });
    const looked = await client.call({ case: "lookup", value: { path: ["big"] } });
    expect(looked.result).toMatchObject({ case: "lookup", value: { entry: { size: 0n, generation: 0n } } });
    expect(await runInDurableObject(stub(id), (_, state) => usedSpace(state.storage.sql))).toBe(0);
    expect(client.usage).toEqual([]);
  });

  it("lets a Volume over its size shrink, and refuses it growth", async () => {
    const id = `usage-${crypto.randomUUID()}`;
    const before = await session(id);
    const [big, small, more] = await chunksIn(id, [3000, 2900, 200]);
    if (big === undefined || small === undefined || more === undefined) {
      throw new Error("missing chunks");
    }
    expect((await write(before.client, "a", [big])).result.case).toBe("commit");
    // The size is set below what's used, as a deploy might.
    const { client, hello: answer } = await session(id, 1000);
    expect(answer.result).toMatchObject({ case: "hello", value: { size: 1000n, used: 3000n } });
    // A shrink that leaves it over the size.
    expect((await write(client, "a", [small])).result.case).toBe("commit");
    expect((await write(client, "b", [more])).result).toMatchObject({ case: "error", value: { code: Code.NO_SPACE } });
    expect((await write(client, "a", [])).result.case).toBe("commit");
  });

  it("refuses a held Commit past the size once its chunk lands", async () => {
    const id = `usage-${crypto.randomUUID()}`;
    const { client } = await session(id, 1000);
    const bytes = new Uint8Array(2000);
    crypto.getRandomValues(bytes);
    const sha256 = new Uint8Array(await crypto.subtle.digest("SHA-256", bytes));
    const opened = await client.call({
      case: "open",
      value: { path: ["held"], disposition: Disposition.CREATE, access: { read: true, write: true }, share: { read: true, write: true, delete: true } },
    });
    if (opened.result.case !== "open") {
      throw new Error(`open: ${JSON.stringify(opened.result)}`);
    }
    const reply = client.call({
      case: "commit",
      value: {
        id: opened.result.value.entry?.id ?? 0n,
        handle: opened.result.value.handle,
        size: 2000n,
        extents: [{ sha256, length: 2000 }],
        awaitChunks: true,
      },
    });
    await stub(id).storeChunk(id, toHex(sha256), bytes.buffer);
    expect((await reply).result).toMatchObject({ case: "error", value: { code: Code.NO_SPACE } });
  });

  it("refuses a WebSocket whose size header is malformed", async () => {
    const response = await stub(`usage-${crypto.randomUUID()}`).fetch(
      new Request("https://volume.invalid/session", {
        headers: { Upgrade: "websocket", "X-FlareFS-Principal": "p", "X-FlareFS-Volume-Label": "L", "X-FlareFS-Volume-Size": "1e3" },
      }),
    );
    expect(response.status).toBe(400);
  });
});
