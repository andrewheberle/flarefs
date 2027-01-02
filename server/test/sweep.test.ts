import { env } from "cloudflare:workers";
import { sealOf } from "./sealed";
import { runInDurableObject } from "cloudflare:test";
import { afterEach, describe, expect, it, vi } from "vitest";
import { SEAL_OVERHEAD, chunkCipher, type ChunkCipher } from "../src/volume/cipher";
import { ChunkState, chunkKey, recordChunk, sealedChunkKey, storeChunk } from "../src/volume/chunks";
import { missingChunks } from "../src/volume/content";
import { writeExtents } from "../src/volume/extents";
import { GRACE_NS, LIMITS, MARGIN_NS, RUN_INTERVAL_NS, marking, runBatch, startRun, type Mark } from "../src/volume/gc";
import type { VolumeObject } from "../src/volume/object";
import {
  CHANGES_KEPT_NS,
  LIST_INTERVAL_NS,
  ORPHAN_AGE_NS,
  SWEEP_LIMITS,
  listingFor,
  sweepBatch,
  type Listing,
  type RunReport,
  type SweepLimits,
  type SweepStore,
} from "../src/volume/sweep";
import { runAlarm } from "./alarm";
import { lockedError } from "./lock";

const NS_PER_MS = 1_000_000n;
const NS_PER_DAY = 24n * 60n * 60n * 1000n * NS_PER_MS;

/** The time now, in nanoseconds, as the object's clock gives it. */
function nowNs(): bigint {
  return BigInt(Date.now()) * NS_PER_MS;
}

/** A Volume's object of its own, named as the Worker names them, so each test starts with an empty Volume. */
function fresh(): { volume: string; stub: DurableObjectStub<VolumeObject> } {
  const volume = `sweep-${crypto.randomUUID()}`;
  return { volume, stub: env.VOLUMES.get(env.VOLUMES.idFromName(volume)) };
}

function toHex(bytes: ArrayBuffer | Uint8Array): string {
  return Array.from(bytes instanceof Uint8Array ? bytes : new Uint8Array(bytes), (b) => b.toString(16).padStart(2, "0")).join("");
}

function hashBytes(hash: string): ArrayBuffer {
  return Uint8Array.from(hash.match(/../g) ?? [], (h) => Number.parseInt(h, 16)).buffer;
}

/** A chunk of random bytes, with its SHA-256. */
interface Chunk {
  readonly hash: string;
  readonly bytes: Uint8Array<ArrayBuffer>;
}

async function newChunk(length = 100): Promise<Chunk> {
  const bytes = crypto.getRandomValues(new Uint8Array(length));
  return { hash: toHex(await crypto.subtle.digest("SHA-256", bytes)), bytes };
}

/** `env.CHUNKS`, with some of its methods replaced; the cast is because R2Bucket has no smaller interface to implement. */
function bucketWith(overrides: Partial<Record<keyof R2Bucket, unknown>>): R2Bucket {
  return new Proxy(env.CHUNKS, {
    get(target, key): unknown {
      const override: unknown = Reflect.get(overrides, key);
      if (override !== undefined) {
        return override;
      }
      const value: unknown = Reflect.get(target, key);
      return typeof value === "function" ? value.bind(target) : value;
    },
  });
}

/** What a test works with inside the object: its storage, its cipher and a store for sweep.ts. */
interface Volume {
  readonly storage: DurableObjectStorage;
  readonly sql: SqlStorage;
  readonly cipher: ChunkCipher;
  readonly volume: string;
  store(bucket?: R2Bucket): SweepStore;
  /** Stores a chunk as an upload does: its sealed object, then its row. */
  put(chunk: Chunk): Promise<void>;
  /** The key of the chunk's sealed object. */
  key(chunk: Chunk): Promise<string>;
  /** The chunk's row, or `undefined`. */
  row(chunk: Chunk): { state: number; since: string | null } | undefined;
  /** Whether R2 has the chunk's sealed object. */
  inR2(chunk: Chunk): Promise<boolean>;
}

/** Runs `body` inside the object for `volume`, with a {@link Volume} to work with. */
function inVolume<T>(stub: DurableObjectStub<VolumeObject>, volume: string, body: (v: Volume) => Promise<T>): Promise<T> {
  return runInDurableObject(stub, async (instance, state) => {
    const cipher = await chunkCipher(await instance.chunkKey());
    const { sql } = state.storage;
    const key = async (chunk: Chunk): Promise<string> => sealedChunkKey(volume, await cipher.name(chunk.hash));
    const v: Volume = {
      storage: state.storage,
      sql,
      cipher,
      volume,
      store: (bucket = env.CHUNKS) => ({ bucket, cipher: () => Promise.resolve(cipher), volume, held: false }),
      async put(chunk) {
        await env.CHUNKS.put(await key(chunk), await cipher.seal(chunk.hash, chunk.bytes.buffer));
        recordChunk(sql, chunk.hash, chunk.bytes.byteLength, 1n, true);
      },
      key,
      row(chunk) {
        return sql
          .exec<{ state: number; since: string | null }>(
            "SELECT state, CAST(unreferenced_since AS TEXT) AS since FROM chunks WHERE hash = ?",
            hashBytes(chunk.hash),
          )
          .toArray()[0];
      },
      async inR2(chunk) {
        return (await env.CHUNKS.head(await key(chunk))) !== null;
      },
    };
    return body(v);
  });
}

/** Runs a whole run at `now`, mark and all, as the object's alarms would. */
async function wholeRun(v: Volume, now: bigint, store = v.store(), limits: SweepLimits = SWEEP_LIMITS): Promise<RunReport> {
  startRun(v.sql, now);
  return finishRun(v, now, store, limits);
}

/** Runs the run in progress to its end at `now`. */
async function finishRun(v: Volume, now: bigint, store = v.store(), limits: SweepLimits = SWEEP_LIMITS): Promise<RunReport> {
  let mark: Mark | null = null;
  while (marking(v.sql)) {
    mark = v.storage.transactionSync(() => runBatch(v.sql, mark, now, LIMITS)).mark;
  }
  let listing: Listing | null = null;
  for (;;) {
    const result = await sweepBatch(store, v.storage, listingFor(v.sql, listing), () => now, limits);
    listing = result.listing;
    if (result.report !== undefined) {
      return result.report;
    }
  }
}

/** Runs the run in progress up to the end of its mark. */
function mark(v: Volume, now: bigint): void {
  let m: Mark | null = null;
  while (marking(v.sql)) {
    m = v.storage.transactionSync(() => runBatch(v.sql, m, now, LIMITS)).mark;
  }
}

/** A file referencing `chunks`, so the mark finds them referenced. */
function reference(v: Volume, ino: number, chunks: readonly Chunk[]): void {
  writeExtents(
    v.sql,
    ino,
    1,
    chunks.map((c) => ({ sha256: new Uint8Array(hashBytes(c.hash)), length: c.bytes.byteLength })),
  );
}

