import { env } from "cloudflare:workers";
import { evictDurableObject } from "cloudflare:test";
import { describe, expect, it, vi } from "vitest";
import { ChangeKind, Disposition, Kind, Want, type Change, type Reply } from "../src/gen/flarefs/v1/flarefs_pb";
import { connect, hello, type Call, type TestClient } from "./client";

const ROOT = 1n;

/** A name no other test uses, since every test shares the dev Volume. */
function uniqueName(): string {
  return `t-${crypto.randomUUID()}`;
}

async function session(machine: string): Promise<TestClient> {
  const client = await connect();
  await client.call(hello(machine));
  return client;
}

function idOf(reply: Reply): bigint {
  if (reply.result.case !== "open") {
    throw new Error(`expected an OpenResult, got ${JSON.stringify(reply.result)}`);
  }
  return reply.result.value.entry?.id ?? 0n;
}

function create(path: string[], want = Want.UNSPECIFIED): Call {
  return { case: "open", value: { path, disposition: Disposition.CREATE, want } };
}

/** The pushed changes to any of `ids`, as plain values, leaving out other tests' changes. */
function about(changes: Change[], ids: readonly bigint[]): { id: bigint; parent: bigint; kind: ChangeKind }[] {
  return changes
    .filter((c) => ids.includes(c.id))
    .map(({ id, parent, kind }) => ({ id, parent, kind }));
}

