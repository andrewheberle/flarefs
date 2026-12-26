import type { Role } from "./config";
import type { Keyring } from "./keyring";
import { annotate } from "./tracing";
import type { ChunkCipher } from "./volume/cipher";
import { MAX_UPLOAD_LENGTH, chunkKey, isChunkHash, sealedChunkKey, type UploadAnswer } from "./volume/chunks";

/** What {@link uploadChunk} needs from the Worker's environment. */
export interface UploadStore {
  /** The caller's role on the Volume (ADR 0053): only an Editor may upload. */
  readonly role: Role;
  /** The edge cache, which uploads that create a chunk fill (design review §3.2.6), or `null` to fill none. */
  readonly cache: Cache | null;
  /** The Volume's keys, for sealing and opening its chunks (ADR 0023). */
  readonly keys: Keyring;
  /**
   * Puts a checked chunk, sealed under the Volume key `keyId`, to R2 and
   * records it, through its Volume's object (ADR 0020). Resolves to what it
   * did.
   */
  readonly store: (hash: string, sealed: ArrayBuffer, keyId: string) => Promise<UploadAnswer>;
  /** Keeps the Worker running until `promise` settles, after the response. */
  readonly waitUntil: (promise: Promise<unknown>) => void;
}

/** What {@link serveChunk} needs from the Worker's environment. */
export interface ChunkStore extends UploadStore {
  /** The bucket holding every Volume's chunks, which downloads read. */
  readonly bucket: R2Bucket;
  /** The edge cache, which downloads read and fill, as well as uploads. */
  readonly cache: Cache;
  /**
   * Tells the Volume's object that a download found the chunk's object
   * missing or damaged, so it marks the chunk lost (ADR 0030). `began` is
   * when the download began, as {@link Date.now} gives it.
   */
  readonly lost: (hash: string, began: number) => Promise<void>;
}

/** Tells spike S4, and anyone debugging, whether a download came from the edge cache. */
export const CACHE_STATUS_HEADER = "X-FlareFS-Cache";

/**
 * Marks a 500 answer to a download whose chunk failed its integrity check,
 * with the value `corrupt`. A client tries every other 5xx answer again,
 * but fails this one at once: the chunk is damaged, and asking again won't
 * mend it (ADR 0030).
 */
export const CHUNK_STATUS_HEADER = "X-FlareFS-Chunk";

/**
 * How long the edge cache keeps a chunk: 30 days. A chunk's content never
 * changes, but garbage collection deletes a chunk 30 days after its last
 * reference goes, and a cached copy outlives that by at most this long
 * after its last fetch or upload (ADR 0022). It has no `public`: the copy
 * put into the Cache API is never sent to a client as it is.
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
    return badHash();
  }
  switch (request.method) {
    case "GET":
      return download(request, store, volume, hash);
    case "PUT":
      return uploadChunk(request, store, volume, hash);
    default:
      return new Response("Method not allowed", { status: 405, headers: { Allow: "GET, PUT" } });
  }
}

function badHash(): Response {
  return text(400, "A chunk is named by its SHA-256, as 64 lowercase hex characters");
}

/**
 * Answers a `PUT` of the chunk `hash` of Volume `volume`, as
 * {@link serveChunk} does. It checks the chunk and seals it (ADR 0023), then has the Volume's object store
 * it in R2 unless it's already there and record it (ADR 0020). A sealed
 * chunk it created goes into the edge cache too, after the response, so the
 * first download through the same data centre, such as by a colleague
 * opening a file just saved, needn't wait on R2. Returns 201 when it created the
 * chunk and 200 when the chunk already existed, so a retry is harmless, and
 * 503 when the object couldn't store it or garbage collection is deleting
 * it, both of which the client retries (ADR 0022). A Viewer's is refused
 * with 403, before its body is read (ADR 0053).
 */
export async function uploadChunk(
  request: Request,
  store: UploadStore,
  volume: string,
  hash: string,
): Promise<Response> {
  if (store.role !== "editor") {
    return text(403, "You're a Viewer of this Volume, so you can't change anything on it");
  }
  if (!isChunkHash(hash)) {
    return badHash();
  }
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
  annotate({ bytes: length });
  // Asked for while the body arrives, as the first request in an isolate
  // waits on the Volume's object for it. Its failure is met below, unless
  // the body is refused first.
  const current = store.keys.current();
  current.catch(() => undefined);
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

  let cipher: ChunkCipher;
  let sealed: ArrayBuffer;
  let stored: UploadAnswer;
  try {
    cipher = await current;
    sealed = (await cipher.seal(hash, body)).buffer;
    stored = await store.store(hash, sealed, cipher.id);
    if (stored === "stale key") {
      // A point-in-time restore gave the Volume a new key.
      cipher = await store.keys.refresh(cipher);
      sealed = (await cipher.seal(hash, body)).buffer;
      stored = await store.store(hash, sealed, cipher.id);
    }
  } catch (err) {
    // The object reset, was overloaded or mid-deploy, or R2 failed: no row
    // was added without the chunk, and a retry is harmless.
    console.error({ message: "storing a chunk", volume, error: err instanceof Error ? err.message : String(err) });
    return text(503, "Couldn't store the chunk; try again");
  }
  switch (stored) {
    case "created": {
      // R2 has just taken these sealed bytes, checking their SHA-256, so
      // the cached copy is what R2 holds.
      if (store.cache !== null) {
        const key = sealedCacheKey(new URL(request.url).origin, volume, await cipher.name(hash));
        store.waitUntil(store.cache.put(key, cacheable(sealed)));
      }
      return new Response(null, { status: 201 });
    }
    case "existed":
      // Not cached: at most R2's size was checked, so a good copy here
      // could hide damage there from the next download, which would find
      // it and report the chunk lost (ADR 0030).
      return new Response(null, { status: 200 });
    case "deleting":
      // Once the delete finishes, the retried upload stores it afresh.
      return text(503, "The chunk is being deleted; try again");
    case "revoked":
      // A Chunk pass outlives a revocation, but an upload doesn't (ADR 0046).
      return text(401, "The sign-in was revoked");
    case "stale key":
      // The key changed twice, or the isolate's refresh raced the change.
      return text(503, "The Volume's key changed; try again");
    default: {
      const unknown: never = stored;
      throw new Error(`unknown store result ${JSON.stringify(unknown)}`);
    }
  }
}