/** Whether the chunk's row is marked lost (ADR 0030). */
/** The slot a name starts from in a listing's table of `slots`, as sweep.ts finds it, which keeps it private. */
function slotOf(name: string, slots: number): number {
  const high = Number.parseInt(name.slice(0, 8), 16);
  const low = Number.parseInt(name.slice(8, 16), 16);
  return Math.imul(high ^ Math.imul(low, 0x85ebca6b), 0x9e3779b1) & (slots - 1);
}

function lostOf(v: Volume, chunk: Chunk): boolean {
  return (
    v.sql.exec<{ lost: number }>("SELECT lost_ns IS NOT NULL AS lost FROM chunks WHERE hash = ?", hashBytes(chunk.hash)).one()
      .lost === 1
  );
}

/** The days, in nanoseconds. */
function days(n: number): bigint {
  return BigInt(n) * NS_PER_DAY;
}

describe("deleting unreferenced chunks", () => {
  afterEach(() => {
    vi.restoreAllMocks();
  });

  it("condemns a chunk the mark finds unreferenced at the run's end, and leaves a referenced one live", async () => {
    const { volume, stub } = fresh();
    const report = await inVolume(stub, volume, async (v) => {
      const kept = await newChunk();
      const dropped = await newChunk();
      await v.put(kept);
      await v.put(dropped);
      reference(v, 10, [kept]);
      const t0 = nowNs();
      startRun(v.sql, t0);
      mark(v, t0);
      // The mark has found it, but it's live until the run's end.
      expect(v.row(dropped)).toEqual({ state: ChunkState.LIVE, since: t0.toString() });
      const report = await finishRun(v, t0);
      expect(v.row(dropped)).toEqual({ state: ChunkState.CONDEMNED, since: t0.toString() });
      expect(v.row(kept)).toEqual({ state: ChunkState.LIVE, since: null });
      expect(await v.inR2(dropped)).toBe(true);
      return report;
    });
    expect(report).toMatchObject({ condemned: 1, deleted: 0, failed: 0 });
  });

  it("leaves live a chunk a Commit references between the mark and the run's end", async () => {
    const { volume, stub } = fresh();
    await inVolume(stub, volume, async (v) => {
      const chunk = await newChunk();
      await v.put(chunk);
      const t0 = nowNs();
      startRun(v.sql, t0);
      mark(v, t0);
      // As a Commit does when it lands.
      v.sql.exec("UPDATE chunks SET unreferenced_since = NULL WHERE hash = ?", hashBytes(chunk.hash));
      expect(await finishRun(v, t0)).toMatchObject({ condemned: 0 });
      expect(v.row(chunk)).toEqual({ state: ChunkState.LIVE, since: null });
    });
  });

  it("deletes a condemned chunk only once it's been unreferenced for 30 days and the margin", async () => {
    const { volume, stub } = fresh();
    await inVolume(stub, volume, async (v) => {
      const chunk = await newChunk(300);
      await v.put(chunk);
      const t0 = nowNs();
      await wholeRun(v, t0);
      expect(v.row(chunk)?.state).toBe(ChunkState.CONDEMNED);

      // A day short of the grace period and margin: kept.
      expect(await wholeRun(v, t0 + GRACE_NS)).toMatchObject({ deleted: 0, expired: 0 });
      expect(v.row(chunk)?.state).toBe(ChunkState.CONDEMNED);
      expect(await v.inR2(chunk)).toBe(true);

      expect(await wholeRun(v, t0 + GRACE_NS + MARGIN_NS + 1n)).toMatchObject({
        deleted: 1,
        deletedBytes: 300,
        failed: 0,
      });
      expect(v.row(chunk)).toBeUndefined();
      expect(await v.inR2(chunk)).toBe(false);
    });
  });

  it("counts from the condemnation, however long a chunk was unreferenced while live", async () => {
    const { volume, stub } = fresh();
    await inVolume(stub, volume, async (v) => {
      const chunk = await newChunk();
      await v.put(chunk);
      const t0 = nowNs();
      // Found unreferenced long ago, by a mark that only reported, or in a Volume left idle.
      v.sql.exec(
        "UPDATE chunks SET unreferenced_since = CAST(? AS INTEGER) WHERE hash = ?",
        (t0 - days(90)).toString(),
        hashBytes(chunk.hash),
      );
      expect(await wholeRun(v, t0)).toMatchObject({ condemned: 1, deleted: 0 });
      // A restore to before the condemnation must not find the row live
      // with its object gone, so the delete waits 31 days from it.
      expect(await wholeRun(v, t0 + RUN_INTERVAL_NS)).toMatchObject({ deleted: 0 });
      expect(await wholeRun(v, t0 + GRACE_NS)).toMatchObject({ deleted: 0 });
      expect(await wholeRun(v, t0 + GRACE_NS + MARGIN_NS + 1n)).toMatchObject({ deleted: 1 });
      expect(v.row(chunk)).toBeUndefined();
    });
  });

  it("counts from the time a run held up by retries condemns a chunk, not from the run's start", async () => {
    const { volume, stub } = fresh();
    await inVolume(stub, volume, async (v) => {
      const chunk = await newChunk();
      await v.put(chunk);
      const t0 = nowNs();
      startRun(v.sql, t0);
      mark(v, t0);
      // The deletion pass runs 3 days after the run started, as after days of failed alarms.
      const condemnedAt = t0 + days(3);
      expect(await finishRun(v, condemnedAt)).toMatchObject({ condemned: 1 });
      const stamped = v.sql
        .exec<{ at: string }>("SELECT CAST(condemned_ns AS TEXT) AS at FROM chunks WHERE hash = ?", hashBytes(chunk.hash))
        .one().at;
      expect(stamped).toBe(condemnedAt.toString());
      // A restore to day 2 finds the row live, so the object stays until 31 days from day 3.
      expect(await wholeRun(v, t0 + GRACE_NS + MARGIN_NS + 1n)).toMatchObject({ deleted: 0 });
      expect(await v.inR2(chunk)).toBe(true);
      expect(await wholeRun(v, condemnedAt + GRACE_NS + MARGIN_NS + 1n)).toMatchObject({ deleted: 1 });
      expect(v.row(chunk)).toBeUndefined();
    });
  });

  it("gives a condemned chunk without a time one, and counts from it", async () => {
    const { volume, stub } = fresh();
    await inVolume(stub, volume, async (v) => {
      const chunk = await newChunk();
      await v.put(chunk);
      const t0 = nowNs();
      v.sql.exec(
        "UPDATE chunks SET state = ?, unreferenced_since = CAST(? AS INTEGER) WHERE hash = ?",
        ChunkState.CONDEMNED,
        (t0 - days(90)).toString(),
        hashBytes(chunk.hash),
      );
      expect(await wholeRun(v, t0)).toMatchObject({ deleted: 0 });
      expect(await wholeRun(v, t0 + GRACE_NS + MARGIN_NS + 1n)).toMatchObject({ deleted: 1 });
    });
  });

  it("deletes a chunk's plaintext object too", async () => {
    const { volume, stub } = fresh();
    await inVolume(stub, volume, async (v) => {
      const chunk = await newChunk();
      await env.CHUNKS.put(chunkKey(volume, chunk.hash), chunk.bytes);
      recordChunk(v.sql, chunk.hash, chunk.bytes.byteLength, 1n, false);
      const t0 = nowNs();
      await wholeRun(v, t0);
      expect(await wholeRun(v, t0 + GRACE_NS + MARGIN_NS + 1n)).toMatchObject({ deleted: 1 });
      expect(await env.CHUNKS.head(chunkKey(volume, chunk.hash))).toBeNull();
    });
  });

  it("works through many chunks in batches, a call to R2 for each batch it deletes", async () => {
    const { volume, stub } = fresh();
    await inVolume(stub, volume, async (v) => {
      const chunks = await Promise.all(Array.from({ length: 7 }, () => newChunk()));
      for (const chunk of chunks) {
        await v.put(chunk);
      }
      const limits = { ...SWEEP_LIMITS, deleteRows: 3, deleteChunks: 2, listRows: 2 };
      const t0 = nowNs();
      expect(await wholeRun(v, t0, v.store(), limits)).toMatchObject({ condemned: 7 });
      let deletes = 0;
      const counting = bucketWith({
        delete: (keys: string | string[]) => {
          deletes++;
          return env.CHUNKS.delete(keys);
        },
      });
      expect(await wholeRun(v, t0 + GRACE_NS + MARGIN_NS + 1n, v.store(counting), limits)).toMatchObject({ deleted: 7 });
      expect(deletes).toBe(4);
      for (const chunk of chunks) {
        expect(await v.inR2(chunk)).toBe(false);
      }
    });
  });

  it("leaves a chunk deleting when R2's delete fails, and the next run deletes it", async () => {
    const { volume, stub } = fresh();
    const error = vi.spyOn(console, "error").mockImplementation(() => undefined);
    await inVolume(stub, volume, async (v) => {
      const chunk = await newChunk();
      await v.put(chunk);
      const t0 = nowNs();
      await wholeRun(v, t0);
      const failing = bucketWith({ delete: () => Promise.reject(new Error("R2 is down")) });
      const due = t0 + GRACE_NS + MARGIN_NS + 1n;
      expect(await wholeRun(v, due, v.store(failing))).toMatchObject({ deleted: 0, failed: 1 });
      expect(error).toHaveBeenCalledWith(expect.objectContaining({ message: "garbage collection delete", error: "R2 is down" }));
      expect(v.row(chunk)?.state).toBe(ChunkState.DELETING);
      expect(await v.inR2(chunk)).toBe(true);

      expect(await wholeRun(v, due + RUN_INTERVAL_NS)).toMatchObject({ deleted: 1, failed: 0 });
      expect(v.row(chunk)).toBeUndefined();
      expect(await v.inR2(chunk)).toBe(false);
    });
  });

  it("deletes the rest of a batch when R2 refuses one chunk's objects, leaving that one deleting", async () => {
    const { volume, stub } = fresh();
    vi.spyOn(console, "error").mockImplementation(() => undefined);
    await inVolume(stub, volume, async (v) => {
      const [first, locked, last] = [await newChunk(), await newChunk(), await newChunk()];
      for (const chunk of [first, locked, last]) {
        await v.put(chunk);
      }
      const t0 = nowNs();
      await wholeRun(v, t0);
      const lockedKey = await v.key(locked);
      // A sealed object put days ago, as migration does, still under the bucket lock.
      const locking = bucketWith({
        delete: (keys: string | string[]) =>
          (Array.isArray(keys) ? keys : [keys]).includes(lockedKey)
            ? Promise.reject(new Error("delete: Object is protected by a bucket lock rule. (10069)"))
            : env.CHUNKS.delete(keys),
      });
      const due = t0 + GRACE_NS + MARGIN_NS + 1n;
      expect(await wholeRun(v, due, v.store(locking))).toMatchObject({ deleted: 2, failed: 1 });
      expect(v.row(locked)?.state).toBe(ChunkState.DELETING);
      expect(v.row(first)).toBeUndefined();
      expect(v.row(last)).toBeUndefined();

      expect(await wholeRun(v, due + RUN_INTERVAL_NS)).toMatchObject({ deleted: 1, failed: 0 });
    });
  });

  it("deletes again the chunks of a batch cut short before R2 answered", async () => {
    const { volume, stub } = fresh();
    await inVolume(stub, volume, async (v) => {
      const chunk = await newChunk();
      const later = await newChunk();
      await v.put(chunk);
      await v.put(later);
      const t0 = nowNs();
      await wholeRun(v, t0);
      const due = t0 + GRACE_NS + MARGIN_NS + 1n;
      startRun(v.sql, due);
      mark(v, due);
      // The Volume's key can't be read this time, as when the master key is unavailable.
      const failing: SweepStore = { ...v.store(), cipher: () => Promise.reject(new Error("no master key")) };
      await expect(sweepBatch(failing, v.storage, null, () => due)).rejects.toThrow("no master key");
      expect(v.row(chunk)?.state).toBe(ChunkState.DELETING);
      // The alarm tries again, and the batch reads the same chunks.
      expect(await finishRun(v, due)).toMatchObject({ deleted: 2, failed: 0 });
      expect(v.row(chunk)).toBeUndefined();
      expect(v.row(later)).toBeUndefined();
      expect(await v.inR2(chunk)).toBe(false);
    });
  });

  it("makes live again a condemned chunk an upload revives, and counts it in the next report", async () => {
    const { volume, stub } = fresh();
    await inVolume(stub, volume, async (v) => {
      const chunk = await newChunk();
      await v.put(chunk);
      const t0 = nowNs();
      await wholeRun(v, t0);
      expect(missingChunks(v.sql, [new Uint8Array(hashBytes(chunk.hash))])).toHaveLength(1);
      const stored = await storeChunk(env.CHUNKS, v.sql, v.cipher, volume, chunk.hash, await sealOf(v.cipher, chunk), nowNs);
      expect(stored).toBe("existed");
      expect(v.row(chunk)).toEqual({ state: ChunkState.LIVE, since: null });
      // Still unreferenced, so found again by the next run, and never deleted before 31 days from then.
      const report = await wholeRun(v, t0 + GRACE_NS + MARGIN_NS + 1n);
      expect(report).toMatchObject({ revived: 1, condemned: 1, deleted: 0 });
      expect(await wholeRun(v, t0 + GRACE_NS + MARGIN_NS + RUN_INTERVAL_NS)).toMatchObject({ revived: 0 });
    });
  });

  it("refuses an upload whose chunk is deleted while it awaits R2, leaving no row without an object", async () => {
    const { volume, stub } = fresh();
    await inVolume(stub, volume, async (v) => {
      const chunk = await newChunk();
      await v.put(chunk);
      const t0 = nowNs();
      await wholeRun(v, t0);
      expect(v.row(chunk)?.state).toBe(ChunkState.CONDEMNED);
      const due = t0 + GRACE_NS + MARGIN_NS + 1n;
      const deletion: { run?: Promise<RunReport> } = {};
      // The upload's put finds the object, then the whole deletion runs
      // before R2 answers its head.
      const racing = bucketWith({
        head: async (key: string) => {
          const head = await env.CHUNKS.head(key);
          deletion.run = wholeRun(v, due);
          await deletion.run;
          return head;
        },
      });
      const stored = await storeChunk(racing, v.sql, v.cipher, volume, chunk.hash, await sealOf(v.cipher, chunk), nowNs);
      expect(stored).toBe("deleting");
      expect(await deletion.run).toMatchObject({ deleted: 1 });
      expect(v.row(chunk)).toBeUndefined();
      expect(await v.inR2(chunk)).toBe(false);

      // The client tries again, and the upload puts the chunk back.
      const again = await storeChunk(env.CHUNKS, v.sql, v.cipher, volume, chunk.hash, await sealOf(v.cipher, chunk), nowNs);
      expect(again).toBe("created");
      expect(v.row(chunk)?.state).toBe(ChunkState.LIVE);
      expect(await v.inR2(chunk)).toBe(true);
    });
  });

  it("lists a restored condemned row whose object has gone as missing, and an upload puts it back live", async () => {
    const { volume, stub } = fresh();
    await inVolume(stub, volume, async (v) => {
      const chunk = await newChunk();
      // As a point-in-time restore brings back a row whose object was deleted since.
      recordChunk(v.sql, chunk.hash, chunk.bytes.byteLength, 1n, true);
      v.sql.exec(
        "UPDATE chunks SET state = ?, unreferenced_since = CAST(? AS INTEGER) WHERE hash = ?",
        ChunkState.CONDEMNED,
        nowNs().toString(),
        hashBytes(chunk.hash),
      );
      expect(missingChunks(v.sql, [new Uint8Array(hashBytes(chunk.hash))]).map((h) => toHex(h))).toEqual([chunk.hash]);
      expect(await wholeRun(v, nowNs())).toMatchObject({ listing: true, missing: 1, deleted: 0 });
      const stored = await storeChunk(env.CHUNKS, v.sql, v.cipher, volume, chunk.hash, await sealOf(v.cipher, chunk), nowNs);
      expect(stored).toBe("created");
      expect(v.row(chunk)).toEqual({ state: ChunkState.LIVE, since: null });
      expect(await v.inR2(chunk)).toBe(true);
      expect(missingChunks(v.sql, [new Uint8Array(hashBytes(chunk.hash))])).toEqual([]);
    });
  });
});