describe("the change feed", () => {
  it("pushes each change to other Sessions in order, and none to the Session that made it", async () => {
    const a = await session("A");
    const b = await session("B");
    const name = uniqueName();
    const folder = idOf(await a.call(create([name], Want.FOLDER)));
    const file = idOf(await a.call(create([name, "f.txt"])));
    await a.call({ case: "posixRename", value: { folder, name: "f.txt", toFolder: folder, toName: "g.txt" } });
    await a.call({ case: "setInfo", value: { id: file, attributes: 0x2 } });
    await a.call({ case: "unlink", value: { folder, name: "g.txt" } });

    const expected = [
      { id: folder, parent: ROOT, kind: ChangeKind.CREATED },
      { id: file, parent: folder, kind: ChangeKind.CREATED },
      { id: file, parent: folder, kind: ChangeKind.RENAMED_FROM },
      { id: file, parent: folder, kind: ChangeKind.RENAMED_TO },
      { id: file, parent: folder, kind: ChangeKind.INFO },
      { id: file, parent: folder, kind: ChangeKind.UNLINKED },
    ];
    await vi.waitFor(() => {
      expect(about(b.pushed, [folder, file])).toEqual(expected);
    });
    // Anything pushed to a would have arrived before the reply to this call.
    await a.call({ case: "lookup", value: { path: [] } });
    a.close();
    b.close();

    const seqs = b.pushed.filter((c) => c.id === folder || c.id === file).map((c) => c.seq);
    expect(seqs).toEqual([...seqs].sort((x, y) => (x < y ? -1 : 1)));
    expect(new Set(seqs).size).toBe(seqs.length);
    expect(about(a.pushed, [folder, file])).toEqual([]);
  });

  it("pushes a change that adds a name or changes a file with its entry as it is when pushed, and a removal without", async () => {
    const a = await session("A");
    const b = await session("B");
    const name = uniqueName();
    const folder = idOf(await a.call(create([name], Want.FOLDER)));
    const file = idOf(await a.call(create([name, "f.txt"])));
    await a.call({ case: "setInfo", value: { id: file, attributes: 0x2 } });
    await a.call({
      case: "open",
      value: { path: [name, "f.txt"], disposition: Disposition.OVERWRITE, access: { write: true }, posix: true },
    });
    await a.call({ case: "posixRename", value: { folder, name: "f.txt", toFolder: folder, toName: "g.txt" } });
    await a.call({ case: "unlink", value: { folder, name: "g.txt" } });

    await vi.waitFor(() => {
      expect(about(b.pushed, [folder, file])).toHaveLength(7);
    });
    a.close();
    b.close();
    const pushed = b.pushed.filter((c) => c.id === folder || c.id === file);
    const entries = pushed.map((c) => c.entry);
    expect(entries[0]).toMatchObject({ id: folder, parent: ROOT, name, kind: Kind.FOLDER });
    expect(entries[1]).toMatchObject({ id: file, parent: folder, name: "f.txt", kind: Kind.FILE, attributes: 0x20 });
    expect(entries[2]).toMatchObject({ id: file, attributes: 0x2 });
    expect(pushed[3]?.kind).toBe(ChangeKind.CONTENT);
    expect(entries[3]).toMatchObject({ id: file, generation: (entries[1]?.generation ?? 0n) + 1n, attributes: 0x20 });
    expect(pushed[4]?.kind).toBe(ChangeKind.RENAMED_FROM);
    expect(entries[4]).toBeUndefined();
    expect(entries[5]).toMatchObject({ id: file, parent: folder, name: "g.txt" });
    expect(pushed[6]?.kind).toBe(ChangeKind.UNLINKED);
    expect(entries[6]).toBeUndefined();
  });

  it("pushes no entry with a change to a file a POSIX delete left without a name", async () => {
    const a = await session("A");
    const b = await session("B");
    const name = uniqueName();
    const file = idOf(
      await a.call({
        case: "open",
        value: { path: [name], disposition: Disposition.CREATE, access: { read: true, write: true }, posix: true },
      }),
    );
    await a.call({ case: "unlink", value: { folder: ROOT, name } });
    await a.call({ case: "setInfo", value: { id: file, attributes: 0x2 } });
    await vi.waitFor(() => {
      expect(about(b.pushed, [file]).map((c) => c.kind)).toEqual([
        ChangeKind.CREATED,
        ChangeKind.UNLINKED,
        ChangeKind.INFO,
      ]);
    });
    a.close();
    b.close();
    const info = b.pushed.filter((c) => c.id === file).at(-1);
    expect(info).toMatchObject({ parent: 0n, kind: ChangeKind.INFO });
    expect(info?.entry).toBeUndefined();
  });

  it("pushes nothing to a WebSocket before its Hello", async () => {
    const a = await session("A");
    const early = await connect();
    const folder = idOf(await a.call(create([uniqueName()], Want.FOLDER)));
    // A call before Hello still gets its refusal, after any push.
    await early.call({ case: "lookup", value: { path: [] } });
    a.close();
    early.close();
    expect(about(early.pushed, [folder])).toEqual([]);
  });

  it("reaches Sessions whose WebSockets are hibernating", async () => {
    const a = await session("A");
    const b = await session("B");
    await evictDurableObject(env.VOLUMES.get(env.VOLUMES.idFromName("dev")));
    const folder = idOf(await a.call(create([uniqueName()], Want.FOLDER)));
    await vi.waitFor(() => {
      expect(about(b.pushed, [folder])).toEqual([{ id: folder, parent: ROOT, kind: ChangeKind.CREATED }]);
    });
    a.close();
    b.close();
  });

  it("pushes the removal of a Delete pending file when the Session holding it ends", async () => {
    const a = await session("A");
    const b = await session("B");
    const name = uniqueName();
    const opened = await a.call({
      case: "open",
      value: { path: [name], disposition: Disposition.CREATE, access: { delete: true }, share: { read: true, write: true, delete: true } },
    });
    if (opened.result.case !== "open") {
      throw new Error("Open failed");
    }
    const { handle } = opened.result.value;
    const file = idOf(opened);
    await a.call({ case: "setDelete", value: { id: file, handle, deletePending: true } });
    a.close();
    await vi.waitFor(() => {
      expect(about(b.pushed, [file]).at(-1)).toEqual({ id: file, parent: ROOT, kind: ChangeKind.UNLINKED });
    });
    b.close();
  });
});

