import { env } from "cloudflare:workers";
import { createExecutionContext, runInDurableObject, waitOnExecutionContext } from "cloudflare:test";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { LostChunk, LostChunksPage } from "../src/repair";
import { SEAL_OVERHEAD } from "../src/volume/cipher";
import { ChunkState, MAX_CHUNK_LENGTH, markLost, recordChunk, repairChunk, storeChunk, type Repaired } from "../src/volume/chunks";
import type { VolumeObject } from "../src/volume/object";
import { LOST_PAGE, lostPage } from "../src/volume/sweep";
import worker from "../src/worker";
import { devAuth } from "./key";
import { cipherOf, sealOf, sealedKeyOf } from "./sealed";
import { TEST_ADMIN_TOKEN } from "./token";

const LOST_URL = "https://flarefs.test/v1/admin/volumes/dev/lost-chunks";
const ADMIN = { Authorization: `Bearer ${TEST_ADMIN_TOKEN}` };

const dev = (): DurableObjectStub<VolumeObject> => env.VOLUMES.get(env.VOLUMES.idFromName("dev"));

/** A request as the Worker receives it, which is how its fetch handler types it. */
const IncomingRequest = Request<unknown, IncomingRequestCfProperties>;

async function send(url: string, init: RequestInit = {}): Promise<Response> {
  const ctx = createExecutionContext();
  const response = await worker.fetch(new IncomingRequest(new Request(url, { headers: ADMIN, ...init })), env, ctx);
  await waitOnExecutionContext(ctx);
  return response;
}

async function list(cursor?: string): Promise<LostChunksPage> {
  const response = await send(cursor === undefined ? LOST_URL : `${LOST_URL}?cursor=${cursor}`);
  expect(response.status).toBe(200);
  expect(response.headers.get("Cache-Control")).toBe("no-store");
  // The Worker answers with a LostChunksPage; the tests check its fields.
  return response.json<LostChunksPage>();
}

function put(ref: string, body: Uint8Array<ArrayBuffer>): Promise<Response> {
  return send(`${LOST_URL}/${ref}`, { method: "PUT", body, headers: { ...ADMIN, "Content-Length": String(body.byteLength) } });
}

/** A chunk, and the bytes a Backup holds for it. */
interface Chunk {
  readonly hash: string;
  readonly bytes: Uint8Array<ArrayBuffer>;
  readonly sealed: Uint8Array<ArrayBuffer>;
  readonly name: string;
}

async function newChunk(length = 100): Promise<Chunk> {
  const bytes = new Uint8Array(length);
  crypto.getRandomValues(bytes.subarray(0, 65_536));
  const hash = new Uint8Array(await crypto.subtle.digest("SHA-256", bytes)).toHex();
  const cipher = await cipherOf();
  return { hash, bytes, sealed: await cipher.seal(hash, bytes.buffer), name: await cipher.name(hash) };
}

/** A time after anything a test stores, for a finding of a chunk lost to be up to date. */
const later = (): bigint => BigInt(Date.now() + 60_000) * 1_000_000n;

/** Records `chunk` as lost since `at`, without an object. */
async function lose(chunk: Pick<Chunk, "hash" | "bytes">, at = 7n): Promise<void> {
  await runInDurableObject(dev(), (_, state) => {
    recordChunk(state.storage.sql, chunk.hash, chunk.bytes.byteLength, 1n, true);
    expect(markLost(state.storage.sql, chunk.hash, at, later())).toBe(true);
  });
}

async function lostChunk(length?: number): Promise<Chunk> {
  const chunk = await newChunk(length);
  await lose(chunk);
  return chunk;
}

/** What the listing gives for `chunk`. */
async function listed(chunk: Chunk): Promise<LostChunk> {
  const found = (await list()).chunks.find((c) => c.name === chunk.name);
  if (found === undefined) {
    throw new Error("the chunk isn't listed as lost");
  }
  return found;
}

/** Everything the Volume's row for `chunk` holds. */
function row(chunk: Chunk): Promise<Record<string, unknown> | undefined> {
  return runInDurableObject(dev(), (_, state) =>
    state.storage.sql
      .exec(
        `SELECT len, state, encrypted, CAST(first_seen AS TEXT) AS first_seen, CAST(lost_ns AS TEXT) AS lost, CAST(stored_ns AS TEXT) AS stored
         FROM chunks WHERE hash = ?`,
        Uint8Array.fromHex(chunk.hash).buffer,
      )
      .toArray()[0],
  );
}

