import { env } from "cloudflare:workers";
import { runInDurableObject } from "cloudflare:test";
import { describe, expect, it } from "vitest";
import { Code, Disposition, Want } from "../src/gen/flarefs/v1/flarefs_pb";
import { requireHandle } from "../src/volume/handles";
import { Refusal } from "../src/volume/refusal";
import { closeSession, endGraces, graceSessionsExcept } from "../src/volume/sessions";
import { ALL, DELETE, READ, WRITE } from "../src/volume/share";
import { entryById, open, release, type OpenRequest, type OpenResult } from "../src/volume/volume";
import { connect, hello } from "./client";

const NOW = 1_800_000_000_000_000_000n;
const LATER = NOW + 1_000n;

function inVolume<T>(fn: (sql: SqlStorage) => T): Promise<T> {
  const stub = env.VOLUMES.get(env.VOLUMES.newUniqueId());
  return runInDurableObject(stub, (_, state) => fn(state.storage.sql));
}

/** An open of "f" by `session`, creating it if need be. */
function openF(
  session: string,
  access: number,
  share: number,
  more: Partial<OpenRequest> = {},
): OpenRequest {
  return {
    session,
    path: ["f"],
    disposition: Disposition.OPEN_IF,
    want: Want.UNSPECIFIED,
    attributes: 0,
    access,
    share,
    posix: false,
    ...more,
  };
}

/** Opens, returning the result or the refusal's code. */
function attempt(sql: SqlStorage, request: OpenRequest, now = NOW): OpenResult | Code {
  try {
    return open(sql, request, now);
  } catch (err) {
    if (err instanceof Refusal) {
      return err.code;
    }
    throw err;
  }
}

function handleOf(result: OpenResult | Code): number {
  if (typeof result !== "object") {
    throw new Error(`the open was refused with ${String(result)}`);
  }
  return result.handle;
}

function handles(sql: SqlStorage): { session: string; ino: number; access: number; share: number }[] {
  return sql
    .exec<{ session: string; ino: number; access: number; share: number }>(
      "SELECT session, ino, access, share FROM handles ORDER BY handle",
    )
    .toArray();
}

function changeCount(sql: SqlStorage): number {
  return sql.exec<{ n: number }>("SELECT count(*) AS n FROM changes").one().n;
}

/** Office's open of a document for editing: read and write, denying write and delete. */
const EDIT = { access: READ | WRITE, share: READ };

