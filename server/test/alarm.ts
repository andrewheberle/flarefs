import { runInDurableObject } from "cloudflare:test";
import type { VolumeObject } from "../src/volume/object";

/** An alarm due sooner than this after the last could go off by itself before a test's next step. */
const SOON_MS = 1000;

/** How far ahead such an alarm is moved: longer than any test runs. */
const PARKED_MS = 60 * 60 * 1000;

/**
 * Runs the alarm pending on `stub`'s object now, as `runDurableObjectAlarm`
 * from `cloudflare:test` does, and then parks the next one, so that only the
 * test runs it. Tests use this one instead.
 *
 * A garbage collection run sets the alarm for its next batch 50 ms ahead
 * (`GC_BATCH_GAP_MS`). On a slow machine that passes before the test's next
 * step, and workerd runs the batch itself: the test then misses it, or finds
 * no alarm pending while it runs, and takes the run as finished (#608). So an
 * alarm due within a second is moved an hour ahead. A later one stays as it
 * is, as tests check when a failed batch is retried and when a grace ends.
 *
 * It doesn't cover a run's first alarm, a second after the run starts
 * (`GC_START_MS`), which goes off by itself if the test takes that long to
 * get here.
 *
 * @returns Whether an alarm was pending.
 */
export function runAlarm(stub: DurableObjectStub<VolumeObject>): Promise<boolean> {
  // All in one call, so there's no trip back to the test between the object
  // setting its next alarm and this parking it.
  return runInDurableObject(stub, async (instance, { storage }) => {
    if ((await storage.getAlarm()) === null) {
      return false;
    }
    await storage.deleteAlarm();
    await instance.alarm();
    const next = await storage.getAlarm();
    if (next !== null && next < Date.now() + SOON_MS) {
      await storage.setAlarm(Date.now() + PARKED_MS);
    }
    return true;
  });
}