describe("a restored condemned chunk stored in plaintext", () => {
  /** Records `chunk` as stored in plaintext, and condemned, as a restore can bring it back. */
  function restored(v: Volume, chunk: Chunk): void {
    recordChunk(v.sql, chunk.hash, chunk.bytes.byteLength, 1n, false);
    v.sql.exec(
      "UPDATE chunks SET state = ?, unreferenced_since = CAST(? AS INTEGER) WHERE hash = ?",
      ChunkState.CONDEMNED,
      nowNs().toString(),
      hashBytes(chunk.hash),
    );
  }

  function encryptedOf(v: Volume, chunk: Chunk): number | undefined {
    return v.sql.exec<{ encrypted: number }>("SELECT encrypted FROM chunks WHERE hash = ?", hashBytes(chunk.hash)).toArray()[0]
      ?.encrypted;
  }

  it("is revived by an upload while its plaintext object is still there", async () => {
    const { volume, stub } = fresh();
    await inVolume(stub, volume, async (v) => {
      const chunk = await newChunk();
      await env.CHUNKS.put(chunkKey(volume, chunk.hash), chunk.bytes);
      restored(v, chunk);
      const stored = await storeChunk(env.CHUNKS, v.sql, v.cipher, volume, chunk.hash, await sealOf(v.cipher, chunk), nowNs);
      expect(stored).toBe("existed");
      expect(v.row(chunk)).toEqual({ state: ChunkState.LIVE, since: null });
      expect(encryptedOf(v, chunk)).toBe(0);
      expect(await v.inR2(chunk)).toBe(false);
    });
  });

  it("is sealed and put again by an upload once its plaintext object has gone", async () => {
    const { volume, stub } = fresh();
    await inVolume(stub, volume, async (v) => {
      const chunk = await newChunk();
      restored(v, chunk);
      const stored = await storeChunk(env.CHUNKS, v.sql, v.cipher, volume, chunk.hash, await sealOf(v.cipher, chunk), nowNs);
      expect(stored).toBe("created");
      expect(v.row(chunk)).toEqual({ state: ChunkState.LIVE, since: null });
      expect(encryptedOf(v, chunk)).toBe(1);
      expect(await v.inR2(chunk)).toBe(true);
    });
  });
});

