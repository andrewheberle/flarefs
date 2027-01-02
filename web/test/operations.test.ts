import { describe, expect, it } from "vitest";
import { Folder } from "../src/folder";
import { Code, Kind, type Entry } from "../src/gen/flarefs/v1/flarefs_pb";
import { changeProblem, checkProblem, createProblem, failuresTitle, itemsIn, moveItems, planDelete, runDelete, type Item } from "../src/operations";
import { RequestFailed, SignedOut } from "../src/api";
import { Disconnected, NotRenewed, Refused, Replaced } from "../src/session";
import { FakeSession, entry } from "./fake";

/** An error's own text, which no message may hold. */
const OWN_TEXT = "the error's own text";

const HIDDEN = 0x2;
const READONLY = 0x1;

const tree = (): FakeSession =>
  new FakeSession([
    entry(2, 1, "Docs", Kind.FOLDER),
    entry(3, 2, "a.txt"),
    entry(4, 2, "b.txt"),
    entry(5, 2, "Inner", Kind.FOLDER),
    entry(6, 5, ".secret"),
    entry(7, 5, "system.ini", Kind.FILE, { attributes: HIDDEN }),
    entry(8, 5, "deep.txt"),
    entry(9, 1, "Other", Kind.FOLDER),
    entry(10, 9, "b.txt"),
    entry(11, 1, "readme.txt"),
  ]);

/** The items with these names in the folder `path`, whose ID is `folder`. */
function pick(session: FakeSession, path: readonly string[], folder: bigint, ...names: string[]): Item[] {
  const entries = names.map((name) => [...session.entries.values()].find((e) => e.parent === folder && e.name === name));
  return itemsIn(
    path,
    entries.filter((e): e is Entry => e !== undefined),
  );
}

const never = new AbortController().signal;

describe("a listing over the Session that changes it", () => {
  it("shows a folder created, a file renamed, one moved out, and one deleted", async () => {
    const session = tree();
    const folder = new Folder(session, ["Docs"], () => undefined);
    await folder.start();
    const names = (): string[] => (folder.current.status === "ready" ? folder.current.entries.map((e) => e.name).sort() : []);
    await session.createFolder(["Docs", "New"]);
    expect(names()).toEqual(["Inner", "New", "a.txt", "b.txt"]);
    const [a, b] = pick(session, ["Docs"], 2n, "a.txt", "b.txt");
    if (a === undefined || b === undefined) {
      throw new Error("missing items");
    }
    await session.rename(a.path, a.entry, ["Docs", "c.txt"]);
    expect(names()).toEqual(["Inner", "New", "b.txt", "c.txt"]);
    await session.rename(b.path, b.entry, ["b.txt"]);
    expect(names()).toEqual(["Inner", "New", "c.txt"]);
    // Open elsewhere, sharing delete: it's Delete pending, and shows as gone.
    session.shared.add(3n);
    await runDelete(session, await planDelete(session, pick(session, ["Docs"], 2n, "c.txt"), never), never);
    expect(session.entries.get(3n)?.deletePending).toBe(true);
    expect(names()).toEqual(["Inner", "New"]);
  });
});

describe("moveItems", () => {
  it("moves each item into the folder, keeping its name", async () => {
    const session = tree();
    expect(await moveItems(session, pick(session, ["Docs"], 2n, "a.txt", "Inner"), ["Other"], never)).toEqual([]);
    expect(session.paths).toEqual(expect.arrayContaining(["Other/a.txt", "Other/Inner", "Other/Inner/deep.txt"]));
  });

  it("says what stayed and why, and moves the rest", async () => {
    const session = tree();
    session.locked.add(3n);
    session.shared.add(8n);
    session.entries.set(12n, entry(12, 2, "c.txt"));
    const failures = await moveItems(session, pick(session, ["Docs"], 2n, "a.txt", "b.txt", "Inner", "c.txt"), ["Other"], never);
    expect(failures.map((f) => f.message)).toEqual([
      'Locked: "a.txt" can\'t be moved, as it\'s open elsewhere.',
      '"b.txt" can\'t be moved, as "b.txt" already exists there.',
      'Locked: "Inner" can\'t be moved, as something in it is open elsewhere.',
    ]);
    expect(session.paths).toContain("Other/c.txt");
  });
});

describe("moveItems, once stopped", () => {
  it("finishes the item under way, and starts no more", async () => {
    const session = tree();
    const release = session.hold();
    const abort = new AbortController();
    const moving = moveItems(session, pick(session, ["Docs"], 2n, "a.txt", "Inner"), ["Other"], abort.signal);
    abort.abort();
    release();
    expect(await moving).toEqual([]);
    expect(session.paths).toContain("Other/a.txt");
    expect(session.paths).toContain("Docs/Inner");
  });
});

