import { env } from "cloudflare:workers";
import { createExecutionContext, runInDurableObject, waitOnExecutionContext } from "cloudflare:test";
import { describe, expect, it } from "vitest";
import { CACHE_STATUS_HEADER, serveChunk } from "../src/chunks";
import { ChunkState, MAX_CHUNK_LENGTH, MAX_UPLOAD_LENGTH, chunkKey, recordChunk, storeChunk } from "../src/volume/chunks";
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

/** A dev Volume `chunks` row. */
interface ChunkRow {
  readonly len: number;
  readonly first_seen: number;
  readonly state: number;
  readonly unreferenced_since: number | null;
}

/** Decodes a chunk's name to the bytes its row is keyed by. */
function hashBytes(hash: string): ArrayBuffer {
  return Uint8Array.from(hash.match(/../g) ?? [], (h) => Number.parseInt(h, 16)).buffer;
}

/** The dev Volume's `chunks` row for `hash`, if it has one. */
function chunkRow(hash: string): Promise<ChunkRow | undefined> {
  return runInDurableObject(dev(), (_, state) =>
    state.storage.sql
      .exec<{ len: number; first_seen: number; state: number; unreferenced_since: number | null }>(
        "SELECT len, first_seen, state, unreferenced_since FROM chunks WHERE hash = ?",
        hashBytes(hash),
      )
      .toArray()[0],
  );
}

/** Gives the dev Volume's chunk `hash` a row in `state`, as garbage collection will (ADR 0022). */
function setRow(hash: string, length: number, state: ChunkState): Promise<void> {
  return runInDurableObject(dev(), (_, ctx) => {
    recordChunk(ctx.storage.sql, hash, length, 1_000n);
    ctx.storage.sql.exec("UPDATE chunks SET state = ?, unreferenced_since = 3000 WHERE hash = ?", state, hashBytes(hash));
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
    expect(cached?.headers.get("Cache-Control")).toBe("max-age=2592000, immutable");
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
    expect(results).toEqual(["created", "existed"]);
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

describe("storeChunk and garbage collection (ADR 0022)", () => {
  const clock = (): bigint => 5_000n;

  it.each([
    { name: "R2 still has it", inR2: true, want: "existed" },
    { name: "R2 lacks it", inR2: false, want: "created" },
  ])("makes a condemned chunk live when $name", async ({ inR2, want }) => {
    const bytes = randomBytes(64);
    const hash = await sha256(bytes);
    if (inR2) {
      await env.CHUNKS.put(chunkKey("dev", hash), bytes);
    }
    await setRow(hash, 64, ChunkState.CONDEMNED);
    const stored = await runInDurableObject(dev(), (_, state) =>
      storeChunk(env.CHUNKS, state.storage.sql, "dev", hash, bytes.buffer, clock),
    );
    expect(stored).toBe(want);
    expect(await chunkRow(hash)).toEqual({ len: 64, first_seen: 1_000, state: ChunkState.LIVE, unreferenced_since: null });
  });

  it("refuses an upload that finds its chunk deleting once R2 answers, recording nothing", async () => {
    const bytes = randomBytes(64);
    const hash = await sha256(bytes);
    await setRow(hash, 64, ChunkState.LIVE);
    const stored = await runInDurableObject(dev(), (_, state) => {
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
      return storeChunk(racing, state.storage.sql, "dev", hash, bytes.buffer, clock);
    });
    expect(stored).toBe("deleting");
    expect(await chunkRow(hash)).toEqual({ len: 64, first_seen: 1_000, state: ChunkState.DELETING, unreferenced_since: 3_000 });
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
