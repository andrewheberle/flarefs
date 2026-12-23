import { describe, expect, it, vi } from "vitest";
import { Kind } from "../src/gen/flarefs/v1/flarefs_pb";
import { Uploads, unfinished, type UploadItem } from "../src/uploads";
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
});
