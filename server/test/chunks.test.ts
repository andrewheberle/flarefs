import { env } from "cloudflare:workers";
import { createExecutionContext, evictDurableObject, runInDurableObject, waitOnExecutionContext } from "cloudflare:test";
import { afterEach, beforeAll, describe, expect, it, vi } from "vitest";
import { CACHE_STATUS_HEADER, CHUNK_STATUS_HEADER, serveChunk } from "../src/chunks";
import { keyring } from "../src/keyring";
import { SEAL_OVERHEAD } from "../src/volume/cipher";
import type { VolumeObject } from "../src/volume/object";
import { ChunkState, MAX_CHUNK_LENGTH, MAX_UPLOAD_LENGTH, chunkKey, recordChunk, storeChunk } from "../src/volume/chunks";
import worker from "../src/worker";
import { lockBucket, lockedError } from "./lock";
import { cacheKeyOf, cipherOf, sealOf, sealedKeyOf, uncache } from "./sealed";
import { devAuth } from "./key";

/** The dev account's key, issued before the tests. */
const AUTH: Record<string, string> = {};

beforeAll(async () => {
  Object.assign(AUTH, await devAuth());
});

const dev = (): DurableObjectStub<VolumeObject> => env.VOLUMES.get(env.VOLUMES.idFromName("dev"));

/** Random bytes, so each test's chunks are its own. */
function randomBytes(length: number): Uint8Array<ArrayBuffer> {
  const bytes = new Uint8Array(length);
  // getRandomValues fills at most 65,536 bytes a call.
  for (let i = 0; i < length; i += 65_536) {
    crypto.getRandomValues(bytes.subarray(i, Math.min(i + 65_536, length)));
  }
  return bytes;
}

async function sha256(bytes: Uint8Array<ArrayBuffer>): Promise<string> {
  const digest = new Uint8Array(await crypto.subtle.digest("SHA-256", bytes));
  return Array.from(digest, (b) => b.toString(16).padStart(2, "0")).join("");
}

function chunkUrl(hash: string, volume = "dev"): string {
  return `https://flarefs.test/v1/volumes/${volume}/chunks/${hash}`;
}

/** A request as the Worker receives it, which is how its fetch handler types it. */
const IncomingRequest = Request<unknown, IncomingRequestCfProperties>;

/** Sends a request to the Worker, and waits for what it does after responding, such as filling the cache. */
async function send(request: Request): Promise<Response> {
  const ctx = createExecutionContext();
  const response = await worker.fetch(new IncomingRequest(request), env, ctx);
  await waitOnExecutionContext(ctx);
  return response;
}

/**
 * Uploads a chunk. A request made here has no Content-Length unless it's set,
 * where one over HTTP gets it from the client, so it's set for bytes.
 */
function put(hash: string, body: Uint8Array<ArrayBuffer> | ReadableStream<Uint8Array>): Promise<Response> {
  const headers: Record<string, string> = { ...AUTH };
  if (body instanceof Uint8Array) {
    headers["Content-Length"] = String(body.byteLength);
  }
  return send(new Request(chunkUrl(hash), { method: "PUT", body, headers }));
}

function get(hash: string, headers: Record<string, string> = AUTH): Promise<Response> {
  return send(new Request(chunkUrl(hash), { headers }));
}

/** A dev Volume `chunks` row. */
interface ChunkRow {
  readonly len: number;
  readonly first_seen: number;
  readonly state: number;
  readonly unreferenced_since: number | null;
  readonly encrypted: number;
}

/** Decodes a chunk's name to the bytes its row is keyed by. */
function hashBytes(hash: string): ArrayBuffer {
  return Uint8Array.from(hash.match(/../g) ?? [], (h) => Number.parseInt(h, 16)).buffer;
}

/** The dev Volume's `chunks` row for `hash`, if it has one. */
function chunkRow(hash: string): Promise<ChunkRow | undefined> {
  return runInDurableObject(dev(), (_, state) =>
    state.storage.sql
      .exec<{ len: number; first_seen: number; state: number; unreferenced_since: number | null; encrypted: number }>(
        "SELECT len, first_seen, state, unreferenced_since, encrypted FROM chunks WHERE hash = ?",
        hashBytes(hash),
      )
      .toArray()[0],
  );
}

/**
 * Gives the dev Volume's chunk `hash` a row in `state`, as garbage collection
 * will (ADR 0022), as a sealed chunk unless `encrypted` is false.
 */
function setRow(hash: string, length: number, state: ChunkState, encrypted = true): Promise<void> {
  return runInDurableObject(dev(), (_, ctx) => {
    recordChunk(ctx.storage.sql, hash, length, 1_000n, encrypted);
    ctx.storage.sql.exec("UPDATE chunks SET state = ?, unreferenced_since = 3000 WHERE hash = ?", state, hashBytes(hash));
  });
}