describe("listing R2", () => {
  afterEach(() => {
    vi.restoreAllMocks();
  });

  /** Puts a sealed object for `chunk` with no row, as an upload abandoned before its row does. */
  async function orphan(v: Volume, chunk: Chunk): Promise<void> {
    await env.CHUNKS.put(await v.key(chunk), await v.cipher.seal(chunk.hash, chunk.bytes.buffer));
  }

  it("keeps an object without a row until it's more than 8 days old, then deletes it", async () => {
    const { volume, stub } = fresh();
    await inVolume(stub, volume, async (v) => {
      const chunk = await newChunk();
      await orphan(v, chunk);
      const t0 = nowNs();
      expect(await wholeRun(v, t0 + ORPHAN_AGE_NS - days(1))).toMatchObject({
        listing: true,
        listed: 1,
        orphansDeleted: 0,
        orphansKept: 1,
      });
      expect(await v.inR2(chunk)).toBe(true);

      // The next listing waits 7 days.
      expect(await wholeRun(v, t0 + ORPHAN_AGE_NS + days(1))).toMatchObject({ listing: false, orphansDeleted: 0 });
      const report = await wholeRun(v, t0 + ORPHAN_AGE_NS - days(1) + LIST_INTERVAL_NS);
      expect(report).toMatchObject({ listing: true, orphansDeleted: 1, orphansKept: 0, failed: 0 });
      expect(await v.inR2(chunk)).toBe(false);
      expect(v.sql.exec("SELECT name FROM sweeping").toArray()).toEqual([]);
    });
  });

  it("fences an object without a row while it's deleted, so an upload of its chunk then is told to retry", async () => {
    const { volume, stub } = fresh();
    await inVolume(stub, volume, async (v) => {
      const chunk = await newChunk();
      await orphan(v, chunk);
      const upload: { stored?: Promise<string> } = {};
      // The upload arrives once the sweep has fenced the object, before R2 deletes it.
      const racing = bucketWith({
        delete: async (key: string | string[]) => {
          if (key === (await v.key(chunk))) {
            upload.stored ??= storeChunk(env.CHUNKS, v.sql, v.cipher, volume, chunk.hash, await sealOf(v.cipher, chunk), nowNs);
            await upload.stored;
          }
          return env.CHUNKS.delete(key);
        },
      });
      expect(await wholeRun(v, nowNs() + ORPHAN_AGE_NS + 1n, v.store(racing))).toMatchObject({ orphansDeleted: 1 });
      expect(await upload.stored).toBe("deleting");
      expect(v.row(chunk)).toBeUndefined();
      expect(await v.inR2(chunk)).toBe(false);

      // Once the fence is gone, the upload goes through.
      const again = await storeChunk(env.CHUNKS, v.sql, v.cipher, volume, chunk.hash, await sealOf(v.cipher, chunk), nowNs);
      expect(again).toBe("created");
      expect(await v.inR2(chunk)).toBe(true);
    });
  });

  it.each([
    { name: "returns null", put: undefined },
    { name: "throws the bucket lock's error", put: () => Promise.reject(lockedError()) },
  ])("tells an upload to retry when a sweep fenced and deleted its object while it awaited R2, whose put $name", async ({ put }) => {
    const { volume, stub } = fresh();
    await inVolume(stub, volume, async (v) => {
      const chunk = await newChunk();
      await orphan(v, chunk);
      const sweep: { run?: Promise<RunReport> } = {};
      // The upload's put finds the object, then the whole sweep runs before R2 answers its head.
      const racing = bucketWith({
        put,
        head: async (key: string) => {
          const head = await env.CHUNKS.head(key);
          sweep.run = wholeRun(v, nowNs() + ORPHAN_AGE_NS + 1n);
          await sweep.run;
          return head;
        },
      });
      const stored = await storeChunk(racing, v.sql, v.cipher, volume, chunk.hash, await sealOf(v.cipher, chunk), nowNs);
      expect(await sweep.run).toMatchObject({ orphansDeleted: 1 });
      expect(stored).toBe("deleting");
      expect(v.row(chunk)).toBeUndefined();
    });
  });

  it("keeps the object of a chunk an upload records after the listing named the rows", async () => {
    const { volume, stub } = fresh();
    await inVolume(stub, volume, async (v) => {
      const chunk = await newChunk();
      await orphan(v, chunk);
      const now = nowNs() + ORPHAN_AGE_NS + 1n;
      startRun(v.sql, now);
      mark(v, now);
      let listing: Listing | null = null;
      // Through the deletion pass, and the listing's naming of the rows, which has none.
      for (let i = 0; i < 2; i++) {
        listing = (await sweepBatch(v.store(), v.storage, listingFor(v.sql, listing), () => now)).listing;
      }
      expect(listing).not.toBeNull();
      const held = listing;
      const stored = await storeChunk(env.CHUNKS, v.sql, v.cipher, volume, chunk.hash, await sealOf(v.cipher, chunk), nowNs, (name) => {
        held?.note(name);
      });
      expect(stored).toBe("existed");
      const report = await finishRunFrom(v, now, held);
      expect(report).toMatchObject({ orphansDeleted: 0, missing: 0 });
      expect(await v.inR2(chunk)).toBe(true);
    });
  });

  /** Runs the run in progress, which is listing with `listing`, to its end. */
  async function finishRunFrom(v: Volume, now: bigint, listing: Listing | null): Promise<RunReport> {
    let current = listing;
    for (;;) {
      const result = await sweepBatch(v.store(), v.storage, listingFor(v.sql, current), () => now);
      current = result.listing;
      if (result.report !== undefined) {
        return result.report;
      }
    }
  }

  it("leaves an object the bucket lock refuses to delete for the next listing", async () => {
    const { volume, stub } = fresh();
    const error = vi.spyOn(console, "error").mockImplementation(() => undefined);
    await inVolume(stub, volume, async (v) => {
      const chunk = await newChunk();
      await orphan(v, chunk);
      const locked = bucketWith({
        delete: () =>
          Promise.reject(new Error("delete: Object is protected by a bucket lock rule and cannot be modified or deleted. (10069)")),
      });
      const t0 = nowNs() + ORPHAN_AGE_NS + 1n;
      expect(await wholeRun(v, t0, v.store(locked))).toMatchObject({ orphansDeleted: 0, orphansKept: 1, failed: 0 });
      expect(error).not.toHaveBeenCalled();
      expect(await v.inR2(chunk)).toBe(true);
      expect(v.sql.exec("SELECT name FROM sweeping").toArray()).toEqual([]);

      expect(await wholeRun(v, t0 + LIST_INTERVAL_NS)).toMatchObject({ orphansDeleted: 1 });
      expect(await v.inR2(chunk)).toBe(false);
    });
  });

  it("counts a failed delete of an object without a row, and deletes it at the next listing", async () => {
    const { volume, stub } = fresh();
    const error = vi.spyOn(console, "error").mockImplementation(() => undefined);
    await inVolume(stub, volume, async (v) => {
      const chunk = await newChunk();
      await orphan(v, chunk);
      // Without a row, nothing says that this name is a plaintext chunk's SHA-256.
      const plain = await newChunk();
      await env.CHUNKS.put(chunkKey(volume, plain.hash), plain.bytes);
      const failing = bucketWith({ delete: () => Promise.reject(new Error("R2 is down")) });
      const t0 = nowNs() + ORPHAN_AGE_NS + 1n;
      expect(await wholeRun(v, t0, v.store(failing))).toMatchObject({ orphansDeleted: 0, failed: 2 });
      expect(error).toHaveBeenCalledWith(expect.objectContaining({ message: "garbage collection delete", error: "R2 is down" }));
      expect(JSON.stringify(error.mock.calls)).not.toContain(plain.hash);
      expect(await wholeRun(v, t0 + LIST_INTERVAL_NS)).toMatchObject({ orphansDeleted: 2 });
    });
  });

  it("refuses an upload whose name is fenced when it starts, even if the fence goes before R2 answers", async () => {
    const { volume, stub } = fresh();
    await inVolume(stub, volume, async (v) => {
      const chunk = await newChunk();
      await orphan(v, chunk);
      const name = await v.cipher.name(chunk.hash);
      v.sql.exec("INSERT INTO sweeping (name) VALUES (?)", name);
      // The sweep's delete lands and its fence goes while the upload's put is out.
      const racing = bucketWith({
        put: async (...args: Parameters<R2Bucket["put"]>) => {
          const put = await env.CHUNKS.put(...args);
          await env.CHUNKS.delete(await v.key(chunk));
          v.sql.exec("DELETE FROM sweeping WHERE name = ?", name);
          return put;
        },
      });
      const stored = await storeChunk(racing, v.sql, v.cipher, volume, chunk.hash, await sealOf(v.cipher, chunk), nowNs);
      expect(stored).toBe("deleting");
      expect(v.row(chunk)).toBeUndefined();
    });
  });

  it("works through every fence a run left, past those whose delete fails", async () => {
    const { volume, stub } = fresh();
    vi.spyOn(console, "error").mockImplementation(() => undefined);
    await inVolume(stub, volume, async (v) => {
      const chunks = await Promise.all(Array.from({ length: 5 }, () => newChunk()));
      const names: string[] = [];
      for (const chunk of chunks) {
        await orphan(v, chunk);
        names.push(await v.cipher.name(chunk.hash));
        v.sql.exec("INSERT INTO sweeping (name) VALUES (?)", names.at(-1));
      }
      const first = [...names].sort()[0] ?? "";
      const failing = bucketWith({
        delete: (key: string | string[]) =>
          key === sealedChunkKey(volume, first) ? Promise.reject(new Error("R2 is down")) : env.CHUNKS.delete(key),
      });
      const report = await wholeRun(v, nowNs(), v.store(failing), { ...SWEEP_LIMITS, deleteChunks: 2 });
      expect(report).toMatchObject({ orphansDeleted: 4, failed: 1 });
      expect(v.sql.exec<{ name: string }>("SELECT name FROM sweeping").toArray().map((r) => r.name)).toEqual([first]);
    });
  });

  it("deletes the object behind a fence a run left, at the next run's start", async () => {
    const { volume, stub } = fresh();
    await inVolume(stub, volume, async (v) => {
      const chunk = await newChunk();
      await orphan(v, chunk);
      // As if the object stopped between fencing the object and deleting it.
      v.sql.exec("INSERT INTO sweeping (name) VALUES (?)", await v.cipher.name(chunk.hash));
      const stored = await storeChunk(env.CHUNKS, v.sql, v.cipher, volume, chunk.hash, await sealOf(v.cipher, chunk), nowNs);
      expect(stored).toBe("deleting");
      expect(await wholeRun(v, nowNs())).toMatchObject({ orphansDeleted: 1 });
      expect(await v.inR2(chunk)).toBe(false);
      expect(v.sql.exec("SELECT name FROM sweeping").toArray()).toEqual([]);
    });
  });

  it("reports a row whose object is missing and an object of the wrong size, and deletes neither", async () => {
    const { volume, stub } = fresh();
    const error = vi.spyOn(console, "error").mockImplementation(() => undefined);
    await inVolume(stub, volume, async (v) => {
      const missing = await newChunk();
      const wrong = await newChunk(200);
      const plainWrong = await newChunk(50);
      const fine = await newChunk();
      const fineInPlaintext = await newChunk();
      recordChunk(v.sql, missing.hash, missing.bytes.byteLength, 1n, true);
      await v.put(wrong);
      await env.CHUNKS.put(await v.key(wrong), new Uint8Array(150));
      await env.CHUNKS.put(chunkKey(volume, plainWrong.hash), new Uint8Array(49));
      recordChunk(v.sql, plainWrong.hash, plainWrong.bytes.byteLength, 1n, false);
      await v.put(fine);
      await env.CHUNKS.put(chunkKey(volume, fineInPlaintext.hash), fineInPlaintext.bytes);
      recordChunk(v.sql, fineInPlaintext.hash, fineInPlaintext.bytes.byteLength, 1n, false);
      reference(v, 10, [missing, wrong, plainWrong, fine, fineInPlaintext]);

      const report = await wholeRun(v, nowNs() + ORPHAN_AGE_NS + 1n);
      expect(report).toMatchObject({ listed: 4, missing: 1, mismatched: 2, orphansDeleted: 0, orphansKept: 0, lost: 3 });
      expect(error).toHaveBeenCalledWith(expect.objectContaining({ message: "garbage collection listing", problem: "wrong size" }));
      // One in plaintext is named by its SHA-256, which would confirm a known file.
      expect(error).toHaveBeenCalledWith(expect.objectContaining({ object: await v.cipher.name(wrong.hash), size: 150 }));
      expect(error).toHaveBeenCalledWith(expect.objectContaining({ object: "in plaintext", size: 49 }));
      expect(JSON.stringify(error.mock.calls)).not.toContain(plainWrong.hash);
      for (const chunk of [missing, wrong, plainWrong, fine, fineInPlaintext]) {
        expect(v.row(chunk)?.state).toBe(ChunkState.LIVE);
      }
      // Lost, so the next upload of each stores it afresh (ADR 0030).
      expect([missing, wrong, plainWrong, fine, fineInPlaintext].map((chunk) => lostOf(v, chunk))).toEqual([
        true,
        true,
        true,
        false,
        false,
      ]);
      expect((await env.CHUNKS.head(await v.key(wrong)))?.size).toBe(150);
      expect((await env.CHUNKS.head(await v.key(fine)))?.size).toBe(fine.bytes.byteLength + SEAL_OVERHEAD);
    });
  });

  it("marks lost over many batches only the live chunks whose object is missing", async () => {
    const { volume, stub } = fresh();
    await inVolume(stub, volume, async (v) => {
      const missing = await Promise.all(Array.from({ length: 5 }, () => newChunk()));
      const kept = await Promise.all(Array.from({ length: 3 }, () => newChunk()));
      for (const chunk of missing) {
        recordChunk(v.sql, chunk.hash, chunk.bytes.byteLength, 1n, true);
      }
      for (const chunk of kept) {
        await v.put(chunk);
      }
      reference(v, 10, [...missing, ...kept]);
      // Condemned, so not lost: it counts as missing already.
      const condemned = await newChunk();
      recordChunk(v.sql, condemned.hash, condemned.bytes.byteLength, 1n, true);
      v.sql.exec("UPDATE chunks SET state = ? WHERE hash = ?", ChunkState.CONDEMNED, hashBytes(condemned.hash));
      reference(v, 11, [condemned]);

      const limits = { ...SWEEP_LIMITS, listRows: 2 };
      const report = await wholeRun(v, nowNs() + ORPHAN_AGE_NS + 1n, v.store(), limits);
      expect(report).toMatchObject({ missing: 6, lost: 5 });
      expect(missing.map((chunk) => lostOf(v, chunk))).toEqual([true, true, true, true, true]);
      expect(kept.map((chunk) => lostOf(v, chunk))).toEqual([false, false, false]);
      expect(lostOf(v, condemned)).toBe(false);
    });
  });

  it("doesn't mark lost a chunk stored after the listing began", async () => {
    const { volume, stub } = fresh();
    await inVolume(stub, volume, async (v) => {
      const now = nowNs() + ORPHAN_AGE_NS + 1n;
      const [old, recent] = [await newChunk(), await newChunk()];
      recordChunk(v.sql, old.hash, old.bytes.byteLength, 1n, true);
      // Stored in the millisecond the listing began, so its upload's put
      // may have come after the listing looked for it.
      recordChunk(v.sql, recent.hash, recent.bytes.byteLength, now, true);
      reference(v, 10, [old, recent]);
      const report = await wholeRun(v, now, v.store());
      expect(report).toMatchObject({ missing: 2, lost: 1 });
      expect([lostOf(v, old), lostOf(v, recent)]).toEqual([true, false]);
    });
  });

  it("marks every lost chunk though uploads add names while it marks them", async () => {
    const { volume, stub } = fresh();
    await inVolume(stub, volume, async (v) => {
      // Two lost chunks whose names start from one slot of the listing's
      // table, so the second sits in the next. Doubled, the table puts the
      // first 1,024 slots on, and the second back in the slot both start
      // from, behind where marking goes on from.
      const named = async (): Promise<{ chunk: Chunk; name: string }> => {
        const chunk = await newChunk();
        return { chunk, name: await v.cipher.name(chunk.hash) };
      };
      const bySlot = new Map<number, { chunk: Chunk; name: string }[]>();
      let found: { first: Chunk; second: Chunk; slot: number } | null = null;
      while (found === null) {
        const one = await named();
        const slot = slotOf(one.name, 1024);
        for (const other of bySlot.get(slot) ?? []) {
          // The rows are named in order of hash, so the lower takes the slot.
          const [first, second] = other.chunk.hash < one.chunk.hash ? [other, one] : [one, other];
          if (slot < 1023 && slotOf(first.name, 2048) === slot + 1024 && slotOf(second.name, 2048) === slot) {
            found = { first: first.chunk, second: second.chunk, slot };
          }
        }
        bySlot.set(slot, [...(bySlot.get(slot) ?? []), one]);
      }
      const { first, second, slot } = found;
      for (const chunk of [first, second]) {
        recordChunk(v.sql, chunk.hash, chunk.bytes.byteLength, 1n, true);
      }
      reference(v, 10, [first, second]);
      startRun(v.sql, nowNs());
      mark(v, nowNs());
      const limits = { ...SWEEP_LIMITS, listRows: 1 };
      let listing: Listing | null = null;
      // Through the listing of R2, which finds neither chunk's object, and
      // the first marked.
      while (!(listingFor(v.sql, listing)?.markingLost ?? false)) {
        const result = await sweepBatch(v.store(), v.storage, listingFor(v.sql, listing), nowNs, limits);
        listing = result.listing;
      }
      expect([lostOf(v, first), lostOf(v, second)]).toEqual([true, false]);
      // Enough names new to the listing to double its table, if it kept
      // them, none of them near the two chunks' slots.
      for (let added = 0; added < 800; ) {
        const name = toHex(crypto.getRandomValues(new Uint8Array(32)));
        const at = slotOf(name, 2048);
        if (Math.abs(at - slot) > 64 && Math.abs(at - slot - 1024) > 64) {
          listing?.note(name);
          added++;
        }
      }
      for (;;) {
        const result = await sweepBatch(v.store(), v.storage, listingFor(v.sql, listing), nowNs, limits);
        listing = result.listing;
        if (result.report !== undefined) {
          break;
        }
      }
      expect(lostOf(v, second)).toBe(true);
    });
  });

  it("doesn't mark lost a chunk an upload stores afresh while the listing marks them", async () => {
    const { volume, stub } = fresh();
    await inVolume(stub, volume, async (v) => {
      const chunks = [await newChunk(), await newChunk()];
      for (const chunk of chunks) {
        recordChunk(v.sql, chunk.hash, chunk.bytes.byteLength, 1n, true);
      }
      reference(v, 10, chunks);
      startRun(v.sql, nowNs());
      mark(v, nowNs());
      // A batch marks one chunk lost at a time.
      const limits = { ...SWEEP_LIMITS, listRows: 1 };
      let listing: Listing | null = null;
      // Through the deletion phase, the naming of the rows, the listing of
      // R2, which finds neither chunk's object, and the first chunk marked.
      while (!(listingFor(v.sql, listing)?.markingLost ?? false)) {
        const result = await sweepBatch(v.store(), v.storage, listingFor(v.sql, listing), nowNs, limits);
        listing = result.listing;
      }
      // Uploads record both chunks' names, as the object tells the listing.
      for (const chunk of chunks) {
        await v.put(chunk);
        listing?.note(await v.cipher.name(chunk.hash));
      }
      for (;;) {
        const result = await sweepBatch(v.store(), v.storage, listingFor(v.sql, listing), nowNs, limits);
        listing = result.listing;
        if (result.report !== undefined) {
          break;
        }
      }
      expect(chunks.filter((chunk) => lostOf(v, chunk))).toHaveLength(1);
    });
  });

  it("finds each object once over many slices and pages, and only the Volume's own", async () => {
    const { volume, stub } = fresh();
    const other = fresh();
    await inVolume(other.stub, other.volume, async (o) => {
      await env.CHUNKS.put(await o.key(await newChunk()), new Uint8Array(10));
    });
    await inVolume(stub, volume, async (v) => {
      const kept = await Promise.all(Array.from({ length: 9 }, () => newChunk()));
      for (const chunk of kept) {
        await v.put(chunk);
      }
      reference(v, 10, kept);
      const orphans = await Promise.all(Array.from({ length: 4 }, () => newChunk()));
      for (const chunk of orphans) {
        await orphan(v, chunk);
      }
      const limits = { ...SWEEP_LIMITS, listRows: 2, sliceNames: 3, listPages: 1 };
      const report = await wholeRun(v, nowNs() + ORPHAN_AGE_NS + 1n, v.store(), limits);
      expect(report).toMatchObject({ listing: true, listed: 13, missing: 0, mismatched: 0, orphansDeleted: 4 });
      for (const chunk of kept) {
        expect(await v.inR2(chunk)).toBe(true);
      }
      for (const chunk of orphans) {
        expect(await v.inR2(chunk)).toBe(false);
      }
    });
  });

  it("holds a slice's names in a table that grows past its first size", async () => {
    const { volume, stub } = fresh();
    await inVolume(stub, volume, async (v) => {
      // More rows than three quarters of the table's first 1,024 slots, none with an object.
      for (let i = 0; i < 1000; i++) {
        const hash = toHex(await crypto.subtle.digest("SHA-256", new Uint32Array([i])));
        recordChunk(v.sql, hash, 100, 1n, true);
      }
      const kept = await newChunk();
      await v.put(kept);
      const report = await wholeRun(v, nowNs() + ORPHAN_AGE_NS + 1n);
      expect(report).toMatchObject({ listing: true, listed: 1, missing: 1000, orphansDeleted: 0 });
      expect(await v.inR2(kept)).toBe(true);
    });
  });

  it("doesn't count a chunk being deleted as missing", async () => {
    const { volume, stub } = fresh();
    vi.spyOn(console, "error").mockImplementation(() => undefined);
    await inVolume(stub, volume, async (v) => {
      const chunk = await newChunk();
      await v.put(chunk);
      const t0 = nowNs();
      await wholeRun(v, t0);
      // The delete fails, but the object has gone anyway.
      const failing = bucketWith({
        delete: async (keys: string | string[]) => {
          await env.CHUNKS.delete(keys);
          throw new Error("R2 is down");
        },
      });
      expect(await wholeRun(v, t0 + LIST_INTERVAL_NS + GRACE_NS, v.store(failing))).toMatchObject({
        listing: true,
        failed: 1,
        missing: 0,
      });
    });
  });
});

