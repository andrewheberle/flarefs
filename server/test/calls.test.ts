import { describe, expect, it } from "vitest";
import { Code, Disposition, Kind, Want, type Reply } from "../src/gen/flarefs/v1/flarefs_pb";
import { connect, hello, type Call } from "./client";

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
