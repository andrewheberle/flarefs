import { create } from "@bufbuild/protobuf";
import { readFileSync } from "node:fs";
import { describe, expect, it } from "vitest";
import { CHUNK_MAX } from "../src/chunker";
import { Code, EntrySchema, Kind, type Entry } from "../src/gen/flarefs/v1/flarefs_pb";
import { RequestFailed } from "../src/api";
import { Disconnected, NotRenewed, Refused } from "../src/session";
import { Content, MAX_CHUNKS, TooLarge, TooManyCopies, Unconfirmed, copyName, settle, upload, uploadProblem, type Asked, type Sent, type UploadAs, type UploadOutcome, type UploadProgress } from "../src/upload";
import { FakeSession, entry } from "./fake";

const READONLY = 0x1;
const never = new AbortController().signal;

const tree = (): FakeSession =>
  new FakeSession([
    entry(2, 1, "Docs", Kind.FOLDER),
    entry(3, 2, "report.txt", Kind.FILE, { size: 3n }),
    entry(4, 2, "Sub", Kind.FOLDER),
    entry(5, 2, "fixed.txt", Kind.FILE, { attributes: READONLY }),
  ]);

/** Content of `chunks` chunks, all different: each is a megabyte of one byte, which only the maximum cuts. */
const contentOf = (chunks: number): Content => new Content(new Blob(Array.from({ length: chunks }, (_, i) => new Uint8Array(CHUNK_MAX).fill(i + 1))));

/** Uploads `name` to Docs. */
function run(
  session: FakeSession,
  name: string,
  as: UploadAs,
  content = contentOf(1),
  signal = never,
  onProgress: (p: UploadProgress) => void = () => undefined,
  // As if the user had just been asked about the file there.
  asked: Asked | null = [...session.entries.values()].find((e) => e.parent === 2n && e.name === name) ?? null,
): Promise<UploadOutcome> {
  return upload({ session, store: session.store, folder: ["Docs"], name, content, as, asked }, signal, onProgress);
}

