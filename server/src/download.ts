import { toHex } from "./volume/cipher";
import { SHA256_LENGTH, type Download } from "./volume/content";
import type { PackedExtents } from "./volume/extents";

/** What {@link serveDownload} needs from the Worker's environment. */
export interface DownloadSource {
  /**
   * Reads a chunk of the Volume whole, opened if it's sealed (ADR 0023),
   * or returns `null` if it's missing.
   */
  readonly read: (hash: string) => Promise<Uint8Array | null>;
  /** Calls the Worker itself to send a part of a large download, with {@link sendPart}. */
  readonly callForPart: (part: DownloadPart) => Promise<PartCall>;
  /** Looks a file up by ID in the Volume's object, through {@link Download}'s rules. */
  readonly lookup: (id: number) => Promise<Download | null>;
}

/**
 * Consecutive chunks of a file, and the bytes of them to send. One of a large
 * download goes to a call in the same Worker, which runs the same release, and
 * over RPC, which takes at most 32 MiB, so it has only its own chunks.
 */
export interface DownloadPart extends PackedExtents {
  /** The first byte to send, counted from the start of the part's first chunk. */
  readonly start: number;
  /** The last byte to send, counted likewise. */
  readonly end: number;
  /** How many of the file's chunks come before the part's. */
  readonly before: number;
  /** How many chunks the file has. */
  readonly of: number;
}

/** A call that's sending a part, which lasts until it's disposed of. */
export interface PartCall extends Disposable {
  /** The part's bytes, which fail if a chunk can't be read. */
  readonly bytes: ReadableStream<Uint8Array>;
}

/**
 * The most bytes one call sends: 25 GiB. Cloudflare allows each call 5 minutes
 * of CPU time, which is enough for about 65 GiB at the average chunk, and
 * allows one request 32 calls. The largest file, 400,000 chunks of 1 MiB,
 * takes 16.
 */
const PART_BYTES = 25 * 1024 ** 3;

/** A file ID in a URL: a positive decimal number, without leading zeros. */
const FILE_ID = /^[1-9][0-9]{0,15}$/;

/** The plain-text types shown inline, by extension. */
const TEXT = "text/plain; charset=utf-8";

/**
 * The types a browser shows inline: PDF, raster images, audio, video and
 * plain text (ADR 0025). Anything else is sent as an attachment, so a file
 * that could run script, such as HTML or SVG, never renders on the web
 * hostname, where it would have the user's access.
 */
const INLINE_TYPES: ReadonlyMap<string, string> = new Map([
  ["pdf", "application/pdf"],
  ["png", "image/png"],
  ["jpg", "image/jpeg"],
  ["jpeg", "image/jpeg"],
  ["gif", "image/gif"],
  ["webp", "image/webp"],
  ["avif", "image/avif"],
  ["bmp", "image/bmp"],
  ["mp3", "audio/mpeg"],
  ["m4a", "audio/mp4"],
  ["aac", "audio/aac"],
  ["oga", "audio/ogg"],
  ["ogg", "audio/ogg"],
  ["opus", "audio/ogg"],
  ["wav", "audio/wav"],
  ["flac", "audio/flac"],
  ["weba", "audio/webm"],
  ["mp4", "video/mp4"],
  ["m4v", "video/mp4"],
  ["mov", "video/quicktime"],
  ["webm", "video/webm"],
  ["ogv", "video/ogg"],
  ["txt", TEXT],
  ["log", TEXT],
]);

/**
 * The policy of a file sent as `type`, or as an attachment if it's
 * `undefined`. It stops the file running script or posting forms if a browser
 * ever took it for a page.
 *
 * A browser opens audio and video in a page of its own, which asks for the
 * file again. Under `sandbox` alone that page has no origin, so the browser
 * leaves the sign-in's cookies out of that request, and nothing plays.
 */