describe("the chunk endpoints", () => {
  it("round-trips a chunk, and records it with the Volume", async () => {
    const bytes = randomBytes(1000);
    const hash = await sha256(bytes);

    const stored = await put(hash, bytes);
    expect(stored.status).toBe(201);
    expect(await chunkRow(hash)).toMatchObject({ len: 1000, encrypted: 1 });

    const fetched = await get(hash);
    expect(fetched.status).toBe(200);
    expect(fetched.headers.get("Cache-Control")).toBe("no-store");
    expect(new Uint8Array(await fetched.arrayBuffer())).toEqual(bytes);
  });

  it("accepts a chunk of 1 MiB", async () => {
    const bytes = randomBytes(MAX_UPLOAD_LENGTH);
    const response = await put(await sha256(bytes), bytes);
    expect(response.status).toBe(201);
  });

  it("answers a second upload of a chunk with 200, without rewriting it", async () => {
    const bytes = randomBytes(64);
    const hash = await sha256(bytes);
    expect((await put(hash, bytes)).status).toBe(201);
    const key = await sealedKeyOf(hash);
    const first = await env.CHUNKS.head(key);
    const row = await chunkRow(hash);

    expect((await put(hash, bytes)).status).toBe(200);
    const second = await env.CHUNKS.head(key);
    expect(second?.uploaded).toEqual(first?.uploaded);
    expect(await chunkRow(hash)).toEqual(row);
  });

  it("records a chunk that R2 already had sealed without a row, with its plaintext's length", async () => {
    // As if the object stored it and then failed to record it.
    const bytes = randomBytes(300);
    const hash = await sha256(bytes);
    await env.CHUNKS.put(await sealedKeyOf(hash), await (await cipherOf()).seal(hash, bytes.buffer));
    expect(await chunkRow(hash)).toBeUndefined();

    expect((await put(hash, bytes)).status).toBe(200);
    expect(await chunkRow(hash)).toMatchObject({ len: 300, encrypted: 1 });
    expect(await caches.default.match(await cacheKeyOf(hash))).toBeUndefined();
  });

  it("refuses a body that doesn't match its hash, storing and recording nothing", async () => {
    const bytes = randomBytes(100);
    const hash = await sha256(randomBytes(100));
    const response = await put(hash, bytes);
    expect(response.status).toBe(400);
    expect(await env.CHUNKS.head(await sealedKeyOf(hash))).toBeNull();
    expect(await chunkRow(hash)).toBeUndefined();
  });

  it("keeps each Volume's chunks under its own prefix", async () => {
    const bytes = randomBytes(10);
    const hash = await sha256(bytes);
    await put(hash, bytes);
    const key = await sealedKeyOf(hash);
    expect(key).toMatch(/^vol\/dev\/c\/[0-9a-f]{64}$/);
    expect(await env.CHUNKS.head(key)).not.toBeNull();
  });

  it.each([
    { name: "no token", url: chunkUrl("0".repeat(64)), init: {}, status: 401 },
    { name: "the wrong token", url: chunkUrl("0".repeat(64)), init: { headers: { Authorization: "Bearer nope" } }, status: 401 },
    { name: "an unknown Volume", url: chunkUrl("0".repeat(64), "nope"), init: { headers: AUTH }, status: 404 },
    { name: "a hash that's too short", url: chunkUrl("0".repeat(63)), init: { headers: AUTH }, status: 400 },
    { name: "an upper-case hash", url: chunkUrl("A".repeat(64)), init: { headers: AUTH }, status: 400 },
    { name: "a missing chunk", url: chunkUrl("0".repeat(64)), init: { headers: AUTH }, status: 404 },
    { name: "a DELETE", url: chunkUrl("0".repeat(64)), init: { method: "DELETE", headers: AUTH }, status: 405 },
  ])("refuses $name", async ({ url, init, status }) => {
    const response = await send(new Request(url, init));
    expect(response.status).toBe(status);
  });

  it("refuses an upload without a Content-Length", async () => {
    const bytes = randomBytes(10);
    const stream = new ReadableStream<Uint8Array>({
      start(controller): void {
        controller.enqueue(bytes);
        controller.close();
      },
    });
    const response = await put(await sha256(bytes), stream);
    expect(response.status).toBe(411);
  });

  it("refuses an upload over 1 MiB", async () => {
    const bytes = randomBytes(MAX_UPLOAD_LENGTH + 1);
    const response = await put(await sha256(bytes), bytes);
    expect(response.status).toBe(413);
  });

  it("refuses an empty upload", async () => {
    const response = await put(await sha256(new Uint8Array(0)), new Uint8Array(0));
    expect(response.status).toBe(400);
  });

  it("serves the first download of a chunk an upload created from the edge cache", async () => {
    const bytes = randomBytes(500);
    const hash = await sha256(bytes);
    expect((await put(hash, bytes)).status).toBe(201);

    const first = await get(hash);
    expect(first.headers.get(CACHE_STATUS_HEADER)).toBe("hit");
    expect(first.headers.get("Cache-Control")).toBe("no-store");
    expect(new Uint8Array(await first.arrayBuffer())).toEqual(bytes);
  });

  it("doesn't cache an upload that finds its chunk already there, so the next download reads R2", async () => {
    const bytes = randomBytes(500);
    const hash = await sha256(bytes);
    await put(hash, bytes);
    await uncache(hash);
    expect((await put(hash, bytes)).status).toBe(200);

    expect(await caches.default.match(await cacheKeyOf(hash))).toBeUndefined();
    const first = await get(hash);
    expect(first.headers.get(CACHE_STATUS_HEADER)).toBe("miss");
    expect(new Uint8Array(await first.arrayBuffer())).toEqual(bytes);
  });

  it("serves a second download from the edge cache", async () => {
    const bytes = randomBytes(500);
    const hash = await sha256(bytes);
    await put(hash, bytes);
    await uncache(hash);

    const first = await get(hash);
    expect(first.headers.get(CACHE_STATUS_HEADER)).toBe("miss");
    expect(first.headers.get("Cache-Control")).toBe("no-store");
    await first.arrayBuffer();
    const second = await get(hash);
    expect(second.headers.get(CACHE_STATUS_HEADER)).toBe("hit");
    expect(second.headers.get("Cache-Control")).toBe("no-store");
    expect(new Uint8Array(await second.arrayBuffer())).toEqual(bytes);
  });

  it.each([{ filled: "an upload" }, { filled: "a download" }])("keeps a lifetime, without public, on the copy $filled caches", async ({ filled }) => {
    const bytes = randomBytes(500);
    const hash = await sha256(bytes);
    await put(hash, bytes);
    if (filled === "a download") {
      await uncache(hash);
      await (await get(hash)).arrayBuffer();
    }

    const cached = await caches.default.match(await cacheKeyOf(hash));
    expect(cached?.headers.get("Cache-Control")).toBe("max-age=2592000, immutable");
    await cached?.arrayBuffer();
  });

  it("tells the client not to cache a hit cached with public before", async () => {
    // As the Worker cached chunks before #186.
    const bytes = randomBytes(500);
    const hash = await sha256(bytes);
    await put(hash, bytes);
    await uncache(hash);
    await caches.default.put(
      new Request(chunkUrl(hash)),
      new Response(bytes, { headers: { "Cache-Control": "public, max-age=31536000, immutable" } }),
    );

    const response = await get(hash);
    expect(response.headers.get(CACHE_STATUS_HEADER)).toBe("hit");
    expect(response.headers.get("Cache-Control")).toBe("no-store");
    expect(new Uint8Array(await response.arrayBuffer())).toEqual(bytes);
  });

  it("checks the token before the cache", async () => {
    const bytes = randomBytes(500);
    const hash = await sha256(bytes);
    await put(hash, bytes);
    await (await get(hash)).arrayBuffer();

    expect((await get(hash, {})).status).toBe(401);
  });

  it("doesn't cache a missing chunk", async () => {
    const bytes = randomBytes(20);
    const hash = await sha256(bytes);
    expect((await get(hash)).status).toBe(404);
    await put(hash, bytes);
    expect((await get(hash)).status).toBe(200);
  });
});