describe("upload", () => {
  it("creates a new file with its content, once its chunks are there", async () => {
    const session = tree();
    const outcome = await run(session, "new.bin", "new", contentOf(3));
    expect(outcome).toMatchObject({ kind: "done", entry: { name: "new.bin", size: BigInt(3 * CHUNK_MAX), generation: 1n } });
    expect(session.calls).toEqual(["lookup Docs/new.bin", "missingChunks 3", "createFile Docs/new.bin"]);
    expect(session.handles.size).toBe(0);
  });

  it("uploads an empty file", async () => {
    const session = tree();
    expect(await run(session, "empty", "new", contentOf(0))).toMatchObject({ kind: "done", entry: { size: 0n } });
    expect(session.store.sent).toEqual([]);
  });

  it("sends only the chunks the Volume lacks, each once", async () => {
    const session = tree();
    await run(session, "first.bin", "new", contentOf(2));
    session.store.sent.length = 0;
    const zeros = new Uint8Array(CHUNK_MAX);
    const content = new Content(new Blob([new Uint8Array(CHUNK_MAX).fill(1), zeros, zeros, new Uint8Array(CHUNK_MAX).fill(2)]));
    const outcome = await run(session, "second.bin", "new", content);
    expect(session.store.sent).toHaveLength(1);
    expect(outcome.kind === "done" && session.contents.get(outcome.entry.id)).toHaveLength(4);
  });

  it("says how far it has got", async () => {
    const seen: UploadProgress[] = [];
    await run(tree(), "new.bin", "new", contentOf(2), never, (p) => seen.push(p));
    expect(seen).toEqual([
      { phase: "reading", done: CHUNK_MAX },
      { phase: "reading", done: 2 * CHUNK_MAX },
      { phase: "sending", done: 0 },
      { phase: "sending", done: CHUNK_MAX },
      { phase: "sending", done: 2 * CHUNK_MAX },
      { phase: "saving", done: 2 * CHUNK_MAX },
    ]);
  });

  it("replaces a file through a Handle it holds throughout, keeping its ID", async () => {
    const session = tree();
    session.store.before = () => {
      expect([...session.handles.values()]).toEqual([3n]);
    };
    expect(await run(session, "report.txt", "replace")).toMatchObject({ kind: "done", entry: { id: 3n, size: BigInt(CHUNK_MAX), generation: 1n } });
    expect(session.calls).toEqual(["openToReplace Docs/report.txt", "missingChunks 1", "commit", "release"]);
  });

  it("asks before it replaces a file, whatever its case, having sent nothing", async () => {
    const session = tree();
    expect(await run(session, "REPORT.txt", "new")).toEqual({ kind: "conflict", conflict: "exists", asked: { id: 3n, generation: 0n } });
    expect(session.store.sent).toEqual([]);
  });

  it("asks when the name appears while its chunks are sent", async () => {
    const session = tree();
    session.store.before = () => {
      session.entries.set(9n, entry(9, 2, "new.bin", Kind.FILE, { size: 7n }));
    };
    expect(await run(session, "new.bin", "new")).toMatchObject({ kind: "conflict", conflict: "exists" });
    expect(session.entries.get(9n)).toMatchObject({ size: 7n, generation: 0n });
  });

  it.each([
    { as: "new", name: "Sub", conflict: "folder" },
    { as: "replace", name: "Sub", conflict: "folder" },
    { as: "replace", name: "fixed.txt", conflict: "read-only" },
  ] as const)("asks rather than put $name in place as $as: $conflict", async ({ as, name, conflict }) => {
    const session = tree();
    expect(await run(session, name, as)).toEqual({ kind: "conflict", conflict });
    expect(session.store.sent).toEqual([]);
  });

  it("finds a file open elsewhere Locked, having sent nothing, and uploads a copy beside it", async () => {
    const session = tree();
    session.locked.add(3n);
    const content = contentOf(1);
    expect(await run(session, "report.txt", "replace", content)).toEqual({ kind: "conflict", conflict: "locked" });
    expect(session.store.sent).toEqual([]);
    expect(await run(session, "report.txt", "copy", content)).toMatchObject({ kind: "done", entry: { name: "report (2).txt" } });
    expect(session.entries.get(3n)).toMatchObject({ size: 3n, generation: 0n });
    expect(await run(session, "report.txt", "copy", content)).toMatchObject({ kind: "done", entry: { name: "report (3).txt" } });
  });

  it.each([
    { why: "it has been saved since", asked: { id: 3n, generation: 1n } },
    { why: "another file has its name", asked: { id: 9n, generation: 0n } },
    { why: "the user was never asked about it", asked: null },
  ])("asks again rather than replace a file when $why", async ({ asked }) => {
    const session = tree();
    const outcome = await run(session, "report.txt", "replace", undefined, never, undefined, asked);
    expect(outcome).toEqual({ kind: "conflict", conflict: "changed", asked: { id: 3n, generation: 0n } });
    expect(session.store.sent).toEqual([]);
    expect(session.handles.size).toBe(0);
    expect(session.entries.get(3n)).toMatchObject({ size: 3n, generation: 0n });
  });

  it("creates a file that has gone since the user chose to replace it", async () => {
    const session = tree();
    session.entries.delete(3n);
    expect(await run(session, "report.txt", "replace")).toMatchObject({ kind: "done", entry: { name: "report.txt" } });
  });

  it.each(["new", "replace"] as const)("leaves everything as it was when interrupted as %s, and sends only the rest when tried again", async (as) => {
    const session = tree();
    const name = as === "new" ? "new.bin" : "report.txt";
    const before = session.paths;
    const abort = new AbortController();
    let puts = 0;
    session.store.before = () => {
      if (++puts === 6) {
        abort.abort(new Disconnected("dropped"));
      }
    };
    const content = contentOf(8);
    await expect(run(session, name, as, content, abort.signal)).rejects.toBeInstanceOf(Disconnected);
    expect(session.paths).toEqual(before);
    expect(session.entries.get(3n)).toMatchObject({ size: 3n, generation: 0n });
    expect(session.handles.size).toBe(0);
    expect(session.calls).not.toContain("commit");

    const sent = session.store.sent.length;
    expect(sent).toBeGreaterThan(0);
    session.store.before = () => undefined;
    expect(await run(session, name, as, content)).toMatchObject({ kind: "done", entry: { size: BigInt(8 * CHUNK_MAX) } });
    expect(session.store.sent).toHaveLength(8);
    expect(new Set(session.store.sent).size).toBe(8);
  });

  it.each([
    { as: "new", name: "new.bin", sent: { path: ["Docs", "new.bin"], replacing: null } },
    { as: "replace", name: "report.txt", sent: { path: ["Docs", "report.txt"], replacing: { id: 3n, generation: 0n } } },
    // The name it was trying, not the one it's a copy of.
    { as: "copy", name: "report.txt", sent: { path: ["Docs", "report (2).txt"], replacing: null } },
  ] as const)("doesn't say whether it was uploaded when the connection drops as it's saved as $as, but what to look for", async ({ as, name, sent }) => {
    const session = tree();
    loseReplies(session);
    const err = await run(session, name, as).catch((err: unknown) => err);
    expect(err).toBeInstanceOf(Unconfirmed);
    expect(err).toMatchObject({ sent: { ...sent, pieces: [{ length: CHUNK_MAX }] } });
  });

  it("stops sending the other chunks once one fails", async () => {
    const session = tree();
    let others: AbortSignal | undefined;
    session.store.before = (signal) => {
      others = signal;
      throw new Error("the server answered 503");
    };
    // More chunks than are sent at once, but few, as cutting them is slow.
    await expect(run(session, "new.bin", "new", contentOf(6))).rejects.toThrow("the server answered 503");
    expect(others?.aborted).toBe(true);
    expect(session.store.sent).toEqual([]);
    expect(session.paths).not.toContain("Docs/new.bin");
  });

  it("fails when the Volume refuses to create the file", async () => {
    const session = tree();
    session.createFile = () => Promise.reject(new Refused(Code.NO_SPACE, ""));
    await expect(run(session, "new.bin", "new")).rejects.toEqual(new Refused(Code.NO_SPACE, ""));
    expect(session.paths).not.toContain("Docs/new.bin");
  });

  it("only releases the file it was replacing when its Commit is refused", async () => {
    const session = tree();
    session.commit = () => Promise.reject(new Refused(Code.NO_SPACE, ""));
    await expect(run(session, "report.txt", "replace")).rejects.toEqual(new Refused(Code.NO_SPACE, ""));
    expect(session.entries.get(3n)).toMatchObject({ size: 3n });
    expect(session.handles.size).toBe(0);
  });

  it.each([
    { as: "new", name: "new.bin" },
    { as: "replace", name: "report.txt" },
  ] as const)("sends a chunk again that has gone by the time it's saved as $as", async ({ as, name }) => {
    const session = tree();
    const [createFile, commit] = [session.createFile.bind(session), session.commit.bind(session)];
    let first = true;
    const losing = (): void => {
      if (first) {
        first = false;
        session.store.chunks.clear();
      }
    };
    session.createFile = (path, pieces) => {
      losing();
      return createFile(path, pieces);
    };
    session.commit = (file, pieces) => {
      losing();
      return commit(file, pieces);
    };
    expect(await run(session, name, as)).toMatchObject({ kind: "done" });
    expect(session.store.sent).toHaveLength(2);
  });
});

