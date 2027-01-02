import { env } from "cloudflare:workers";
import {
  createExecutionContext,
  evictDurableObject,
  runInDurableObject,
  waitOnExecutionContext,
} from "cloudflare:test";
import { afterEach, describe, expect, it, vi } from "vitest";
import { chunkCipher } from "../src/volume/cipher";
import { ChunkState, chunkKey, recordChunk, sealedChunkKey } from "../src/volume/chunks";
import { GRACE_NS, MARGIN_NS, RUN_INTERVAL_NS } from "../src/volume/gc";
import { MIGRATION_LIMITS, needsPass, passInProgress, startPass, type MigrationLimits } from "../src/volume/migrate";
import type { VolumeObject } from "../src/volume/object";
import worker from "../src/worker";
import { runAlarm } from "./alarm";
import { devAuth } from "./key";
import { lockBucket } from "./lock";

const NS_PER_MS = 1_000_000n;

/** A Volume's object of its own, named as the Worker names them, so each test starts with an empty Volume. */
function fresh(): { name: string; stub: DurableObjectStub<VolumeObject> } {
  const name = `migrate-${crypto.randomUUID()}`;
  return { name, stub: env.VOLUMES.get(env.VOLUMES.idFromName(name)) };
}

const dev = (): DurableObjectStub<VolumeObject> => env.VOLUMES.get(env.VOLUMES.idFromName("dev"));

function randomBytes(length: number): Uint8Array<ArrayBuffer> {
  return crypto.getRandomValues(new Uint8Array(length));
}

function toHex(bytes: ArrayBuffer): string {
  return Array.from(new Uint8Array(bytes), (b) => b.toString(16).padStart(2, "0")).join("");
}

function hashBytes(hash: string): ArrayBuffer {
  return Uint8Array.from(hash.match(/../g) ?? [], (h) => Number.parseInt(h, 16)).buffer;
}

/** A chunk stored as before ADR 0023: its plaintext under its SHA-256, and a row not marked encrypted. */
interface Plain {
  readonly hash: string;
  readonly bytes: Uint8Array<ArrayBuffer>;
}

/** Stores `count` chunks of `volume` in plaintext, as before ADR 0023, in hash order. */
async function plaintext(stub: DurableObjectStub<VolumeObject>, volume: string, count: number): Promise<Plain[]> {
  const chunks: Plain[] = [];
  for (let i = 0; i < count; i++) {
    const bytes = randomBytes(100 + i);
    const hash = toHex(await crypto.subtle.digest("SHA-256", bytes));
    await env.CHUNKS.put(chunkKey(volume, hash), bytes);
    chunks.push({ hash, bytes });
  }
  await runInDurableObject(stub, (_, state) => {
    for (const { hash, bytes } of chunks) {
      recordChunk(state.storage.sql, hash, bytes.byteLength, 1n, false);
    }
  });
  return chunks.sort((a, b) => a.hash.localeCompare(b.hash));
}

/** A chunk's row, as migration sees it. */
interface Row {
  readonly encrypted: number;
  readonly migrated: string | null;
}

function rowOf(stub: DurableObjectStub<VolumeObject>, hash: string): Promise<Row> {
  return runInDurableObject(stub, (_, state) =>
    state.storage.sql
      .exec<{ encrypted: number; migrated: string | null }>(
        "SELECT encrypted, CAST(migrated_ns AS TEXT) AS migrated FROM chunks WHERE hash = ?",
        hashBytes(hash),
      )
      .one(),
  );
}

/** Opens the sealed object of chunk `hash`, or returns `null` if there's none. */
async function openSealed(stub: DurableObjectStub<VolumeObject>, volume: string, hash: string): Promise<Uint8Array | null> {
  const cipher = await chunkCipher(await stub.chunkKey());
  const sealed = await env.CHUNKS.get(sealedChunkKey(volume, await cipher.name(hash)));
  return sealed === null ? null : cipher.open(hash, await sealed.arrayBuffer());
}