describe("a change the connection drops during", () => {
  const dropped = new Disconnected("the Session's connection ended");
  const [a] = pick(tree(), ["Docs"], 2n, "a.txt");

  it("may not have been made", () => {
    expect(createProblem("New", dropped)).toBe('"New" may not have been created, as the connection dropped.');
    expect(a === undefined ? "" : changeProblem("renamed", a.entry, dropped, "c.txt")).toBe('"a.txt" may not have been renamed, as the connection dropped.');
  });

  it("wasn't made if the sign-in couldn't be renewed before it", () => {
    const failure = new RequestFailed({ kind: "status", status: 503 });
    expect(createProblem("New", new NotRenewed(OWN_TEXT, { cause: failure }))).toBe('"New" can\'t be created. Error 503, creating a folder.');
  });

  it("is reported for each item left, and none is tried again", async () => {
    const session = tree();
    const items = pick(session, ["Docs"], 2n, "a.txt", "b.txt");
    session.hold();
    const moved = moveItems(session, items, ["Other"], never);
    session.drop();
    const failures = await moved;
    expect(failures.map((f) => f.unsure)).toEqual([true, true]);
    expect(failures.map((f) => f.message)).toEqual([
      '"a.txt" may not have been moved, as the connection dropped.',
      '"b.txt" may not have been moved, as the connection dropped.',
    ]);
    expect(session.paths).toEqual(expect.arrayContaining(["Docs/a.txt", "Docs/b.txt"]));
  });
});

describe("failuresTitle", () => {
  const refused = { path: ["a.txt"], message: "", unsure: false };
  const unsure = { path: ["b.txt"], message: "", unsure: true };

  it.each([
    { name: "only refusals", failures: [refused], want: "1 item not moved" },
    { name: "only changes the connection dropped during", failures: [unsure, unsure], want: "2 items may not have been moved" },
    { name: "both", failures: [refused, unsure, unsure], want: "1 item not moved, and 2 more may not have been" },
  ])("counts $name", ({ failures, want }) => {
    expect(failuresTitle("moved", failures)).toBe(want);
  });
});

describe("planDelete", () => {
  it("counts what's inside the folders picked, at any depth, and what's hidden", async () => {
    const session = tree();
    const plan = await planDelete(session, pick(session, [], 1n, "Docs", "readme.txt"), never);
    expect(plan).toMatchObject({ inside: 6, hidden: 2 });
    expect(plan.items.map((i) => i.path.join("/"))).toEqual([
      "Docs",
      "readme.txt",
      "Docs/a.txt",
      "Docs/b.txt",
      "Docs/Inner",
      "Docs/Inner/.secret",
      "Docs/Inner/system.ini",
      "Docs/Inner/deep.txt",
    ]);
  });

  it("doesn't count a hidden item that was picked itself, or one that's Delete pending", async () => {
    const session = new FakeSession([
      entry(2, 1, ".cache", Kind.FOLDER),
      entry(3, 2, ".going", Kind.FILE, { deletePending: true }),
    ]);
    expect(await planDelete(session, pick(session, [], 1n, ".cache"), never)).toMatchObject({ inside: 0, hidden: 0 });
  });

  it("finds nothing in a folder that has gone, and fails if one can't be read", async () => {
    const session = tree();
    const docs = pick(session, [], 1n, "Docs");
    session.readDir = () => Promise.reject(new Refused(Code.NOT_FOUND, ""));
    expect(await planDelete(session, docs, never)).toMatchObject({ inside: 0 });
    session.readDir = () => Promise.reject(new Disconnected("dropped"));
    await expect(planDelete(session, docs, never)).rejects.toBeInstanceOf(Disconnected);
  });
});