/** Has `session` save what it's asked to, and its connection drop before it says so. */
function loseReplies(session: FakeSession): void {
  const [createFile, commit] = [session.createFile.bind(session), session.commit.bind(session)];
  session.createFile = async (path, pieces) => {
    await createFile(path, pieces);
    throw new Disconnected("dropped");
  };
  session.commit = async (file, pieces) => {
    await commit(file, pieces);
    throw new Disconnected("dropped");
  };
}

/** A file that counts how much of it is read, and says it's `size` bytes, whatever it holds. */
class CountedBlob extends Blob {
  read = 0;

  constructor(
    parts: BlobPart[],
    private readonly claimed?: number,
  ) {
    super(parts);
  }

  override get size(): number {
    return this.claimed ?? super.size;
  }

  override slice(start = 0, end = this.size): Blob {
    this.read += Math.min(end, this.size) - start;
    return super.slice(start, end);
  }
}

describe("a file with too many chunks", () => {
  const megabytes = (n: number): Uint8Array<ArrayBuffer>[] => Array.from({ length: n }, (_, i) => new Uint8Array(CHUNK_MAX).fill(i + 1));

  it.each(["new", "replace", "copy"] as const)("is refused by its size, unread, before anything is asked: %s", async (as) => {
    const session = tree();
    const file = new CountedBlob([], MAX_CHUNKS * CHUNK_MAX + 1);
    await expect(run(session, "report.txt", as, new Content(file))).rejects.toBeInstanceOf(TooLarge);
    expect(file.read).toBe(0);
    expect(session.calls).toEqual([]);
  });

  it("is read no further than it takes to cut too many, and nothing of it is asked about or sent", async () => {
    const session = tree();
    // 16 MiB that isn't too large by its size, in about 60 chunks.
    const file = new CountedBlob(Array.from({ length: 256 }, () => crypto.getRandomValues(new Uint8Array(65536))));
    await expect(run(session, "new.bin", "new", new Content(file, 20))).rejects.toBeInstanceOf(TooLarge);
    expect(file.read).toBeLessThan(file.size);
    expect(session.calls).toEqual(["lookup Docs/new.bin"]);
    expect(session.store.sent).toEqual([]);
  });

  it("is uploaded with exactly as many as fit", async () => {
    const session = tree();
    const outcome = await run(session, "new.bin", "new", new Content(new Blob(megabytes(3)), 3));
    expect(outcome).toMatchObject({ kind: "done", entry: { size: BigInt(3 * CHUNK_MAX) } });
  });

  it("has the limit that the server and the Go client have", () => {
    const limitIn = (path: string, pattern: RegExp): number => {
      const found = pattern.exec(readFileSync(new URL(`../../${path}`, import.meta.url), "utf8"));
      return Number(found?.[1]?.replaceAll("_", ""));
    };
    expect(limitIn("server/src/volume/content.ts", /^export const MAX_EXTENTS = ([\d_]+);$/m)).toBe(MAX_CHUNKS);
    expect(limitIn("client/internal/work/limit.go", /^const MaxChunks = ([\d_]+)$/m)).toBe(MAX_CHUNKS);
  });
});

