import { env } from "cloudflare:workers";
import { createExecutionContext, runInDurableObject, waitOnExecutionContext } from "cloudflare:test";
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from "vitest";
import { SEAL_OVERHEAD } from "../src/volume/cipher";
import { ChunkState, chunkKey, markLost, recordChunk, storeChunk } from "../src/volume/chunks";
import { missingChunks } from "../src/volume/content";
import { writeExtents } from "../src/volume/extents";
import { RUN_INTERVAL_NS } from "../src/volume/gc";
import type { VolumeObject } from "../src/volume/object";
import { MAX_LOST_PUSHED } from "../src/volume/sweep";
import worker from "../src/worker";
import { runAlarm } from "./alarm";
import { TEST_PRINCIPAL, connect, hello, restoreObjectVolumes, setObjectVolumes, type TestClient } from "./client";
import { cipherOf, sealOf, sealedKeyOf, uncache } from "./sealed";
import { devAuth } from "./key";

/** The dev account's key, issued before the tests. */
const AUTH: Record<string, string> = {};

beforeAll(async () => {
  Object.assign(AUTH, await devAuth());
});

const dev = (): DurableObjectStub<VolumeObject> => env.VOLUMES.get(env.VOLUMES.idFromName("dev"));

/** A request as the Worker receives it, which is how its fetch handler types it. */
const IncomingRequest = Request<unknown, IncomingRequestCfProperties>;

/** Sends a request to the Worker, and waits for what it does after responding, such as reporting a lost chunk. */
async function send(request: Request): Promise<Response> {
  const ctx = createExecutionContext();
  const response = await worker.fetch(new IncomingRequest(request), env, ctx);
  await waitOnExecutionContext(ctx);
  return response;
}

function chunkUrl(hash: string): string {
  return `https://flarefs.test/v1/volumes/dev/chunks/${hash}`;
}

function put(hash: string, body: Uint8Array<ArrayBuffer>): Promise<Response> {
  return send(
    new Request(chunkUrl(hash), {
      method: "PUT",
      body,
      headers: { ...AUTH, "Content-Length": String(body.byteLength) },
    }),
  );
}

function get(hash: string): Promise<Response> {
  return send(new Request(chunkUrl(hash), { headers: AUTH }));
}

function hashBytes(hash: string): ArrayBuffer {
  return Uint8Array.from(hash.match(/../g) ?? [], (h) => Number.parseInt(h, 16)).buffer;
}

function toHex(bytes: Uint8Array): string {
  return Array.from(bytes, (b) => b.toString(16).padStart(2, "0")).join("");
}

/** A chunk of random bytes, with its SHA-256. */
interface Chunk {
  readonly hash: string;
  readonly bytes: Uint8Array<ArrayBuffer>;
}

async function newChunk(length = 100): Promise<Chunk> {
  const bytes = crypto.getRandomValues(new Uint8Array(length));
  return { hash: toHex(new Uint8Array(await crypto.subtle.digest("SHA-256", bytes))), bytes };
}

/** The dev Volume's row for a chunk, if it has one. */
interface Row {
  readonly state: number;
  readonly encrypted: number;
  readonly lost: string | null;
}

function row(hash: string): Promise<Row | undefined> {
  return runInDurableObject(dev(), (_, state) =>
    state.storage.sql
      .exec<{ state: number; encrypted: number; lost: string | null }>(
        "SELECT state, encrypted, CAST(lost_ns AS TEXT) AS lost FROM chunks WHERE hash = ?",
        hashBytes(hash),
      )
      .toArray()[0],
  );
}

/** Uploads a chunk through the Worker, and returns it. */
async function stored(length = 100): Promise<Chunk> {
  const chunk = await newChunk(length);
  expect((await put(chunk.hash, chunk.bytes)).status).toBe(201);
  await uncache(chunk.hash);
  return chunk;
}

/** A time after anything a test stores, for a finding of a chunk lost to be up to date. */
function later(): bigint {
  return BigInt(Date.now() + 60_000) * 1_000_000n;
}

