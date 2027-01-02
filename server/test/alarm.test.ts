import { env } from "cloudflare:workers";
import { runInDurableObject } from "cloudflare:test";
import { describe, expect, it, vi } from "vitest";
import { recordChunk } from "../src/volume/chunks";
import { LIMITS, RUN_INTERVAL_NS } from "../src/volume/gc";
import type { VolumeObject } from "../src/volume/object";
import { runAlarm } from "./alarm";

const MINUTE_MS = 60_000;

/** A Volume's object of its own. */
function fresh(): DurableObjectStub<VolumeObject> {
  return env.VOLUMES.get(env.VOLUMES.idFromName(`alarm-${crypto.randomUUID()}`));
}

const pending = (stub: DurableObjectStub<VolumeObject>): Promise<number | null> => runInDurableObject(stub, (_, { storage }) => storage.getAlarm());

/** Sets an alarm on `stub`'s object which, when it runs, sets the next for `next`, or none. */
function nextAt(stub: DurableObjectStub<VolumeObject>, next: number | null): Promise<void> {
  return runInDurableObject(stub, async (instance, { storage }) => {
    vi.spyOn(instance, "alarm").mockImplementation(async () => {
      if (next !== null) {
        await storage.setAlarm(next);
      }
    });
    await storage.setAlarm(Date.now() + MINUTE_MS);
  });
}

describe("runAlarm", () => {
  it("does nothing without an alarm pending", async () => {
    const stub = fresh();
    expect(await runAlarm(stub)).toBe(false);
    expect(await pending(stub)).toBeNull();
  });

  it("leaves none pending if the object sets no other", async () => {
    const stub = fresh();
    await nextAt(stub, null);
    expect(await runAlarm(stub)).toBe(true);
    expect(await pending(stub)).toBeNull();
    expect(await runAlarm(stub)).toBe(false);
  });

  it("leaves a later alarm as it is", async () => {
    const stub = fresh();
    const next = Date.now() + MINUTE_MS;
    await nextAt(stub, next);
    expect(await runAlarm(stub)).toBe(true);
    expect(await pending(stub)).toBe(next);
  });

  it("parks the alarm for a garbage collection run's next batch, so that it can't go off by itself (#608)", async () => {
    const stub = fresh();
    await runInDurableObject(stub, (instance, { storage: { sql } }) => {
      for (let n = 0; n < 4; n++) {
        recordChunk(sql, String(n).repeat(64), 1, 1n, true);
      }
      // More than one batch.
      instance.background.limits.mark = { ...LIMITS, sweepChunks: 1 };
      sql.exec("UPDATE gc SET finished_ns = CAST(? AS INTEGER)", (BigInt(Date.now()) * 1_000_000n - RUN_INTERVAL_NS - 1n).toString());
    });
    await stub.download(1);
    const before = Date.now();
    expect(await runAlarm(stub)).toBe(true);
    const started = await runInDurableObject(stub, (_, { storage }) => storage.sql.exec("SELECT started_ns FROM gc").one().started_ns);
    expect(started).not.toBeNull();
    // Without the parking it's 50 ms ahead, or already gone.
    expect((await pending(stub)) ?? 0).toBeGreaterThan(before + 10 * MINUTE_MS);
  });
});