describe("sealed chunks (ADR 0023)", () => {
  /** The dev Volume's key's row: its ID and the master key that wrapped it. */
  function keyRow(): Promise<{ key_id: string; master_id: string } | undefined> {
    return runInDurableObject(dev(), (_, state) =>
      state.storage.sql.exec<{ key_id: string; master_id: string }>("SELECT key_id, master_id FROM volume_key").toArray()[0],
    );
  }

  it("stores a chunk neither in plaintext nor named by its SHA-256", async () => {
    const bytes = randomBytes(2000);
    const hash = await sha256(bytes);
    expect((await put(hash, bytes)).status).toBe(201);

    expect(await env.CHUNKS.head(chunkKey("dev", hash))).toBeNull();
    const key = await sealedKeyOf(hash);
    expect(key).not.toContain(hash);
    const stored = new Uint8Array(await ((await env.CHUNKS.get(key))?.arrayBuffer() ?? Promise.resolve(new ArrayBuffer(0))));
    expect(stored.byteLength).toBe(2000 + SEAL_OVERHEAD);
    expect(stored.subarray(1 + 12, 1 + 12 + 2000)).not.toEqual(bytes);
    expect(await (await cipherOf()).open(hash, stored.buffer)).toEqual(bytes);
  });

  it("names a chunk differently in each Volume's key", async () => {
    const hash = "ab".repeat(32);
    const other = await cipherOf("other");
    expect(await other.name(hash)).not.toBe(await (await cipherOf()).name(hash));
  });

  it("caches an upload as R2 holds it: sealed, and not under its SHA-256", async () => {
    const bytes = randomBytes(700);
    const hash = await sha256(bytes);
    await put(hash, bytes);

    const cached = await (await caches.default.match(await cacheKeyOf(hash)))?.arrayBuffer();
    expect(cached).toEqual(await (await env.CHUNKS.get(await sealedKeyOf(hash)))?.arrayBuffer());
    expect(await caches.default.match(new Request(chunkUrl(hash)))).toBeUndefined();
  });

  it("serves the plaintext from R2, then from the edge cache, which holds it sealed", async () => {
    const bytes = randomBytes(700);
    const hash = await sha256(bytes);
    await put(hash, bytes);
    await uncache(hash);

    const fromR2 = await get(hash);
    expect(fromR2.headers.get(CACHE_STATUS_HEADER)).toBe("miss");
    expect(new Uint8Array(await fromR2.arrayBuffer())).toEqual(bytes);
    const cached = await caches.default.match(await cacheKeyOf(hash));
    const copy = new Uint8Array(await (cached?.arrayBuffer() ?? Promise.resolve(new ArrayBuffer(0))));
    expect(copy.byteLength).toBe(700 + SEAL_OVERHEAD);
    expect(copy.subarray(13, 713)).not.toEqual(bytes);
    expect(await caches.default.match(new Request(chunkUrl(hash)))).toBeUndefined();

    const fromCache = await get(hash);
    expect(fromCache.headers.get(CACHE_STATUS_HEADER)).toBe("hit");
    expect(new Uint8Array(await fromCache.arrayBuffer())).toEqual(bytes);
  });

  it("refuses to serve a chunk altered in R2", async () => {
    const bytes = randomBytes(400);
    const hash = await sha256(bytes);
    await put(hash, bytes);
    const key = await sealedKeyOf(hash);
    const sealed = new Uint8Array(await ((await env.CHUNKS.get(key))?.arrayBuffer() ?? Promise.resolve(new ArrayBuffer(0))));
    sealed[100] = (sealed[100] ?? 0) ^ 1;
    await env.CHUNKS.put(key, sealed);
    await uncache(hash);

    const response = await get(hash);
    expect(response.status).toBe(500);
    // Which the client fails at once rather than retrying.
    expect(response.headers.get(CHUNK_STATUS_HEADER)).toBe("corrupt");
    await response.arrayBuffer();
    // Nor caches it.
    expect((await get(hash)).status).toBe(500);
  });

  it("refuses to serve a chunk truncated in R2", async () => {
    const bytes = randomBytes(400);
    const hash = await sha256(bytes);
    await put(hash, bytes);
    const key = await sealedKeyOf(hash);
    const sealed = await ((await env.CHUNKS.get(key))?.arrayBuffer() ?? Promise.resolve(new ArrayBuffer(0)));
    await env.CHUNKS.put(key, sealed.slice(0, 200));
    await uncache(hash);

    expect((await get(hash)).status).toBe(500);
  });

  it("refuses another chunk's sealed object put in a chunk's place", async () => {
    const a = randomBytes(300);
    const b = randomBytes(300);
    const [hashA, hashB] = [await sha256(a), await sha256(b)];
    await put(hashA, a);
    await put(hashB, b);
    const sealedA = await ((await env.CHUNKS.get(await sealedKeyOf(hashA)))?.arrayBuffer() ?? Promise.resolve(new ArrayBuffer(0)));
    await env.CHUNKS.put(await sealedKeyOf(hashB), sealedA);
    await uncache(hashB);

    expect((await get(hashB)).status).toBe(500);
  });

  it("fetches again from R2 a cached copy that doesn't open", async () => {
    const bytes = randomBytes(400);
    const hash = await sha256(bytes);
    await put(hash, bytes);
    await caches.default.put(
      await cacheKeyOf(hash),
      new Response(randomBytes(400 + SEAL_OVERHEAD), { headers: { "Cache-Control": "max-age=60" } }),
    );

    const response = await get(hash);
    expect(response.status).toBe(200);
    expect(response.headers.get(CACHE_STATUS_HEADER)).toBe("miss");
    expect(new Uint8Array(await response.arrayBuffer())).toEqual(bytes);
  });

  it("still serves, and doesn't seal again, a chunk stored in plaintext before ADR 0023", async () => {
    const bytes = randomBytes(500);
    const hash = await sha256(bytes);
    await env.CHUNKS.put(chunkKey("dev", hash), bytes);
    await setRow(hash, 500, ChunkState.LIVE, false);

    const fromR2 = await get(hash);
    expect(fromR2.status).toBe(200);
    expect(fromR2.headers.get(CACHE_STATUS_HEADER)).toBe("miss");
    expect(new Uint8Array(await fromR2.arrayBuffer())).toEqual(bytes);
    const fromCache = await get(hash);
    expect(fromCache.headers.get(CACHE_STATUS_HEADER)).toBe("hit");
    expect(new Uint8Array(await fromCache.arrayBuffer())).toEqual(bytes);

    expect((await put(hash, bytes)).status).toBe(200);
    expect(await env.CHUNKS.head(await sealedKeyOf(hash))).toBeNull();
    expect(await chunkRow(hash)).toMatchObject({ len: 500, encrypted: 0 });
    expect(await caches.default.match(await cacheKeyOf(hash))).toBeUndefined();
  });

  it("refuses plaintext put in place of a sealed chunk that's gone", async () => {
    const bytes = randomBytes(300);
    const hash = await sha256(bytes);
    await put(hash, bytes);
    await env.CHUNKS.delete(await sealedKeyOf(hash));
    await uncache(hash);
    await env.CHUNKS.put(chunkKey("dev", hash), randomBytes(300));

    expect((await get(hash)).status).toBe(500);
  });

  it("refuses a plaintext chunk altered in R2", async () => {
    const bytes = randomBytes(300);
    const hash = await sha256(bytes);
    const altered = bytes.slice();
    altered[0] = (altered[0] ?? 0) ^ 1;
    await env.CHUNKS.put(chunkKey("dev", hash), altered);
    await setRow(hash, 300, ChunkState.LIVE, false);

    expect((await get(hash)).status).toBe(500);
    // Nor caches it.
    expect(await caches.default.match(new Request(chunkUrl(hash)))).toBeUndefined();
  });

  it("doesn't serve a plaintext copy in the edge cache that doesn't hash to its name", async () => {
    // As a chunk altered in R2 and cached before ADR 0023 would be.
    const bytes = randomBytes(300);
    const hash = await sha256(bytes);
    await env.CHUNKS.put(chunkKey("dev", hash), bytes);
    await setRow(hash, 300, ChunkState.LIVE, false);
    await caches.default.put(
      new Request(chunkUrl(hash)),
      new Response(randomBytes(300), { headers: { "Cache-Control": "max-age=2592000, immutable" } }),
    );

    const response = await get(hash);
    expect(response.status).toBe(200);
    expect(response.headers.get(CACHE_STATUS_HEADER)).toBe("miss");
    expect(new Uint8Array(await response.arrayBuffer())).toEqual(bytes);
    // The bad copy is replaced by the checked one.
    const cached = await caches.default.match(new Request(chunkUrl(hash)));
    expect(new Uint8Array(await (cached?.arrayBuffer() ?? Promise.resolve(new ArrayBuffer(0))))).toEqual(bytes);
  });

  it("revives a condemned plaintext chunk without sealing it", async () => {
    const bytes = randomBytes(64);
    const hash = await sha256(bytes);
    await env.CHUNKS.put(chunkKey("dev", hash), bytes);
    await setRow(hash, 64, ChunkState.CONDEMNED, false);

    expect((await put(hash, bytes)).status).toBe(200);
    expect(await chunkRow(hash)).toMatchObject({ state: ChunkState.LIVE, unreferenced_since: null, encrypted: 0 });
    expect(await env.CHUNKS.head(await sealedKeyOf(hash))).toBeNull();
    expect(await caches.default.match(await cacheKeyOf(hash))).toBeUndefined();
  });

  it("creates the Volume's key once, and keeps it when the object restarts", async () => {
    const first = await dev().chunkKey();
    expect(await dev().chunkKey()).toEqual(first);
    const row = await keyRow();
    expect(row?.key_id).toBe(first.id);
    expect(row?.master_id).toMatch(/^[0-9a-f]{16}$/);

    await evictDurableObject(dev());
    expect(await dev().chunkKey()).toEqual(first);
    expect(await keyRow()).toEqual(row);
  });

  it.each([{ first: "an upload" }, { first: "a download" }])("asks the object again for a key that no longer matches, as after a restore, at $first", async ({ first }) => {
    // The isolate learns the key from a first upload.
    const before = randomBytes(100);
    const beforeHash = await sha256(before);
    await put(beforeHash, before);
    expect((await get(beforeHash)).status).toBe(200);
    const old = await dev().chunkKey();

    // As a point-in-time restore to before the key was made would.
    await runInDurableObject(dev(), (_, state) => {
      state.storage.sql.exec("DELETE FROM volume_key");
    });
    await evictDurableObject(dev());
    const after = randomBytes(100);
    const afterHash = await sha256(after);
    if (first === "an upload") {
      expect((await put(afterHash, after)).status).toBe(201);
    } else {
      // Stored by another isolate, which has the new key.
      const { id } = await dev().chunkKey();
      const sealed = await sealOf(await cipherOf(), { hash: afterHash, bytes: after });
      expect(await dev().storeSealedChunk("dev", afterHash, sealed, id, { principal: "tests@example.com", grant: null, device: null })).toBe("created");
    }
    expect((await dev().chunkKey()).id).not.toBe(old.id);
    const object = await env.CHUNKS.get(await sealedKeyOf(afterHash));
    expect(await (await cipherOf()).open(afterHash, (await object?.arrayBuffer()) ?? new ArrayBuffer(0))).toEqual(after);

    const response = await get(afterHash);
    expect(response.status).toBe(200);
    expect(new Uint8Array(await response.arrayBuffer())).toEqual(after);
  });
});