/** Starts a pass with `limits`, as a finished garbage collection run does. */
async function startPassWith(stub: DurableObjectStub<VolumeObject>, limits: Partial<MigrationLimits> = {}): Promise<void> {
  await runInDurableObject(stub, async (instance, state) => {
    instance.background.limits.migration = { ...MIGRATION_LIMITS, ...limits };
    startPass(state.storage.sql, 1, BigInt(Date.now()) * NS_PER_MS);
    await state.storage.setAlarm(Date.now() + 1000);
  });
}

/** Runs alarms until none is pending, and returns how many ran. */
async function drain(stub: DurableObjectStub<VolumeObject>): Promise<number> {
  let alarms = 0;
  while (await runAlarm(stub)) {
    alarms++;
  }
  return alarms;
}

/** Moves the migration of chunk `hash` back by `ns`, as if it happened then. */
function migratedAgo(stub: DurableObjectStub<VolumeObject>, hash: string, ns: bigint): Promise<void> {
  return runInDurableObject(stub, (_, state) => {
    state.storage.sql.exec(
      "UPDATE chunks SET migrated_ns = migrated_ns - CAST(? AS INTEGER) WHERE hash = ?",
      ns.toString(),
      hashBytes(hash),
    );
  });
}

/** The migration row's `done`. */
function doneOf(stub: DurableObjectStub<VolumeObject>): Promise<number> {
  return runInDurableObject(stub, (_, state) => state.storage.sql.exec<{ done: number }>("SELECT done FROM migration").one().done);
}

/** Downloads chunk `hash` of the dev Volume through the Worker. */
async function download(hash: string): Promise<Response> {
  const ctx = createExecutionContext();
  const request = new Request<unknown, IncomingRequestCfProperties>(`https://flarefs.test/v1/volumes/dev/chunks/${hash}`, {
    headers: await devAuth(),
  });
  const response = await worker.fetch(request, env, ctx);
  await waitOnExecutionContext(ctx);
  return response;
}

