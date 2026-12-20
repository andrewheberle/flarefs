import type { Keyring } from "./keyring";
import { decodeToken, openToken, sealToken } from "./sealed-token";
import { MAX_CHUNK_LENGTH, isChunkHash, type Repaired } from "./volume/chunks";
import { SEAL_OVERHEAD, toHex, type ChunkCipher } from "./volume/cipher";
import type { LostPage } from "./volume/object";
import type { LostPosition } from "./volume/sweep";

/**
 * The operator's routes that repair a Volume's lost chunks from a Backup
 * (ADR 0030): one lists them, and the other takes one as the Backup holds it,
 * sealed. The caller has already authenticated the request by the admin token.
 */

/** What the routes need from one Volume. */
export interface LostChunks {
  /** Reads the lost chunks after `after`, or the first, from the Volume's object. */
  readonly page: (after: LostPosition | null) => Promise<LostPage>;
  /** Has the Volume's object store the lost chunk `hash`, sealed under its key `keyId`. */
  readonly repair: (hash: string, sealed: ArrayBuffer, keyId: string) => Promise<Repaired>;
  readonly keys: Keyring;
}

/** A page of a Volume's lost chunks, as the route answers. */
export interface LostChunksPage {
  /** The ID of the Volume's key, which tells whether a Backup is of this Volume. */
  readonly key: string;
  readonly chunks: readonly LostChunk[];
  /** The `cursor` of the next page, or `null` on the last. */
  readonly next: string | null;
}

/** A lost chunk, as the listing shows it: never by its SHA-256, which would confirm a known file (ADR 0023). */
export interface LostChunk {
  /** Its keyed name, which a Backup knows it by. */
  readonly name: string;
  /** What to send it back to, as the Volume can't look a chunk up by its keyed name. */
  readonly ref: string;
}

/** What the listing's cursors, and its chunks' refs, are sealed as: see {@link sealToken}. */
const CURSOR_LABEL = "lost chunks cursor";
const REF_LABEL = "lost chunk ref";

const NO_STORE = { "Cache-Control": "no-store" };

/**
 * Answers `GET /v1/admin/volumes/<volume ID>/lost-chunks` with a
 * {@link LostChunksPage}: the first, or with `?cursor=` the one after the
 * page that gave it. A chunk repaired meanwhile moves no other, so the pages
 * can be repaired as they're read.
 */
export async function serveLostChunks(request: Request, source: LostChunks, volume: string): Promise<Response> {
  if (request.method !== "GET") {
    return new Response("Method not allowed", { status: 405, headers: { Allow: "GET", ...NO_STORE } });
  }
  const cursor = new URL(request.url).searchParams.get("cursor");
  try {
    let after: LostPosition | null = null;
    if (cursor !== null) {
      after = parsePosition((await openUnder(source.keys, CURSOR_LABEL, cursor))?.value);
      if (after === null) {
        return text(400, "The cursor parameter isn't one this listing gave");
      }
    }
    const { keyId, chunks, next } = await source.page(after);
    let cipher = await source.keys.current();
    if (cipher.id !== keyId) {
      cipher = await source.keys.refresh(cipher);
    }
    if (cipher.id !== keyId) {
      throw new Error("the Volume's key isn't the one its object has");
    }
    const page: LostChunksPage = {
      key: keyId,
      chunks: await Promise.all(chunks.map(async (hash) => ({ name: await cipher.name(hash), ref: await sealToken(cipher, REF_LABEL, hash) }))),
      next: next === null ? null : await sealToken(cipher, CURSOR_LABEL, `${next.lostNs} ${next.hash}`),
    };
    return Response.json(page, { headers: NO_STORE });
  } catch (err) {
    console.error({ message: "listing lost chunks", volume, error: err instanceof Error ? err.message : String(err) });
    return text(503, "Couldn't list the lost chunks; try again");
  }
}

