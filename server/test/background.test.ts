import { env } from "cloudflare:workers";
import { runInDurableObject } from "cloudflare:test";
import { afterEach, describe, expect, it, vi } from "vitest";
import { Disposition, Want } from "../src/gen/flarefs/v1/flarefs_pb";
import type { Background } from "../src/volume/background";
import { chunkKey, recordChunk } from "../src/volume/chunks";
import { commit } from "../src/volume/content";
import { writeExtents, type Extent } from "../src/volume/extents";
import { LIMITS, RUN_INTERVAL_NS } from "../src/volume/gc";
import { moveInProgress, MOVE_LIMITS } from "../src/volume/move";
import { GC_START_MS, type VolumeObject } from "../src/volume/object";
import { ALL, WRITE } from "../src/volume/share";
import { open } from "../src/volume/volume";
import { runAlarm } from "./alarm";
import { writeOldExtents } from "./lists";

/**
 * The rules {@link Background} keeps, whatever the passes do: one alarm,
 * only ever moved sooner, but by a resume, and never left set for nothing
 * (ADRs 0022 and 0040; grace.test.ts has the resume),
 * extent lists moved before old chunks are sealed (ADR 0039), and no chunk
 * missed by a run that's marking as it's referenced (ADR 0022).
 */

const MINUTE_MS = 60_000;

afterEach(() => {
  vi.restoreAllMocks();
});

/** A Volume's object of its own. */
function fresh(): { name: string; stub: DurableObjectStub<VolumeObject> } {
  const name = `background-${crypto.randomUUID()}`;
  return { name, stub: env.VOLUMES.get(env.VOLUMES.idFromName(name)) };
}

/** Runs `use` in `stub`'s object, with its {@link Background} and storage. */
function within<T>(stub: DurableObjectStub<VolumeObject>, use: (background: Background, storage: DurableObjectStorage) => T | Promise<T>): Promise<T> {
  return runInDurableObject(stub, (instance, { storage }) => use(instance.background, storage));
}

const pending = (stub: DurableObjectStub<VolumeObject>): Promise<number | null> => within(stub, (_, storage) => storage.getAlarm());

/** Makes a run due, and starts it by using the Volume. */
function startRun(stub: DurableObjectStub<VolumeObject>): Promise<void> {
  return within(stub, (background, { sql }) => {
    sql.exec("UPDATE gc SET finished_ns = CAST(? AS INTEGER)", (BigInt(Date.now()) * 1_000_000n - RUN_INTERVAL_NS - 1n).toString());
    background.used();
  });
}

/** Runs alarms until none is pending. */
async function drain(stub: DurableObjectStub<VolumeObject>): Promise<void> {
  while (await runAlarm(stub));
}

/** Chunk `n`'s extent, 100 bytes. */
function extentOf(n: number): { sha256: Uint8Array<ArrayBuffer>; length: number } {
  return { sha256: new Uint8Array(32).fill(n), length: 100 };
}

/** Records chunk `n`, and returns its extent. */
function chunk(sql: SqlStorage, n: number): Extent {
  const extent = extentOf(n);
  recordChunk(sql, extent.sha256.toHex(), extent.length, 1n, true);
  return extent;
}

/** Whether chunk `n` is live with no time it was found unreferenced. */
function kept(sql: SqlStorage, n: number): boolean {
  const row = sql
    .exec<{ state: number; since: number | null }>("SELECT state, unreferenced_since AS since FROM chunks WHERE hash = ?", extentOf(n).sha256.buffer)
    .one();
  return row.state === 0 && row.since === null;
}

describe("the alarm", () => {
  it("is moved sooner by what's due first, and never later", async () => {
    const { stub } = fresh();
    const now = Date.now();
    await within(stub, (background) => background.graceStarted(now + 50 * MINUTE_MS));
    expect(await pending(stub)).toBe(now + 50 * MINUTE_MS);
    // A later grace, then a name left, whose record goes in two hours.
    await within(stub, async (background) => {
      background.nameLeft();
      await background.graceStarted(now + 60 * MINUTE_MS);
    });
    expect(await pending(stub)).toBe(now + 50 * MINUTE_MS);
    await within(stub, (background) => background.graceStarted(now + 40 * MINUTE_MS));
    expect(await pending(stub)).toBe(now + 40 * MINUTE_MS);
    await startRun(stub);
    expect(await pending(stub)).toBeLessThanOrEqual(Date.now() + GC_START_MS);
    // Or the run would go on by itself, and log as another test counts the lines.
    await within(stub, (_, storage) => storage.deleteAlarm());
  });

  it("is set for the soonest of several asked for at once", async () => {
    const { stub } = fresh();
    const now = Date.now();
    await within(stub, async (background) => {
      await Promise.all([40, 20, 30].map((minutes) => background.graceStarted(now + minutes * MINUTE_MS)));
    });
    expect(await pending(stub)).toBe(now + 20 * MINUTE_MS);
  });

  it("is left unset after a run with nothing more to do, and by one with nothing to do at all", async () => {
    vi.spyOn(console, "log").mockImplementation(() => undefined);
    const { stub } = fresh();
    await startRun(stub);
    const running = (): Promise<boolean> => within(stub, (_, { sql }) => sql.exec("SELECT started_ns FROM gc").one().started_ns !== null);
    while (await running()) {
      expect(await runAlarm(stub)).toBe(true);
    }
    // By the batch that finished it, not by one more with nothing to do.
    expect(await pending(stub)).toBeNull();

    await within(stub, (background) => background.run());
    expect(await pending(stub)).toBeNull();
  });
});

