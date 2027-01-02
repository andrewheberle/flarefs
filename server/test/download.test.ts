import { env, exports } from "cloudflare:workers";
import { runInDurableObject } from "cloudflare:test";
import { beforeAll, describe, expect, it, vi } from "vitest";
import { disposition, parseRange, partsOf, serveDownload, type DownloadPart, type DownloadSource } from "../src/download";
import { Disposition, type Entry, type Reply } from "../src/gen/flarefs/v1/flarefs_pb";
import { MAX_EXTENTS, type Download } from "../src/volume/content";
import { connect, hello, type TestClient } from "./client";
import { cipherOf, sealOf, sealedKeyOf } from "./sealed";
import { devAuth } from "./key";
import { standInForProvider, type Browser } from "./oidc";
import worker from "../src/worker";
import { WEB_ORIGIN, send, signInWeb } from "./web";

/** A browser signed in on the web hostname, as everyone may use Volume `dev` there. */
let browser: Browser;

beforeAll(async () => {
  ({ browser } = await signInWeb(await standInForProvider()));
});

/** The signed-in browser's request to `path` on the web hostname. */
function web(path: string, init: RequestInit = {}): Promise<Response> {
  return browser.fetch(`${WEB_ORIGIN}${path}`, init);
}

function randomBytes(length: number): Uint8Array<ArrayBuffer> {
  const bytes = new Uint8Array(length);
  // It takes at most 64 KiB at once.
  for (let at = 0; at < length; at += 65_536) {
    crypto.getRandomValues(bytes.subarray(at, at + 65_536));
  }
  return bytes;
}

async function sha256(bytes: Uint8Array<ArrayBuffer>): Promise<Uint8Array> {
  return new Uint8Array(await crypto.subtle.digest("SHA-256", bytes));
}

function toHex(bytes: Uint8Array): string {
  return Array.from(bytes, (b) => b.toString(16).padStart(2, "0")).join("");
}

/** What a Reply of `kind` carries. */
type ResultOf<C> = Extract<Reply["result"], { case: C }> extends { value: infer V } ? V : never;

/** The reply's result, which must be a `kind`. */
function resultOf<C extends NonNullable<Reply["result"]["case"]>>(reply: Reply, kind: C): ResultOf<C> {
  const { result } = reply;
  if (result.case !== kind) {
    throw new Error(`expected ${kind}, got ${JSON.stringify(result)}`);
  }
  // Narrowed by the check above; TypeScript can't carry it through the generic.
  return result.value as ResultOf<C>;
}

/** A file written through a native Session. */
interface Written {
  readonly id: bigint;
  readonly generation: bigint;
  readonly content: Uint8Array<ArrayBuffer>;
  /** The chunks' hashes, in order. */
  readonly hashes: readonly string[];
}

/**
 * Writes a file named `name` in the dev Volume's root through a native
 * Session, as chunks of the given lengths of random bytes, and leaves the
 * Session open with its Handle released.
 */
async function write(client: TestClient, name: string, lengths: readonly number[]): Promise<Written> {
  const chunks = lengths.map(randomBytes);
  const hashes = await Promise.all(chunks.map(sha256));
  for (const [i, chunk] of chunks.entries()) {
    const response = await send(
      new Request(`https://flarefs.test/v1/volumes/dev/chunks/${toHex(hashes[i] ?? new Uint8Array())}`, {
        method: "PUT",
        body: chunk,
        headers: { ...(await devAuth()), "Content-Length": String(chunk.byteLength) },
      }),
    );
    expect(response.ok).toBe(true);
  }
  const committed = await commitNew(client, name, hashes.map((sha256, i) => ({ sha256, length: lengths[i] ?? 0 })));
  const size = lengths.reduce((a, b) => a + b, 0);
  const content = new Uint8Array(size);
  let at = 0;
  for (const chunk of chunks) {
    content.set(chunk, at);
    at += chunk.byteLength;
  }
  return { id: committed.id, generation: committed.generation, content, hashes: hashes.map(toHex) };
}

