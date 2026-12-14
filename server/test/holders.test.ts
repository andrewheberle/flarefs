import { describe, expect, it } from "vitest";
import { Code, Disposition } from "../src/gen/flarefs/v1/flarefs_pb";
import { TEST_PRINCIPAL, connect, hello } from "./client";

/** A file name no other test uses, since every test shares the dev Volume. */
function uniqueName(): string {
  return `h-${crypto.randomUUID()}.docx`;
}

describe("ListHolders", () => {
  it("lists each Session's Handles on a file, with who holds them, until they're released", async () => {
    const office = await connect();
    const other = await connect();
    await office.call(hello("office-pc"));
    await other.call(hello("other-pc"));
    const name = uniqueName();
    // Office opens a document for read and write, sharing only read.
    const opened = await office.call({
      case: "open",
      value: {
        path: [name],
        disposition: Disposition.OPEN_IF,
        access: { read: true, write: true },
        share: { read: true },
      },
    });
    if (opened.result.case !== "open") {
      throw new Error("Open failed");
    }
    const id = opened.result.value.entry?.id ?? 0n;
    const held = await other.call({ case: "listHolders", value: { id } });
    await office.call({ case: "release", value: { handle: opened.result.value.handle } });
    const released = await other.call({ case: "listHolders", value: { id } });
    office.close();
    other.close();

    expect(held.result).toMatchObject({
      case: "listHolders",
      value: {
        holders: [
          {
            principal: TEST_PRINCIPAL,
            machine: "office-pc",
            access: { read: true, write: true, delete: false },
            share: { read: true, write: false, delete: false },
          },
        ],
      },
    });
    expect(released.result).toMatchObject({ case: "listHolders", value: { holders: [] } });
  });

  it("refuses an ID no file or folder has with NOT_FOUND", async () => {
    const client = await connect();
    await client.call(hello());
    const reply = await client.call({ case: "listHolders", value: { id: 999_999_999n } });
    client.close();
    expect(reply.result).toMatchObject({ case: "error", value: { code: Code.NOT_FOUND } });
  });
});
