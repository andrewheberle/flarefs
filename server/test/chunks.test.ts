import { env } from "cloudflare:workers";
import { createExecutionContext, runInDurableObject, waitOnExecutionContext } from "cloudflare:test";
import { describe, expect, it } from "vitest";
import { CACHE_STATUS_HEADER, serveChunk } from "../src/chunks";
import { MAX_CHUNK_LENGTH, MAX_UPLOAD_LENGTH, chunkKey, recordChunk, storeChunk } from "../src/volume/chunks";
import worker from "../src/worker";
import { TEST_TOKEN } from "./token";

const AUTH = { Authorization: `Bearer ${TEST_TOKEN}` };

const dev = (): DurableObjectStub => env.VOLUMES.get(env.VOLUMES.idFromName("dev"));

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

/** The dev Volume's `chunks` row for `hash`, if it has one. */
function chunkRow(hash: string): Promise<{ len: number; first_seen: number } | undefined> {
  return runInDurableObject(dev(), (_, state) => {
    const bytes = Uint8Array.from(hash.match(/../g) ?? [], (h) => Number.parseInt(h, 16));
    return state.storage.sql
      .exec<{ len: number; first_seen: number }>(
        "SELECT len, first_seen FROM chunks WHERE hash = ?",
        bytes.buffer,
      )
      .toArray()[0];
  });
}

describe("the chunk endpoints", () => {
  it("round-trips a chunk, and records it with the Volume", async () => {
    const bytes = randomBytes(1000);
    const hash = await sha256(bytes);

    const stored = await put(hash, bytes);
    expect(stored.status).toBe(201);
    expect(await chunkRow(hash)).toMatchObject({ len: 1000 });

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
    const first = await env.CHUNKS.head(chunkKey("dev", hash));
    const row = await chunkRow(hash);

    expect((await put(hash, bytes)).status).toBe(200);
    const second = await env.CHUNKS.head(chunkKey("dev", hash));
    expect(second?.uploaded).toEqual(first?.uploaded);
    expect(await chunkRow(hash)).toEqual(row);
  });

  it("records a chunk that R2 already had without a row, with R2's length", async () => {
    // As if the object stored it and then failed to record it.
    const bytes = randomBytes(300);
    const hash = await sha256(bytes);
    await env.CHUNKS.put(chunkKey("dev", hash), bytes);
    expect(await chunkRow(hash)).toBeUndefined();

    expect((await put(hash, bytes)).status).toBe(200);
    expect(await chunkRow(hash)).toMatchObject({ len: 300 });
  });

  it("refuses a body that doesn't match its hash, storing and recording nothing", async () => {
    const bytes = randomBytes(100);
    const hash = await sha256(randomBytes(100));
    const response = await put(hash, bytes);
    expect(response.status).toBe(400);
    expect(await env.CHUNKS.head(chunkKey("dev", hash))).toBeNull();
    expect(await chunkRow(hash)).toBeUndefined();
  });

  it("keeps each Volume's chunks under its own key", async () => {
    const bytes = randomBytes(10);
    const hash = await sha256(bytes);
    await put(hash, bytes);
    expect(await env.CHUNKS.head(`vol/dev/c/${hash}`)).not.toBeNull();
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

  it("serves a second download from the edge cache", async () => {
    const bytes = randomBytes(500);
    const hash = await sha256(bytes);
    await put(hash, bytes);

    const first = await get(hash);
    expect(first.headers.get(CACHE_STATUS_HEADER)).toBe("miss");
    expect(first.headers.get("Cache-Control")).toBe("no-store");
    await first.arrayBuffer();
    const second = await get(hash);
    expect(second.headers.get(CACHE_STATUS_HEADER)).toBe("hit");
    expect(second.headers.get("Cache-Control")).toBe("no-store");
    expect(new Uint8Array(await second.arrayBuffer())).toEqual(bytes);
  });

  it("keeps a lifetime, without public, on the copy it caches", async () => {
    const bytes = randomBytes(500);
    const hash = await sha256(bytes);
    await put(hash, bytes);
    await (await get(hash)).arrayBuffer();

    const cached = await caches.default.match(new Request(chunkUrl(hash)));
    expect(cached?.headers.get("Cache-Control")).toBe("max-age=31536000, immutable");
    await cached?.arrayBuffer();
  });

  it("tells the client not to cache a hit cached with public before", async () => {
    // As the Worker cached chunks before #186.
    const bytes = randomBytes(500);
    const hash = await sha256(bytes);
    await put(hash, bytes);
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
        bucket: env.CHUNKS,
        cache: caches.default,
        store: () => Promise.reject(new Error("Durable Object reset")),
        waitUntil: () => undefined,
      },
      "dev",
      hash,
    );
    expect(response.status).toBe(503);
  });
});

describe("storeChunk", () => {
  const clock = (): bigint => 5_000n;

  it("creates and records a chunk, and reports a second store as not created", async () => {
    const bytes = randomBytes(200);
    const hash = await sha256(bytes);
    const results = await runInDurableObject(dev(), async (_, state) => [
      await storeChunk(env.CHUNKS, state.storage.sql, "dev", hash, bytes.buffer, clock),
      await storeChunk(env.CHUNKS, state.storage.sql, "dev", hash, bytes.buffer, () => 9_000n),
    ]);
    expect(results).toEqual([true, false]);
    expect((await env.CHUNKS.head(chunkKey("dev", hash)))?.size).toBe(200);
    expect(await chunkRow(hash)).toMatchObject({ len: 200, first_seen: 5_000 });
  });

  it.each([
    { name: "a hash that isn't hex", hash: "zz".repeat(32), length: 10 },
    { name: "an empty body", hash: "ef".repeat(32), length: 0 },
    { name: "a body over 1 MiB", hash: "ef".repeat(32), length: MAX_UPLOAD_LENGTH + 1 },
  ])("throws on $name, putting nothing in R2", async ({ hash, length }) => {
    await runInDurableObject(dev(), async (_, state) => {
      await expect(storeChunk(env.CHUNKS, state.storage.sql, "dev", hash, new ArrayBuffer(length), clock)).rejects.toThrow();
    });
    expect(await env.CHUNKS.head(chunkKey("dev", hash))).toBeNull();
  });

  it("adds no row when R2 fails", async () => {
    const bytes = randomBytes(50);
    const hash = await sha256(bytes);
    // A stand-in for the bucket with only the method storeChunk calls first;
    // the cast is because R2Bucket has no smaller interface to implement.
    const failing = { put: () => Promise.reject(new Error("R2 is down")) } as unknown as R2Bucket;
    await runInDurableObject(dev(), async (_, state) => {
      await expect(storeChunk(failing, state.storage.sql, "dev", hash, bytes.buffer, clock)).rejects.toThrow("R2 is down");
    });
    expect(await chunkRow(hash)).toBeUndefined();
  });
});

describe("recordChunk", () => {
  it("keeps when a chunk was first seen", async () => {
    const hash = "ab".repeat(32);
    const firstSeen = await runInDurableObject(dev(), (_, state) => {
      recordChunk(state.storage.sql, hash, 10, 1_000n);
      recordChunk(state.storage.sql, hash, 10, 2_000n);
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
        recordChunk(state.storage.sql, hash, length, 0n);
      }).toThrow();
    });
  });
});
