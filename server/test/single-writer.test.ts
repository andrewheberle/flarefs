import { env } from "cloudflare:workers";
import { runInDurableObject } from "cloudflare:test";
import { describe, expect, it } from "vitest";
import { Code, Disposition, Want } from "../src/gen/flarefs/v1/flarefs_pb";
import { Refusal } from "../src/volume/refusal";
import { closeSession } from "../src/volume/sessions";
import { ALL, DELETE, READ, WRITE } from "../src/volume/share";
import {
  ROOT,
  entryById,
  open,
  posixRename,
  release,
  rename,
  setDelete,
  unlink,
  type OpenResult,
} from "../src/volume/volume";

/** One Session at a time has a file open for writing (ADR 0043). */

const NOW = 1_800_000_000_000_000_000n;

function inVolume<T>(fn: (sql: SqlStorage) => T): Promise<T> {
  const stub = env.VOLUMES.get(env.VOLUMES.newUniqueId());
  return runInDurableObject(stub, (_, state) => fn(state.storage.sql));
}

/** Runs `fn`, returning the code it's refused with, or "ok". */
function codeOf(fn: () => unknown): Code | "ok" {
  try {
    fn();
  } catch (err) {
    if (err instanceof Refusal) {
      return err.code;
    }
    throw err;
  }
  return "ok";
}

interface Opener {
  readonly session: string;
  readonly access: number;
  readonly share?: number;
  readonly disposition?: Disposition;
  readonly posix?: boolean;
}

/** Opens `name` in the root, creating it if need be: sharing everything, as a Linux open does, unless told. */
function openAt(sql: SqlStorage, name: string, o: Opener): OpenResult {
  return open(
    sql,
    {
      session: o.session,
      path: [name],
      disposition: o.disposition ?? Disposition.OPEN_IF,
      want: Want.FILE,
      attributes: 0,
      access: o.access,
      share: o.share ?? ALL,
      posix: o.posix ?? false,
    },
    NOW,
  );
}

/** A Linux open for writing. */
const WRITER = { access: READ | WRITE, posix: true };