/**
 * Sends a chunk from the edge cache or R2, opened with the Volume's key
 * (ADR 0023). The token was checked before this runs, and never becomes
 * part of a cache key.
 */
async function download(
  request: Request,
  store: ChunkStore,
  volume: string,
  hash: string,
): Promise<Response> {
  let read: ChunkRead | null;
  const began = Date.now();
  try {
    read = await readChunk(
      { bucket: store.bucket, keys: store.keys, cache: { cache: store.cache, origin: new URL(request.url).origin, waitUntil: store.waitUntil } },
      volume,
      hash,
    );
  } catch (err) {
    if (err instanceof CorruptChunkError) {
      // The chunk's hash stays out of the log, as it would confirm a known file.
      console.error({ message: "a chunk failed its integrity check", volume, key: err.keyId });
      store.waitUntil(reportLost(store.lost, volume, hash, began));
      return new Response("The chunk failed its integrity check", {
        status: 500,
        headers: { [CHUNK_STATUS_HEADER]: "corrupt" },
      });
    }
    console.error({ message: "reading a chunk", volume, error: err instanceof Error ? err.message : String(err) });
    return text(503, "Couldn't read the chunk; try again");
  }
  if (read === null) {
    // A chunk the Volume has no row for is left as it is.
    store.waitUntil(reportLost(store.lost, volume, hash, began));
    return text(404, "No such chunk");
  }
  annotate({ bytes: read.bytes.byteLength, cache: read.from });
  return new Response(read.bytes, {
    headers: {
      "Content-Type": "application/octet-stream",
      "Content-Length": String(read.bytes.byteLength),
      "Cache-Control": SENT,
      [CACHE_STATUS_HEADER]: read.from,
    },
  });
}

/**
 * Tells the Volume's object, through `lost`, that the chunk `hash` of
 * `volume` was missing or damaged when a download that began at `began`
 * read it (ADR 0030), after the response, logging
 * rather than throwing if it can't: the next download or listing reports it
 * again.
 */
export async function reportLost(
  lost: (hash: string, began: number) => Promise<void>,
  volume: string,
  hash: string,
  began: number,
): Promise<void> {
  try {
    await lost(hash, began);
  } catch (err) {
    console.error({ message: "reporting a lost chunk", volume, error: err instanceof Error ? err.message : String(err) });
  }
}

/** Where {@link readChunk} reads chunks. */
export interface ChunkSource {
  /** The bucket holding every Volume's chunks. */
  readonly bucket: R2Bucket;
  /** The Volume's keys. */
  readonly keys: Keyring;
  /** The edge cache, and what it needs, or none to read R2 alone. */
  readonly cache?: {
    readonly cache: Cache;
    /** The origin cache keys are made under: the request's. */
    readonly origin: string;
    /** Keeps the Worker running until `promise` settles, after the response. */
    readonly waitUntil: (promise: Promise<unknown>) => void;
  };
}

/** A chunk's plaintext, and whether it came from the edge cache. */
export interface ChunkRead {
  readonly bytes: Uint8Array<ArrayBuffer>;
  readonly from: "hit" | "miss";
}

/**
 * A chunk that failed its integrity check in R2: a sealed chunk its key
 * couldn't open, or a plaintext one that doesn't hash to its name.
 */
export class CorruptChunkError extends Error {
  override readonly name = "CorruptChunkError";

  /** @param keyId the ID of the Volume key it was read under. */
  constructor(readonly keyId: string) {
    super(`a chunk read under Volume key ${keyId} failed its integrity check`);
  }
}

