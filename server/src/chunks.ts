import { MAX_CHUNK_LENGTH, chunkKey, isChunkHash } from "./volume/chunks";

/** What {@link serveChunk} needs from the Worker's environment. */
export interface ChunkStore {
  /** The bucket holding every Volume's chunks. */
  readonly bucket: R2Bucket;
  /** The edge cache for downloads (design review §3.2.6). */
  readonly cache: Cache;
  /** Records a chunk that R2 has with its Volume's object (ADR 0013). */
  readonly record: (hash: string, length: number) => Promise<void>;
  /** Keeps the Worker running until `promise` settles, after the response. */
  readonly waitUntil: (promise: Promise<unknown>) => void;
}

/** Tells spike S4, and anyone debugging, whether a download came from the edge cache. */
export const CACHE_STATUS_HEADER = "X-FlareFS-Cache";

/** Chunks never change, so a cached copy never goes stale. */
const IMMUTABLE = "public, max-age=31536000, immutable";

/**
 * Answers a `GET` or `PUT` of the chunk `hash` of Volume `volume`, at
 * `/v1/volumes/<volume ID>/chunks/<sha256>`. The caller has already
 * authenticated the request and checked that the Volume exists.
 */
export async function serveChunk(
  request: Request,
  store: ChunkStore,
  volume: string,
  hash: string,
): Promise<Response> {
  if (!isChunkHash(hash)) {
    return text(400, "A chunk is named by its SHA-256, as 64 lowercase hex characters");
  }
  switch (request.method) {
    case "GET":
      return download(request, store, volume, hash);
    case "PUT":
      return upload(request, store, volume, hash);
    default:
      return new Response("Method not allowed", { status: 405, headers: { Allow: "GET, PUT" } });
  }
}

/**
 * Stores a chunk in R2 unless it's already there, then records it with the
 * Volume's object. Returns 201 when it created the chunk and 200 when the
 * chunk already existed, so a retry is harmless.
 */
async function upload(
  request: Request,
  store: ChunkStore,
  volume: string,
  hash: string,
): Promise<Response> {
  const declared = request.headers.get("Content-Length");
  if (declared === null) {
    return text(411, "A chunk upload needs a Content-Length");
  }
  if (!/^\d+$/.test(declared)) {
    return text(400, "The Content-Length isn't a number");
  }
  const length = Number(declared);
  if (length > MAX_CHUNK_LENGTH) {
    return text(413, `A chunk is at most ${String(MAX_CHUNK_LENGTH)} bytes`);
  }
  if (length === 0) {
    return text(400, "A chunk is at least 1 byte");
  }
  // At most 4 MiB, so the Worker reads the body whole and checks its hash
  // itself: a mismatch is then the client's fault (400), told apart from
  // R2 failing (500).
  const body = await request.arrayBuffer();
  if (body.byteLength !== length) {
    return text(400, "The body's length doesn't match its Content-Length");
  }
  if (toHex(await crypto.subtle.digest("SHA-256", body)) !== hash) {
    return text(400, "The body's SHA-256 doesn't match the chunk's name");
  }

  const key = chunkKey(volume, hash);
  // R2 checks the hash too, and If-None-Match: * never overwrites a chunk.
  const created = await store.bucket.put(key, body, {
    sha256: hash,
    onlyIf: new Headers({ "If-None-Match": "*" }),
  });
  // A put that finds the chunk there returns null. Record the length R2 has,
  // whether or not this request stored it (ADR 0013).
  const stored = created ?? (await store.bucket.head(key));
  if (stored === null) {
    throw new Error(`R2 refused to create ${key}, but has no object there`);
  }
  await store.record(hash, stored.size);
  return new Response(null, { status: created === null ? 200 : 201 });
}

/**
 * Sends a chunk from the edge cache, or from R2 and then into the cache. The
 * cache key is the URL alone: the token was checked before this runs, and
 * never becomes part of the key.
 */
async function download(
  request: Request,
  store: ChunkStore,
  volume: string,
  hash: string,
): Promise<Response> {
  const url = new URL(request.url);
  const cacheKey = new Request(`${url.origin}${url.pathname}`);
  const cached = await store.cache.match(cacheKey);
  if (cached !== undefined) {
    return withCacheStatus(cached, "hit");
  }

  const object = await store.bucket.get(chunkKey(volume, hash));
  if (object === null) {
    return text(404, "No such chunk");
  }
  const response = new Response(object.body, {
    headers: {
      "Content-Type": "application/octet-stream",
      "Content-Length": String(object.size),
      "Cache-Control": IMMUTABLE,
      ETag: object.httpEtag,
    },
  });
  store.waitUntil(store.cache.put(cacheKey, response.clone()));
  return withCacheStatus(response, "miss");
}

function withCacheStatus(response: Response, status: "hit" | "miss"): Response {
  const copy = new Response(response.body, response);
  copy.headers.set(CACHE_STATUS_HEADER, status);
  return copy;
}

function text(status: number, message: string): Response {
  return new Response(message, { status });
}

function toHex(digest: ArrayBuffer): string {
  return Array.from(new Uint8Array(digest), (b) => b.toString(16).padStart(2, "0")).join("");
}
