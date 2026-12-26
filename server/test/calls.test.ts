import { describe, expect, it, vi } from "vitest";
import { Code, Disposition, Kind, Want, type Reply } from "../src/gen/flarefs/v1/flarefs_pb";
import { connect, hello, type Call, type TestClient } from "./client";

function codeOf(reply: Reply): Code | undefined {
  return reply.result.case === "error" ? reply.result.value.code : undefined;
}

/** A folder name no other test uses, since every test shares the dev Volume. */
function uniqueName(): string {
  return `t-${crypto.randomUUID()}`;
}

describe("a call before Hello", () => {
  it.each<{ name: string; call: Call }>([
    { name: "Lookup", call: { case: "lookup", value: { path: [] } } },
    { name: "ReadDir", call: { case: "readDir", value: { folder: 1n } } },
    {
      name: "Open",
      call: { case: "open", value: { path: [uniqueName()], disposition: Disposition.CREATE } },
    },
    { name: "SetInfo", call: { case: "setInfo", value: { id: 1n, attributes: 0x2 } } },
    { name: "Release", call: { case: "release", value: { handle: 1n } } },
  ])("refuses $name with NO_SESSION, and changes nothing", async ({ call }) => {
    const client = await connect();
    const refused = await client.call(call);
    await client.call(hello());
    const root = await client.call({ case: "lookup", value: { path: [] } });
    client.close();
    expect(codeOf(refused)).toBe(Code.NO_SESSION);
    // The SetInfo above would have hidden the root.
    expect(root.result.value).toMatchObject({ entry: { attributes: 0 } });
  });
});

describe("namespace calls", () => {
  it("open, look up, list and change entries over a Session", async () => {
    const client = await connect();
    await client.call(hello());
    const folder = uniqueName();
    const made = await client.call({
      case: "open",
      value: { path: [folder], disposition: Disposition.CREATE, want: Want.FOLDER },
    });
    const file = await client.call({
      case: "open",
      value: { path: [folder, "Notes.txt"], disposition: Disposition.OPEN_IF },
    });
    const found = await client.call({ case: "lookup", value: { path: [folder.toUpperCase(), "NOTES.TXT"] } });
    if (made.result.case !== "open" || file.result.case !== "open") {
      throw new Error("Open failed");
    }
    const folderId = made.result.value.entry?.id ?? 0n;
    const fileId = file.result.value.entry?.id ?? 0n;
    const listed = await client.call({ case: "readDir", value: { folder: folderId } });
    const set = await client.call({
      case: "setInfo",
      value: { id: fileId, writtenNs: 1_234_567_890_123_456_789n },
    });
    client.close();

    expect(file.result.value).toMatchObject({
      created: true,
      entry: { parent: folderId, name: "Notes.txt", kind: Kind.FILE },
    });
    expect(found.result).toMatchObject({
      case: "lookup",
      value: { entry: { id: fileId }, folders: [1n, folderId] },
    });
    expect(listed.result).toMatchObject({
      case: "readDir",
      value: { entries: [{ id: fileId, name: "Notes.txt" }] },
    });
    expect(set.result).toMatchObject({
      case: "setInfo",
      value: { id: fileId, writtenNs: 1_234_567_890_123_456_789n },
    });
  });

  it.each<{ name: string; call: Call; code: Code }>([
    { name: "a missing name", call: { case: "lookup", value: { path: [uniqueName()] } }, code: Code.NOT_FOUND },
    { name: "an invalid name", call: { case: "lookup", value: { path: ["a|b"] } }, code: Code.INVALID_NAME },
    { name: "an ID beyond any file's", call: { case: "readDir", value: { folder: 2n ** 63n } }, code: Code.NOT_FOUND },
    { name: "an ID of 0", call: { case: "setInfo", value: { id: 0n } }, code: Code.NOT_FOUND },
    { name: "Open without a disposition", call: { case: "open", value: { path: [uniqueName()] } }, code: Code.INVALID_ARGUMENT },
  ])("refuse $name with its code", async ({ call, code }) => {
    const client = await connect();
    await client.call(hello());
    const reply = await client.call(call);
    client.close();
    expect(codeOf(reply)).toBe(code);
  });
});