/** Makes a file named `name` in the dev Volume's root, of chunks it already has. */
async function commitNew(client: TestClient, name: string, extents: readonly { sha256: Uint8Array; length: number }[]): Promise<Pick<Entry, "id" | "generation">> {
  const opened = resultOf(
    await client.call({
      case: "open",
      value: { path: [name], disposition: Disposition.CREATE, access: { read: true, write: true }, share: { read: true, write: true, delete: true } },
    }),
    "open",
  );
  const committed = resultOf(
    await client.call({
      case: "commit",
      value: {
        id: opened.entry?.id ?? 0n,
        handle: opened.handle,
        baseGeneration: opened.entry?.generation ?? 0n,
        size: BigInt(extents.reduce((n, e) => n + e.length, 0)),
        extents: [...extents],
      },
    }),
    "commit",
  );
  await client.call({ case: "release", value: { handle: opened.handle } });
  return committed;
}

function fileUrl(id: bigint | string): string {
  return `/v1/volumes/dev/files/${String(id)}`;
}

describe("the download route", () => {
  let client: TestClient;
  let pdf: Written;

  beforeAll(async () => {
    client = await connect();
    await client.call(hello());
    // Three chunks, so ranges cross extents' edges.
    pdf = await write(client, `report-${crypto.randomUUID()}.PDF`, [100, 50, 200]);
  });

  it("sends a whole file, with headers that keep it from being cached, sniffed or run", async () => {
    const response = await web(fileUrl(pdf.id));
    expect(response.status).toBe(200);
    expect(new Uint8Array(await response.arrayBuffer())).toEqual(pdf.content);
    expect(Object.fromEntries(response.headers)).toMatchObject({
      "content-length": "350",
      "content-type": "application/pdf",
      etag: `"${String(pdf.id)}.${String(pdf.generation)}"`,
      "accept-ranges": "bytes",
      "cache-control": "no-store",
      "x-content-type-options": "nosniff",
      "content-security-policy": "sandbox; frame-ancestors 'none'",
      "cross-origin-resource-policy": "same-origin",
    });
    expect(response.headers.get("Content-Disposition")).toMatch(/^inline; /);
  });

  it.each([
    { name: "a range across extents", range: "bytes=90-160", start: 90, end: 160 },
    { name: "a range within an extent", range: "bytes=110-119", start: 110, end: 119 },
    { name: "an open-ended range", range: "bytes=300-", start: 300, end: 349 },
    { name: "a suffix", range: "bytes=-10", start: 340, end: 349 },
    { name: "a range past the end", range: "bytes=340-1000", start: 340, end: 349 },
    { name: "the first byte", range: "bytes=0-0", start: 0, end: 0 },
  ])("sends $name", async ({ range, start, end }) => {
    const response = await web(fileUrl(pdf.id), { headers: { Range: range } });
    expect(response.status).toBe(206);
    expect(response.headers.get("Content-Range")).toBe(`bytes ${String(start)}-${String(end)}/350`);
    expect(response.headers.get("Content-Length")).toBe(String(end - start + 1));
    expect(new Uint8Array(await response.arrayBuffer())).toEqual(pdf.content.slice(start, end + 1));
  });

  it("answers 416 to a range starting past the end", async () => {
    const response = await web(fileUrl(pdf.id), { headers: { Range: "bytes=350-" } });
    expect(response.status).toBe(416);
    expect(response.headers.get("Content-Range")).toBe("bytes */350");
  });

  it("sends the whole file for several ranges", async () => {
    const response = await web(fileUrl(pdf.id), { headers: { Range: "bytes=0-1,5-6" } });
    expect(response.status).toBe(200);
    expect((await response.arrayBuffer()).byteLength).toBe(350);
  });

  it("honours a range only for the Generation the client has", async () => {
    const etag = `"${String(pdf.id)}.${String(pdf.generation)}"`;
    const same = await web(fileUrl(pdf.id), { headers: { Range: "bytes=0-9", "If-Range": etag } });
    const other = await web(fileUrl(pdf.id), { headers: { Range: "bytes=0-9", "If-Range": `"${String(pdf.id)}.0"` } });
    expect([same.status, other.status]).toEqual([206, 200]);
    await same.arrayBuffer();
    expect((await other.arrayBuffer()).byteLength).toBe(350);
  });

  it("answers 304 when the client has the current Generation", async () => {
    const etag = `"${String(pdf.id)}.${String(pdf.generation)}"`;
    const response = await web(fileUrl(pdf.id), { headers: { "If-None-Match": etag } });
    expect(response.status).toBe(304);
    expect(response.headers.get("ETag")).toBe(etag);
  });

  it("ignores a Range on a HEAD", async () => {
    const past = await web(fileUrl(pdf.id), { method: "HEAD", headers: { Range: "bytes=350-" } });
    const within = await web(fileUrl(pdf.id), { method: "HEAD", headers: { Range: "bytes=0-9" } });
    expect([past.status, within.status]).toEqual([200, 200]);
    expect(within.headers.get("Content-Length")).toBe("350");
    expect(within.headers.get("Content-Range")).toBeNull();
  });

  it.each([
    { name: "a list holding the current ETag", header: (etag: string) => `"other", ${etag}`, status: 304 },
    { name: "a weak form of the current ETag", header: (etag: string) => `W/${etag}`, status: 304 },
    { name: "a wildcard", header: () => "*", status: 304 },
    { name: "an ETag holding a comma and a star", header: () => `"unrelated,*,tag"`, status: 200 },
  ])("answers $status to If-None-Match with $name", async ({ header, status }) => {
    const etag = `"${String(pdf.id)}.${String(pdf.generation)}"`;
    const response = await web(fileUrl(pdf.id), { headers: { "If-None-Match": header(etag) } });
    await response.arrayBuffer();
    expect(response.status).toBe(status);
  });

  it("answers a HEAD without a body", async () => {
    const response = await web(fileUrl(pdf.id), { method: "HEAD" });
    expect(response.status).toBe(200);
    expect(response.headers.get("Content-Length")).toBe("350");
    expect(await response.text()).toBe("");
  });

  it("names a new ETag after a Commit", async () => {
    const file = await write(client, `etag-${crypto.randomUUID()}.txt`, [10]);
    const before = (await web(fileUrl(file.id))).headers.get("ETag");
    const opened = resultOf(await client.call({ case: "open", value: { path: [(await nameOf(file.id)) ?? ""], disposition: Disposition.OPEN, access: { write: true }, share: { read: true, write: true, delete: true } } }), "open");
    resultOf(
      await client.call({
        case: "commit",
        value: { id: file.id, handle: opened.handle, baseGeneration: file.generation, size: 0n, extents: [] },
      }),
      "commit",
    );
    await client.call({ case: "release", value: { handle: opened.handle } });
    const after = await web(fileUrl(file.id));
    expect(after.headers.get("ETag")).not.toBe(before);
    expect(after.headers.get("Content-Length")).toBe("0");
    expect(await after.text()).toBe("");
  });

  it.each([
    { name: "PDF", ext: "pdf", type: "application/pdf", kind: "inline" },
    { name: "a raster image", ext: "png", type: "image/png", kind: "inline" },
    { name: "audio", ext: "mp3", type: "audio/mpeg", kind: "inline" },
    { name: "video", ext: "mp4", type: "video/mp4", kind: "inline" },
    { name: "plain text", ext: "txt", type: "text/plain; charset=utf-8", kind: "inline" },
    { name: "HTML", ext: "html", type: "application/octet-stream", kind: "attachment" },
    { name: "SVG", ext: "svg", type: "application/octet-stream", kind: "attachment" },
    { name: "a Word document", ext: "docx", type: "application/octet-stream", kind: "attachment" },
  ])("sends $name as $kind", async ({ ext, type, kind }) => {
    const file = await write(client, `file-${crypto.randomUUID()}.${ext}`, [5]);
    const response = await web(fileUrl(file.id));
    await response.arrayBuffer();
    expect(response.headers.get("Content-Type")).toBe(type);
    expect(response.headers.get("Content-Disposition")?.split(";")[0]).toBe(kind);
  });

  const SANDBOX = "sandbox; frame-ancestors 'none'";
  const MEDIA = "sandbox allow-same-origin; frame-ancestors 'none'";

  it.each([
    ...["mp3", "m4a", "aac", "oga", "ogg", "opus", "wav", "flac", "weba"].map((ext) => ({ ext, policy: MEDIA })),
    ...["mp4", "m4v", "mov", "webm", "ogv"].map((ext) => ({ ext, policy: MEDIA })),
    ...["pdf", "png", "jpg", "jpeg", "gif", "webp", "avif", "bmp", "txt", "log"].map((ext) => ({ ext, policy: SANDBOX })),
    ...["html", "svg", "docx", "mkv"].map((ext) => ({ ext, policy: SANDBOX })),
  ])("sends a .$ext file with the policy $policy", async ({ ext, policy }) => {
    const file = await write(client, `policy-${crypto.randomUUID()}.${ext}`, [5]);
    const whole = await web(fileUrl(file.id));
    const range = await web(fileUrl(file.id), { headers: { Range: "bytes=0-1" } });
    await Promise.all([whole.arrayBuffer(), range.arrayBuffer()]);
    expect([whole.status, range.status]).toEqual([200, 206]);
    for (const response of [whole, range]) {
      expect(response.headers.get("Content-Security-Policy")).toBe(policy);
      expect(response.headers.get("X-Content-Type-Options")).toBe("nosniff");
    }
  });

  it("sends a file without an extension as an attachment", async () => {
    const file = await write(client, `Makefile-${crypto.randomUUID()}`, [5]);
    const response = await web(fileUrl(file.id));
    await response.arrayBuffer();
    expect(response.headers.get("Content-Disposition")?.split(";")[0]).toBe("attachment");
  });

  it.each([
    { name: "a file ID that doesn't exist", id: "999999999" },
    { name: "the root folder", id: "1" },
    { name: "an ID that isn't a number", id: "abc" },
    { name: "an ID with a leading zero", id: "01" },
    { name: "an ID beyond a safe number", id: "9999999999999999" },
  ])("answers 404 for $name", async ({ id }) => {
    const response = await web(fileUrl(id));
    expect(response.status).toBe(404);
  });

  it("answers 404 for a Delete pending file", async () => {
    const file = await write(client, `doomed-${crypto.randomUUID()}.txt`, [5]);
    const name = (await nameOf(file.id)) ?? "";
    const opened = resultOf(
      await client.call({ case: "open", value: { path: [name], disposition: Disposition.OPEN, access: { delete: true }, share: { read: true, write: true, delete: true } } }),
      "open",
    );
    resultOf(await client.call({ case: "setDelete", value: { id: file.id, handle: opened.handle, deletePending: true } }), "setDelete");
    const response = await web(fileUrl(file.id));
    await client.call({ case: "release", value: { handle: opened.handle } });
    expect(response.status).toBe(404);
  });

  it("refuses methods other than GET and HEAD", async () => {
    const response = await web(fileUrl(pdf.id), { method: "POST", headers: { Origin: WEB_ORIGIN } });
    expect(response.status).toBe(405);
    expect(response.headers.get("Allow")).toBe("GET, HEAD");
  });

  it("cuts a download short when a chunk is missing, and tells the Volume it's lost", async () => {
    const error = vi.spyOn(console, "error").mockImplementation(() => undefined);
    const file = await write(client, `broken-${crypto.randomUUID()}.bin`, [10, 10]);
    const missing = file.hashes[1] ?? "";
    await env.CHUNKS.delete(await sealedKeyOf(missing));
    const response = await web(fileUrl(file.id));
    expect(response.status).toBe(200);
    await expect(response.arrayBuffer()).rejects.toThrow();
    // Without the hash, which would confirm a known file.
    await vi.waitFor(() => {
      expect(error).toHaveBeenCalledWith({ message: "streaming a download", volume: "dev", error: "chunk 2 of 2 is missing" });
    });
    expect(JSON.stringify(error.mock.calls)).not.toContain(missing);
    // Reported after the response, so it's awaited here (ADR 0030).
    const lost = (hash: string): Promise<boolean> =>
      runInDurableObject(env.VOLUMES.get(env.VOLUMES.idFromName("dev")), (_, state) =>
        state.storage.sql
          .exec<{ lost: number }>(
            "SELECT lost_ns IS NOT NULL AS lost FROM chunks WHERE hash = ?",
            Uint8Array.from(hash.match(/../g) ?? [], (h) => Number.parseInt(h, 16)).buffer,
          )
          .one().lost === 1,
      );
    await vi.waitFor(async () => {
      expect(await lost(missing)).toBe(true);
    });
    expect(await lost(file.hashes[0] ?? "")).toBe(false);
    vi.restoreAllMocks();
  });

  it("cuts a download short when a chunk is of the wrong length, and logs which without its hash", async () => {
    const error = vi.spyOn(console, "error").mockImplementation(() => undefined);
    const file = await write(client, `short-${crypto.randomUUID()}.bin`, [10, 10]);
    const hash = file.hashes[1] ?? "";
    await env.CHUNKS.put(await sealedKeyOf(hash), await sealOf(await cipherOf(), { hash, bytes: new Uint8Array(4) }));
    const response = await web(fileUrl(file.id));
    await expect(response.arrayBuffer()).rejects.toThrow();
    await vi.waitFor(() => {
      expect(error).toHaveBeenCalledWith({ message: "streaming a download", volume: "dev", error: "chunk 2 of 2 is 4 bytes, not 10" });
    });
    expect(JSON.stringify(error.mock.calls)).not.toContain(hash);
    vi.restoreAllMocks();
  });

  // The local tests don't apply Cloudflare's limits on a request's calls and
  // CPU time, but they do apply the 32 MiB one on what the Volume's object
  // may answer the Worker with, so a HEAD is enough to test that.
  it("finds a file of the most chunks a file can have", { timeout: 120_000 }, async () => {
    const chunk = await write(client, `chunk-${crypto.randomUUID()}.bin`, [10]);
    const extent = { sha256: await sha256(chunk.content), length: 10 };
    const file = await commitNew(client, `largest-${crypto.randomUUID()}.bin`, new Array<typeof extent>(MAX_EXTENTS).fill(extent));
    const response = await web(fileUrl(file.id), { method: "HEAD" });
    expect(response.status).toBe(200);
    expect(response.headers.get("Content-Length")).toBe(String(MAX_EXTENTS * 10));
  });

  // For some minutes after a deploy, the Worker and a Volume's object can run
  // different releases. A download may fail then, but never sends wrong bytes.
  describe("while the Worker and the Volume's object run different releases", () => {
    it.each<{ method: string; headers: Record<string, string> }>([
      { method: "GET", headers: {} },
      { method: "GET", headers: { Range: "bytes=2-3" } },
      { method: "HEAD", headers: {} },
    ])("answers 503 to a $method with $headers if the object is of v0.11.0 or before", async ({ method, headers }) => {
      const warn = vi.spyOn(console, "warn").mockImplementation(() => undefined);
      const read = vi.fn(() => Promise.resolve(new Uint8Array(10)));
      // What such an object answers: each chunk as an object of its own.
      const old = { name: "old.bin", generation: 1, size: 10, extents: [{ hash: "00".repeat(32), length: 10 }] };
      const response = await serveDownload(
        new Request("https://flarefs.test/", { method, headers }),
        // Not a Download, which is the point of the test.
        { read, callForPart: unsplit, lookup: () => Promise.resolve(old as unknown as Download) },
        "dev",
        "2",
      );
      expect(response.status).toBe(503);
      expect(response.headers.get("Retry-After")).toBe("30");
      expect(response.headers.get("Content-Length")).not.toBe("10");
      expect(read).not.toHaveBeenCalled();
      expect(warn).toHaveBeenCalledOnce();
      vi.restoreAllMocks();
    });

    it("gives a Worker of v0.11.0 or before no list of extents, so it fails before it sends any content", async () => {
      const file = await env.VOLUMES.get(env.VOLUMES.idFromName("dev")).download(Number(pdf.id));
      // That Worker reads `extents.length` before it answers with content, and
      // throws if there's no `extents`. An `extents` of another form could be misread.
      expect(file).toMatchObject({ size: 350 });
      expect(file).not.toHaveProperty("extents");
    });
  });

  /** The name of file `id` in the dev Volume's root, from a listing. */
  async function nameOf(id: bigint): Promise<string | undefined> {
    const listing = resultOf(await client.call({ case: "readDir", value: { folder: 1n } }), "readDir");
    return listing.entries.find((e) => e.id === id)?.name;
  }
});

