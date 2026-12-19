import { create, toBinary, type MessageInitShape } from "@bufbuild/protobuf";
import { ExportPageSchema, type ExportRecordSchema } from "./gen/flarefs/v1/export_pb";
import type { Keyring } from "./keyring";
import { isChunkHash, sealedChunkKey } from "./volume/chunks";
import { FORMAT, SEAL_OVERHEAD, type ChunkCipher } from "./volume/cipher";
import type { ExportFrom, PlainRecord } from "./volume/export";
import type { VolumeExport } from "./volume/object";

/**
 * The routes a Backup reads (ADR 0028), with a Service account's key that has
 * the `backup` scope: the export of a Volume's metadata, and its chunks as R2
 * stores them. The caller has already authenticated the request, and checked
 * that the Volume exists and lists the account.
 */

/** Neither a Backup's copy of a Volume nor its cursors are for a cache on the way. */
const NO_STORE = { "Cache-Control": "no-store" };

/** What {@link serveExport} needs from the Worker's environment. */
export interface ExportSource {
  /** Reads a page from the Volume's object. */
  readonly page: (from: ExportFrom) => Promise<VolumeExport>;
  readonly keys: Keyring;
}

/**
 * Answers `GET /v1/volumes/<volume ID>/backup/export` with an ExportPage: the
 * first of a full export, or with `?from=` of one since an earlier export
 * that finished, or with `?cursor=` the page after the last. It seals the
 * records here rather than in the Volume's object, which every client's calls
 * wait on.
 */
export async function serveExport(request: Request, source: ExportSource, volume: string, principal: string): Promise<Response> {
  if (request.method !== "GET") {
    return new Response("Method not allowed", { status: 405, headers: { Allow: "GET", ...NO_STORE } });
  }
  const params = new URL(request.url).searchParams;
  const [cursor, finished] = [params.get("cursor"), params.get("from")];
  if (cursor !== null && finished !== null) {
    return text(400, "Give cursor or from, not both");
  }
  const token = cursor ?? finished;
  const sealed = token === null ? null : sealedToken(token);
  if (token !== null && sealed === null) {
    return text(400, "The cursor or from parameter isn't one an export gave");
  }

  let body: Uint8Array<ArrayBuffer>;
  try {
    let cipher = await source.keys.current();
    let from: ExportFrom = { kind: "full" };
    if (sealed !== null) {
      let position = await openToken(cipher, sealed);
      if (position === null) {
        cipher = await source.keys.refresh(cipher);
        position = await openToken(cipher, sealed);
      }
      if (position === null) {
        // Not one this key sealed, so perhaps from before the Volume had it.
        return startOver();
      }
      from = cursor !== null ? { kind: "cursor", cursor: position } : { kind: "since", finished: position };
    }
    const { key, exported } = await source.page(from);
    switch (exported.kind) {
      case "malformed":
        return text(400, "The cursor or from parameter isn't one an export gave");
      case "start over":
        return startOver();
      case "page":
        break;
      default: {
        const unhandled: never = exported;
        throw new Error(`unhandled export ${JSON.stringify(unhandled)}`);
      }
    }
    if (cipher.id !== key.id) {
      cipher = await source.keys.refresh(cipher);
    }
    if (cipher.id !== key.id) {
      throw new Error("the Volume's key isn't the one the object stores");
    }
    const records = await sealAll(cipher, exported.records);
    const next = await sealToken(cipher, exported.cursor);
    body = toBinary(
      ExportPageSchema,
      create(ExportPageSchema, {
        key: { id: key.id, wrapped: new Uint8Array(key.wrapped), masterId: key.masterId },
        records,
        progress: exported.finished ? { case: "finished", value: next } : { case: "cursor", value: next },
      }),
    );
    if (exported.finished) {
      console.log({ message: "exported a Volume", volume, principal });
    }
  } catch (err) {
    console.error({ message: "exporting a Volume", volume, error: err instanceof Error ? err.message : String(err) });
    return text(503, "Couldn't read the export; try again");
  }
  return new Response(body, { headers: { "Content-Type": "application/x-protobuf", ...NO_STORE } });
}

/**
 * Answers `GET /v1/volumes/<volume ID>/backup/chunks/<name>` with the chunk
 * under that keyed name, as R2 stores it: sealed (ADR 0023). The edge cache is
 * left alone, as a Backup reads each chunk once. A chunk stored in plaintext
 * before ADR 0023 shares the sealed ones' prefix, under its own SHA-256, and
 * is kept for a while once migrated. It's answered as missing
 * ({@link sealedDigest}), as a Backup's key reads no content. The answer
 * carries the SHA-256 that R2 keeps of the stored bytes, as RFC 9530's
 * `Repr-Digest`, as a Backup can't check a chunk against its keyed name.
 */