describe("Handles across Sessions", () => {
  /** Opens `path` for read and write, denying the others' write unless `shareWrite`. */
  function edit(path: string[], shareWrite = false): Call {
    return {
      case: "open",
      value: {
        path,
        disposition: Disposition.OPEN_IF,
        access: { read: true, write: true },
        share: { read: true, write: shareWrite },
      },
    };
  }

  function handleOf(reply: Reply): bigint {
    if (reply.result.case !== "open") {
      throw new Error(`expected an OpenResult, got ${JSON.stringify(reply.result)}`);
    }
    return reply.result.value.handle;
  }

  it("refuse a write open in one Session while another denies write, until it closes", async () => {
    const path = [uniqueName()];
    const a = await connect();
    const b = await connect();
    await a.call(hello("A"));
    await b.call(hello("B"));

    const first = await a.call(edit(path));
    const refused = await b.call(edit(path, true));
    // The same Session isn't checked against itself: its kernel does that.
    const again = await a.call(edit(path));
    a.close();
    // b's opens succeed once a's Session has ended and released its Handles.
    const after = await vi.waitFor(async () => {
      const reply = await b.call(edit(path, true));
      expect(reply.result.case).toBe("open");
      return reply;
    });
    b.close();

    expect(handleOf(first)).toBeGreaterThan(0n);
    expect(codeOf(refused)).toBe(Code.SHARING_VIOLATION);
    expect(handleOf(again)).toBeGreaterThan(handleOf(first));
    expect(handleOf(after)).toBeGreaterThan(handleOf(again));
  });

  it("free a file once released", async () => {
    const path = [uniqueName()];
    const a = await connect();
    const b = await connect();
    await a.call(hello("A"));
    await b.call(hello("B"));

    const handle = handleOf(await a.call(edit(path)));
    const refused = await b.call(edit(path));
    const released = await a.call({ case: "release", value: { handle } });
    // b can't release a's Handle, and releasing an unknown one does nothing.
    const unknown = await b.call({ case: "release", value: { handle: 2n ** 64n - 1n } });
    const opened = await b.call(edit(path));
    a.close();
    b.close();

    expect(codeOf(refused)).toBe(Code.SHARING_VIOLATION);
    expect(released.result.case).toBe("release");
    expect(unknown.result.case).toBe("release");
    expect(opened.result.case).toBe("open");
  });

  it("aren't registered for an open that only reads and shares everything", async () => {
    const client = await connect();
    await client.call(hello());
    const reply = await client.call({
      case: "open",
      value: {
        path: [uniqueName()],
        disposition: Disposition.OPEN_IF,
        access: { read: true },
        share: { read: true, write: true, delete: true },
      },
    });
    client.close();
    expect(handleOf(reply)).toBe(0n);
  });
});