describe("runDelete", () => {
  it("deletes files and whole folders", async () => {
    const session = tree();
    const plan = await planDelete(session, pick(session, [], 1n, "Docs", "readme.txt"), never);
    const progress: number[] = [];
    expect(await runDelete(session, plan, never, (done) => progress.push(done))).toEqual([]);
    expect(session.paths).toEqual(["Other", "Other/b.txt"]);
    expect(progress).toEqual([1, 2, 3, 4, 5, 6, 7, 8]);
  });

  it("keeps a Locked file and the folders holding it, and reports only the file", async () => {
    const session = tree();
    session.locked.add(8n);
    const failures = await runDelete(session, await planDelete(session, pick(session, [], 1n, "Docs"), never), never);
    expect(failures).toEqual([{ path: ["Docs", "Inner", "deep.txt"], message: 'Locked: "deep.txt" can\'t be deleted, as it\'s open elsewhere.', unsure: false }]);
    expect(session.paths).toEqual(["Docs", "Docs/Inner", "Docs/Inner/deep.txt", "Other", "Other/b.txt", "readme.txt"]);
    // The folders weren't asked for, as they can't go.
    expect(session.calls).not.toContain("delete Docs/Inner");
    expect(session.calls).not.toContain("delete Docs");
  });

  it("keeps a read-only file", async () => {
    const session = new FakeSession([entry(2, 1, "fixed.txt", Kind.FILE, { attributes: READONLY })]);
    const failures = await runDelete(session, await planDelete(session, pick(session, [], 1n, "fixed.txt"), never), never);
    expect(failures.map((f) => f.message)).toEqual(['"fixed.txt" can\'t be deleted, as it\'s read-only.']);
  });

  it("leaves what was added after the user confirmed, and its folder", async () => {
    const session = tree();
    const plan = await planDelete(session, pick(session, [], 1n, "Docs"), never);
    session.entries.set(20n, entry(20, 2, "late.txt"));
    const failures = await runDelete(session, plan, never);
    expect(failures.map((f) => f.message)).toEqual([
      '"Docs" can\'t be deleted, as something is still in it: added since, or open elsewhere until it\'s closed.',
    ]);
    expect(session.paths).toContain("Docs/late.txt");
  });

  it("reports an item someone else moved as not deleted, and still deletes the folder it left", async () => {
    const session = tree();
    const plan = await planDelete(session, pick(session, [], 1n, "Docs", "readme.txt"), never);
    session.entries.set(3n, entry(3, 9, "a.txt"));
    session.entries.set(11n, entry(11, 1, "renamed.txt"));
    const failures = await runDelete(session, plan, never);
    expect(failures.map((f) => f.path.join("/")).sort()).toEqual(["Docs/a.txt", "readme.txt"]);
    expect(failures[0]?.message).toContain("someone else has moved, renamed or deleted it");
    expect(session.paths).toEqual(["Other", "Other/a.txt", "Other/b.txt", "renamed.txt"]);
  });

  it("reports a folder someone else moved once, not everything in it", async () => {
    const session = tree();
    const plan = await planDelete(session, pick(session, [], 1n, "Docs"), never);
    session.entries.set(2n, entry(2, 9, "Docs", Kind.FOLDER));
    const failures = await runDelete(session, plan, never);
    expect(failures.map((f) => f.path)).toEqual([["Docs"]]);
    expect(session.paths).toContain("Other/Docs/Inner/deep.txt");
  });

  it("reports each item picked when the folder they're in has moved", async () => {
    const session = tree();
    const plan = await planDelete(session, pick(session, ["Docs"], 2n, "a.txt", "b.txt"), never);
    session.entries.set(2n, entry(2, 9, "Docs", Kind.FOLDER));
    expect(await runDelete(session, plan, never)).toHaveLength(2);
  });

  it("counts a file that's Delete pending already as done", async () => {
    const session = tree();
    const plan = await planDelete(session, pick(session, ["Docs"], 2n, "a.txt"), never);
    session.entries.set(3n, entry(3, 2, "a.txt", Kind.FILE, { deletePending: true }));
    expect(await runDelete(session, plan, never)).toEqual([]);
  });

  it("leaves alone a file that has taken the name of one picked", async () => {
    const session = tree();
    const plan = await planDelete(session, pick(session, ["Docs"], 2n, "a.txt", "b.txt"), never);
    session.entries.delete(4n);
    session.entries.set(21n, entry(21, 2, "b.txt"));
    const failures = await runDelete(session, plan, never);
    expect(failures.map((f) => f.path)).toEqual([["Docs", "b.txt"]]);
    expect(session.paths).toContain("Docs/b.txt");
  });

  it("stops once its signal aborts", async () => {
    const session = tree();
    const plan = await planDelete(session, pick(session, [], 1n, "Docs"), never);
    const abort = new AbortController();
    abort.abort();
    await runDelete(session, plan, abort.signal);
    expect(session.calls.filter((c) => c.startsWith("delete"))).toEqual([]);
  });
});

