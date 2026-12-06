import { MAX_UPLOAD_LENGTH, chunkKey, isChunkHash, type Stored } from "./volume/chunks";

/** What {@link serveChunk} needs from the Worker's environment. */
export interface ChunkStore {
  /** The bucket holding every Volume's chunks, which downloads read. */
  readonly bucket: R2Bucket;
  /** The edge cache for downloads (design review §3.2.6). */
  readonly cache: Cache;
  /**
   * Puts a checked chunk to R2 and records it, through its Volume's object
   * (ADR 0020). Resolves to what it did.
   */
  readonly store: (hash: string, body: ArrayBuffer) => Promise<Stored>;
  /** Keeps the Worker running until `promise` settles, after the response. */
  readonly waitUntil: (promise: Promise<unknown>) => void;
}

/** Tells spike S4, and anyone debugging, whether a download came from the edge cache. */
export const CACHE_STATUS_HEADER = "X-FlareFS-Cache";

/**
 * How long the edge cache keeps a chunk: 30 days. A chunk's content never
 * changes, but garbage collection deletes a chunk 30 days after its last
 * reference goes, and a cached copy outlives that by at most this long
 * after its last fetch (ADR 0022). It has no `public`: the copy put into the
 * Cache API is never sent to a client as it is.
 */
const CACHED = "max-age=2592000, immutable";

/**
 * What a client is told about caching a chunk: not to, since the request
 * carried the token, and a shared cache on the way, such as a TLS-inspecting
 * proxy, would otherwise keep the Volume's content and serve it to anyone
 * behind it (#186). The client keeps its own chunk cache.
 */
const SENT = "no-store";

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
 * Checks a chunk, then has the Volume's object store it in R2 unless it's
 * already there and record it (ADR 0020). Returns 201 when it created the
 * chunk and 200 when the chunk already existed, so a retry is harmless, and
 * 503 when the object couldn't store it or garbage collection is deleting
 * it, both of which the client retries (ADR 0022).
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
  if (length > MAX_UPLOAD_LENGTH) {
    return text(413, `A chunk upload is at most ${String(MAX_UPLOAD_LENGTH)} bytes`);
  }
  if (length === 0) {
    return text(400, "A chunk is at least 1 byte");
  }
  // At most 1 MiB, so the Worker reads the body whole and checks its hash
  // itself: a mismatch is then the client's fault (400), told apart from
  // storing it failing (503), and never reaches the Volume's object.
  const body = await request.arrayBuffer();
  if (body.byteLength !== length) {
    return text(400, "The body's length doesn't match its Content-Length");
  }
  if (toHex(await crypto.subtle.digest("SHA-256", body)) !== hash) {
    return text(400, "The body's SHA-256 doesn't match the chunk's name");
  }

  let stored: Stored;
  try {
    stored = await store.store(hash, body);
  } catch (err) {
    // The object reset, was overloaded or mid-deploy, or R2 failed: no row
    // was added without the chunk, and a retry is harmless.
    console.error({ message: "storing a chunk", volume, error: err instanceof Error ? err.message : String(err) });
    return text(503, "Couldn't store the chunk; try again");
  }
  switch (stored) {
    case "created":
      return new Response(null, { status: 201 });
    case "existed":
      return new Response(null, { status: 200 });
    case "deleting":
      // Once the delete finishes, the retried upload stores it afresh.
      return text(503, "The chunk is being deleted; try again");
    default: {
      const unknown: never = stored;
      throw new Error(`unknown store result ${JSON.stringify(unknown)}`);
    }
  }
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
      "Cache-Control": CACHED,
      ETag: object.httpEtag,
    },
  });
  store.waitUntil(store.cache.put(cacheKey, response.clone()));
  return withCacheStatus(response, "miss");
}

/**
 * Readies a response for the client: told not to cache it, whatever the
 * cached copy says, and told whether it came from the edge cache.
 */
function withCacheStatus(response: Response, status: "hit" | "miss"): Response {
  const copy = new Response(response.body, response);
  copy.headers.set("Cache-Control", SENT);
  copy.headers.set(CACHE_STATUS_HEADER, status);
  return copy;
}

function text(status: number, message: string): Response {
  return new Response(message, { status });
}

function toHex(digest: ArrayBuffer): string {
  return Array.from(new Uint8Array(digest), (b) => b.toString(16).padStart(2, "0")).join("");
}