/** A file of random chunks that only a fake `read` knows, for what the Volume and R2 can't show. */
interface Fake {
  readonly file: Download;
  readonly content: Uint8Array<ArrayBuffer>;
  /** The chunks by their hash, which is their place in the file. */
  readonly chunks: ReadonlyMap<string, Uint8Array>;
}

function fakeFile(lengths: readonly number[]): Fake {
  const size = lengths.reduce((a, b) => a + b, 0);
  const content = randomBytes(size);
  const hashes = new Uint8Array(lengths.length * 32);
  const chunks = new Map<string, Uint8Array>();
  let at = 0;
  for (const [i, length] of lengths.entries()) {
    const hash = hashes.subarray(i * 32, (i + 1) * 32);
    new DataView(hash.buffer, hash.byteOffset).setUint32(0, i);
    chunks.set(toHex(hash), content.subarray(at, at + length));
    at += length;
  }
  return { file: { name: "fake.bin", generation: 1, size, hashes, lengths: Uint32Array.from(lengths) }, content, chunks };
}

/** For a download that's sent in one part, so it makes no calls. */
function unsplit(): never {
  throw new Error("a part was sent by a call");
}

/** The body of `response`, which must have one. The Workers types leave what a body holds as `any`, and it's always bytes, hence the cast. */
function bodyOf(response: Response): ReadableStream<Uint8Array> {
  if (response.body === null) {
    throw new Error("expected a body");
  }
  return response.body as ReadableStream<Uint8Array>;
}