describe("after a Rollback", () => {
  it("deletes neither a condemned chunk nor an object without a row until the undo's time is up", async () => {
    const { volume, stub } = fresh();
    await inVolume(stub, volume, async (v) => {
      const condemned = await newChunk();
      const stray = await newChunk();
      await v.put(condemned);
      await env.CHUNKS.put(await v.key(stray), await v.cipher.seal(stray.hash, stray.bytes.buffer));
      const t0 = nowNs();
      await wholeRun(v, t0);
      expect(v.row(condemned)?.state).toBe(ChunkState.CONDEMNED);

      // Both are old enough by now, but for the Rollback.
      const held = await wholeRun(v, t0 + days(40), { ...v.store(), held: true });
      expect(held).toMatchObject({ deleted: 0, orphansDeleted: 0, orphansKept: 1 });
      expect([await v.inR2(condemned), await v.inR2(stray)]).toEqual([true, true]);

      const after = await wholeRun(v, t0 + days(52));
      expect(after).toMatchObject({ deleted: 1, orphansDeleted: 1 });
      expect([await v.inR2(condemned), await v.inR2(stray)]).toEqual([false, false]);
    });
  });
});

describe("trimming the changes log", () => {
  it("removes rows more than 30 days old, and keeps newer ones", async () => {
    const { volume, stub } = fresh();
    await inVolume(stub, volume, async (v) => {
      const now = nowNs();
      const at = [now - CHANGES_KEPT_NS - days(5), now - CHANGES_KEPT_NS - 1n, now - CHANGES_KEPT_NS + days(1), now];
      for (const t of at) {
        v.sql.exec("INSERT INTO changes (ino, parent, kind, at_ns) VALUES (1, 0, 1, CAST(? AS INTEGER))", t.toString());
      }
      const report = await wholeRun(v, now, v.store(), { ...SWEEP_LIMITS, trimRows: 1 });
      expect(report).toMatchObject({ trimmed: 2 });
      const left = v.sql
        .exec<{ at: string }>("SELECT CAST(at_ns AS TEXT) AS at FROM changes ORDER BY seq")
        .toArray()
        .map((r) => r.at);
      expect(left).toEqual([at[2]?.toString(), at[3]?.toString()]);
    });
  });
});