describe("chunk migration", () => {
  afterEach(() => {
    vi.restoreAllMocks();
  });

  it("follows a garbage collection run, seals each plaintext chunk under its keyed name, and marks its row", async () => {
    const log = vi.spyOn(console, "log").mockImplementation(() => undefined);
    const { name, stub } = fresh();
    const chunks = await plaintext(stub, name, 5);
    await runInDurableObject(stub, (instance, state) => {
      instance.background.limits.migration = { ...MIGRATION_LIMITS, batchChunks: 2, concurrency: 2 };
      state.storage.sql.exec(
        "UPDATE gc SET finished_ns = CAST(? AS INTEGER)",
        (BigInt(Date.now()) * NS_PER_MS - RUN_INTERVAL_NS - 1n).toString(),
      );
    });
    await stub.chunkKey(); // Any call starts the run.
    await drain(stub);

    for (const { hash, bytes } of chunks) {
      expect(await openSealed(stub, name, hash)).toEqual(bytes);
      const row = await rowOf(stub, hash);
      expect(row.encrypted).toBe(1);
      expect(row.migrated).not.toBeNull();
      // Kept for a point-in-time restore to before the migration.
      expect(await env.CHUNKS.head(chunkKey(name, hash))).not.toBeNull();
    }
    const bytes = chunks.reduce((n, c) => n + c.bytes.byteLength, 0);
    expect(log).toHaveBeenCalledWith(expect.objectContaining({ message: "garbage collection", run: 1 }));
    expect(log).toHaveBeenCalledWith({
      message: "chunk migration",
      volume: name,
      run: 1,
      migrated: 5,
      migratedBytes: bytes,
      failed: 0,
      deleted: 0,
      remaining: 0,
      remainingBytes: 0,
      awaitingDeletion: 5,
      batches: 3,
      durationMs: expect.any(Number) as number,
    });
    expect(await runInDurableObject(stub, (_, state) => passInProgress(state.storage.sql))).toBe(false);
  });

  it("doesn't start a pass for a Volume with nothing in plaintext", async () => {
    const log = vi.spyOn(console, "log").mockImplementation(() => undefined);
    const { stub } = fresh();
    await runInDurableObject(stub, (_, state) => {
      state.storage.sql.exec(
        "UPDATE gc SET finished_ns = CAST(? AS INTEGER)",
        (BigInt(Date.now()) * NS_PER_MS - RUN_INTERVAL_NS - 1n).toString(),
      );
    });
    await stub.chunkKey();
    await drain(stub);
    expect(log).not.toHaveBeenCalledWith(expect.objectContaining({ message: "chunk migration" }));
    expect(await doneOf(stub)).toBe(1);
  });

  it("records that it's done once nothing is left to migrate or delete, and then reads no chunks", async () => {
    vi.spyOn(console, "log").mockImplementation(() => undefined);
    const { name, stub } = fresh();
    const [chunk] = await plaintext(stub, name, 1);
    if (chunk === undefined) {
      throw new Error("expected a chunk");
    }
    await startPassWith(stub);
    await drain(stub);
    // Its plaintext object still awaits deletion.
    expect(await doneOf(stub)).toBe(0);

    await migratedAgo(stub, chunk.hash, GRACE_NS + MARGIN_NS + 1n);
    await startPassWith(stub);
    await drain(stub);
    expect(await doneOf(stub)).toBe(1);

    // A plaintext row can't come back, so one put there by hand shows the
    // check no longer looks at the chunks.
    const found = await runInDurableObject(stub, (_, state) => {
      const { sql } = state.storage;
      sql.exec("UPDATE chunks SET encrypted = 0 WHERE hash = ?", hashBytes(chunk.hash));
      return needsPass(sql);
    });
    expect(found).toBe(false);
  });

  it("migrates at most a run's budget, and the next pass goes on from there", async () => {
    const log = vi.spyOn(console, "log").mockImplementation(() => undefined);
    const { name, stub } = fresh();
    const chunks = await plaintext(stub, name, 5);
    await startPassWith(stub, { perRun: 3, batchChunks: 2 });
    await drain(stub);
    expect(log).toHaveBeenLastCalledWith(expect.objectContaining({ migrated: 3, remaining: 2, awaitingDeletion: 3 }));
    expect((await Promise.all(chunks.map(async (c) => (await rowOf(stub, c.hash)).encrypted))).sort()).toEqual([0, 0, 1, 1, 1]);

    await startPassWith(stub, { perRun: 3, batchChunks: 2 });
    await drain(stub);
    expect(log).toHaveBeenLastCalledWith(expect.objectContaining({ migrated: 2, remaining: 0, awaitingDeletion: 5 }));
  });

  it("keeps a plaintext object 30 days and a day after its chunk migrates, then deletes it", async () => {
    const log = vi.spyOn(console, "log").mockImplementation(() => undefined);
    const { name, stub } = fresh();
    const [kept, deleted] = await plaintext(stub, name, 2);
    if (kept === undefined || deleted === undefined) {
      throw new Error("expected two chunks");
    }
    await startPassWith(stub);
    await drain(stub);

    // Just inside the grace, and just past it.
    await migratedAgo(stub, kept.hash, GRACE_NS + MARGIN_NS - 60_000n * NS_PER_MS);
    await migratedAgo(stub, deleted.hash, GRACE_NS + MARGIN_NS + 1n);
    await startPassWith(stub, { perRun: 0 });
    await drain(stub);

    expect(await env.CHUNKS.head(chunkKey(name, kept.hash))).not.toBeNull();
    expect((await rowOf(stub, kept.hash)).migrated).not.toBeNull();
    expect(await env.CHUNKS.head(chunkKey(name, deleted.hash))).toBeNull();
    expect(await rowOf(stub, deleted.hash)).toEqual({ encrypted: 1, migrated: null });
    expect(await openSealed(stub, name, deleted.hash)).toEqual(deleted.bytes);
    expect(log).toHaveBeenLastCalledWith(expect.objectContaining({ migrated: 0, deleted: 1, awaitingDeletion: 1 }));
  });

  it("goes on from where it got to after the object restarts", async () => {
    const log = vi.spyOn(console, "log").mockImplementation(() => undefined);
    const { name, stub } = fresh();
    const chunks = await plaintext(stub, name, 6);
    await startPassWith(stub, { batchChunks: 2 });
    expect(await runAlarm(stub)).toBe(true);
    // A restart loses the limits, and the alarm too here, which the object schedules again.
    await runInDurableObject(stub, (_, state) => state.storage.deleteAlarm());
    await evictDurableObject(stub);
    await runInDurableObject(stub, (instance) => {
      instance.background.limits.migration = { ...MIGRATION_LIMITS, batchChunks: 2 };
    });
    expect(await runInDurableObject(stub, (_, state) => state.storage.getAlarm())).not.toBeNull();
    await drain(stub);

    for (const { hash, bytes } of chunks) {
      expect(await openSealed(stub, name, hash)).toEqual(bytes);
    }
    // The batch before the restart counts in the pass.
    expect(log).toHaveBeenLastCalledWith(expect.objectContaining({ migrated: 6, remaining: 0, batches: 4 }));
  });

  it("counts a chunk whose plaintext object is missing or altered as failed, and leaves its row", async () => {
    const log = vi.spyOn(console, "log").mockImplementation(() => undefined);
    const error = vi.spyOn(console, "error").mockImplementation(() => undefined);
    const { name, stub } = fresh();
    const [missing, altered, good] = await plaintext(stub, name, 3);
    if (missing === undefined || altered === undefined || good === undefined) {
      throw new Error("expected three chunks");
    }
    await env.CHUNKS.delete(chunkKey(name, missing.hash));
    await env.CHUNKS.put(chunkKey(name, altered.hash), randomBytes(altered.bytes.byteLength));
    await startPassWith(stub);
    await drain(stub);

    expect(await rowOf(stub, missing.hash)).toEqual({ encrypted: 0, migrated: null });
    expect(await rowOf(stub, altered.hash)).toEqual({ encrypted: 0, migrated: null });
    expect(await openSealed(stub, name, altered.hash)).toBeNull();
    expect(await openSealed(stub, name, good.hash)).toEqual(good.bytes);
    // Each by its keyed name, as its SHA-256 would confirm a known file.
    const cipher = await chunkCipher(await stub.chunkKey());
    for (const { hash } of [missing, altered]) {
      expect(error).toHaveBeenCalledWith(expect.objectContaining({ message: "chunk migration", chunk: await cipher.name(hash) }));
      expect(JSON.stringify([error.mock.calls, log.mock.calls])).not.toContain(hash);
    }
    expect(log).toHaveBeenLastCalledWith(expect.objectContaining({ migrated: 1, failed: 2, remaining: 2 }));
  });

  it("counts a chunk it can't store sealed as failed, and logs why without its hash", async () => {
    const log = vi.spyOn(console, "log").mockImplementation(() => undefined);
    const error = vi.spyOn(console, "error").mockImplementation(() => undefined);
    const { name, stub } = fresh();
    const [chunk] = await plaintext(stub, name, 1);
    if (chunk === undefined) {
      throw new Error("expected a chunk");
    }
    const keyed = await (await chunkCipher(await stub.chunkKey())).name(chunk.hash);
    await env.CHUNKS.put(sealedChunkKey(name, keyed), new Uint8Array(3));
    await startPassWith(stub);
    await drain(stub);

    expect(await rowOf(stub, chunk.hash)).toEqual({ encrypted: 0, migrated: null });
    expect(error).toHaveBeenCalledWith({ message: "chunk migration", chunk: keyed, error: expect.stringContaining("R2 holds 3 bytes") as unknown });
    expect(log).toHaveBeenLastCalledWith(expect.objectContaining({ migrated: 0, failed: 1, remaining: 1 }));
    expect(JSON.stringify([error.mock.calls, log.mock.calls])).not.toContain(chunk.hash);
  });

  it("marks a chunk whose sealed object is already there and held by the bucket lock (ADR 0030)", async () => {
    const log = vi.spyOn(console, "log").mockImplementation(() => undefined);
    const { name, stub } = fresh();
    const [chunk] = await plaintext(stub, name, 1);
    if (chunk === undefined) {
      throw new Error("expected a chunk");
    }
    // As if an earlier batch stopped after R2 took the sealed chunk and before marking its row.
    const cipher = await chunkCipher(await stub.chunkKey());
    await env.CHUNKS.put(sealedChunkKey(name, await cipher.name(chunk.hash)), await cipher.seal(chunk.hash, chunk.bytes.slice().buffer));
    lockBucket();
    await startPassWith(stub);
    await drain(stub);

    expect((await rowOf(stub, chunk.hash)).encrypted).toBe(1);
    expect(await openSealed(stub, name, chunk.hash)).toEqual(chunk.bytes);
    expect(log).toHaveBeenLastCalledWith(expect.objectContaining({ migrated: 1, failed: 0, remaining: 0 }));
  });

  it("leaves a deleting chunk alone", async () => {
    vi.spyOn(console, "log").mockImplementation(() => undefined);
    const { name, stub } = fresh();
    const [chunk] = await plaintext(stub, name, 1);
    if (chunk === undefined) {
      throw new Error("expected a chunk");
    }
    await runInDurableObject(stub, (_, state) => {
      state.storage.sql.exec("UPDATE chunks SET state = ? WHERE hash = ?", ChunkState.DELETING, hashBytes(chunk.hash));
    });
    await startPassWith(stub);
    await drain(stub);
    expect(await rowOf(stub, chunk.hash)).toEqual({ encrypted: 0, migrated: null });
    expect(await openSealed(stub, name, chunk.hash)).toBeNull();
  });

  it("ends a pass whose batch fails, without retrying it", async () => {
    vi.spyOn(console, "log").mockImplementation(() => undefined);
    const error = vi.spyOn(console, "error").mockImplementation(() => undefined);
    const { name, stub } = fresh();
    await plaintext(stub, name, 1);
    await stub.chunkKey();
    await runInDurableObject(stub, (_, state) => {
      // A key wrapped by a master key that isn't bound, so the batch can't seal.
      state.storage.sql.exec("UPDATE volume_key SET master_id = '0000000000000000'");
    });
    await evictDurableObject(stub);
    await startPassWith(stub);
    expect(await drain(stub)).toBe(1);
    expect(error).toHaveBeenCalledWith(expect.objectContaining({ message: "chunk migration batch", volume: name }));
    expect(await runInDurableObject(stub, (_, state) => passInProgress(state.storage.sql))).toBe(false);
  });

  it("serves a chunk by its plaintext name until it migrates, and after a restore to before its migration", async () => {
    vi.spyOn(console, "log").mockImplementation(() => undefined);
    const stub = dev();
    const [chunk] = await plaintext(stub, "dev", 1);
    if (chunk === undefined) {
      throw new Error("expected a chunk");
    }
    const before = await download(chunk.hash);
    expect(before.status).toBe(200);
    expect(new Uint8Array(await before.arrayBuffer())).toEqual(chunk.bytes);

    await startPassWith(stub);
    await drain(stub);
    expect((await rowOf(stub, chunk.hash)).encrypted).toBe(1);

    // A point-in-time restore to before the migration brings the row back
    // unmarked, but R2 keeps both objects.
    await runInDurableObject(stub, (_, state) => {
      state.storage.sql.exec("UPDATE chunks SET encrypted = 0, migrated_ns = NULL WHERE hash = ?", hashBytes(chunk.hash));
    });
    const restored = await download(chunk.hash);
    expect(restored.status).toBe(200);
    expect(new Uint8Array(await restored.arrayBuffer())).toEqual(chunk.bytes);

    // The next pass finds the sealed object there, and marks the row again.
    await startPassWith(stub);
    await drain(stub);
    expect((await rowOf(stub, chunk.hash)).encrypted).toBe(1);
    expect(await openSealed(stub, "dev", chunk.hash)).toEqual(chunk.bytes);
  });
});