describe("what a refusal says", () => {
  it.each([
    { code: Code.EXISTS, want: '"New" already exists here.' },
    { code: Code.PATH_NOT_FOUND, want: "This folder has been moved or deleted." },
    { code: Code.DELETE_PENDING, want: '"New" can\'t be created, as something of that name, or this folder, is being deleted.' },
    { code: Code.ACCESS_DENIED, want: '"New" can\'t be created, as you may not be allowed to change this Volume.' },
    { code: Code.INVALID_ARGUMENT, want: '"New" can\'t be created. Refused (INVALID_ARGUMENT), creating a folder.' },
  ])("creating a folder: $want", ({ code, want }) => {
    expect(createProblem("New", new Refused(code, OWN_TEXT))).toBe(want);
  });

  it.each([
    { name: "a:b", why: "a name can't contain control characters or any of < > : \" / \\ | ? *" },
    { name: "a\tb", why: "a name can't contain control characters or any of < > : \" / \\ | ? *" },
    { name: "a.", why: "a name can't end with a dot or a space" },
    { name: "a ", why: "a name can't end with a dot or a space" },
    { name: "x".repeat(256), why: "a name can't be longer than 255 characters" },
    { name: "CON", why: '"CON" is a name Windows reserves' },
    { name: "lpt\u00b9 .tar.gz", why: '"lpt\u00b9" is a name Windows reserves' },
  ])("a name that isn't allowed: $why", ({ name, why }) => {
    const refused = new Refused(Code.INVALID_NAME, OWN_TEXT);
    expect(createProblem(name, refused)).toBe(`"${name}" can't be created, as ${why}.`);
    expect(changeProblem("renamed", entry(2, 1, "ok"), refused, name)).toBe(`"ok" can't be renamed, as ${why}.`);
    // One that was there before the rule.
    expect(changeProblem("deleted", entry(2, 1, name), refused)).toBe(`"${name}" can't be deleted, as ${why}.`);
  });

  it("gives a name the app finds nothing wrong with the fixed reason", () => {
    // As a path that's too long is refused, or by a rule newer than the app.
    expect(createProblem("x".repeat(255), new Refused(Code.INVALID_NAME, OWN_TEXT))).toBe(`"${"x".repeat(255)}" can't be created. Refused (INVALID_NAME), creating a folder.`);
    expect(changeProblem("renamed", entry(2, 1, "a"), new Refused(Code.INVALID_NAME, OWN_TEXT), "console")).toBe('"a" can\'t be renamed. Refused (INVALID_NAME), renaming an item.');
  });

  it.each([
    { err: new Refused(Code.ACCESS_DENIED, OWN_TEXT), want: '"a" can\'t be deleted, as you may not be allowed to change this Volume.' },
    { err: new Replaced(OWN_TEXT), want: '"a" can\'t be deleted: another file or folder has taken its name since it was listed.' },
    { err: new SignedOut(OWN_TEXT), want: '"a" can\'t be deleted, as your sign-in has ended.' },
    { err: new TypeError(OWN_TEXT), want: '"a" can\'t be deleted. Unexpected error, deleting an item.' },
  ])("deleting: $want", ({ err, want }) => {
    expect(changeProblem("deleted", entry(2, 1, "a"), err)).toBe(want);
  });

  it.each([
    { err: new Disconnected(OWN_TEXT), want: "Couldn't check what's inside. No answer, checking what to delete." },
    { err: new Refused(Code.ACCESS_DENIED, OWN_TEXT), want: "Couldn't check what's inside. Refused (ACCESS_DENIED), checking what to delete." },
    { err: new SignedOut(OWN_TEXT), want: "Couldn't check what's inside, as your sign-in has ended." },
  ])("checking before a delete: $want", ({ err, want }) => {
    expect(checkProblem(err)).toBe(want);
  });

  it.each([
    { code: Code.SHARING_VIOLATION, want: 'Locked: "a" can\'t be renamed, as it\'s open elsewhere.' },
    { code: Code.EXISTS, want: '"a" can\'t be renamed, as "b" already exists there.' },
    { code: Code.NOT_FOUND, want: '"a" can\'t be renamed, as it\'s no longer there: someone else has moved, renamed or deleted it.' },
    { code: Code.PATH_NOT_FOUND, want: '"a" can\'t be renamed, as a folder on the way has been moved or deleted.' },
    { code: Code.DELETE_PENDING, want: '"a" can\'t be renamed, as it or its folder is being deleted.' },
    { code: Code.ACCESS_DENIED, want: '"a" can\'t be renamed, as you may not be allowed to change this Volume.' },
  ])("renaming a file: $want", ({ code, want }) => {
    expect(changeProblem("renamed", entry(2, 1, "a"), new Refused(code, OWN_TEXT), "b")).toBe(want);
  });
});