describe("expiring Generation history", () => {
  it("expires history after trimming the changes log, over many batches, and reports it", async () => {
    const { volume, stub } = fresh();
    await inVolume(stub, volume, async (v) => {
      const now = nowNs();
      const deleted = now - days(31);
      // Three deleted files' histories, of two Generations each, and their extents.
      for (const lineage of [1001, 1002, 1003]) {
        for (const generation of [1, 2]) {
          v.sql.exec(
            `INSERT INTO history (lineage, ino, generation, size, btime_ns, mtime_ns, ctime_ns, superseded_ns)
             VALUES (?, ?, ?, 0, 0, 0, 0, CAST(? AS INTEGER))`,
            lineage,
            lineage,
            generation,
            (deleted - BigInt(generation)).toString(),
          );
          writeExtents(v.sql, lineage, generation, [{ sha256: new Uint8Array(32), length: 1 }]);
        }
      }
      v.sql.exec("INSERT INTO changes (ino, parent, kind, at_ns) VALUES (1, 0, 1, CAST(? AS INTEGER))", (now - days(40)).toString());
      const report = await wholeRun(v, now, v.store(), { ...SWEEP_LIMITS, trimRows: 1, expiryLineages: 1 });
      expect(report).toMatchObject({ trimmed: 1, generationsExpired: 6 });
      expect(v.sql.exec("SELECT count(*) AS n FROM history").one()).toEqual({ n: 0 });
      expect(v.sql.exec("SELECT count(*) AS n FROM generations").one()).toEqual({ n: 0 });
    });
  });
});