/** Marks the dev Volume's chunk lost, as a download or a listing would. */
function lose(hash: string): Promise<boolean> {
  return runInDurableObject(dev(), (_, state) => markLost(state.storage.sql, hash, 7n, later()));
}

/** `env.CHUNKS`, with some of its methods replaced; the cast is because R2Bucket has no smaller interface to implement. */
function bucketWith(overrides: Partial<Record<keyof R2Bucket, unknown>>): R2Bucket {
  return new Proxy(env.CHUNKS, {
    get(target, key): unknown {
      const override: unknown = Reflect.get(overrides, key);
      if (override !== undefined) {
        return override;
      }
      const value: unknown = Reflect.get(target, key);
      return typeof value === "function" ? value.bind(target) : value;
    },
  });
}

afterEach(() => {
  vi.restoreAllMocks();
});

describe("finding a chunk lost", () => {
  beforeEach(() => {
    vi.spyOn(console, "error").mockImplementation(() => undefined);
  });

  it("marks a live chunk lost when a download finds its object missing, writing the row once", async () => {
    const chunk = await stored();
    await env.CHUNKS.delete(await sealedKeyOf(chunk.hash));
    expect((await get(chunk.hash)).status).toBe(404);
    const first = await row(chunk.hash);
    expect(first).toMatchObject({ state: ChunkState.LIVE });
    expect(first?.lost).not.toBeNull();

    expect((await get(chunk.hash)).status).toBe(404);
    expect((await row(chunk.hash))?.lost).toBe(first?.lost);
  });

  it("marks a live chunk lost when a download finds its object fails its integrity check", async () => {
    const chunk = await stored();
    await env.CHUNKS.put(await sealedKeyOf(chunk.hash), new Uint8Array(chunk.bytes.byteLength + SEAL_OVERHEAD));
    const response = await get(chunk.hash);
    expect(response.status).toBe(500);
    expect((await row(chunk.hash))?.lost).not.toBeNull();
  });

  it("leaves alone a chunk the Volume has no row for, and one that's condemned", async () => {
    const unknown = await newChunk();
    expect((await get(unknown.hash)).status).toBe(404);
    expect(await row(unknown.hash)).toBeUndefined();

    const condemned = await stored();
    await runInDurableObject(dev(), (_, state) => {
      state.storage.sql.exec("UPDATE chunks SET state = ? WHERE hash = ?", ChunkState.CONDEMNED, hashBytes(condemned.hash));
    });
    await env.CHUNKS.delete(await sealedKeyOf(condemned.hash));
    expect((await get(condemned.hash)).status).toBe(404);
    expect((await row(condemned.hash))?.lost).toBeNull();
  });

  it("is told of a damaged chunk a file's download meets", async () => {
    const chunk = await stored();
    await env.CHUNKS.delete(await sealedKeyOf(chunk.hash));
    await dev().chunkLost(chunk.hash, Date.now() + 1);
    expect((await row(chunk.hash))?.lost).not.toBeNull();
    // A name that isn't a chunk's is ignored, as is a time that isn't one.
    await dev().chunkLost("not a hash", Date.now());
    await dev().chunkLost(chunk.hash, Number.NaN);
  });

  it("marks a chunk lost only if it was stored before the millisecond the look at R2 began", async () => {
    const chunk = await newChunk();
    const storedAt = BigInt(Date.now() - 60_000) * 1_000_000n;
    const marked = (lookedAt: bigint): Promise<boolean> =>
      runInDurableObject(dev(), (_, state) => markLost(state.storage.sql, chunk.hash, 7n, lookedAt));
    await runInDurableObject(dev(), (_, state) => {
      recordChunk(state.storage.sql, chunk.hash, chunk.bytes.byteLength, storedAt, true);
    });
    // Stored in the millisecond the look began: perhaps after it.
    expect(await marked(storedAt)).toBe(false);
    expect((await row(chunk.hash))?.lost).toBeNull();
    // Stored a millisecond before: a loss the look really found.
    expect(await marked(storedAt + 1_000_000n)).toBe(true);
    expect((await row(chunk.hash))?.lost).not.toBeNull();
  });

  it("ignores a download's report from before an upload stored the chunk", async () => {
    const chunk = await stored();
    await env.CHUNKS.delete(await sealedKeyOf(chunk.hash));
    await dev().chunkLost(chunk.hash, Date.now() - 60_000);
    expect((await row(chunk.hash))?.lost).toBeNull();

    // Nor, once it's lost and healed, a report from before the healing.
    await lose(chunk.hash);
    const began = Date.now() - 1_000;
    expect((await put(chunk.hash, chunk.bytes)).status).toBe(201);
    await dev().chunkLost(chunk.hash, began);
    expect((await row(chunk.hash))?.lost).toBeNull();
  });
});