async function object(chunk: Chunk): Promise<Uint8Array | null> {
  const found = await env.CHUNKS.get(await sealedKeyOf(chunk.hash));
  return found === null ? null : new Uint8Array(await found.arrayBuffer());
}

/** Repairs `chunk` in the dev Volume's object, with `put` in place of the bucket's. */
function repairWith(chunk: Chunk, put: (key: string, value: ArrayBuffer, options?: R2PutOptions) => Promise<unknown>): Promise<Repaired> {
  const bucket = new Proxy(env.CHUNKS, {
    get: (target, key): unknown => {
      const value: unknown = key === "put" ? put : Reflect.get(target, key);
      return typeof value === "function" ? value.bind(target) : value;
    },
  });
  return runInDurableObject(dev(), async (_, state) =>
    repairChunk(bucket, state.storage.sql, await cipherOf(), "dev", chunk.hash, chunk.sealed.buffer, later),
  );
}

beforeEach(async () => {
  await runInDurableObject(dev(), (_, state) => {
    state.storage.sql.exec("DELETE FROM chunks");
  });
});

afterEach(() => {
  vi.restoreAllMocks();
});

describe("the repair routes", () => {
  it.each([
    { name: "no token", headers: async () => Promise.resolve({}) },
    { name: "a client's key", headers: devAuth },
    { name: "a wrong token", headers: async () => Promise.resolve({ Authorization: "Bearer not-the-admin-token-0123456789abcdef" }) },
  ])("refuse $name", async ({ headers }) => {
    const chunk = await lostChunk();
    const { ref } = await listed(chunk);
    const auth = await headers();
    expect((await send(LOST_URL, { headers: auth })).status).toBe(401);
    const response = await send(`${LOST_URL}/${ref}`, {
      method: "PUT",
      body: chunk.sealed,
      headers: { ...auth, "Content-Length": String(chunk.sealed.byteLength) },
    });
    expect(response.status).toBe(401);
    expect(await object(chunk)).toBeNull();
  });

  it("take only their own methods, and Volumes that exist", async () => {
    const listing = await send(LOST_URL, { method: "POST" });
    expect([listing.status, listing.headers.get("Allow")]).toEqual([405, "GET"]);
    const repair = await send(`${LOST_URL}/ref`);
    expect([repair.status, repair.headers.get("Allow")]).toEqual([405, "PUT"]);
    expect((await send("https://flarefs.test/v1/admin/volumes/nope/lost-chunks")).status).toBe(404);
  });
});

describe("listing lost chunks", () => {
  it("names each live, lost chunk by its keyed name, with the Volume's key, and never its SHA-256", async () => {
    const chunk = await lostChunk();
    const healthy = await newChunk();
    const condemned = await lostChunk();
    await runInDurableObject(dev(), (_, state) => {
      recordChunk(state.storage.sql, healthy.hash, 100, 1n, true);
      state.storage.sql.exec("UPDATE chunks SET state = ? WHERE hash = ?", ChunkState.CONDEMNED, Uint8Array.fromHex(condemned.hash).buffer);
    });
    const page = await list();
    expect(page).toMatchObject({ key: (await cipherOf()).id, next: null });
    expect(page.chunks.map((c) => c.name)).toEqual([chunk.name]);
    expect(JSON.stringify(page)).not.toContain(chunk.hash);
  });

  it("pages past 1,000 chunks, though those of a page are repaired before the next is read", async () => {
    const extra = 5;
    await runInDurableObject(dev(), (_, state) => {
      for (let i = 0; i < LOST_PAGE + extra; i++) {
        const hash = crypto.getRandomValues(new Uint8Array(32)).toHex();
        recordChunk(state.storage.sql, hash, 100, 1n, true);
        // Many found lost at once, and some apart, past what a number holds exactly.
        markLost(state.storage.sql, hash, 1_800_000_000_000_000_000n + BigInt(i % 3), later());
      }
    });
    const first = await list();
    expect(first.chunks).toHaveLength(LOST_PAGE);
    await runInDurableObject(dev(), (_, state) => {
      for (const hash of lostPage(state.storage.sql, null).chunks) {
        state.storage.sql.exec("UPDATE chunks SET lost_ns = NULL WHERE hash = ?", Uint8Array.fromHex(hash).buffer);
      }
    });
    const second = await list(first.next ?? "");
    expect(second.chunks).toHaveLength(extra);
    expect(second.next).toBeNull();
    expect(new Set([...first.chunks, ...second.chunks].map((c) => c.name)).size).toBe(LOST_PAGE + extra);
  });

  it("reads no healthy chunk's row", async () => {
    const plan = await runInDurableObject(dev(), (_, state) => {
      const exec = vi.spyOn(state.storage.sql, "exec");
      lostPage(state.storage.sql, null);
      const call: unknown[] = exec.mock.calls[0] ?? [];
      const [query, ...bindings] = call;
      exec.mockRestore();
      return state.storage.sql.exec<{ detail: string }>(`EXPLAIN QUERY PLAN ${String(query)}`, ...bindings).toArray().map((r) => r.detail);
    });
    expect(plan).toEqual([expect.stringContaining("USING INDEX chunks_lost")]);
  });

  it("refuses a cursor it didn't give, such as a chunk's ref", async () => {
    const { ref } = await listed(await lostChunk());
    for (const cursor of ["", "nope", ref]) {
      expect((await send(`${LOST_URL}?cursor=${cursor}`)).status).toBe(400);
    }
  });
});