function policyOf(type: string | undefined): string {
  // Never add allow-scripts beside allow-same-origin: together they would let
  // a user's file run script with the access of whoever opens it.
  const sandbox = type !== undefined && /^(audio|video)\//.test(type) ? "sandbox allow-same-origin" : "sandbox";
  return `${sandbox}; frame-ancestors 'none'`;
}

/**
 * How many chunks a download has in memory at once, at most 1 MiB each: the
 * one being sent, and those read ahead of it, as most of a download's time
 * goes on waiting for R2. A cancelled download has read at most one fewer
 * than this for nothing.
 */
const CHUNKS_HELD = 4;

/** A byte range of a file, both ends included. */
interface ByteRange {
  readonly start: number;
  readonly end: number;
}

/**
 * Answers a `GET` or `HEAD` of file `fileId` of Volume `volume`, at
 * `/v1/volumes/<volume ID>/files/<file ID>` on the web hostname (ADR 0025):
 * its current Generation, streamed from its chunks, with `Range`, an `ETag`
 * naming the Generation, and headers that keep the browser from caching it
 * or running it, and other sites from embedding it. The caller has already
 * authenticated the request and checked the user may use the Volume.
 *
 * A download of more than `partBytes` is split over calls to the Worker
 * itself, as one request hasn't the CPU time for the largest files (#1020).
 * A smaller one is sent from here, which saves a call and its log line.
 */
export async function serveDownload(
  request: Request,
  source: DownloadSource,
  volume: string,
  fileId: string,
  partBytes = PART_BYTES,
): Promise<Response> {
  if (request.method !== "GET" && request.method !== "HEAD") {
    return new Response("Method not allowed", { status: 405, headers: { Allow: "GET, HEAD" } });
  }
  const id = FILE_ID.test(fileId) ? Number(fileId) : 0;
  const file = Number.isSafeInteger(id) && id > 0 ? await source.lookup(id) : null;
  if (file === null) {
    return new Response("No such file", { status: 404, headers: { "Cache-Control": "no-store" } });
  }

  if (!isReadable(file)) {
    console.warn({ message: "a Volume's object runs another release, so a download was refused", volume });
    return new Response("FlareFS is being updated; try again shortly", {
      status: 503,
      headers: { "Retry-After": "30", "Cache-Control": "no-store" },
    });
  }

  const type = INLINE_TYPES.get(extensionOf(file.name));
  const etag = `"${String(id)}.${String(file.generation)}"`;
  const headers = new Headers({
    ETag: etag,
    "Accept-Ranges": "bytes",
    "Cache-Control": "no-store",
    "X-Content-Type-Options": "nosniff",
    "Content-Security-Policy": policyOf(type),
    "Cross-Origin-Resource-Policy": "same-origin",
  });
  if (matches(request.headers.get("If-None-Match"), etag)) {
    return new Response(null, { status: 304, headers });
  }

  headers.set("Content-Type", type ?? "application/octet-stream");
  headers.set("Content-Disposition", disposition(type === undefined ? "attachment" : "inline", file.name));

  // A Range is honoured only for a GET (RFC 9110 §14.2), and only against
  // the Generation the client already has part of, so a resumed download
  // never splices two Generations.
  const ifRange = request.headers.get("If-Range");
  const rangeHeader =
    request.method === "GET" && (ifRange === null || ifRange === etag) ? request.headers.get("Range") : null;
  const range = rangeHeader === null ? null : parseRange(rangeHeader, file.size);
  if (range === "unsatisfiable") {
    headers.set("Content-Range", `bytes */${String(file.size)}`);
    return new Response(null, { status: 416, headers });
  }
  const { start, end } = range ?? { start: 0, end: file.size - 1 };
  const length = end - start + 1;
  headers.set("Content-Length", String(length));
  if (range !== null) {
    headers.set("Content-Range", `bytes ${String(start)}-${String(end)}/${String(file.size)}`);
  }
  const status = range === null ? 200 : 206;
  if (request.method === "HEAD" || length === 0) {
    return new Response(null, { status, headers });
  }

  // A fixed-length stream sends the Content-Length, so a download cut short
  // by a missing chunk shows as incomplete rather than ending early.
  const { readable, writable } = new FixedLengthStream(length);
  const parts = [...partsOf(file, start, end, partBytes)];
  const [only] = parts;
  const sent = only !== undefined && parts.length === 1 ? sendPart(source.read, only, writable) : sendParts(source.callForPart, parts, writable);
  sent.catch((err: unknown) => {
    console.error({ message: "streaming a download", volume, error: err instanceof Error ? err.message : String(err) });
  });
  return new Response(readable, { status, headers });
}