/**
 * Reads the chunk `hash` of `volume` and returns its plaintext, or `null`
 * if there's no such chunk (ADR 0023). It looks in the edge cache before
 * R2, and in each for the sealed chunk under its keyed name before the
 * plaintext one stored before ADR 0023, so a chunk already cached costs no
 * R2 read. What it reads from R2 goes into the cache as R2 holds it: sealed,
 * or in plaintext for a chunk not yet migrated (#190).
 *
 * A plaintext chunk, from R2 or the edge cache, is checked against its
 * SHA-256 before it's served or cached, so bytes put under its plaintext name, such as in place
 * of a sealed chunk that's gone, are refused rather than served.
 *
 * A chunk found or opened under neither name, under the isolate's key, has
 * the Volume's object asked for the key again, as a point-in-time restore
 * may have given the Volume a new one.
 *
 * @throws CorruptChunkError if the chunk in R2 fails its integrity check.
 * @throws Error if the key can't be had from the object, or R2 fails.
 */
export async function readChunk(source: ChunkSource, volume: string, hash: string): Promise<ChunkRead | null> {
  const cipher = await source.keys.current();
  const read = await readUnder(source, cipher, volume, hash, true);
  if (read !== "missing" && read !== "corrupt") {
    return read;
  }
  const fresh = await source.keys.refresh(cipher);
  const retried = fresh.id === cipher.id ? read : await readUnder(source, fresh, volume, hash, false);
  if (retried !== "missing" && retried !== "corrupt") {
    return retried;
  }
  if (read === "corrupt" || retried === "corrupt") {
    throw new CorruptChunkError(fresh.id);
  }
  return null;
}

/**
 * One pass of {@link readChunk} under `cipher`: the edge cache, then R2,
 * each for the sealed chunk and, if `plaintext`, for the plaintext one.
 */
async function readUnder(
  source: ChunkSource,
  cipher: ChunkCipher,
  volume: string,
  hash: string,
  plaintext: boolean,
): Promise<ChunkRead | "missing" | "corrupt"> {
  const { bucket } = source;
  const name = await cipher.name(hash);
  const cache =
    source.cache === undefined
      ? undefined
      : {
          ...source.cache,
          sealedKey: sealedCacheKey(source.cache.origin, volume, name),
          // The download's URL, as chunks were cached before ADR 0023.
          plainKey: new Request(`${source.cache.origin}/v1/volumes/${volume}/chunks/${hash}`),
        };

  if (cache !== undefined) {
    const hit = await cache.cache.match(cache.sealedKey);
    if (hit !== undefined) {
      const bytes = await cipher.open(hash, await hit.arrayBuffer());
      if (bytes !== null) {
        return { bytes, from: "hit" };
      }
      // Fetched again from R2 below.
      cache.waitUntil(cache.cache.delete(cache.sealedKey));
    }
  }
  if (plaintext && cache !== undefined) {
    const hit = await cache.cache.match(cache.plainKey);
    if (hit !== undefined) {
      // Checked like a plaintext chunk from R2, as copies cached before ADR
      // 0023 weren't.
      const bytes = new Uint8Array(await hit.arrayBuffer());
      if (await hashesTo(bytes, hash)) {
        return { bytes, from: "hit" };
      }
      // Awaited, so it can't remove the checked copy put below.
      await cache.cache.delete(cache.plainKey);
    }
  }

  const sealed = await bucket.get(sealedChunkKey(volume, name));
  if (sealed !== null) {
    const body = await sealed.arrayBuffer();
    const bytes = await cipher.open(hash, body);
    if (bytes === null) {
      return "corrupt";
    }
    cache?.waitUntil(cache.cache.put(cache.sealedKey, cacheable(body)));
    return { bytes, from: "miss" };
  }
  if (!plaintext) {
    return "missing";
  }
  const plain = await bucket.get(chunkKey(volume, hash));
  if (plain === null) {
    return "missing";
  }
  const bytes = new Uint8Array(await plain.arrayBuffer());
  if (!(await hashesTo(bytes, hash))) {
    return "corrupt";
  }
  cache?.waitUntil(cache.cache.put(cache.plainKey, cacheable(bytes.slice().buffer)));
  return { bytes, from: "miss" };
}

/**
 * What the edge cache keeps the sealed chunk of `volume` with the keyed name
 * `name` under. It isn't a route the Worker serves: it only keys the cache.
 */
function sealedCacheKey(origin: string, volume: string, name: string): Request {
  return new Request(`${origin}/v1/volumes/${volume}/sealed/${name}`);
}

/** A copy of a chunk for the edge cache, sealed, or in plaintext as R2 holds one not yet migrated. */
function cacheable(body: ArrayBuffer): Response {
  return new Response(body, {
    headers: {
      "Content-Type": "application/octet-stream",
      "Content-Length": String(body.byteLength),
      "Cache-Control": CACHED,
    },
  });
}

function text(status: number, message: string): Response {
  return new Response(message, { status });
}

/** Reports whether `bytes` are the plaintext of the chunk `hash`. */
async function hashesTo(bytes: Uint8Array<ArrayBuffer>, hash: string): Promise<boolean> {
  return toHex(await crypto.subtle.digest("SHA-256", bytes)) === hash;
}

function toHex(digest: ArrayBuffer): string {
  return Array.from(new Uint8Array(digest), (b) => b.toString(16).padStart(2, "0")).join("");
}