describe("trimming a long changes log", () => {
  it("reads only its own batch of rows when none is old enough", async () => {
    const { volume, stub } = fresh();
    await runInDurableObject(stub, async (instance, state) => {
      const cipher = await chunkCipher(await instance.chunkKey());
      const now = nowNs();
      for (let i = 0; i < 200; i++) {
        state.storage.sql.exec("INSERT INTO changes (ino, parent, kind, at_ns) VALUES (1, 0, 1, CAST(? AS INTEGER))", now.toString());
      }
      // The storage, counting the rows read by statements on `changes`.
      const cursors: SqlStorageCursor<Record<string, SqlStorageValue>>[] = [];
      const sql = new Proxy(state.storage.sql, {
        get(target, key, receiver): unknown {
          if (key !== "exec") {
            return Reflect.get(target, key, receiver) as unknown;
          }
          return (query: string, ...bindings: unknown[]) => {
            const cursor = target.exec(query, ...bindings);
            if (query.includes("FROM changes")) {
              cursors.push(cursor);
            }
            return cursor;
          };
        },
      });
      const storage = new Proxy(state.storage, {
        get(target, key): unknown {
          if (key === "sql") {
            return sql;
          }
          const value: unknown = Reflect.get(target, key);
          return typeof value === "function" ? value.bind(target) : value;
        },
      });
      startRun(state.storage.sql, now);
      state.storage.sql.exec("UPDATE gc SET phase = 3");
      const store: SweepStore = { bucket: env.CHUNKS, cipher: () => Promise.resolve(cipher), volume, held: false };
      const result = await sweepBatch(store, storage, null, () => now, { ...SWEEP_LIMITS, trimRows: 10 });
      expect(result.report).toMatchObject({ trimmed: 0 });
      // A few reads for each row of the batch, finding and removing it, and none of the other 190.
      expect(cursors.reduce((n, c) => n + c.rowsRead, 0)).toBeLessThan(4 * 10);
    });
  });
});

describe("garbage collection's deletion in a Volume's object", () => {
  afterEach(() => {
    vi.restoreAllMocks();
  });

  it("runs every phase in alarms, logs one report, and leaves no alarm pending", async () => {
    const log = vi.spyOn(console, "log").mockImplementation(() => undefined);
    const { volume, stub } = fresh();
    await inVolume(stub, volume, async (v) => {
      await v.put(await newChunk());
      v.sql.exec(
        "UPDATE gc SET finished_ns = CAST(? AS INTEGER)",
        (nowNs() - RUN_INTERVAL_NS - 1n).toString(),
      );
    });
    await stub.download(1);
    while (await runAlarm(stub)) {
      // Each runs a batch.
    }
    expect(log).toHaveBeenCalledWith(
      expect.objectContaining({ message: "garbage collection", volume, unreferenced: 1, condemned: 1, listing: true, listed: 1 }),
    );
    expect(await runInDurableObject(stub, (_, state) => state.storage.getAlarm())).toBeNull();
  });
});
