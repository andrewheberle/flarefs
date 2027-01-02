import { create } from "@bufbuild/protobuf";
import { describe, expect, it, vi } from "vitest";
import { EntrySchema, Kind } from "../src/gen/flarefs/v1/flarefs_pb";
import { Disconnected } from "../src/session";
import { Uploads, retryable, stoppable, unfinished, type UploadItem } from "../src/uploads";
import { FakeSession, entry } from "./fake";

const file = (name: string, text = name): File => new File([text], name);

/** A page's uploads to `session`'s Volume, and how they stand. */
function page(session: FakeSession): { readonly uploads: Uploads; readonly states: () => string[]; readonly item: (name: string) => UploadItem } {
  let items: readonly UploadItem[] = [];
  const uploads = new Uploads(session.store, (next) => {
    items = next;
  });
  return {
    uploads,
    states: () => items.map(({ name, state }) => `${name} ${state.status}`),
    item: (name) => {
      const found = items.find((i) => i.name === name);
      if (found === undefined) {
        throw new Error(`no upload of ${name}`);
      }
      return found;
    },
  };
}

/** Holds each chunk sent until the returned function is called, or its upload stops. */
function holdChunks({ store }: FakeSession): () => void {
  let release = (): void => undefined;
  const held = new Promise<void>((resolve) => {
    release = resolve;
  });
  store.before = (signal) =>
    Promise.race([
      held,
      new Promise<void>((resolve) => {
        signal.addEventListener("abort", () => {
          resolve();
        });
      }),
    ]);
  return release;
}