/** The folder Lookup gives at `path`. */
async function folderAt(client: TestClient, path: string[]): Promise<{ id: bigint; writtenNs: bigint; changedNs: bigint }> {
  const reply = await client.call({ case: "lookup", value: { path } });
  if (reply.result.case !== "lookup" || reply.result.value.entry === undefined) {
    throw new Error(`expected a LookupResult, got ${JSON.stringify(reply.result)}`);
  }
  const { id, writtenNs, changedNs } = reply.result.value.entry;
  return { id, writtenNs, changedNs };
}

describe("folder times (#406)", () => {
  it("gives the reply to a call that adds or takes a name the folders it changed, as they are after it", async () => {
    const a = await session("A");
    const name = uniqueName();
    const made = await a.call(create([name], Want.FOLDER));
    expect(made.folders.map((f) => f.id)).toEqual([ROOT]);
    const folder = idOf(made);
    const other = idOf(await a.call(create([uniqueName()], Want.FOLDER)));

    const created = await a.call(create([name, "f.txt"]));
    expect(created.folders.map((f) => f.id)).toEqual([folder]);
    const after = await folderAt(a, [name]);
    expect(created.folders[0]).toMatchObject({ kind: Kind.FOLDER, writtenNs: after.writtenNs, changedNs: after.changedNs });

    const moved = await a.call({ case: "posixRename", value: { folder, name: "f.txt", toFolder: other, toName: "g.txt" } });
    expect(moved.folders.map((f) => f.id).sort()).toEqual([folder, other].sort());

    const file = idOf(await a.call(create([name, "h.txt"])));
    const info = await a.call({ case: "setInfo", value: { id: file, attributes: 0x2 } });
    expect(info.folders).toEqual([]);
    const looked = await a.call({ case: "lookup", value: { path: [name] } });
    expect(looked.folders).toEqual([]);

    const unlinked = await a.call({ case: "unlink", value: { folder, name: "h.txt" } });
    expect(unlinked.folders.map((f) => f.id)).toEqual([folder]);
    a.close();
  });

  it("pushes the folder with each change that adds a name to it or takes one from it", async () => {
    const a = await session("A");
    const b = await session("B");
    const name = uniqueName();
    const folder = idOf(await a.call(create([name], Want.FOLDER)));
    const file = idOf(await a.call(create([name, "f.txt"])));
    await a.call({ case: "setInfo", value: { id: file, attributes: 0x2 } });
    await a.call({ case: "posixRename", value: { folder, name: "f.txt", toFolder: ROOT, toName: `${name}.txt` } });
    await a.call({ case: "unlink", value: { folder: ROOT, name: `${name}.txt` } });
    await vi.waitFor(() => {
      expect(about(b.pushed, [file])).toHaveLength(5);
    });
    const last = await folderAt(a, [name]);
    a.close();
    b.close();
    const pushed = b.pushed.filter((c) => c.id === file);
    expect(pushed.map((c) => [c.kind, c.folder?.id])).toEqual([
      [ChangeKind.CREATED, folder],
      [ChangeKind.INFO, undefined],
      [ChangeKind.RENAMED_FROM, folder],
      [ChangeKind.RENAMED_TO, ROOT],
      [ChangeKind.UNLINKED, ROOT],
    ]);
    // As the folder is when the push is sent.
    expect(pushed[2]?.folder).toMatchObject({ kind: Kind.FOLDER, writtenNs: last.writtenNs, changedNs: last.changedNs });
  });

  it("gives the reply to the Release that removes a file Delete pending its folder", async () => {
    const a = await session("A");
    const name = uniqueName();
    const folder = idOf(await a.call(create([name], Want.FOLDER)));
    const opened = await a.call({
      case: "open",
      value: { path: [name, "f.txt"], disposition: Disposition.CREATE, access: { delete: true } },
    });
    if (opened.result.case !== "open") {
      throw new Error("expected an OpenResult");
    }
    const { handle, entry } = opened.result.value;
    const marked = await a.call({ case: "setDelete", value: { id: entry?.id ?? 0n, handle, deletePending: true } });
    expect(marked.folders).toEqual([]);
    const released = await a.call({ case: "release", value: { handle } });
    expect(released.folders.map((f) => f.id)).toEqual([folder]);
    a.close();
  });
});