describe("serveChunk", () => {
  it("answers 503 when the Volume's object can't store a chunk, so the client retries", async () => {
    const bytes = randomBytes(100);
    const hash = await sha256(bytes);
    const request = new Request(chunkUrl(hash), {
      method: "PUT",
      body: bytes,
      headers: { "Content-Length": String(bytes.byteLength) },
    });
    const response = await serveChunk(
      request,
      {
        role: "editor",
        bucket: env.CHUNKS,
        cache: caches.default,
        keys: keyring("dev", () => dev().chunkKey()),
        store: () => Promise.reject(new Error("Durable Object reset")),
        lost: () => Promise.resolve(),
        waitUntil: () => undefined,
      },
      "dev",
      hash,
    );
    expect(response.status).toBe(503);
    expect(response.headers.get(CHUNK_STATUS_HEADER)).toBeNull();
  });

  it.each([
    { answer: "deleting" as const, status: 503, stores: 1 },
    { answer: "revoked" as const, status: 401, stores: 1 },
    { answer: "stale key" as const, status: 503, stores: 2 },
  ])("caches nothing when the Volume's object answers $answer", async ({ answer, status, stores }) => {
    const bytes = randomBytes(100);
    const hash = await sha256(bytes);
    let calls = 0;
    const after: Promise<unknown>[] = [];
    const response = await serveChunk(
      new Request(chunkUrl(hash), { method: "PUT", body: bytes, headers: { "Content-Length": String(bytes.byteLength) } }),
      {
        role: "editor",
        bucket: env.CHUNKS,
        cache: caches.default,
        keys: keyring("dev", () => dev().chunkKey()),
        store: () => {
          calls++;
          return Promise.resolve(answer);
        },
        lost: () => Promise.resolve(),
        waitUntil: (promise) => after.push(promise),
      },
      "dev",
      hash,
    );
    await Promise.all(after);
    expect(response.status).toBe(status);
    expect(calls).toBe(stores);
    expect(await caches.default.match(await cacheKeyOf(hash))).toBeUndefined();
  });

  it("answers 503 to an upload when the Volume's key can't be had, so the client retries", async () => {
    const bytes = randomBytes(100);
    const hash = await sha256(bytes);
    const response = await serveChunk(
      new Request(chunkUrl(hash), { method: "PUT", body: bytes, headers: { "Content-Length": String(bytes.byteLength) } }),
      {
        role: "editor",
        bucket: env.CHUNKS,
        cache: caches.default,
        keys: keyring(`no-key-${crypto.randomUUID()}`, () => Promise.reject(new Error("Durable Object reset"))),
        store: () => Promise.reject(new Error("not called")),
        lost: () => Promise.resolve(),
        waitUntil: () => undefined,
      },
      "dev",
      hash,
    );
    expect(response.status).toBe(503);
  });

  it("answers 503 without the corrupt mark when R2 can't be read, so the client retries", async () => {
    const hash = await sha256(randomBytes(100));
    const bucket = {
      get: (): Promise<never> => Promise.reject(new Error("R2 unavailable")),
      head: (): Promise<never> => Promise.reject(new Error("R2 unavailable")),
    };
    const response = await serveChunk(
      new Request(chunkUrl(hash), { headers: AUTH }),
      {
        role: "editor",
        // A stand-in that fails every read; it has only what a download calls.
        bucket: bucket as unknown as R2Bucket,
        cache: caches.default,
        keys: keyring("dev", () => dev().chunkKey()),
        store: () => Promise.reject(new Error("not called")),
        lost: () => Promise.resolve(),
        waitUntil: () => undefined,
      },
      "dev",
      hash,
    );
    expect(response.status).toBe(503);
    expect(response.headers.get(CHUNK_STATUS_HEADER)).toBeNull();
  });
});