describe("the order of the passes", () => {
  it("moves every extent list before it seals the first old chunk, then leaves no alarm", async () => {
    const log = vi.spyOn(console, "log").mockImplementation(() => undefined);
    const { name, stub } = fresh();
    const bytes = new Uint8Array(100).fill(7);
    const sha256 = new Uint8Array(await crypto.subtle.digest("SHA-256", bytes));
    await env.CHUNKS.put(chunkKey(name, sha256.toHex()), bytes);
    await within(stub, (background, { sql }) => {
      recordChunk(sql, sha256.toHex(), bytes.byteLength, 1n, false);
      for (const ino of [10, 11, 12]) {
        writeOldExtents(sql, ino, 1, [{ sha256, length: bytes.byteLength }]);
      }
      background.limits.move = { ...MOVE_LIMITS, batchGenerations: 1 };
    });
    await startRun(stub);

    const states: string[] = [];
    while (await runAlarm(stub)) {
      const state = await within(stub, (_, { sql }) => {
        const left = sql.exec<{ n: number }>("SELECT COUNT(*) AS n FROM extent_pages").one().n;
        const sealed = sql.exec<{ encrypted: number }>("SELECT encrypted FROM chunks").one().encrypted === 1;
        return `${String(left)} lists left, ${sealed ? "sealed" : "not sealed"}${moveInProgress(sql) ? ", moving" : ""}`;
      });
      if (states.at(-1) !== state) {
        states.push(state);
      }
    }
    expect(states).toEqual([
      "3 lists left, not sealed",
      "3 lists left, not sealed, moving",
      "2 lists left, not sealed, moving",
      "1 lists left, not sealed, moving",
      "0 lists left, not sealed",
      "0 lists left, sealed",
    ]);
    expect(log.mock.calls).toEqual(
      ["garbage collection", "extent list migration", "chunk migration"].map((message): unknown[] => [expect.objectContaining({ message, volume: name })]),
    );
    expect(await pending(stub)).toBeNull();
  });
});

describe("a chunk referenced while a run is marking", () => {
  /** A Volume whose run has read every extent list, and sealed its set, with chunks 1 to 3 recorded and nothing naming them. */
  async function marking(): Promise<DurableObjectStub<VolumeObject>> {
    const { stub } = fresh();
    await within(stub, (background, { sql }) => {
      writeExtents(sql, 10, 1, [chunk(sql, 0)]);
      for (const n of [1, 2, 3]) {
        chunk(sql, n);
      }
      background.limits.mark = { ...LIMITS, sweepChunks: 2 };
    });
    await startRun(stub);
    // Reads the one list, then finds no more.
    expect(await runAlarm(stub)).toBe(true);
    expect(await runAlarm(stub)).toBe(true);
    return stub;
  }

  /** Stores a file naming chunks `ns`, as a Commit does, and fails after it if `fails`. */
  function reference(stub: DurableObjectStub<VolumeObject>, ns: readonly number[], fails = false): Promise<void> {
    return within(stub, (background, storage) => {
      storage.transactionSync(() => {
        background.referencing((referenced) => {
          const extents = ns.map(extentOf);
          writeExtents(storage.sql, 11, 1, extents);
          referenced(extents);
          if (fails) {
            throw new Error("refused");
          }
        });
      });
    });
  }

  it("is kept, whether or not the run has swept it", async () => {
    const log = vi.spyOn(console, "log").mockImplementation(() => undefined);
    const stub = await marking();
    // Sweeps chunks 0 and 1, and finds 1 unreferenced.
    expect(await runAlarm(stub)).toBe(true);
    expect(await within(stub, (_, { sql }) => kept(sql, 1))).toBe(false);

    await reference(stub, [1, 2]);
    await drain(stub);
    expect(await within(stub, (_, { sql }) => [0, 1, 2, 3].map((n) => kept(sql, n)))).toEqual([true, true, true, false]);
    expect(log).toHaveBeenCalledWith(expect.objectContaining({ message: "garbage collection", condemned: 1 }));
  });

  it("is kept with those its Commit's base names, which the run finds in the base", async () => {
    vi.spyOn(console, "log").mockImplementation(() => undefined);
    const { stub } = fresh();
    const now = BigInt(Date.now()) * 1_000_000n;
    const file = await within(stub, (background, { sql }) => {
      const opened = open(
        sql,
        { session: "a", path: ["f"], disposition: Disposition.CREATE, want: Want.FILE, attributes: 0, access: WRITE, share: ALL, posix: false },
        now,
      );
      const save = { session: "a", id: opened.entry.id, handle: opened.handle, size: 200 };
      background.referencing((referenced) => commit(sql, { ...save, baseGeneration: 0, extents: [chunk(sql, 0), chunk(sql, 1)] }, now, referenced));
      chunk(sql, 2);
      chunk(sql, 3);
      return save;
    });
    await startRun(stub);
    // Reads the base's list, then finds no more.
    expect(await runAlarm(stub)).toBe(true);
    expect(await runAlarm(stub)).toBe(true);
    await within(stub, (background, { sql }) => {
      const extents = [1, 2].map(extentOf);
      background.referencing((referenced) => commit(sql, { ...file, baseGeneration: 1, extents }, now, referenced));
    });
    await drain(stub);
    expect(await within(stub, (_, { sql }) => [0, 1, 2, 3].map((n) => kept(sql, n)))).toEqual([true, true, true, false]);
  });

  it("isn't kept if the write that referenced it fails", async () => {
    vi.spyOn(console, "log").mockImplementation(() => undefined);
    const stub = await marking();
    await expect(reference(stub, [1, 2], true)).rejects.toThrow("refused");
    await drain(stub);
    expect(await within(stub, (_, { sql }) => [0, 1, 2, 3].map((n) => kept(sql, n)))).toEqual([true, false, false, false]);
  });
});