describe("Open's Handles", () => {
  it("registers a Handle carrying the open's access and Share mode", async () => {
    const result = await inVolume((sql) => {
      const opened = open(sql, openF("a", EDIT.access, EDIT.share), NOW);
      return { opened, handles: handles(sql) };
    });
    expect(result.opened.handle).toBeGreaterThan(0);
    expect(result.handles).toEqual([
      { session: "a", ino: result.opened.entry.id, access: READ | WRITE, share: READ },
    ]);
  });

  it("refuses another Session's conflicting open, which leaves no Handle", async () => {
    const result = await inVolume((sql) => {
      open(sql, openF("a", EDIT.access, EDIT.share), NOW);
      return { refused: attempt(sql, openF("b", READ | WRITE, ALL)), handles: handles(sql).length };
    });
    expect(result).toEqual({ refused: Code.SHARING_VIOLATION, handles: 1 });
  });

  it("doesn't check a Session's opens against its own Handles", async () => {
    const result = await inVolume((sql) => {
      open(sql, openF("a", EDIT.access, EDIT.share), NOW);
      return attempt(sql, openF("a", READ | WRITE, READ));
    });
    expect(handleOf(result)).toBeGreaterThan(0);
  });

  it("checks in both directions", async () => {
    const result = await inVolume((sql) => {
      open(sql, openF("a", READ, READ | WRITE), NOW);
      // b asks only for read, which a shares, but denies a's read.
      return attempt(sql, openF("b", READ, WRITE));
    });
    expect(result).toBe(Code.SHARING_VIOLATION);
  });

  it("refuses an overwrite before it changes the file", async () => {
    const result = await inVolume((sql) => {
      const f = open(sql, openF("a", READ, READ, { attributes: 0x2 }), NOW).entry;
      const changes = changeCount(sql);
      // Overwrite asks for write, which a denies, though b asks for no access itself.
      const refused = attempt(
        sql,
        openF("b", 0, ALL, { disposition: Disposition.OVERWRITE, attributes: 0x1 }),
        LATER,
      );
      return { refused, before: f, after: entryById(sql, f.id), changes: changeCount(sql) - changes };
    });
    expect(result.refused).toBe(Code.SHARING_VIOLATION);
    expect(result.after).toEqual(result.before);
    expect(result.changes).toBe(0);
  });

  it("counts a supersede as asking for delete", async () => {
    const result = await inVolume((sql) => {
      open(sql, openF("a", READ, READ | WRITE), NOW);
      return attempt(sql, openF("b", 0, ALL, { disposition: Disposition.SUPERSEDE }));
    });
    expect(result).toBe(Code.SHARING_VIOLATION);
  });

  it.each([
    { name: "asks for no access", access: 0, share: 0 },
    { name: "only reads and shares everything", access: READ, share: ALL },
  ])("registers no Handle, and checks nothing, for an open that $name", async ({ access, share }) => {
    const result = await inVolume((sql) => {
      // Denies everything, even read: ADR 0006's deviation from NTFS.
      open(sql, openF("a", READ | WRITE, 0), NOW);
      return { opened: attempt(sql, openF("b", access, share)), handles: handles(sql).length };
    });
    expect(handleOf(result.opened)).toBe(0);
    expect(result.handles).toBe(1);
  });

  it("registers a Handle on a file it creates, and on a folder", async () => {
    const result = await inVolume((sql) => ({
      file: open(sql, openF("a", WRITE, READ, { disposition: Disposition.CREATE }), NOW),
      folder: open(sql, openF("a", READ, READ, { path: ["d"], want: Want.FOLDER }), NOW),
    }));
    expect(result.file).toMatchObject({ created: true });
    expect(result.file.handle).toBeGreaterThan(0);
    expect(result.folder.handle).toBeGreaterThan(result.file.handle);
  });

  it("never reuses a Handle's ID", async () => {
    const [first, second] = await inVolume((sql) => {
      const id = open(sql, openF("a", WRITE, ALL), NOW).handle;
      release(sql, "a", id, NOW);
      return [id, open(sql, openF("a", WRITE, ALL), NOW).handle];
    });
    expect(second).toBeGreaterThan(first);
  });
});

describe("an Open with an unknown disposition", () => {
  it("is refused, and the Session's next call works", async () => {
    const client = await connect();
    await client.call(hello());
    const path = [crypto.randomUUID()];
    // eslint-disable-next-line @typescript-eslint/no-unsafe-enum-assignment -- a newer client's disposition isn't in this enum, and the decoder keeps it.
    const disposition = 99 as Disposition;
    const refused = await client.call({ case: "open", value: { path, disposition } });
    const next = await client.call({ case: "open", value: { path, disposition: Disposition.CREATE } });
    client.close();
    expect(refused.result).toMatchObject({ case: "error", value: { code: Code.INVALID_ARGUMENT } });
    // CREATE refuses a name that exists, so the refused Open created nothing.
    expect(next.result).toMatchObject({ case: "open", value: { created: true } });
  });
});

describe("POSIX opens", () => {
  it("share everything, whatever Share mode they give", async () => {
    const result = await inVolume((sql) => {
      const opened = open(sql, openF("a", READ | WRITE, 0, { posix: true }), NOW);
      return { opened, handles: handles(sql) };
    });
    expect(result.handles).toEqual([
      { session: "a", ino: result.opened.entry.id, access: READ | WRITE, share: ALL },
    ]);
  });

  it("never block each other, unless both write (ADR 0043)", async () => {
    const result = await inVolume((sql) => {
      open(sql, openF("a", ALL, 0, { posix: true }), NOW);
      return {
        readAndDelete: attempt(sql, openF("b", READ | DELETE, 0, { posix: true })),
        write: attempt(sql, openF("b", ALL, 0, { posix: true })),
      };
    });
    expect(handleOf(result.readAndDelete)).toBeGreaterThan(0);
    expect(result.write).toBe(Code.SHARING_VIOLATION);
  });

  it("can't delete a file Office has open", async () => {
    const result = await inVolume((sql) => {
      open(sql, openF("a", EDIT.access, EDIT.share), NOW);
      return attempt(sql, openF("b", DELETE, 0, { posix: true }));
    });
    expect(result).toBe(Code.SHARING_VIOLATION);
  });
});