describe("storeChunk", () => {
  const clock = (): bigint => 5_000n;

  it("creates and records a chunk, and reports a second store as not created", async () => {
    const bytes = randomBytes(200);
    const hash = await sha256(bytes);
    const cipher = await cipherOf();
    const results = await runInDurableObject(dev(), async (_, state) => [
      await storeChunk(env.CHUNKS, state.storage.sql, cipher, "dev", hash, await sealOf(cipher, { hash, bytes }), clock),
      await storeChunk(env.CHUNKS, state.storage.sql, cipher, "dev", hash, await sealOf(cipher, { hash, bytes }), () => 9_000n),
    ]);
    expect(results).toEqual(["created", "existed"]);
    expect((await env.CHUNKS.head(await sealedKeyOf(hash)))?.size).toBe(200 + SEAL_OVERHEAD);
    expect(await chunkRow(hash)).toMatchObject({ len: 200, first_seen: 5_000 });
  });

  it.each([
    { name: "a hash that isn't hex", hash: "zz".repeat(32), length: 10 },
    { name: "an empty body", hash: "ef".repeat(32), length: 0 },
    { name: "a body over 1 MiB", hash: "ef".repeat(32), length: MAX_UPLOAD_LENGTH + 1 },
  ])("throws on $name, putting nothing in R2", async ({ hash, length }) => {
    const cipher = await cipherOf();
    let puts = 0;
    // A stand-in for the bucket that counts puts; the cast is because
    // R2Bucket has no smaller interface to implement.
    const counting = {
      put: (...args: Parameters<R2Bucket["put"]>) => {
        puts++;
        return env.CHUNKS.put(...args);
      },
      head: (key: string) => env.CHUNKS.head(key),
    } as unknown as R2Bucket;
    await runInDurableObject(dev(), async (_, state) => {
      await expect(
        storeChunk(counting, state.storage.sql, cipher, "dev", hash, new ArrayBuffer(length + SEAL_OVERHEAD), clock),
      ).rejects.toThrow();
    });
    expect(puts).toBe(0);
  });

  it("adds no row when R2 fails", async () => {
    const bytes = randomBytes(50);
    const hash = await sha256(bytes);
    // A stand-in for the bucket with only the method storeChunk calls first;
    // the cast is because R2Bucket has no smaller interface to implement.
    const failing = { put: () => Promise.reject(new Error("R2 is down")) } as unknown as R2Bucket;
    const cipher = await cipherOf();
    await runInDurableObject(dev(), async (_, state) => {
      await expect(
        storeChunk(failing, state.storage.sql, cipher, "dev", hash, await sealOf(cipher, { hash, bytes }), clock),
      ).rejects.toThrow("R2 is down");
    });
    expect(await chunkRow(hash)).toBeUndefined();
  });
});