describe("a lost chunk", () => {
  it("is listed as missing, so a client committing a file that uses it uploads it", async () => {
    const chunk = await stored();
    const healthy = await stored();
    await lose(chunk.hash);
    const missing = await runInDurableObject(dev(), (_, state) =>
      missingChunks(state.storage.sql, [new Uint8Array(hashBytes(chunk.hash)), new Uint8Array(hashBytes(healthy.hash))]),
    );
    expect(missing.map(toHex)).toEqual([chunk.hash]);
  });

  it("is stored afresh by an upload over its damaged object, and made live again", async () => {
    const chunk = await stored();
    const key = await sealedKeyOf(chunk.hash);
    await env.CHUNKS.put(key, new Uint8Array(chunk.bytes.byteLength + SEAL_OVERHEAD));
    await lose(chunk.hash);
    expect((await put(chunk.hash, chunk.bytes)).status).toBe(201);
    expect(await row(chunk.hash)).toEqual({ state: ChunkState.LIVE, encrypted: 1, lost: null });
    // The healing upload cached the chunk, so the download reads R2 only without it.
    await uncache(chunk.hash);
    const response = await get(chunk.hash);
    expect(response.status).toBe(200);
    expect(new Uint8Array(await response.arrayBuffer())).toEqual(chunk.bytes);
  });

  it("is written by an upload when its object is missing", async () => {
    const chunk = await stored();
    await env.CHUNKS.delete(await sealedKeyOf(chunk.hash));
    await lose(chunk.hash);
    expect((await put(chunk.hash, chunk.bytes)).status).toBe(201);
    expect((await row(chunk.hash))?.lost).toBeNull();
    await uncache(chunk.hash);
    expect(new Uint8Array(await (await get(chunk.hash)).arrayBuffer())).toEqual(chunk.bytes);
  });

  it("stored in plaintext is sealed under its keyed name when it's healed", async () => {
    const chunk = await newChunk();
    await runInDurableObject(dev(), (_, state) => {
      recordChunk(state.storage.sql, chunk.hash, chunk.bytes.byteLength, 1n, false);
      markLost(state.storage.sql, chunk.hash, 7n, later());
    });
    expect((await put(chunk.hash, chunk.bytes)).status).toBe(201);
    expect(await row(chunk.hash)).toEqual({ state: ChunkState.LIVE, encrypted: 1, lost: null });
    expect(await env.CHUNKS.head(await sealedKeyOf(chunk.hash))).not.toBeNull();
    expect(await env.CHUNKS.head(chunkKey("dev", chunk.hash))).toBeNull();
  });

  it("is made live again by an upload that writes its missing object while it's found lost", async () => {
    const chunk = await stored();
    await env.CHUNKS.delete(await sealedKeyOf(chunk.hash));
    const healed = (): Promise<number> =>
      runInDurableObject(dev(), (_, state) => state.storage.sql.exec<{ healed: number }>("SELECT healed FROM gc").one().healed);
    const before = await healed();
    const result = await runInDurableObject(dev(), async (_, state) => {
      const { sql } = state.storage;
      // A download finds it lost while the upload's put is out.
      const losing = bucketWith({
        put: (key: string, value: ArrayBuffer, options?: R2PutOptions) => {
          markLost(sql, chunk.hash, 7n, later());
          return env.CHUNKS.put(key, value, options);
        },
      });
      return storeChunk(losing, sql, await cipherOf(), "dev", chunk.hash, await sealOf(await cipherOf(), chunk), () => later());
    });
    expect(result).toBe("created");
    expect((await row(chunk.hash))?.lost).toBeNull();
    expect(await healed()).toBe(before + 1);
  });

  it("stays lost when the bucket lock refuses the write, for a later upload", async () => {
    const chunk = await stored();
    await lose(chunk.hash);
    const locked = bucketWith({
      put: () => Promise.reject(new Error("put: Object is locked by a bucket policy (10069)")),
    });
    await expect(
      runInDurableObject(dev(), async (instance, state) =>
        storeChunk(
          locked,
          state.storage.sql,
          await cipherOf(),
          "dev",
          chunk.hash,
          await sealOf(await cipherOf(), chunk),
          () => 9n,
        ),
      ),
    ).rejects.toThrow(/bucket lock/);
    expect((await row(chunk.hash))?.lost).not.toBeNull();
  });

  it("isn't stored afresh once healthy: an upload never overwrites a chunk that isn't lost", async () => {
    const chunk = await stored();
    const key = await sealedKeyOf(chunk.hash);
    const damaged = new Uint8Array(chunk.bytes.byteLength + SEAL_OVERHEAD).fill(7);
    await env.CHUNKS.put(key, damaged);
    expect((await put(chunk.hash, chunk.bytes)).status).toBe(200);
    const object = await env.CHUNKS.get(key);
    expect(new Uint8Array((await object?.arrayBuffer()) ?? new ArrayBuffer(0))).toEqual(damaged);
  });

  it("is still found lost by a download after an upload that finds its damaged object, which caches nothing", async () => {
    const chunk = await stored();
    await env.CHUNKS.put(await sealedKeyOf(chunk.hash), new Uint8Array(chunk.bytes.byteLength + SEAL_OVERHEAD).fill(7));
    expect((await put(chunk.hash, chunk.bytes)).status).toBe(200);
    expect((await get(chunk.hash)).status).toBe(500);
    expect((await row(chunk.hash))?.lost).not.toBeNull();
  });
});

