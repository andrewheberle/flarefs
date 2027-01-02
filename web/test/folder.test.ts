import { describe, expect, it } from "vitest";
import { Folder, type FolderState } from "../src/folder";
import { ChangeKind, Code, Kind } from "../src/gen/flarefs/v1/flarefs_pb";
import { RequestFailed } from "../src/api";
import { NotRenewed, Patience, Refused, TimedOut } from "../src/session";
import { FakeSession, change, entry } from "./fake";

/** Starts a Folder on `path`, recording every state it reports. */
async function open(session: FakeSession, path: string[]): Promise<{ folder: Folder; states: FolderState[] }> {
  const states: FolderState[] = [];
  const folder = new Folder(session, path, (s) => states.push(s));
  await folder.start();
  return { folder, states };
}

/** The names a ready state lists, sorted, or the state's status. */
function names(state: FolderState): string[] | string {
  return state.status === "ready" ? state.entries.map((e) => e.name).sort() : state.status;
}

const tree = (): FakeSession =>
  new FakeSession([
    entry(2, 1, "Docs", Kind.FOLDER),
    entry(3, 2, "a.txt"),
    entry(4, 2, "b.txt"),
    entry(5, 1, "readme.txt"),
    entry(6, 2, "gone.txt", Kind.FILE, { deletePending: true }),
    entry(7, 1, "Other", Kind.FOLDER),
    entry(8, 2, "Inner", Kind.FOLDER),
    entry(9, 8, "deep.txt"),
    entry(11, 1, "Doomed", Kind.FOLDER, { deletePending: true }),
  ]);