export async function serveSealedChunk(request: Request, bucket: R2Bucket, volume: string, name: string): Promise<Response> {
  if (request.method !== "GET") {
    return new Response("Method not allowed", { status: 405, headers: { Allow: "GET", ...NO_STORE } });
  }
  if (!isChunkHash(name)) {
    return text(400, "A chunk's name is 64 lowercase hex characters");
  }
  let body: Uint8Array<ArrayBuffer>;
  let digest: Uint8Array | null;
  try {
    const object = await bucket.get(sealedChunkKey(volume, name));
    if (object === null) {
      return text(404, "No such chunk");
    }
    digest = sealedDigest(name, object);
    if (digest === null) {
      await object.body.cancel();
      return text(404, "No such chunk");
    }
    body = new Uint8Array(await object.arrayBuffer());
  } catch (err) {
    console.error({ message: "reading a chunk for a Backup", volume, error: err instanceof Error ? err.message : String(err) });
    return text(503, "Couldn't read the chunk; try again");
  }
  // The format byte is a second safeguard: no sealed chunk is without it.
  if (body.byteLength <= SEAL_OVERHEAD || body[0] !== FORMAT) {
    return text(404, "No such chunk");
  }
  return new Response(body, {
    headers: { "Content-Type": "application/octet-stream", "Repr-Digest": `sha-256=:${digest.toBase64()}:`, ...NO_STORE },
  });
}

/**
 * The SHA-256 of the object R2 has under `name`, or `null` unless it was
 * stored as a sealed chunk, rather than in plaintext. It's the one the put gave, which R2 keeps apart
 * from the bytes, so damage to them can't make one pass for the other. Every
 * put of a chunk has given one. A plaintext chunk's is its name, which a
 * sealed one's name, an HMAC, can't be. One without it can't be told, so it
 * isn't taken for sealed.
 */
function sealedDigest(name: string, { checksums }: R2Object): Uint8Array | null {
  const digest = checksums.sha256 === undefined ? null : new Uint8Array(checksums.sha256);
  return digest === null || digest.toHex() === name ? null : digest;
}

/**
 * What an export's cursors are sealed as. It isn't the label of any record
 * (export.ts), so a record can't be passed off as a cursor.
 */
const CURSOR_LABEL = "cursor";

/**
 * Seals where an export has got to, as base64url. It holds times, file IDs
 * and perhaps an extent page's SHA-256, which would confirm a known file
 * (ADR 0023).
 */
async function sealToken(cipher: ChunkCipher, position: string): Promise<string> {
  const sealed = await cipher.sealRecord(await cipher.recordName(CURSOR_LABEL), new TextEncoder().encode(position));
  return sealed.toBase64({ alphabet: "base64url", omitPadding: true });
}

/** Opens what {@link sealToken} sealed, or returns `null` if it wasn't sealed with this key. */
async function openToken(cipher: ChunkCipher, sealed: Uint8Array<ArrayBuffer>): Promise<string | null> {
  const position = await cipher.openRecord(await cipher.recordName(CURSOR_LABEL), sealed);
  return position === null ? null : new TextDecoder().decode(position);
}

/** Decodes a cursor from a request, or returns `null` if it can't be one. */
function sealedToken(token: string): Uint8Array<ArrayBuffer> | null {
  try {
    const sealed = Uint8Array.fromBase64(token, { alphabet: "base64url" });
    return sealed.byteLength > SEAL_OVERHEAD ? sealed : null;
  } catch {
    return null;
  }
}

/** A record as a page carries it. */
type SealedRecord = MessageInitShape<typeof ExportRecordSchema>;

/** Seals `records`, naming each record and chunk once however many need it. */
async function sealAll(cipher: ChunkCipher, records: readonly PlainRecord[]): Promise<SealedRecord[]> {
  const names = new Map<string, Promise<Uint8Array<ArrayBuffer>>>();
  const nameOf = (label: string): Promise<Uint8Array<ArrayBuffer>> => {
    const name = names.get(label) ?? cipher.recordName(label);
    names.set(label, name);
    return name;
  };
  const chunks = new Map<string, Promise<Uint8Array>>();
  const chunkOf = (hash: string): Promise<Uint8Array> => {
    const name = chunks.get(hash) ?? cipher.name(hash).then((hex) => Uint8Array.fromHex(hex));
    chunks.set(hash, name);
    return name;
  };
  return Promise.all(
    records.map(async ({ label, value, root, needs, chunks: hashes }) => {
      const key = await nameOf(label);
      return {
        key,
        sealed: value === null ? new Uint8Array(0) : await cipher.sealRecord(key, value),
        root,
        records: joined(await Promise.all(needs.map(nameOf))),
        chunks: joined(await Promise.all(split(hashes).map(chunkOf))),
      };
    }),
  );
}

/** The SHA-256s in `hashes`, in hex. */
function split(hashes: Uint8Array): string[] {
  return Array.from({ length: hashes.byteLength / 32 }, (_, i) => hashes.subarray(i * 32, (i + 1) * 32).toHex());
}

function joined(parts: readonly Uint8Array[]): Uint8Array<ArrayBuffer> {
  const all = new Uint8Array(parts.reduce((n, part) => n + part.byteLength, 0));
  let at = 0;
  for (const part of parts) {
    all.set(part, at);
    at += part.byteLength;
  }
  return all;
}

function startOver(): Response {
  return text(410, "The export is too old to go on from, or the Volume was rolled back since: start a full one");
}

function text(status: number, message: string): Response {
  return new Response(message, { status, headers: NO_STORE });
}