describe("repairing a lost chunk", () => {
  it.each([
    { name: "whose object is gone", damaged: false, length: 100 },
    { name: "whose object is damaged", damaged: true, length: 100 },
    { name: "larger than an upload may be, from before ADR 0016", damaged: false, length: MAX_CHUNK_LENGTH },
  ])("stores one $name as the Backup holds it, and makes it live", async ({ damaged, length }) => {
    const log = vi.spyOn(console, "log").mockImplementation(() => undefined);
    const chunk = await lostChunk(length);
    if (damaged) {
      await env.CHUNKS.put(await sealedKeyOf(chunk.hash), new Uint8Array(length + SEAL_OVERHEAD));
    }
    expect((await put((await listed(chunk)).ref, chunk.sealed)).status).toBe(201);
    expect(await object(chunk)).toEqual(chunk.sealed);
    expect(await row(chunk)).toMatchObject({ len: length, state: ChunkState.LIVE, encrypted: 1, first_seen: "1", lost: null });
    expect(log.mock.calls).toEqual([[{ message: "repaired a lost chunk", volume: "dev", chunk: chunk.name, bytes: length + SEAL_OVERHEAD }]]);
    expect((await list()).chunks).toEqual([]);

    const response = await send(`https://flarefs.test/v1/volumes/dev/chunks/${chunk.hash}`, { headers: await devAuth() });
    expect(new Uint8Array(await response.arrayBuffer())).toEqual(chunk.bytes);
    // A Backup reads each chunk's checksum from R2.
    expect((await env.CHUNKS.head(await sealedKeyOf(chunk.hash)))?.checksums.sha256).toEqual(await crypto.subtle.digest("SHA-256", chunk.sealed));
  });

  it("refuses one that isn't lost, leaving its object and row", async () => {
    const chunk = await lostChunk();
    const { ref } = await listed(chunk);
    // A client heals it first, with a seal of its own.
    await runInDurableObject(dev(), async (_, state) =>
      storeChunk(env.CHUNKS, state.storage.sql, await cipherOf(), "dev", chunk.hash, await sealOf(await cipherOf(), chunk), () => 9n),
    );
    const before = [await object(chunk), await row(chunk)];
    expect((await put(ref, chunk.sealed)).status).toBe(409);
    expect([await object(chunk), await row(chunk)]).toEqual(before);
    expect(before[0]).not.toEqual(chunk.sealed);
  });

  it("refuses a body that isn't the chunk, leaving its object and row", async () => {
    const chunk = await lostChunk();
    const damaged = new Uint8Array(100 + SEAL_OVERHEAD).fill(7);
    await env.CHUNKS.put(await sealedKeyOf(chunk.hash), damaged);
    const { ref } = await listed(chunk);
    const before = await row(chunk);
    const flipped = chunk.sealed.slice();
    flipped[50] = (flipped[50] ?? 0) ^ 1;
    const wrong = await (await cipherOf()).seal(chunk.hash, (await newChunk()).bytes.buffer);
    for (const body of [
      flipped, // doesn't open
      chunk.sealed.slice(0, 60),
      new Uint8Array(0),
      (await newChunk()).sealed, // another chunk
      wrong, // opens, but to the wrong content
    ]) {
      expect((await put(ref, body)).status).toBe(422);
    }
    expect(await object(chunk)).toEqual(damaged);
    expect(await row(chunk)).toEqual(before);
  });

  it("refuses a ref it didn't give, and a body no sealed chunk is as long as", async () => {
    const chunk = await lostChunk();
    const page = await list();
    expect((await put("nope", chunk.sealed)).status).toBe(400);
    expect((await put(chunk.hash, chunk.sealed)).status).toBe(400);
    expect((await put(page.chunks[0]?.ref ?? "", new Uint8Array(MAX_CHUNK_LENGTH + SEAL_OVERHEAD + 1))).status).toBe(413);
    expect(await object(chunk)).toBeNull();
  });

  it("leaves one the bucket lock holds as it was, and says so", async () => {
    const chunk = await lostChunk();
    const before = await row(chunk);
    expect(await repairWith(chunk, () => Promise.reject(new Error("put: Object is locked by a bucket policy (10069)")))).toBe("locked");
    expect(await row(chunk)).toEqual(before);

    const { ref } = await listed(chunk);
    const refused = vi.spyOn(env.CHUNKS, "put").mockRejectedValue(new Error("put: Object is locked by a bucket policy (10069)"));
    const response = await put(ref, chunk.sealed);
    refused.mockRestore();
    expect(response.status).toBe(423);
    expect(await row(chunk)).toEqual(before);
    expect(await object(chunk)).toBeNull();
  });

  it("makes one live whose whole object the bucket lock keeps, such as after a repair stopped before recording it", async () => {
    const chunk = await lostChunk();
    // Another seal of the same chunk, as a client's upload makes.
    const kept = await (await cipherOf()).seal(chunk.hash, chunk.bytes.buffer);
    await env.CHUNKS.put(await sealedKeyOf(chunk.hash), kept);
    expect(await repairWith(chunk, () => Promise.reject(new Error("put: Object is locked by a bucket policy (10069)")))).toBe("repaired");
    expect(await row(chunk)).toMatchObject({ state: ChunkState.LIVE, lost: null });
    expect(await object(chunk)).toEqual(kept);
  });

  it("leaves one lost whose object the bucket lock keeps damaged", async () => {
    const chunk = await lostChunk();
    const damaged = chunk.sealed.slice();
    damaged[50] = (damaged[50] ?? 0) ^ 1;
    await env.CHUNKS.put(await sealedKeyOf(chunk.hash), damaged);
    const before = await row(chunk);
    expect(await repairWith(chunk, () => Promise.reject(new Error("put: Object is locked by a bucket policy (10069)")))).toBe("locked");
    expect(await row(chunk)).toEqual(before);
    expect(await object(chunk)).toEqual(damaged);
  });

  it("says one isn't lost if a client heals it while the put is out, and the bucket lock then refuses the put", async () => {
    const chunk = await lostChunk();
    const result = await runInDurableObject(dev(), async (_, state) => {
      const { sql } = state.storage;
      const healing = new Proxy(env.CHUNKS, {
        get: (target, key): unknown => {
          const value: unknown = Reflect.get(target, key);
          if (key !== "put") {
            return typeof value === "function" ? value.bind(target) : value;
          }
          return async (): Promise<never> => {
            await storeChunk(env.CHUNKS, sql, await cipherOf(), "dev", chunk.hash, await sealOf(await cipherOf(), chunk), later);
            throw new Error("put: Object is locked by a bucket policy (10069)");
          };
        },
      });
      return repairChunk(healing, sql, await cipherOf(), "dev", chunk.hash, chunk.sealed.buffer, later);
    });
    expect(result).toBe("not lost");
    expect(await row(chunk)).toMatchObject({ lost: null });
  });

  it("leaves it lost when R2 fails, to be tried again", async () => {
    const chunk = await lostChunk();
    await expect(repairWith(chunk, () => Promise.reject(new Error("R2 is down")))).rejects.toThrow("R2 is down");
    expect(await row(chunk)).toMatchObject({ lost: "7" });
  });

  it("records nothing if garbage collection deletes its row while the put is out", async () => {
    const chunk = await lostChunk();
    const result = await runInDurableObject(dev(), async (_, state) => {
      const { sql } = state.storage;
      const deleting = new Proxy(env.CHUNKS, {
        get: () => (): Promise<null> => {
          sql.exec("DELETE FROM chunks WHERE hash = ?", Uint8Array.fromHex(chunk.hash).buffer);
          return Promise.resolve(null);
        },
      });
      return repairChunk(deleting, sql, await cipherOf(), "dev", chunk.hash, chunk.sealed.buffer, later);
    });
    expect(result).toBe("not lost");
    expect(await row(chunk)).toBeUndefined();
  });
});