describe("settle", () => {
  /** What was sent by an upload to Docs whose reply was lost, once the Volume had saved it. */
  async function sentBy(session: FakeSession, name: string, as: UploadAs, content?: Content): Promise<Sent> {
    loseReplies(session);
    const err = await run(session, name, as, content).catch((err: unknown) => err);
    if (!(err instanceof Unconfirmed)) {
      throw new Error("its reply wasn't lost");
    }
    return err.sent;
  }

  const saved = { new: { name: "new.bin", at: "new.bin" }, replace: { name: "report.txt", at: "report.txt" }, copy: { name: "report.txt", at: "report (2).txt" } } as const;

  /** The entry at `name` in Docs. */
  const at = (session: FakeSession, name: string): Entry => {
    const found = [...session.entries.values()].find((e) => e.parent === 2n && e.name === name);
    if (found === undefined) {
      throw new Error(`nothing at ${name}`);
    }
    return found;
  };

  it.each(["new", "replace", "copy"] as const)("finds an upload that was saved as %s", async (as) => {
    const session = tree();
    const sent = await sentBy(session, saved[as].name, as, contentOf(2));
    expect(await settle(session, sent)).toMatchObject({ kind: "done", entry: { name: saved[as].at, size: BigInt(2 * CHUNK_MAX) } });
  });

  it("finds an empty file that was saved", async () => {
    const session = tree();
    expect(await settle(session, await sentBy(session, "empty", "new", contentOf(0)))).toMatchObject({ kind: "done" });
  });

  it.each(["new", "replace", "copy"] as const)("finds an upload never saved as %s, having read no content", async (as) => {
    const sent = await sentBy(tree(), saved[as].name, as);
    // As it all was before.
    const session = tree();
    expect(await settle(session, sent)).toEqual({ kind: "not-uploaded" });
    expect(session.calls).toHaveLength(1);
  });

  it.each(["new", "replace"] as const)("finds an upload never saved as %s when its folder has gone", async (as) => {
    const session = tree();
    const sent = await sentBy(session, saved[as].name, as);
    session.entries.delete(2n);
    expect(await settle(session, sent)).toEqual({ kind: "not-uploaded" });
  });

  interface Unknown {
    readonly why: string;
    readonly as: "new" | "replace" | "copy";
    /** What has become of the saved file `e`. */
    readonly then: (session: FakeSession, e: Entry) => void;
  }
  const others = [{ hash: new Uint8Array(32).fill(9), offset: 0, length: CHUNK_MAX }];
  it.each<Unknown>([
    ...(["new", "replace", "copy"] as const).flatMap((as): Unknown[] => [
      {
        why: "a file with other content of the same size",
        as,
        then: (session, e) => {
          session.entries.set(e.id, create(EntrySchema, { ...e, generation: e.generation + 1n }));
          session.contents.set(e.id, others);
        },
      },
      {
        why: "a file of another size",
        as,
        then: (session, e) => {
          session.entries.set(e.id, create(EntrySchema, { ...e, generation: e.generation + 1n, size: 1n }));
        },
      },
      {
        why: "a file that's being deleted",
        as,
        then: (session, e) => {
          session.entries.set(e.id, create(EntrySchema, { ...e, deletePending: true }));
        },
      },
      {
        why: "a folder",
        as,
        then: (session, e) => {
          session.entries.set(e.id, create(EntrySchema, { ...e, kind: Kind.FOLDER }));
        },
      },
    ]),
    {
      why: "another file with the same content, where one was to be replaced",
      as: "replace",
      then: (session, e) => {
        session.entries.delete(e.id);
        session.entries.set(99n, create(EntrySchema, { ...e, id: 99n }));
        session.contents.set(99n, session.contents.get(e.id) ?? []);
      },
    },
  ])("can't tell when there's $why (as $as)", async ({ as, then }) => {
    const session = tree();
    const sent = await sentBy(session, saved[as].name, as);
    then(session, at(session, saved[as].at));
    expect(await settle(session, sent)).toEqual({ kind: "unknown" });
  });

  it("can't tell when the file is moved, and only then given the same content, before its extents are read", async () => {
    const session = tree();
    const sent = await sentBy(session, "new.bin", "new");
    const e = at(session, "new.bin");
    const getExtents = session.getExtents.bind(session);
    session.getExtents = (id): ReturnType<typeof getExtents> => {
      session.entries.set(e.id, create(EntrySchema, { ...e, name: "moved.bin", generation: e.generation + 1n }));
      return getExtents(id);
    };
    expect(await settle(session, sent)).toEqual({ kind: "unknown" });
  });
});