/** Waits long enough for any read that's going to start to have started. */
async function settle(): Promise<void> {
  await new Promise((resolve) => setTimeout(resolve, 50));
}

describe("reading ahead", () => {
  it("reads 4 chunks at once, and sends them in order whichever arrives first", async () => {
    const { file, content, chunks } = fakeFile([10, 20, 30, 40, 50, 60]);
    const waiting: (() => void)[] = [];
    const read = vi.fn(async (hash: string) => {
      await new Promise<void>((resolve) => waiting.push(resolve));
      return chunks.get(hash) ?? null;
    });
    const response = await serveDownload(new Request("https://flarefs.test/"), { read, callForPart: unsplit, lookup: () => Promise.resolve(file) }, "dev", "2");
    const body = response.arrayBuffer();
    await settle();
    expect(read).toHaveBeenCalledTimes(4);
    // The last one asked for answers first, each time.
    while (waiting.length > 0) {
      waiting.pop()?.();
      await settle();
    }
    expect(new Uint8Array(await body)).toEqual(content);
    expect(read).toHaveBeenCalledTimes(6);
  });

  it("holds no more than 4 chunks for a slow reader, and reads no more once it cancels", async () => {
    vi.spyOn(console, "error").mockImplementation(() => undefined);
    const { file, content, chunks } = fakeFile(new Array<number>(20).fill(10));
    const read = vi.fn((hash: string) => Promise.resolve(chunks.get(hash) ?? null));
    const response = await serveDownload(new Request("https://flarefs.test/"), { read, callForPart: unsplit, lookup: () => Promise.resolve(file) }, "dev", "2");
    const reader = bodyOf(response).getReader();
    await settle();
    expect(read).toHaveBeenCalledTimes(4);
    expect((await reader.read()).value).toEqual(content.slice(0, 10));
    await settle();
    expect(read).toHaveBeenCalledTimes(5);
    await reader.cancel();
    await settle();
    expect(read).toHaveBeenCalledTimes(5);
    vi.restoreAllMocks();
  });
});