describe("deletes and renames across Sessions", () => {
  function openResult(reply: Reply): { id: bigint; handle: bigint } {
    if (reply.result.case !== "open") {
      throw new Error(`expected an OpenResult, got ${JSON.stringify(reply.result)}`);
    }
    return { id: reply.result.value.entry?.id ?? 0n, handle: reply.result.value.handle };
  }

  async function sessions(): Promise<[TestClient, TestClient]> {
    const a = await connect();
    const b = await connect();
    await a.call(hello("A"));
    await b.call(hello("B"));
    return [a, b];
  }

  function mkdir(path: string[]): Call {
    return { case: "open", value: { path, disposition: Disposition.OPEN_IF, want: Want.FOLDER } };
  }

  it("refuse a classic rename of a folder with a document open deep inside it in another Session", async () => {
    const [a, b] = await sessions();
    const top = uniqueName();
    await a.call(mkdir([top]));
    await a.call(mkdir([top, "x"]));
    await a.call(mkdir([top, "x", "y"]));
    await b.call({
      case: "open",
      value: {
        path: [top, "x", "y", "doc.docx"],
        disposition: Disposition.OPEN_IF,
        access: { read: true, write: true },
        share: { read: true },
      },
    });
    const folder = openResult(
      await a.call({
        case: "open",
        value: { path: [top], disposition: Disposition.OPEN, want: Want.FOLDER, access: { delete: true }, share: { read: true, write: true, delete: true } },
      }),
    );
    const refused = await a.call({
      case: "rename",
      value: { id: folder.id, handle: folder.handle, to: [uniqueName()] },
    });
    a.close();
    b.close();
    expect(codeOf(refused)).toBe(Code.ACCESS_DENIED);
  });

  it("remove a Delete pending file once its last Handle goes, refusing opens meanwhile", async () => {
    const [a, b] = await sessions();
    const path = [uniqueName()];
    const f = openResult(
      await a.call({
        case: "open",
        value: { path, disposition: Disposition.OPEN_IF, access: { delete: true }, share: { read: true, write: true, delete: true } },
      }),
    );
    const marked = await a.call({ case: "setDelete", value: { id: f.id, handle: f.handle, deletePending: true } });
    const refused = await b.call({ case: "open", value: { path, disposition: Disposition.OPEN } });
    await a.call({ case: "release", value: { handle: f.handle } });
    const gone = await b.call({ case: "lookup", value: { path } });
    a.close();
    b.close();
    expect(marked.result).toMatchObject({ case: "setDelete", value: { deletePending: true } });
    expect(codeOf(refused)).toBe(Code.DELETE_PENDING);
    expect(codeOf(gone)).toBe(Code.NOT_FOUND);
  });

  describe("say whether a Session marking a file Delete pending holds every Handle on it", () => {
    function openForDelete(path: string[]): Call {
      return {
        case: "open",
        value: { path, disposition: Disposition.OPEN_IF, access: { delete: true }, share: { read: true, write: true, delete: true } },
      };
    }

    it("when it alone has the file open, and not when it unmarks it", async () => {
      const [a, b] = await sessions();
      const path = [uniqueName()];
      const f = openResult(await a.call(openForDelete(path)));
      const second = openResult(await a.call(openForDelete(path)));
      const marked = await a.call({ case: "setDelete", value: { id: f.id, handle: f.handle, deletePending: true } });
      const again = await a.call({ case: "setDelete", value: { id: f.id, handle: second.handle, deletePending: true } });
      const unmarked = await a.call({ case: "setDelete", value: { id: f.id, handle: f.handle, deletePending: false } });
      a.close();
      b.close();
      expect(marked).toMatchObject({ soleHolder: true, result: { case: "setDelete", value: { deletePending: true } } });
      expect(again.soleHolder).toBe(true);
      expect(unmarked).toMatchObject({ soleHolder: false, result: { case: "setDelete", value: { deletePending: false } } });
    });

    it("not while another Session has it open", async () => {
      const [a, b] = await sessions();
      const path = [uniqueName()];
      const f = openResult(await a.call(openForDelete(path)));
      const other = openResult(await b.call(openForDelete(path)));
      const marked = await a.call({ case: "setDelete", value: { id: f.id, handle: f.handle, deletePending: true } });
      await b.call({ case: "release", value: { handle: other.handle } });
      const after = await a.call({ case: "setDelete", value: { id: f.id, handle: f.handle, deletePending: true } });
      a.close();
      b.close();
      expect(marked).toMatchObject({ soleHolder: false, result: { case: "setDelete", value: { deletePending: true } } });
      expect(after.soleHolder).toBe(true);
    });
  });

  it("say which file a POSIX rename replaced", async () => {
    const [a, b] = await sessions();
    const [from, to] = [uniqueName(), uniqueName()];
    const create = async (name: string): Promise<bigint> =>
      openResult(await a.call({ case: "open", value: { path: [name], disposition: Disposition.OPEN_IF, posix: true } })).id;
    const source = await create(from);
    const target = await create(to);
    const renamed = await a.call({ case: "posixRename", value: { folder: 1n, name: from, toFolder: 1n, toName: to } });
    const back = await a.call({ case: "posixRename", value: { folder: 1n, name: to, toFolder: 1n, toName: from } });
    a.close();
    b.close();
    expect(renamed).toMatchObject({ removed: target, result: { case: "posixRename", value: { id: source } } });
    expect(back).toMatchObject({ removed: 0n, result: { case: "posixRename", value: { id: source } } });
  });

  describe("say which file a classic rename replaced", () => {
    const access = { read: true, write: true, delete: true };
    const share = { read: true, write: true, delete: true };

    async function create(client: TestClient, name: string): Promise<{ id: bigint; handle: bigint }> {
      return openResult(await client.call({ case: "open", value: { path: [name], disposition: Disposition.CREATE, access, share } }));
    }

    it("or that it replaced none", async () => {
      const [a, b] = await sessions();
      const [from, to] = [uniqueName(), uniqueName()];
      const source = await create(a, from);
      const target = await create(a, to);
      await a.call({ case: "release", value: { handle: target.handle } });
      const rename = async (name: string, replace: boolean): Promise<Reply> =>
        a.call({ case: "rename", value: { id: source.id, handle: source.handle, to: [name], replace } });
      const refused = await rename(to, false);
      const replaced = await rename(to, true);
      const recased = await rename(to.toUpperCase(), true);
      const back = await rename(from, true);
      a.close();
      b.close();
      expect(codeOf(refused)).toBe(Code.EXISTS);
      expect(refused.removed).toBe(0n);
      expect(replaced).toMatchObject({ removed: target.id, result: { case: "rename", value: { id: source.id } } });
      expect(recased).toMatchObject({ removed: 0n, result: { case: "rename", value: { id: source.id } } });
      expect(back).toMatchObject({ removed: 0n, result: { case: "rename", value: { id: source.id } } });
    });

    it("when another Session has just put a different one at the name", async () => {
      const [a, b] = await sessions();
      const [from, to] = [uniqueName(), uniqueName()];
      const source = await create(a, from);
      const first = await create(b, to);
      await b.call({ case: "rename", value: { id: first.id, handle: first.handle, to: [uniqueName()] } });
      const second = await create(b, to);
      await b.call({ case: "release", value: { handle: second.handle } });
      const renamed = await a.call({ case: "rename", value: { id: source.id, handle: source.handle, to: [to], replace: true } });
      a.close();
      b.close();
      expect(second.id).not.toBe(first.id);
      expect(renamed).toMatchObject({ removed: second.id, result: { case: "rename", value: { id: source.id } } });
    });
  });

  it("keep a file a POSIX delete removed reachable by ID while a Handle is open", async () => {
    const [a, b] = await sessions();
    const name = uniqueName();
    // Open for reading, sharing delete: one open for writing would refuse
    // the delete (ADR 0043).
    const f = openResult(
      await a.call({
        case: "open",
        value: { path: [name], disposition: Disposition.OPEN_IF, access: { read: true }, share: { read: true, delete: true } },
      }),
    );
    const unlinked = await b.call({ case: "unlink", value: { folder: 1n, name } });
    const kept = await a.call({ case: "setInfo", value: { id: f.id, attributes: 0x2 } });
    await a.call({ case: "release", value: { handle: f.handle } });
    const gone = await a.call({ case: "setInfo", value: { id: f.id, attributes: 0x2 } });
    a.close();
    b.close();
    expect(unlinked).toMatchObject({ removed: f.id, result: { case: "unlink" } });
    expect(kept.result).toMatchObject({ case: "setInfo", value: { id: f.id, parent: 0n, name: "" } });
    expect(codeOf(gone)).toBe(Code.NOT_FOUND);
  });
});