describe("copyName", () => {
  it.each([
    { name: "a.txt", n: 2, want: "a (2).txt" },
    { name: "archive.tar.gz", n: 3, want: "archive.tar (3).gz" },
    { name: "README", n: 2, want: "README (2)" },
    { name: ".gitignore", n: 2, want: ".gitignore (2)" },
    { name: `${"x".repeat(251)}.txt`, n: 2, want: `${"x".repeat(247)} (2).txt` },
    { name: `${"x".repeat(246)}😀yyy.txt`, n: 2, want: `${"x".repeat(246)} (2).txt` },
    { name: `a.${"x".repeat(253)}`, n: 2, want: `a.${"x".repeat(249)} (2)` },
  ])("names a copy $want", ({ name, n, want }) => {
    expect(copyName(name, n)).toBe(want);
    expect(want.length).toBeLessThanOrEqual(255);
  });
});

describe("uploadProblem", () => {
  it.each([
    { err: new Refused(Code.NO_SPACE, ""), want: '"a" wasn\'t uploaded, as the Volume is full.' },
    { err: new Refused(Code.INVALID_NAME, "own text"), want: '"a" wasn\'t uploaded. Refused (INVALID_NAME), uploading a file.' },
    { err: new RequestFailed({ kind: "no-answer" }), want: '"a" wasn\'t uploaded. No answer, uploading a file.' },
    { err: new RequestFailed({ kind: "status", status: 413 }), want: '"a" wasn\'t uploaded. Error 413, uploading a file.' },
    { err: new TypeError("own text"), want: '"a" wasn\'t uploaded. Unexpected error, uploading a file.' },
    { err: new Refused(Code.ACCESS_DENIED, "own text"), want: '"a" wasn\'t uploaded, as you may not be allowed to change this Volume.' },
    { err: new NotRenewed("own text", { cause: new RequestFailed({ kind: "no-answer" }) }), want: '"a" wasn\'t uploaded. No answer, uploading a file.' },
    { err: new TooManyCopies(), want: '"a" wasn\'t uploaded: too many copies of it are here already.' },
    { err: new Disconnected("gone"), want: '"a" wasn\'t uploaded, as the connection dropped. Trying again sends only what\'s left.' },
    {
      err: new Unconfirmed({ path: ["a"], pieces: [], replacing: null }),
      want: '"a" may not have been uploaded, as the connection dropped before the Volume confirmed it. Check whether it\'s there before trying again.',
    },
    {
      err: new DOMException("x", "NotReadableError"),
      want: '"a" wasn\'t uploaded, as your browser can\'t read it. It may have changed or moved since you chose it.',
    },
  ])("says $want", ({ err, want }) => {
    expect(uploadProblem("a", err)).toBe(want);
  });

  it.each([
    { name: "a:b", want: '"a:b" wasn\'t uploaded, as a name can\'t contain control characters or any of < > : " / \\ | ? *.' },
    { name: "a.", want: '"a." wasn\'t uploaded, as a name can\'t end with a dot or a space.' },
    { name: "x".repeat(256), want: `"${"x".repeat(256)}" wasn't uploaded, as a name can't be longer than 255 characters.` },
    { name: "nul.txt", want: '"nul.txt" wasn\'t uploaded, as "nul" is a name Windows reserves.' },
  ])("says why a name isn't allowed: $want", ({ name, want }) => {
    expect(uploadProblem(name, new Refused(Code.INVALID_NAME, "own text"))).toBe(want);
  });
});