describe("uploads to a bucket with a lock (ADR 0030)", () => {
  afterEach(() => {
    vi.restoreAllMocks();
  });

  it("answers an upload of a chunk the Volume has with 200, after one put", async () => {
    const bytes = randomBytes(64);
    const hash = await sha256(bytes);
    expect((await put(hash, bytes)).status).toBe(201);
    const row = await chunkRow(hash);

    const puts = lockBucket();
    expect((await put(hash, bytes)).status).toBe(200);
    expect(puts.mock.calls).toHaveLength(1);
    expect(await chunkRow(hash)).toEqual(row);
  });

  it("records a chunk that R2 has without a row, and answers 200", async () => {
    // As if the object stopped after R2 took the chunk and before recording it.
    const bytes = randomBytes(300);
    const hash = await sha256(bytes);
    const key = await sealedKeyOf(hash);
    await env.CHUNKS.put(key, await (await cipherOf()).seal(hash, bytes.buffer));
    const before = await env.CHUNKS.head(key);
    expect(await chunkRow(hash)).toBeUndefined();

    lockBucket();
    expect((await put(hash, bytes)).status).toBe(200);
    expect(await chunkRow(hash)).toMatchObject({ len: 300, state: ChunkState.LIVE, encrypted: 1 });
    expect((await env.CHUNKS.head(key))?.etag).toBe(before?.etag);
    expect(await caches.default.match(await cacheKeyOf(hash))).toBeUndefined();
  });

  it("stores a chunk that R2 lacks as before", async () => {
    const bytes = randomBytes(64);
    lockBucket();
    expect((await put(await sha256(bytes), bytes)).status).toBe(201);
  });

  it.each([
    { name: "the locked object is the wrong size", size: 3, error: lockedError(), want: /R2 holds 3 bytes/ },
    { name: "R2 then has no object there", size: 0, error: lockedError(), want: /has no object there/ },
    { name: "R2 fails in another way, though the object is there", size: 64 + SEAL_OVERHEAD, error: new Error("put: Internal error (10001)"), want: /10001/ },
  ])("answers 503 and records nothing when $name", async ({ size, error, want }) => {
    const log = vi.spyOn(console, "error").mockImplementation(() => undefined);
    const bytes = randomBytes(64);
    const hash = await sha256(bytes);
    if (size > 0) {
      await env.CHUNKS.put(await sealedKeyOf(hash), new Uint8Array(size));
    }
    vi.spyOn(env.CHUNKS, "put").mockRejectedValue(error);

    expect((await put(hash, bytes)).status).toBe(503);
    expect(log).toHaveBeenCalledWith({ message: "storing a chunk", volume: "dev", error: expect.stringMatching(want) as unknown });
    expect(await chunkRow(hash)).toBeUndefined();
  });
});