describe("releasing Handles", () => {
  it("frees the file for other Sessions", async () => {
    const result = await inVolume((sql) => {
      const handle = open(sql, openF("a", EDIT.access, EDIT.share), NOW).handle;
      release(sql, "a", handle, NOW);
      return attempt(sql, openF("b", READ | WRITE, READ));
    });
    expect(handleOf(result)).toBeGreaterThan(0);
  });

  it.each([
    { name: "another Session's Handle", session: "b", offset: 0 },
    { name: "an unknown Handle", session: "a", offset: 1_000 },
  ])("does nothing to $name", async ({ session, offset }) => {
    const left = await inVolume((sql) => {
      const handle = open(sql, openF("a", EDIT.access, EDIT.share), NOW).handle;
      release(sql, session, handle + offset, NOW);
      return handles(sql).length;
    });
    expect(left).toBe(1);
  });

  it("happens to all of a Session's Handles when it closes", async () => {
    const result = await inVolume((sql) => {
      open(sql, openF("a", EDIT.access, EDIT.share), NOW);
      open(sql, openF("a", READ, READ, { path: ["g"] }), NOW);
      open(sql, openF("b", READ, READ | WRITE), NOW);
      closeSession(sql, "a", NOW);
      return handles(sql).map((h) => h.session);
    });
    expect(result).toEqual(["b"]);
  });

  it("waits for the grace of a Session found stale as the object starts (ADR 0040)", async () => {
    const result = await inVolume((sql) => {
      sql.exec(
        "INSERT INTO sessions (session, principal, machine, connected) VALUES ('a', 'p', 'm', 1), ('b', 'p', 'm', 1)",
      );
      open(sql, openF("a", WRITE, READ), NOW);
      open(sql, openF("b", WRITE, READ, { path: ["g"] }), NOW);
      graceSessionsExcept(sql, new Set(["b"]), 1000, NOW);
      const during = handles(sql).map((h) => h.session).sort();
      endGraces(sql, 1000, NOW);
      return { during, after: handles(sql).map((h) => h.session) };
    });
    expect(result).toEqual({ during: ["a", "b"], after: ["b"] });
  });
});

describe("requireHandle", () => {
  it.each([
    { name: "a write through a write Handle", session: "a", other: false, access: WRITE, code: null, opened: ALL },
    { name: "a delete through a delete Handle", session: "a", other: false, access: DELETE, code: null, opened: ALL },
    { name: "a delete through a Handle without delete", session: "a", other: false, access: DELETE, code: Code.ACCESS_DENIED, opened: WRITE },
    { name: "another Session's Handle", session: "b", other: false, access: WRITE, code: Code.NO_HANDLE, opened: ALL },
    { name: "a Handle on another file", session: "a", other: true, access: WRITE, code: Code.NO_HANDLE, opened: ALL },
  ] as const)("$name: $code", async ({ session, other, access, code, opened }) => {
    const result = await inVolume((sql) => {
      const f = open(sql, openF("a", opened, ALL), NOW);
      const g = open(sql, openF("a", 0, ALL, { path: ["g"] }), NOW).entry;
      try {
        requireHandle(sql, { session, handle: f.handle, ino: other ? g.id : f.entry.id, access });
        return null;
      } catch (err) {
        if (err instanceof Refusal) {
          return err.code;
        }
        throw err;
      }
    });
    expect(result).toBe(code);
  });

  it("refuses a released Handle", async () => {
    const result = await inVolume((sql) => {
      const f = open(sql, openF("a", WRITE, ALL), NOW);
      closeSession(sql, "a", NOW);
      try {
        requireHandle(sql, { session: "a", handle: f.handle, ino: f.entry.id, access: WRITE });
        return null;
      } catch (err) {
        return err instanceof Refusal ? err.code : err;
      }
    });
    expect(result).toBe(Code.NO_HANDLE);
  });
});