const GIB = 1024 ** 3;

describe("splitting a download over calls", () => {
  const volume = { id: "dev", label: "FlareFS dev", users: ["*"] };
  let client: TestClient;
  let file: Written;

  beforeAll(async () => {
    client = await connect();
    await client.call(hello());
    file = await write(client, `parts-${crypto.randomUUID()}.bin`, [100, 50, 200, 30, 70]);
  });

  /** Asks for `id` in parts of up to 200 bytes, each sent by a call to the Worker itself, as the route does with larger ones. */
  async function inParts(id: bigint, headers: Record<string, string> = {}): Promise<{ response: Response; parts: DownloadPart[] }> {
    const parts: DownloadPart[] = [];
    const source: DownloadSource = {
      read: unsplit,
      lookup: (n) => env.VOLUMES.get(env.VOLUMES.idFromName("dev")).download(n),
      callForPart: (part) => {
        parts.push(part);
        return exports.DownloadParts.send(volume, part);
      },
    };
    const response = await serveDownload(new Request("https://flarefs.test/", { headers }), source, "dev", String(id), 200);
    return { response, parts };
  }

  it("sends a file of several parts whole, with the headers of one download", async () => {
    const { response, parts } = await inParts(file.id);
    expect(response.status).toBe(200);
    expect(response.headers.get("Content-Length")).toBe("450");
    expect(new Uint8Array(await response.arrayBuffer())).toEqual(file.content);
    // 100 and 50, 200, then 30 and 70: no chunk is cut, so none is read twice.
    expect(parts.map((p) => p.lengths.length)).toEqual([2, 1, 2]);
  });

  it("sends a range that starts in one part and ends in another", async () => {
    const { response, parts } = await inParts(file.id, { Range: "bytes=120-400" });
    expect(response.status).toBe(206);
    expect(response.headers.get("Content-Range")).toBe("bytes 120-400/450");
    expect(new Uint8Array(await response.arrayBuffer())).toEqual(file.content.slice(120, 401));
    expect(parts.length).toBeGreaterThan(1);
  });

  it("fails when a later part's chunk is missing, and logs which by its place in the file", async () => {
    const error = vi.spyOn(console, "error").mockImplementation(() => undefined);
    const broken = await write(client, `broken-parts-${crypto.randomUUID()}.bin`, [150, 60, 150]);
    await env.CHUNKS.delete(await sealedKeyOf(broken.hashes[2] ?? ""));
    const { response } = await inParts(broken.id);
    await expect(response.arrayBuffer()).rejects.toThrow();
    await vi.waitFor(() => {
      expect(error).toHaveBeenCalledWith({ message: "streaming part of a download", volume: "dev", error: "chunk 3 of 3 is missing" });
    });
    vi.restoreAllMocks();
  });

  it.each<{ name: string; callForPart: DownloadSource["callForPart"] }>([
    { name: "can't be called", callForPart: () => Promise.reject(new Error("no such call")) },
    {
      name: "ends early as if it were whole",
      callForPart: (part) =>
        Promise.resolve({ bytes: bodyOf(new Response(new Uint8Array(part.end - part.start))), [Symbol.dispose]: () => undefined }),
    },
  ])("fails when a part $name", async ({ callForPart }) => {
    vi.spyOn(console, "error").mockImplementation(() => undefined);
    const fake = fakeFile([200, 200]);
    const source = { read: unsplit, callForPart, lookup: (): Promise<Download> => Promise.resolve(fake.file) };
    const response = await serveDownload(new Request("https://flarefs.test/"), source, "dev", "2", 200);
    await expect(response.arrayBuffer()).rejects.toThrow();
    vi.restoreAllMocks();
  });

  it("holds each part's call until the part is sent, as Cloudflare would end it sooner, and then lets it go", async () => {
    const { file: whole, content } = fakeFile([200, 200]);
    const events: string[] = [];
    const callForPart: DownloadSource["callForPart"] = (part) => {
      events.push(`called ${String(part.before)}`);
      const bytes = new ReadableStream<Uint8Array>({
        async start(controller): Promise<void> {
          await settle();
          controller.enqueue(content.slice(part.before * 200, (part.before + 1) * 200));
          events.push(`sent ${String(part.before)}`);
          controller.close();
        },
      });
      return Promise.resolve({ bytes, [Symbol.dispose]: () => void events.push(`let go ${String(part.before)}`) });
    };
    const source = { read: unsplit, callForPart, lookup: (): Promise<Download> => Promise.resolve(whole) };
    const response = await serveDownload(new Request("https://flarefs.test/"), source, "dev", "2", 200);
    expect(new Uint8Array(await response.arrayBuffer())).toEqual(content);
    expect(events).toEqual(["called 0", "sent 0", "let go 0", "called 1", "sent 1", "let go 1"]);
  });

  it("starts no more parts once the reader cancels", async () => {
    vi.spyOn(console, "error").mockImplementation(() => undefined);
    const { response, parts } = await inParts(file.id);
    await response.body?.cancel();
    await settle();
    expect(parts).toHaveLength(1);
    vi.restoreAllMocks();
  });

  it("splits a file of over 25 GiB on the download route", async () => {
    const error = vi.spyOn(console, "error").mockImplementation(() => undefined);
    const chunk = await write(client, `mib-${crypto.randomUUID()}.bin`, [1024 * 1024]);
    const extent = { sha256: await sha256(chunk.content), length: 1024 * 1024 };
    const large = await commitNew(client, `large-${crypto.randomUUID()}.bin`, new Array<typeof extent>(25 * 1024 + 1).fill(extent));
    const response = await web(fileUrl(large.id));
    expect(response.headers.get("Content-Length")).toBe(String(25 * GIB + 1024 * 1024));
    const reader = bodyOf(response).getReader();
    expect((await reader.read()).value?.slice(0, 1000)).toEqual(chunk.content.slice(0, 1000));
    await reader.cancel();
    // Only a call logs this, so the route made one.
    await vi.waitFor(() => {
      expect(error).toHaveBeenCalledWith(expect.objectContaining({ message: "streaming part of a download" }));
    });
    vi.restoreAllMocks();
  });

  it("can't be reached by a request from outside, which only ever gets the Worker's own fetch handler", async () => {
    await expect(exports.DownloadParts.fetch("https://flarefs.test/")).rejects.toThrow(/fetch/);
    expect(Reflect.ownKeys(worker)).toEqual(["fetch"]);
  });
});