describe("storeChunk and garbage collection (ADR 0022)", () => {
  const clock = (): bigint => 5_000n;

  it.each([
    { name: "R2 still has it", inR2: true, want: "existed" },
    { name: "R2 lacks it", inR2: false, want: "created" },
  ])("makes a condemned chunk live when $name", async ({ inR2, want }) => {
    const bytes = randomBytes(64);
    const hash = await sha256(bytes);
    const cipher = await cipherOf();
    if (inR2) {
      await env.CHUNKS.put(await sealedKeyOf(hash), await cipher.seal(hash, bytes.buffer));
    }
    await setRow(hash, 64, ChunkState.CONDEMNED);
    const stored = await runInDurableObject(dev(), async (_, state) =>
      storeChunk(env.CHUNKS, state.storage.sql, cipher, "dev", hash, await sealOf(cipher, { hash, bytes }), clock),
    );
    expect(stored).toBe(want);
    expect(await chunkRow(hash)).toEqual({
      len: 64,
      first_seen: 1_000,
      state: ChunkState.LIVE,
      unreferenced_since: null,
      encrypted: 1,
    });
  });

  it("refuses an upload that finds its chunk deleting once R2 answers, recording nothing", async () => {
    const bytes = randomBytes(64);
    const hash = await sha256(bytes);
    await setRow(hash, 64, ChunkState.LIVE);
    const cipher = await cipherOf();
    const stored = await runInDurableObject(dev(), async (_, state) => {
      // A stand-in for the bucket that has garbage collection move the row
      // to deleting while the put is awaited; the cast is because R2Bucket
      // has no smaller interface to implement.
      const racing = {
        put: (key: string, value: ArrayBuffer, options: R2PutOptions) => {
          state.storage.sql.exec("UPDATE chunks SET state = ? WHERE hash = ?", ChunkState.DELETING, hashBytes(hash));
          return env.CHUNKS.put(key, value, options);
        },
        head: (key: string) => env.CHUNKS.head(key),
      } as unknown as R2Bucket;
      return storeChunk(racing, state.storage.sql, cipher, "dev", hash, await sealOf(cipher, { hash, bytes }), clock);
    });
    expect(stored).toBe("deleting");
    expect(await chunkRow(hash)).toEqual({
      len: 64,
      first_seen: 1_000,
      state: ChunkState.DELETING,
      unreferenced_since: 3_000,
      encrypted: 1,
    });
  });

  it("answers an upload of a chunk being deleted with 503, which the client retries", async () => {
    const bytes = randomBytes(64);
    const hash = await sha256(bytes);
    await setRow(hash, 64, ChunkState.DELETING);
    const response = await put(hash, bytes);
    expect(response.status).toBe(503);
    expect(await chunkRow(hash)).toMatchObject({ state: ChunkState.DELETING, unreferenced_since: 3_000 });
  });

  it("leaves a live chunk's unreferenced_since alone, since an upload isn't a reference", async () => {
    const bytes = randomBytes(64);
    const hash = await sha256(bytes);
    await setRow(hash, 64, ChunkState.LIVE);
    expect((await put(hash, bytes)).status).toBe(201);
    expect(await chunkRow(hash)).toMatchObject({ state: ChunkState.LIVE, unreferenced_since: 3_000 });
  });
});

describe("recordChunk", () => {
  it("keeps when a chunk was first seen", async () => {
    const hash = "ab".repeat(32);
    const firstSeen = await runInDurableObject(dev(), (_, state) => {
      recordChunk(state.storage.sql, hash, 10, 1_000n, true);
      recordChunk(state.storage.sql, hash, 10, 2_000n, true);
      return state.storage.sql
        .exec<{ first_seen: number }>("SELECT first_seen FROM chunks WHERE hash = ?", new Uint8Array(32).fill(0xab).buffer)
        .one().first_seen;
    });
    expect(firstSeen).toBe(1_000);
  });

  it.each([
    { name: "a hash that isn't hex", hash: "zz".repeat(32), length: 10 },
    { name: "an empty chunk", hash: "cd".repeat(32), length: 0 },
    { name: "a chunk over 4 MiB", hash: "cd".repeat(32), length: MAX_CHUNK_LENGTH + 1 },
  ])("throws on $name", async ({ hash, length }) => {
    await runInDurableObject(dev(), (_, state) => {
      expect(() => {
        recordChunk(state.storage.sql, hash, length, 0n, true);
      }).toThrow();
    });
  });
});