/**
 * Reports whether `file` has the form this release reads. For some minutes
 * after a deploy, a Volume's object can still run the release before, whose
 * answer may have another (see {@link Download}).
 */
function isReadable({ hashes, lengths }: Download): boolean {
  return hashes instanceof Uint8Array && lengths instanceof Uint32Array && hashes.byteLength === lengths.length * SHA256_LENGTH;
}

/**
 * Cuts bytes `start` to `end` of `file` into parts of at most `partBytes`
 * each, between chunks, so that no chunk is read twice. A part has at least
 * one chunk, whatever its length.
 */
export function* partsOf(file: Download, start: number, end: number, partBytes = PART_BYTES): Generator<DownloadPart> {
  const { hashes, lengths } = file;
  let first = 0;
  // Where the part's first chunk starts in the file.
  let offset = 0;
  for (let length = lengths[0]; length !== undefined && offset + length <= start; length = lengths[first]) {
    offset += length;
    first++;
  }
  while (first < lengths.length && offset <= end) {
    let last = first;
    let bytes = lengths[first] ?? 0;
    for (let next = lengths[last + 1]; next !== undefined && offset + bytes <= end && bytes + next <= partBytes; next = lengths[last + 1]) {
      bytes += next;
      last++;
    }
    yield {
      // Copies, as RPC would send the whole list with a view of it.
      hashes: hashes.slice(first * SHA256_LENGTH, (last + 1) * SHA256_LENGTH),
      lengths: lengths.slice(first, last + 1),
      start: Math.max(0, start - offset),
      end: Math.min(bytes, end - offset + 1) - 1,
      before: first,
      of: lengths.length,
    };
    offset += bytes;
    first = last + 1;
  }
}

/**
 * Sends `parts` to `writable`, one after the other, and closes it, or aborts
 * it and throws if one fails or the reader is gone. Each part's bytes pass
 * from stream to stream without script touching them, to keep
 * down the CPU time of this request, which every part goes through.
 */
async function sendParts(
  callForPart: DownloadSource["callForPart"],
  parts: readonly DownloadPart[],
  writable: WritableStream<Uint8Array>,
): Promise<void> {
  try {
    for (const part of parts) {
      // A part sends all its bytes or fails: the call's own fixed-length
      // stream fails if it's closed early, and a stream over RPC fails if the
      // call ends without closing it. So the next part's bytes never follow
      // a part that was cut short.
      using call = await callForPart(part);
      await call.bytes.pipeTo(writable, { preventClose: true });
    }
    await writable.close();
  } catch (err) {
    await writable.abort(err).catch(() => undefined);
    throw err;
  }
}

/**
 * Sends `part` to `writable` and closes it, or aborts it and throws if a
 * chunk can't be read or the reader is gone. It holds at most
 * {@link CHUNKS_HELD} chunks, however slow the reader is, and starts no more
 * reads once a write has failed. A sealed chunk is opened whole, so each
 * chunk is read whole and the bytes the part needs are sent.
 */