describe("Uploads", () => {
  it("says that a file is too large, and can't be tried again, as whoever's signed in", async () => {
    const session = new FakeSession([entry(3, 1, "a")]);
    const { uploads, item } = page(session);
    uploads.connect(session);
    const big = file("a");
    Object.defineProperty(big, "size", { value: 400 * 1024 ** 3 });
    uploads.add([], [big]);
    const want = { status: "failed", message: '"a" wasn\'t uploaded, as it\'s too large for a Volume.', final: true };
    await vi.waitFor(() => {
      expect(item("a").state).toEqual(want);
    });
    expect(retryable(item("a").state)).toBe(false);
    uploads.retry(item("a").id);
    uploads.changeAccount("else@example.com");
    expect(item("a").state).toEqual(want);
    expect(stoppable(item("a").state)).toBe(true);
    expect(retryable({ status: "failed", message: "x" })).toBe(true);
  });

  it("uploads what's added, two at a time, once there's a Session", async () => {
    const session = new FakeSession([entry(2, 1, "Docs", Kind.FOLDER)]);
    const { uploads, states } = page(session);
    uploads.add(["Docs"], [file("a"), file("b"), file("c")]);
    expect(states()).toEqual(["a waiting", "b waiting", "c waiting"]);
    const release = holdChunks(session);
    uploads.connect(session);
    expect(states()).toEqual(["a running", "b running", "c waiting"]);
    expect(unfinished(uploads.items)).toBe(true);
    release();
    await vi.waitFor(() => {
      expect(states()).toEqual(["a done", "b done", "c done"]);
    });
    expect(unfinished(uploads.items)).toBe(false);
    expect(session.paths).toEqual(["Docs", "Docs/a", "Docs/b", "Docs/c"]);
  });

  it.each([
    { as: "replace", want: { status: "done", name: "a" }, paths: ["a"] },
    { as: "copy", want: { status: "done", name: "a (2)" }, paths: ["a", "a (2)"] },
  ] as const)("asks about a name that's taken, and does what the user chooses: $as", async ({ as, want, paths }) => {
    const session = new FakeSession([entry(3, 1, "a")]);
    const { uploads, item } = page(session);
    uploads.connect(session);
    uploads.add([], [file("a")]);
    await vi.waitFor(() => {
      expect(item("a").state).toEqual({ status: "asking", conflict: "exists" });
    });
    uploads.retry(item("a").id, as);
    await vi.waitFor(() => {
      expect(item("a").state).toEqual(want);
    });
    expect(session.paths).toEqual(paths);
  });

  it("asks again when the file changes before the user chooses to replace it, and replaces it once they have", async () => {
    const session = new FakeSession([entry(3, 1, "a")]);
    const { uploads, item } = page(session);
    uploads.connect(session);
    uploads.add([], [file("a")]);
    await vi.waitFor(() => {
      expect(item("a").state).toEqual({ status: "asking", conflict: "exists" });
    });
    // Someone else saves it.
    session.entries.set(3n, create(EntrySchema, { ...entry(3, 1, "a"), generation: 1n }));
    uploads.retry(item("a").id, "replace");
    await vi.waitFor(() => {
      expect(item("a").state).toEqual({ status: "asking", conflict: "changed" });
    });
    expect(session.entries.get(3n)?.generation).toBe(1n);
    // Locked keeps what the user was asked about.
    session.locked.add(3n);
    uploads.retry(item("a").id, "replace");
    await vi.waitFor(() => {
      expect(item("a").state).toEqual({ status: "asking", conflict: "locked" });
    });
    session.locked.clear();
    uploads.retry(item("a").id);
    await vi.waitFor(() => {
      expect(item("a").state).toEqual({ status: "done", name: "a" });
    });
    expect(session.entries.get(3n)?.generation).toBe(2n);
  });

  it("fails what's under way when the Session's connection ends, and carries on with the next", async () => {
    const session = new FakeSession();
    const { uploads, states, item } = page(session);
    const release = holdChunks(session);
    uploads.connect(session);
    uploads.add([], [file("a"), file("b"), file("c")]);
    await vi.waitFor(() => {
      expect(session.calls.filter((c) => c.startsWith("missingChunks"))).toHaveLength(2);
    });
    uploads.connect(null);
    await vi.waitFor(() => {
      expect(states()).toEqual(["a failed", "b failed", "c waiting"]);
    });
    expect(session.paths).toEqual([]);
    release();
    uploads.connect(session);
    uploads.retry(item("a").id);
    await vi.waitFor(() => {
      expect(states()).toEqual(["a done", "b failed", "c done"]);
    });
  });

  it("stops an upload that's cancelled, and starts the next", async () => {
    const session = new FakeSession();
    const { uploads, states, item } = page(session);
    const release = holdChunks(session);
    uploads.connect(session);
    uploads.add([], [file("a"), file("b"), file("c")]);
    uploads.remove(item("a").id);
    expect(states()).toEqual(["b running", "c running"]);
    release();
    await vi.waitFor(() => {
      expect(states()).toEqual(["b done", "c done"]);
    });
    expect(session.paths).toEqual(["b", "c"]);
  });

  it("doesn't cancel an upload the Volume has been asked to save", async () => {
    const session = new FakeSession();
    const { uploads, item } = page(session);
    uploads.connect(session);
    let release = (): void => undefined;
    const createFile = session.createFile.bind(session);
    session.createFile = async (path, pieces) => {
      const { id, state } = item("a");
      expect(state).toMatchObject({ status: "running", phase: "saving" });
      expect(stoppable(state)).toBe(false);
      uploads.remove(id);
      await new Promise<void>((resolve) => {
        release = resolve;
      });
      return createFile(path, pieces);
    };
    uploads.add([], [file("a")]);
    await vi.waitFor(() => {
      expect(item("a").state).toMatchObject({ phase: "saving" });
    });
    release();
    await vi.waitFor(() => {
      expect(item("a").state).toEqual({ status: "done", name: "a" });
    });
  });

  it("tells the page nothing more once it's stopped", async () => {
    const session = new FakeSession();
    const changes: (readonly UploadItem[])[] = [];
    const uploads = new Uploads(session.store, (items) => changes.push(items));
    holdChunks(session);
    uploads.connect(session);
    uploads.add([], [file("a")]);
    await vi.waitFor(() => {
      expect(session.calls).toContain("missingChunks 1");
    });
    const before = changes.length;
    uploads.stop();
    // Long enough for the upload to have stopped.
    await new Promise((resolve) => setTimeout(resolve, 20));
    expect(changes).toHaveLength(before);
  });

  it("uploads nothing as someone else until they say so, and asks them about a name that's taken", async () => {
    const session = new FakeSession([entry(3, 1, "done")]);
    const { uploads, states, item } = page(session);
    uploads.connect(session);
    uploads.add([], [file("done")]);
    await vi.waitFor(() => {
      expect(states()).toEqual(["done asking"]);
    });
    uploads.retry(item("done").id, "replace");
    await vi.waitFor(() => {
      expect(states()).toEqual(["done done"]);
    });
    const release = holdChunks(session);
    uploads.add([], [file("a"), file("b"), file("c")]);
    await vi.waitFor(() => {
      expect(session.calls.filter((c) => c.startsWith("missingChunks"))).toHaveLength(3);
    });
    uploads.connect(null);
    uploads.changeAccount("bob@example.com");
    release();
    uploads.connect(session);
    await new Promise((resolve) => setTimeout(resolve, 20));
    expect(states()).toEqual(["done done", "a failed", "b failed", "c failed"]);
    expect(item("c").state).toEqual({ status: "failed", message: '"c" wasn\'t uploaded.', nowAs: "bob@example.com" });
    expect(session.paths).toEqual(["done"]);
    session.entries.set(4n, entry(4, 1, "a"));
    uploads.retry(item("a").id);
    uploads.retry(item("c").id);
    await vi.waitFor(() => {
      expect(states()).toEqual(["done done", "a asking", "b failed", "c done"]);
    });
  });

  describe("whose connection drops before the Volume says it was saved", () => {
    /**
     * Uploads "a" as a new file, whose connection drops once the Volume has
     * been asked to save it, and has if `saves`.
     */
    async function unanswered(saves: boolean): Promise<ReturnType<typeof page> & { readonly session: FakeSession }> {
      const session = new FakeSession();
      const { uploads, states, item } = page(session);
      const createFile = session.createFile.bind(session);
      session.createFile = async (path, pieces) => {
        session.createFile = createFile;
        if (saves) {
          await createFile(path, pieces);
        }
        uploads.connect(null);
        throw new Disconnected("dropped");
      };
      uploads.connect(session);
      uploads.add([], [file("a")]);
      await vi.waitFor(() => {
        expect(states()).toEqual(["a checking"]);
      });
      return { session, uploads, states, item };
    }

    const notUploaded = '"a" wasn\'t uploaded, as the connection dropped. Trying again sends only what\'s left.';
    const unknown = '"a" may not have been uploaded, as the connection dropped before the Volume confirmed it. Check whether it\'s there before trying again.';

    it("is done, by itself, if the next Session finds it", async () => {
      const { session, uploads, item } = await unanswered(true);
      // Leaving would lose track of it.
      expect(unfinished(uploads.items)).toBe(true);
      uploads.retry(item("a").id);
      expect(item("a").state).toEqual({ status: "checking" });
      uploads.connect(session);
      await vi.waitFor(() => {
        expect(item("a").state).toEqual({ status: "done", name: "a" });
      });
      expect(session.paths).toEqual(["a"]);
      expect(session.calls.filter((c) => c.startsWith("createFile"))).toHaveLength(1);
    });

    it("fails if the next Session doesn't, and isn't uploaded again until the user says so", async () => {
      const { session, uploads, item } = await unanswered(false);
      uploads.connect(session);
      await vi.waitFor(() => {
        expect(item("a").state).toEqual({ status: "failed", message: notUploaded });
      });
      expect(session.paths).toEqual([]);
      uploads.retry(item("a").id);
      await vi.waitFor(() => {
        expect(item("a").state).toEqual({ status: "done", name: "a" });
      });
      expect(session.paths).toEqual(["a"]);
    });

    it("says so if it can't be told, and asks about what's there when tried again", async () => {
      const { session, uploads, item } = await unanswered(false);
      session.entries.set(3n, entry(3, 1, "a", Kind.FILE, { size: 7n }));
      uploads.connect(session);
      await vi.waitFor(() => {
        expect(item("a").state).toEqual({ status: "failed", message: unknown });
      });
      uploads.retry(item("a").id);
      await vi.waitFor(() => {
        expect(item("a").state).toEqual({ status: "asking", conflict: "exists" });
      });
    });

    it("is checked again on the Session after, if its check is cut off", async () => {
      const { session, uploads, item } = await unanswered(true);
      const lookup = session.lookup.bind(session);
      session.lookup = () => {
        session.lookup = lookup;
        uploads.connect(null);
        return Promise.reject(new Disconnected("dropped again"));
      };
      uploads.connect(session);
      await new Promise((resolve) => setTimeout(resolve, 20));
      expect(item("a").state).toEqual({ status: "checking" });
      uploads.connect(session);
      await vi.waitFor(() => {
        expect(item("a").state).toEqual({ status: "done", name: "a" });
      });
    });

    it("says it can't be told once two Sessions got no answer to its check, rather than check for ever", async () => {
      const { uploads, item } = await unanswered(true);
      const checkUnanswered = async (): Promise<void> => {
        const session = new FakeSession();
        session.hold();
        uploads.connect(session);
        expect(session.calls).toEqual(["lookup a"]);
        // As the page does, before the calls waiting have failed.
        session.timeOut();
        uploads.connect(null);
        await new Promise((resolve) => setTimeout(resolve, 20));
      };
      await checkUnanswered();
      expect(item("a").state).toEqual({ status: "checking" });
      await checkUnanswered();
      expect(item("a").state).toEqual({ status: "failed", message: unknown });
    });

    it.each([
      { why: "the Session can't make the call, but goes on", err: new Disconnected("the Session's sign-in couldn't be renewed") },
      { why: "the check goes wrong", err: new Error("the server answered Lookup with something else") },
    ])("says it can't be told if $why, rather than check for ever", async ({ err }) => {
      const { session, uploads, item } = await unanswered(true);
      const lookup = vi.fn(() => Promise.reject(err));
      session.lookup = lookup;
      uploads.connect(session);
      await vi.waitFor(() => {
        expect(item("a").state).toEqual({ status: "failed", message: unknown });
      });
      expect(lookup).toHaveBeenCalledOnce();
    });

    it("isn't checked as someone else, and keeps what's known of it", async () => {
      const { session, uploads, item } = await unanswered(true);
      const before = session.calls.length;
      uploads.changeAccount("bob@example.com");
      uploads.connect(session);
      await new Promise((resolve) => setTimeout(resolve, 20));
      expect(item("a").state).toEqual({ status: "failed", message: unknown, nowAs: "bob@example.com" });
      expect(session.calls).toHaveLength(before);
    });

    it("is checked before those waiting are uploaded", async () => {
      const { session, uploads, states } = await unanswered(true);
      uploads.add([], [file("b"), file("c")]);
      const release = holdChunks(session);
      const before = session.calls.length;
      uploads.connect(session);
      expect(states()).toEqual(["a checking", "b running", "c waiting"]);
      expect(session.calls[before]).toBe("lookup a");
      release();
      await vi.waitFor(() => {
        expect(states()).toEqual(["a done", "b done", "c done"]);
      });
    });

    it("can be dismissed", async () => {
      const { session, uploads, states } = await unanswered(true);
      uploads.remove(uploads.items[0]?.id ?? 0);
      expect(states()).toEqual([]);
      uploads.connect(session);
      expect(states()).toEqual([]);
    });
  });
});