describe("asking Sessions to heal lost chunks", () => {
  let clients: TestClient[] = [];

  beforeEach(async () => {
    // Each test starts with no chunks, and lets the next call start a run.
    await runInDurableObject(dev(), (_, state) => {
      const { sql } = state.storage;
      sql.exec("DELETE FROM chunks");
      sql.exec("DELETE FROM generations");
      sql.exec("UPDATE gc SET healed = 0");
    });
  });

  afterEach(() => {
    for (const client of clients) {
      client.close();
    }
    clients = [];
  });

  async function session(): Promise<TestClient> {
    const client = await connect();
    await client.call(hello());
    clients.push(client);
    return client;
  }

  let nextFile = 1000;

  /**
   * Gives the dev Volume `n` chunks a file references, and returns their
   * hashes: uploaded, or if `lost`, rows without an object, marked lost.
   */
  async function referenced(n: number, lost: boolean): Promise<string[]> {
    const hashes: string[] = [];
    for (let i = 0; i < n; i++) {
      hashes.push(lost ? (await newChunk()).hash : (await stored()).hash);
    }
    const ino = nextFile++;
    return runInDurableObject(dev(), (_, state) => {
      const { sql } = state.storage;
      if (lost) {
        for (const hash of hashes) {
          recordChunk(sql, hash, 100, 1n, true);
          markLost(sql, hash, 7n, later());
        }
      }
      writeExtents(
        sql,
        ino,
        1,
        hashes.map((hash) => ({ sha256: new Uint8Array(hashBytes(hash)), length: 100 })),
      );
      return hashes;
    });
  }

  /** Runs a whole garbage collection run in the dev Volume's alarms, and returns its logged report. */
  async function run(): Promise<Record<string, unknown>> {
    const log = vi.spyOn(console, "log").mockImplementation(() => undefined);
    await runInDurableObject(dev(), (_, state) => {
      state.storage.sql.exec(
        "UPDATE gc SET finished_ns = CAST(? AS INTEGER), started_ns = NULL",
        (BigInt(Date.now()) * 1_000_000n - RUN_INTERVAL_NS - 1n).toString(),
      );
    });
    await dev().download(1);
    while (await runAlarm(dev())) {
      // Each runs a batch.
    }
    const report: unknown = log.mock.calls.map((call): unknown => call[0]).find(
      (entry: unknown) => typeof entry === "object" && entry !== null && Reflect.get(entry, "message") === "garbage collection",
    );
    log.mockRestore();
    if (typeof report !== "object" || report === null) {
      throw new Error("the run logged no report");
    }
    return report as Record<string, unknown>;
  }

  it("sends every Session the lost chunks after a run, and counts them in its report", async () => {
    vi.spyOn(console, "error").mockImplementation(() => undefined);
    const a = await session();
    const b = await session();
    const lost = await referenced(3, true);
    await referenced(2, false);
    const report = await run();
    expect(report).toMatchObject({ lost: 3, healed: 0 });
    // A call after the run, so the push has arrived.
    await a.call(hello());
    await b.call(hello());
    for (const client of [a, b]) {
      expect(client.lost).toHaveLength(1);
      expect(client.lost[0]?.map(toHex).sort()).toEqual([...lost].sort());
    }
  });

  it("doesn't send them to a Viewer, who can't upload, and could read an old one by its hash (ADR 0053)", async () => {
    vi.spyOn(console, "error").mockImplementation(() => undefined);
    const a = await session();
    await referenced(1, true);
    setObjectVolumes([{ id: "dev", label: "FlareFS dev", users: ["*"], viewers: [TEST_PRINCIPAL] }]);
    try {
      expect(await run()).toMatchObject({ lost: 1 });
      await a.call(hello());
      expect(a.lost).toEqual([]);
    } finally {
      restoreObjectVolumes();
    }
    await run();
    await a.call(hello());
    expect(a.lost).toHaveLength(1);
  });

  it("sends nothing after a run that finds no chunk lost", async () => {
    vi.spyOn(console, "error").mockImplementation(() => undefined);
    const a = await session();
    await referenced(2, false);
    expect(await run()).toMatchObject({ lost: 0 });
    await a.call(hello());
    expect(a.lost).toEqual([]);
  });

  it("sends nothing when more chunks are lost than it lists, and logs that a restore is needed", async () => {
    const error = vi.spyOn(console, "error").mockImplementation(() => undefined);
    const a = await session();
    await referenced(MAX_LOST_PUSHED + 1, true);
    expect(await run()).toMatchObject({ lost: MAX_LOST_PUSHED + 1 });
    await a.call(hello());
    expect(a.lost).toEqual([]);
    expect(error).toHaveBeenCalledWith(expect.objectContaining({ lost: MAX_LOST_PUSHED + 1, limit: MAX_LOST_PUSHED }));
  });

  it("counts the chunks healed since the last run in the next run's report", async () => {
    vi.spyOn(console, "error").mockImplementation(() => undefined);
    const chunk = await stored();
    const ino = nextFile++;
    await runInDurableObject(dev(), (_, state) => {
      writeExtents(state.storage.sql, ino, 1, [{ sha256: new Uint8Array(hashBytes(chunk.hash)), length: chunk.bytes.byteLength }]);
    });
    await lose(chunk.hash);
    expect((await put(chunk.hash, chunk.bytes)).status).toBe(201);
    expect(await run()).toMatchObject({ lost: 0, healed: 1 });
    expect(await run()).toMatchObject({ healed: 0 });
  });
});