export async function sendPart(
  read: (hash: string) => Promise<Uint8Array | null>,
  part: DownloadPart,
  writable: WritableStream<Uint8Array>,
): Promise<void> {
  const { start, end, lengths } = part;
  const writer = writable.getWriter();
  // Its failure reaches the write or the close below as well.
  writer.closed.catch(() => undefined);
  try {
    // The next chunk to read, and where the next one to send starts.
    let next = 0;
    let offset = 0;
    // The chunks being read, or read and not yet sent, in order.
    const reads: Promise<Uint8Array>[] = [];
    for (;;) {
      while (next < lengths.length && reads.length < CHUNKS_HELD) {
        const reading = readWhole(read, part, next);
        // Met when its turn comes, unless the download ends first.
        reading.catch(() => undefined);
        reads.push(reading);
        next++;
      }
      const chunk = await reads.shift();
      if (chunk === undefined) {
        break;
      }
      // Resolves once the reader has taken the chunk.
      await writer.write(chunk.subarray(Math.max(0, start - offset), end - offset + 1));
      offset += chunk.byteLength;
    }
    await writer.close();
  } catch (err) {
    await writer.abort(err).catch(() => undefined);
    throw err;
  }
}

/** Reads chunk `index` of `part`, and throws if it's missing or isn't of the length it should be. */
async function readWhole(read: (hash: string) => Promise<Uint8Array | null>, part: DownloadPart, index: number): Promise<Uint8Array> {
  const { hashes, lengths, before, of } = part;
  const chunk = await read(toHex(hashes.subarray(index * SHA256_LENGTH, (index + 1) * SHA256_LENGTH)));
  // By its place, as the error is logged, and its hash would confirm a known file.
  const which = `chunk ${String(before + index + 1)} of ${String(of)}`;
  if (chunk === null) {
    throw new Error(`${which} is missing`);
  }
  if (chunk.byteLength !== lengths[index]) {
    throw new Error(`${which} is ${String(chunk.byteLength)} bytes, not ${String(lengths[index])}`);
  }
  return chunk;
}

/**
 * Reads a `Range` header's single byte range. Several ranges, or a header
 * that isn't a byte range, are ignored, and the whole file is sent, as RFC
 * 9110 allows.
 *
 * @returns the range, `null` to send the whole file, or `"unsatisfiable"` if
 * the range starts past the end.
 */
export function parseRange(header: string, size: number): ByteRange | "unsatisfiable" | null {
  const match = /^bytes=(\d*)-(\d*)$/.exec(header.trim());
  if (match === null) {
    return null;
  }
  const [, first = "", last = ""] = match;
  if (first === "") {
    // A suffix: the last bytes of the file.
    if (last === "") {
      return null;
    }
    const suffix = Number(last);
    return suffix === 0 || size === 0 ? "unsatisfiable" : { start: Math.max(0, size - suffix), end: size - 1 };
  }
  const start = Number(first);
  if (last !== "" && Number(last) < start) {
    return null;
  }
  if (start >= size) {
    return "unsatisfiable";
  }
  return { start, end: last === "" ? size - 1 : Math.min(Number(last), size - 1) };
}

/**
 * Reports whether an `If-None-Match` header names `etag`, or is `*`. Each
 * entity-tag is read whole, as one may hold a comma.
 */
function matches(header: string | null, etag: string): boolean {
  return header?.match(/(?:W\/)?"[^"]*"|\*/g)?.some((tag) => tag === "*" || tag.replace(/^W\//, "") === etag) === true;
}

/** The lower-case extension of `name`, or `""` if it has none. */
function extensionOf(name: string): string {
  const dot = name.lastIndexOf(".");
  return dot <= 0 ? "" : name.slice(dot + 1).toLowerCase();
}

/**
 * A `Content-Disposition` header naming `name` (RFC 6266): in UTF-8, and in
 * ASCII for browsers that don't read the UTF-8 form.
 */
export function disposition(kind: "inline" | "attachment", name: string): string {
  const ascii = name.replace(/[^\x20-\x7e]|["\\]/g, "_");
  const utf8 = encodeURIComponent(name).replace(/['()*]/g, (c) => `%${c.charCodeAt(0).toString(16).toUpperCase()}`);
  return `${kind}; filename="${ascii}"; filename*=UTF-8''${utf8}`;
}