describe("Folder", () => {
  it("lists the root", async () => {
    const { folder } = await open(tree(), []);
    expect(names(folder.current)).toEqual(["Docs", "Other", "readme.txt"]);
  });

  it("lists a folder by its path, leaving out Delete pending files", async () => {
    const session = tree();
    const { folder } = await open(session, ["docs"]);
    expect(names(folder.current)).toEqual(["Inner", "a.txt", "b.txt"]);
    expect(session.calls).toEqual(["lookup docs", "readDir 2"]);
  });

  it.each([
    { name: "a path that names nothing", path: ["Nope"] },
    { name: "a path through a file", path: ["readme.txt", "x"] },
    { name: "a file", path: ["readme.txt"] },
    { name: "a Delete pending folder", path: ["Doomed"] },
  ])("shows $name as missing, and stops following changes", async ({ path }) => {
    const session = tree();
    const { folder } = await open(session, path);
    expect(folder.current).toEqual({ status: "missing" });
    expect(session.subscribers).toBe(0);
  });

  it("shows other failures, and stops following changes", async () => {
    const session = tree();
    session.readDir = () => Promise.reject(new Refused(Code.ACCESS_DENIED, "no"));
    const { folder } = await open(session, []);
    expect(folder.current).toEqual({ status: "failed", fault: { kind: "refused", code: Code.ACCESS_DENIED } });
    expect(session.subscribers).toBe(0);
  });

  it.each([
    {
      name: "a file created in it",
      changes: [change(ChangeKind.CREATED, 10, 2, entry(10, 2, "new.txt"))],
      want: ["Inner", "a.txt", "b.txt", "new.txt"],
    },
    {
      name: "a file created elsewhere",
      changes: [change(ChangeKind.CREATED, 10, 1, entry(10, 1, "new.txt"))],
      want: ["Inner", "a.txt", "b.txt"],
    },
    {
      name: "a file renamed within it",
      changes: [change(ChangeKind.RENAMED_FROM, 3, 2), change(ChangeKind.RENAMED_TO, 3, 2, entry(3, 2, "c.txt"))],
      want: ["Inner", "b.txt", "c.txt"],
    },
    {
      name: "a file moved out",
      changes: [change(ChangeKind.RENAMED_FROM, 3, 2), change(ChangeKind.RENAMED_TO, 3, 7, entry(3, 7, "a.txt"))],
      want: ["Inner", "b.txt"],
    },
    {
      name: "a file moved in",
      changes: [change(ChangeKind.RENAMED_FROM, 5, 1), change(ChangeKind.RENAMED_TO, 5, 2, entry(5, 2, "readme.txt"))],
      want: ["Inner", "a.txt", "b.txt", "readme.txt"],
    },
    { name: "a file removed", changes: [change(ChangeKind.UNLINKED, 4, 2)], want: ["Inner", "a.txt"] },
    {
      name: "a file marked Delete pending",
      changes: [change(ChangeKind.INFO, 4, 2, entry(4, 2, "b.txt", Kind.FILE, { deletePending: true }))],
      want: ["Inner", "a.txt"],
    },
    {
      name: "a file left without a name by a POSIX delete",
      changes: [change(ChangeKind.UNLINKED, 4, 0)],
      want: ["Inner", "a.txt"],
    },
    {
      name: "a file's new content",
      changes: [change(ChangeKind.CONTENT, 3, 2, entry(3, 2, "a.txt", Kind.FILE, { size: 42n }))],
      want: ["Inner", "a.txt", "b.txt"],
    },
    {
      name: "the folder renamed",
      changes: [change(ChangeKind.RENAMED_FROM, 2, 1), change(ChangeKind.RENAMED_TO, 2, 1, entry(2, 1, "Papers", Kind.FOLDER))],
      want: "missing",
    },
    {
      name: "the folder's times changing",
      changes: [change(ChangeKind.INFO, 2, 1, entry(2, 1, "Docs", Kind.FOLDER, { writtenNs: 5n }))],
      want: ["Inner", "a.txt", "b.txt"],
    },
    { name: "the folder removed", changes: [change(ChangeKind.UNLINKED, 2, 1)], want: "missing" },
    {
      name: "the folder marked Delete pending",
      changes: [change(ChangeKind.INFO, 2, 1, entry(2, 1, "Docs", Kind.FOLDER, { deletePending: true }))],
      want: "missing",
    },
  ])("follows $name", async ({ changes, want }) => {
    const session = tree();
    const { folder } = await open(session, ["Docs"]);
    session.push(...changes);
    expect(names(folder.current)).toEqual(want);
  });

  it("shows a folder whose parent is renamed as missing, and keeps it through other changes to the parent", async () => {
    const session = tree();
    const { folder } = await open(session, ["Docs", "Inner"]);
    session.push(change(ChangeKind.INFO, 2, 1, entry(2, 1, "Docs", Kind.FOLDER, { writtenNs: 5n })));
    expect(names(folder.current)).toEqual(["deep.txt"]);
    session.push(change(ChangeKind.RENAMED_FROM, 2, 1), change(ChangeKind.RENAMED_TO, 2, 7, entry(2, 7, "Docs", Kind.FOLDER)));
    expect(folder.current).toEqual({ status: "missing" });
    expect(session.subscribers).toBe(0);
  });

  it("keeps the root listed through a change to the root, which has no entry", async () => {
    const session = tree();
    const { folder } = await open(session, []);
    session.push(change(ChangeKind.INFO, 1, 0));
    expect(names(folder.current)).toEqual(["Docs", "Other", "readme.txt"]);
  });

  it("shows a file's new size", async () => {
    const session = tree();
    const { folder } = await open(session, ["Docs"]);
    session.push(change(ChangeKind.CONTENT, 3, 2, entry(3, 2, "a.txt", Kind.FILE, { size: 42n })));
    const state = folder.current;
    expect(state.status === "ready" ? state.entries.find((e) => e.id === 3n)?.size : null).toBe(42n);
  });

  it.each([
    { name: "a file created in it", pushed: change(ChangeKind.CREATED, 10, 8, entry(10, 8, "new.txt")) },
    { name: "a file moved out of it", pushed: change(ChangeKind.RENAMED_FROM, 9, 8) },
    { name: "a file removed from it", pushed: change(ChangeKind.UNLINKED, 9, 8) },
  ])("shows a listed folder's new times after $name", async ({ pushed }) => {
    const session = tree();
    const { folder } = await open(session, ["Docs"]);
    session.push({ ...pushed, folder: entry(8, 2, "Inner", Kind.FOLDER, { writtenNs: 42n }) });
    const state = folder.current;
    expect(names(state)).toEqual(["Inner", "a.txt", "b.txt"]);
    expect(state.status === "ready" ? state.entries.find((e) => e.id === 8n)?.writtenNs : null).toBe(42n);
  });

  it.each([
    { name: "one listed elsewhere", folder: entry(7, 1, "Other", Kind.FOLDER) },
    { name: "one that has moved away since", folder: entry(8, 7, "Inner", Kind.FOLDER) },
    { name: "the folder itself", folder: entry(2, 1, "Docs", Kind.FOLDER) },
  ])("doesn't list the folder a change came with when it's $name", async ({ folder: touched }) => {
    const session = tree();
    const { folder } = await open(session, ["Docs"]);
    session.push({ ...change(ChangeKind.UNLINKED, 99, Number(touched.id)), folder: touched });
    const state = folder.current;
    expect(state.status === "ready" ? state.entries.filter((e) => e.parent !== 2n) : null).toEqual([]);
    expect(names(state)).toEqual(["Inner", "a.txt", "b.txt"]);
  });

  it("applies changes pushed while the listing is read, after it", async () => {
    const session = tree();
    const release = session.hold();
    const states: FolderState[] = [];
    const folder = new Folder(session, ["Docs"], (s) => states.push(s));
    const started = folder.start();
    session.push(change(ChangeKind.CREATED, 10, 2, entry(10, 2, "early.txt")));
    release();
    await started;
    expect(names(folder.current)).toEqual(["Inner", "a.txt", "b.txt", "early.txt"]);
  });

  it("reports each change as a new state", async () => {
    const session = tree();
    const { states } = await open(session, ["Docs"]);
    session.push(change(ChangeKind.UNLINKED, 4, 2));
    expect(states.map(names)).toEqual([
      ["Inner", "a.txt", "b.txt"],
      ["Inner", "a.txt"],
    ]);
  });

  it("stops following changes once stopped", async () => {
    const session = tree();
    const { folder, states } = await open(session, ["Docs"]);
    folder.stop();
    session.push(change(ChangeKind.UNLINKED, 4, 2));
    expect(session.subscribers).toBe(0);
    expect(states).toHaveLength(1);
  });

  it("reports nothing after being stopped mid-read", async () => {
    const session = tree();
    const release = session.hold();
    const states: FolderState[] = [];
    const folder = new Folder(session, ["Docs"], (s) => states.push(s));
    const started = folder.start();
    folder.stop();
    release();
    await started;
    expect(states).toEqual([]);
  });

  it("reports nothing when the connection drops mid-read, so that what's shown stays", async () => {
    const session = tree();
    session.hold();
    const states: FolderState[] = [];
    const folder = new Folder(session, ["Docs"], (s) => states.push(s));
    const started = folder.start();
    session.drop();
    await started;
    expect(states).toEqual([]);
    expect(session.subscribers).toBe(0);
  });

  it.each([
    { name: "looked up", list: false },
    { name: "listed", list: true },
  ])("isn't asked for a third time once two Sessions got no answer as it was $name, until asked for afresh", async ({ list }) => {
    const patience = new Patience();
    /** Reads the folder on a new Session, which closes without an answer, if it's asked for anything. */
    const unanswered = async (): Promise<{ readonly states: FolderState[]; readonly calls: readonly string[] }> => {
      const session = tree();
      if (!list) {
        session.hold();
      } else {
        session.readDir = (id) => {
          session.calls.push(`readDir ${id.toString()}`);
          return new Promise((_, reject) => {
            session.timeOut();
            reject(new TimedOut("no answer"));
          });
        };
      }
      const states: FolderState[] = [];
      const started = new Folder(session, ["Docs"], (s) => states.push(s), patience).start();
      if (!list) {
        session.timeOut();
      }
      await started;
      return { states, calls: session.calls };
    };
    const last = list ? "readDir 2" : "lookup Docs";
    for (let round = 0; round < 2; round++) {
      for (let ask = 0; ask < 2; ask++) {
        const { states, calls } = await unanswered();
        expect(states).toEqual([]);
        expect(calls.at(-1)).toBe(last);
      }
      expect(await unanswered()).toEqual({ states: [{ status: "failed", fault: { kind: "no-answer" } }], calls: [] });
    }
  });

  it("is asked for on each Session for as long as connections drop, and after an answer", async () => {
    const patience = new Patience();
    const read = async (then: "drop" | "timeOut" | "answer"): Promise<FolderState> => {
      const session = tree();
      const release = session.hold();
      const folder = new Folder(session, ["Docs"], () => undefined, patience);
      const started = folder.start();
      if (then === "answer") {
        release();
      } else {
        session[then]();
      }
      await started;
      return folder.current;
    };
    for (const then of ["drop", "drop", "drop", "timeOut"] as const) {
      expect(await read(then)).toEqual({ status: "loading" });
    }
    expect(names(await read("answer"))).toEqual(["Inner", "a.txt", "b.txt"]);
    expect(await read("timeOut")).toEqual({ status: "loading" });
    expect(names(await read("answer"))).toEqual(["Inner", "a.txt", "b.txt"]);
  });

  it("shows why it couldn't be listed when the sign-in can't be renewed but the connection is up", async () => {
    const session = tree();
    session.lookup = () => Promise.reject(new NotRenewed("not renewed", { cause: new RequestFailed({ kind: "status", status: 500 }) }));
    const { folder } = await open(session, []);
    expect(folder.current).toEqual({ status: "failed", fault: { kind: "status", status: 500 } });
  });
});