describe("a file open for writing in another Session", () => {
  it("refuses a second open for writing, Linux or Windows, whatever the Share modes", async () => {
    const result = await inVolume((sql) => {
      openAt(sql, "f", { session: "a", ...WRITER });
      return {
        linux: codeOf(() => openAt(sql, "f", { session: "b", ...WRITER })),
        windows: codeOf(() => openAt(sql, "f", { session: "b", access: WRITE, share: ALL })),
        writeOnly: codeOf(() => openAt(sql, "f", { session: "b", access: WRITE, posix: true })),
      };
    });
    expect(result).toEqual({
      linux: Code.SHARING_VIOLATION,
      windows: Code.SHARING_VIOLATION,
      writeOnly: Code.SHARING_VIOLATION,
    });
  });

  it("refuses an overwrite or supersede", async () => {
    const result = await inVolume((sql) => {
      openAt(sql, "f", { session: "a", ...WRITER });
      const by = (disposition: Disposition): Code | "ok" =>
        codeOf(() => openAt(sql, "f", { session: "b", access: READ, disposition }));
      return {
        overwrite: by(Disposition.OVERWRITE),
        overwriteIf: by(Disposition.OVERWRITE_IF),
        supersede: by(Disposition.SUPERSEDE),
      };
    });
    expect(result).toEqual({
      overwrite: Code.SHARING_VIOLATION,
      overwriteIf: Code.SHARING_VIOLATION,
      supersede: Code.SHARING_VIOLATION,
    });
  });

  it("lets other Sessions read", async () => {
    const result = await inVolume((sql) => {
      openAt(sql, "f", { session: "a", ...WRITER });
      return {
        // Reads that share everything don't register, and those that
        // register are judged by the Share modes alone.
        linux: codeOf(() => openAt(sql, "f", { session: "b", access: READ, posix: true })),
        windows: codeOf(() => openAt(sql, "f", { session: "b", access: READ, share: READ | WRITE })),
        attributes: codeOf(() => openAt(sql, "f", { session: "b", access: 0 })),
      };
    });
    expect(result).toEqual({ linux: "ok", windows: "ok", attributes: "ok" });
  });

  it("lets another Session write once the writer releases its Handle, or its Session ends", async () => {
    const result = await inVolume((sql) => {
      const a = openAt(sql, "f", { session: "a", ...WRITER });
      release(sql, "a", a.handle, NOW);
      const afterRelease = codeOf(() => openAt(sql, "f", { session: "b", ...WRITER }));
      openAt(sql, "g", { session: "a", ...WRITER });
      closeSession(sql, "a", NOW);
      return { afterRelease, afterSession: codeOf(() => openAt(sql, "g", { session: "c", ...WRITER })) };
    });
    expect(result).toEqual({ afterRelease: "ok", afterSession: "ok" });
  });

  it("refuses a Session that reconnects to write it again once another has it open for writing", async () => {
    // A reconnect that doesn't resume its Session (ADR 0040) gets a new one,
    // and the client registers its Handles again in it, once the old one ends.
    const result = await inVolume((sql) => {
      openAt(sql, "f", { session: "a", ...WRITER });
      closeSession(sql, "a", NOW);
      openAt(sql, "f", { session: "b", ...WRITER });
      return codeOf(() => openAt(sql, "f", { session: "a2", ...WRITER }));
    });
    expect(result).toBe(Code.SHARING_VIOLATION);
  });

  it("refuses a POSIX delete, and a POSIX rename onto it", async () => {
    const result = await inVolume((sql) => {
      const f = openAt(sql, "f", { session: "a", ...WRITER });
      openAt(sql, "g", { session: "b", ...WRITER });
      return {
        unlink: codeOf(() => unlink(sql, { session: "b", folder: ROOT, name: "f", isFolder: false }, NOW)),
        renameOnto: codeOf(() =>
          posixRename(sql, { session: "b", folder: ROOT, name: "g", toFolder: ROOT, toName: "f" }, NOW),
        ),
        // A rename of the file itself moves it, and its writer saves by ID.
        renameIt: codeOf(() =>
          posixRename(sql, { session: "b", folder: ROOT, name: "f", toFolder: ROOT, toName: "moved" }, NOW),
        ),
        still: entryById(sql, f.entry.id).name,
      };
    });
    expect(result).toEqual({
      unlink: Code.SHARING_VIOLATION,
      renameOnto: Code.SHARING_VIOLATION,
      renameIt: "ok",
      still: "moved",
    });
  });

  it("refuses a classic rename onto it, as it does any file another Session has open", async () => {
    const result = await inVolume((sql) => {
      openAt(sql, "f", { session: "a", ...WRITER });
      const g = openAt(sql, "g", { session: "b", access: DELETE });
      return codeOf(() => rename(sql, { session: "b", id: g.entry.id, handle: g.handle, to: ["f"], replace: true }, NOW));
    });
    expect(result).toBe(Code.ACCESS_DENIED);
  });

  it("refuses a classic delete, leaving the file unmarked", async () => {
    const result = await inVolume((sql) => {
      const f = openAt(sql, "f", { session: "a", ...WRITER });
      // A Linux writer shares delete, so the open to delete succeeds, and
      // the mark is refused.
      const d = openAt(sql, "f", { session: "b", access: DELETE });
      return {
        mark: codeOf(() => setDelete(sql, { session: "b", id: f.entry.id, handle: d.handle, deletePending: true }, NOW)),
        pending: entryById(sql, f.entry.id).deletePending,
      };
    });
    expect(result).toEqual({ mark: Code.SHARING_VIOLATION, pending: false });
  });

  it("lets a classic delete be unmarked, and a file only read elsewhere be deleted", async () => {
    const result = await inVolume((sql) => {
      const f = openAt(sql, "f", { session: "b", access: DELETE });
      const marked = setDelete(sql, { session: "b", id: f.entry.id, handle: f.handle, deletePending: true }, NOW);
      const unmarked = setDelete(sql, { session: "b", id: f.entry.id, handle: f.handle, deletePending: false }, NOW);
      openAt(sql, "g", { session: "a", access: READ, share: ALL & ~WRITE, posix: false });
      return {
        marked: marked.deletePending,
        unmarked: unmarked.deletePending,
        unlinkRead: codeOf(() => unlink(sql, { session: "b", folder: ROOT, name: "g", isFolder: false }, NOW)),
      };
    });
    expect(result).toEqual({ marked: true, unmarked: false, unlinkRead: "ok" });
  });

  it("leaves folders to their Share modes", async () => {
    const result = await inVolume((sql) => {
      const folder = (session: string): OpenResult =>
        open(
          sql,
          { session, path: ["d"], disposition: Disposition.OPEN_IF, want: Want.FOLDER, attributes: 0, access: READ | WRITE, share: ALL, posix: false },
          NOW,
        );
      folder("a");
      const second = codeOf(() => folder("b"));
      openAt(sql, "f", { session: "a", ...WRITER });
      return { second, file: codeOf(() => openAt(sql, "f", { session: "b", ...WRITER })) };
    });
    expect(result).toEqual({ second: "ok", file: Code.SHARING_VIOLATION });
  });

  it("never blocks the Session that has it open", async () => {
    const result = await inVolume((sql) => {
      const f = openAt(sql, "f", { session: "a", ...WRITER });
      const again = codeOf(() => openAt(sql, "f", { session: "a", ...WRITER }));
      const overwrite = codeOf(() => openAt(sql, "f", { session: "a", access: WRITE, disposition: Disposition.OVERWRITE }));
      const d = openAt(sql, "f", { session: "a", access: DELETE });
      const mark = codeOf(() => setDelete(sql, { session: "a", id: f.entry.id, handle: d.handle, deletePending: true }, NOW));
      openAt(sql, "g", { session: "a", ...WRITER });
      const unlinked = codeOf(() => unlink(sql, { session: "a", folder: ROOT, name: "g", isFolder: false }, NOW));
      return { again, overwrite, mark, unlinked };
    });
    expect(result).toEqual({ again: "ok", overwrite: "ok", mark: "ok", unlinked: "ok" });
  });
});