/**
 * Answers `PUT /v1/admin/volumes/<volume ID>/lost-chunks/<ref>`, whose body
 * is the chunk as a Backup holds it, by storing it as it is. It first opens
 * the chunk under the Volume's key and checks its SHA-256, so a damaged Backup
 * can't make a lost chunk look healthy. The answer is:
 *
 * - 201 once the chunk is live again, which logs one line.
 * - 409 if the chunk is no longer lost: a client healed it, an earlier try
 *   repaired it, or garbage collection condemned it.
 * - 422 if the body isn't that chunk, sealed under this Volume's key.
 * - 423 if the bucket lock still keeps its damaged object: a later try can work.
 *
 * Every other answer than 201 leaves R2 and the chunk's row as they were.
 */
export async function serveRepair(request: Request, source: LostChunks, volume: string, ref: string): Promise<Response> {
  if (request.method !== "PUT") {
    return new Response("Method not allowed", { status: 405, headers: { Allow: "PUT", ...NO_STORE } });
  }
  const declared = request.headers.get("Content-Length");
  if (declared === null || !/^\d+$/.test(declared)) {
    return text(411, "A repair needs a Content-Length");
  }
  if (Number(declared) > MAX_CHUNK_LENGTH + SEAL_OVERHEAD) {
    return text(413, `A sealed chunk is at most ${String(MAX_CHUNK_LENGTH + SEAL_OVERHEAD)} bytes`);
  }
  const sealed = await request.arrayBuffer();
  let repaired: Repaired;
  let name: string;
  try {
    const opened = await openUnder(source.keys, REF_LABEL, ref);
    if (opened === null || !isChunkHash(opened.value)) {
      return text(400, "The chunk's ref isn't one the listing gave");
    }
    const { cipher, value: hash } = opened;
    const content = await cipher.open(hash, sealed);
    if (content === null || content.byteLength === 0 || toHex(await crypto.subtle.digest("SHA-256", content)) !== hash) {
      return text(422, "The body isn't that chunk as this Volume's key sealed it");
    }
    name = await cipher.name(hash);
    repaired = await source.repair(hash, sealed, cipher.id);
  } catch (err) {
    console.error({ message: "repairing a lost chunk", volume, error: err instanceof Error ? err.message : String(err) });
    return text(503, "Couldn't store the chunk; try again");
  }
  switch (repaired) {
    case "repaired":
      // By its keyed name, as its SHA-256 would confirm a known file.
      console.log({ message: "repaired a lost chunk", volume, chunk: name, bytes: sealed.byteLength });
      return new Response(null, { status: 201, headers: NO_STORE });
    case "not lost":
      return text(409, "The chunk isn't lost");
    case "locked":
      return text(423, "The bucket lock still keeps the chunk's damaged object: try again once it's 7 days old");
    default: {
      const unhandled: never = repaired;
      throw new Error(`unhandled repair ${JSON.stringify(unhandled)}`);
    }
  }
}

/** Opens a token from a request, with the cipher that opened it, or returns `null` if the Volume's key didn't seal it. */
async function openUnder(keys: Keyring, label: string, token: string): Promise<{ cipher: ChunkCipher; value: string } | null> {
  const sealed = decodeToken(token);
  if (sealed === null) {
    return null;
  }
  let cipher = await keys.current();
  let value = await openToken(cipher, label, sealed);
  if (value === null) {
    cipher = await keys.refresh(cipher);
    value = await openToken(cipher, label, sealed);
  }
  return value === null ? null : { cipher, value };
}

/** Reads a position from an opened cursor, or returns `null` if it isn't one. */
function parsePosition(value: string | undefined): LostPosition | null {
  const [lostNs, hash, ...rest] = value?.split(" ") ?? [];
  return lostNs !== undefined && /^\d{1,19}$/.test(lostNs) && hash !== undefined && isChunkHash(hash) && rest.length === 0 ? { lostNs, hash } : null;
}

function text(status: number, message: string): Response {
  return new Response(message, { status, headers: NO_STORE });
}
