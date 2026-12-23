import { describe, expect, it } from "vitest";
import { CHUNK_MAX } from "../src/chunker";
import { Code, Kind } from "../src/gen/flarefs/v1/flarefs_pb";
import { Disconnected, Refused } from "../src/session";
import { Content, Unconfirmed, copyName, upload, uploadProblem, type Asked, type UploadAs, type UploadOutcome, type UploadProgress } from "../src/upload";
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
  it("creates a new file once its chunks are there, commits them, and releases it", async () => {
    const session = tree();
    const outcome = await run(session, "new.bin", "new", contentOf(3));
    expect(outcome).toMatchObject({ kind: "done", entry: { name: "new.bin", size: BigInt(3 * CHUNK_MAX), generation: 1n } });
    expect(session.calls).toEqual(["lookup Docs/new.bin", "missingChunks 3", "createFile Docs/new.bin", "commit", "release"]);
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

  it("doesn't say whether it was uploaded when the connection drops during its Commit", async () => {
    const session = tree();
    const commit = session.commit.bind(session);
    session.commit = async (file, pieces) => {
      await commit(file, pieces);
      throw new Disconnected("dropped");
    };
    await expect(run(session, "report.txt", "replace")).rejects.toBeInstanceOf(Unconfirmed);
    expect(session.entries.get(3n)).toMatchObject({ generation: 1n });
  });

  it("stops sending the other chunks once one fails", async () => {
    const session = tree();
    session.store.before = () => {
      throw new Error("the server answered 503");
    };
    await expect(run(session, "new.bin", "new", contentOf(20))).rejects.toThrow("the server answered 503");
    expect(session.store.sent).toEqual([]);
    expect(session.paths).not.toContain("Docs/new.bin");
  });

  it("leaves no empty file behind when its Commit is refused", async () => {
    const session = tree();
    session.commit = () => Promise.reject(new Refused(Code.NO_SPACE, ""));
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

  it("sends a chunk again that has gone by its Commit", async () => {
    const session = tree();
    const commit = session.commit.bind(session);
    let first = true;
    session.commit = (file, pieces) => {
      if (first) {
        first = false;
        session.store.chunks.clear();
      }
      return commit(file, pieces);
    };
    expect(await run(session, "new.bin", "new")).toMatchObject({ kind: "done" });
    expect(session.store.sent).toHaveLength(2);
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
    { err: new Refused(Code.INVALID_NAME, "a name can't end with a dot"), want: '"a" wasn\'t uploaded: a name can\'t end with a dot.' },
    { err: new Disconnected("gone"), want: '"a" wasn\'t uploaded, as the connection dropped. Trying again sends only what\'s left.' },
    {
      err: new Unconfirmed("gone"),
      want: '"a" may not have been uploaded, as the connection dropped before the Volume confirmed it. Check whether it\'s there before trying again.',
    },
    {
      err: new DOMException("x", "NotReadableError"),
      want: '"a" wasn\'t uploaded, as your browser can\'t read it. It may have changed or moved since you chose it.',
    },
  ])("says $want", ({ err, want }) => {
    expect(uploadProblem("a", err)).toBe(want);
  });
});