describe("partsOf", () => {
  // Cloudflare allows one request 32 calls to Workers, itself included.
  it.each([
    { name: "1 MiB", length: 1024 * 1024, calls: 16 },
    { name: "just over what packs evenly", length: 1024 * 1024 - 1, calls: 16 },
    { name: "256 KiB", length: 256 * 1024, calls: 4 },
  ])("sends the largest file, of chunks of $name, in $calls calls", ({ length, calls }) => {
    const lengths = new Uint32Array(MAX_EXTENTS).fill(length);
    const file = { name: "largest.bin", generation: 1, size: MAX_EXTENTS * length, hashes: new Uint8Array(MAX_EXTENTS * 32), lengths };
    const parts = [...partsOf(file, 0, file.size - 1)];
    expect(parts).toHaveLength(calls);
    expect(parts.reduce((n, p) => n + p.end - p.start + 1, 0)).toBe(file.size);
  });
});

describe("parseRange", () => {
  it.each([
    { header: "bytes=0-9", size: 100, want: { start: 0, end: 9 } },
    { header: "bytes=90-", size: 100, want: { start: 90, end: 99 } },
    { header: "bytes=-10", size: 100, want: { start: 90, end: 99 } },
    { header: "bytes=-200", size: 100, want: { start: 0, end: 99 } },
    { header: "bytes=50-500", size: 100, want: { start: 50, end: 99 } },
    { header: "bytes=100-", size: 100, want: "unsatisfiable" },
    { header: "bytes=-0", size: 100, want: "unsatisfiable" },
    { header: "bytes=0-", size: 0, want: "unsatisfiable" },
    { header: "bytes=-5", size: 0, want: "unsatisfiable" },
    { header: "bytes=9-0", size: 100, want: null },
    { header: "bytes=-", size: 100, want: null },
    { header: "bytes=0-1,4-5", size: 100, want: null },
    { header: "items=0-1", size: 100, want: null },
    { header: "bytes=a-b", size: 100, want: null },
  ])("reads $header of $size bytes", ({ header, size, want }) => {
    expect(parseRange(header, size)).toEqual(want);
  });
});

describe("disposition", () => {
  it.each([
    { name: "report.pdf", want: `inline; filename="report.pdf"; filename*=UTF-8''report.pdf` },
    { name: "Café menu.txt", want: `inline; filename="Caf_ menu.txt"; filename*=UTF-8''Caf%C3%A9%20menu.txt` },
    { name: 'say "hi" (1).txt', want: `inline; filename="say _hi_ (1).txt"; filename*=UTF-8''say%20%22hi%22%20%281%29.txt` },
    { name: "back\\slash's.txt", want: `inline; filename="back_slash's.txt"; filename*=UTF-8''back%5Cslash%27s.txt` },
  ])("names $name", ({ name, want }) => {
    expect(disposition("inline", name)).toBe(want);
  });
});
