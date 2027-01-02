import { annotate } from "../tracing";
import { lastSeq } from "./changes";
import { marking, nextRunAt, runBatch, startRun } from "./gc";
import { clearTunnels, TUNNEL_CLEAR_NS, TUNNEL_KEPT_NS, tunnelsClearNs } from "./history";
import { endPass, migrateBatch, needsPass, passInProgress, startPass } from "./migrate";
import { endMove, moveBatch, moveInProgress, needsMove, startMove } from "./move";
import type { VolumeObject } from "./object";
import { push, pushLost } from "./push";
import { holds } from "./rollback";
import { endGraces, nextGraceEnd } from "./sessions";
import { listingFor, type RunReport, sweepBatch } from "./sweep";

/** How long after a call starts a garbage collection run its first batch runs. */
export const GC_START_MS = 1000;

/**
 * The pause between a garbage collection run's batches, in which the
 * object answers calls.
 */
export const GC_BATCH_GAP_MS = 50;

/** How long after a failed garbage collection batch it's tried again. */
export const GC_RETRY_MS = 60_000;

/**
 * How long after a file leaves a name the alarm clears the old records of
 * names left, if none does sooner: when {@link tunnelsClearNs} has it due,
 * had this been the oldest.
 */
export const TUNNEL_CLEAR_MS = Number((TUNNEL_KEPT_NS + TUNNEL_CLEAR_NS) / 1_000_000n);

/**
 * Has the alarm go off by `atMs`: sets it there, unless it's already set
 * sooner, so no task's wake-up postpones another's. Garbage collection,
 * migration passes, graces and clearing the records of names files left
 * share the one alarm, and {@link runAlarm} does whatever is due. An alarm
 * already past is still pending, and goes off soon, setting the next: so it
 * stays, as moving it would postpone what's due. While {@link runAlarm} runs,
 * `getAlarm()` returns `null`, so its own wake-ups set the next.
 */
export function wake(object: VolumeObject, atMs: number): Promise<void> {
  const next = object.alarms.then(async () => {
    const current = await object.ctx.storage.getAlarm();
    if (current === null || atMs < current) {
      await object.ctx.storage.setAlarm(atMs);
    }
  });
  object.alarms = next.catch(() => undefined);
  return next;
}

/**
 * After a resume ends a grace: moves the alarm to the next grace's end or
 * clearing of names left, or deletes it, if nothing else needs it, so a
 * reconnect within its grace costs no alarm. A garbage collection run or
 * migration pass in progress keeps the alarm as it is.
 */
export function settleAlarm(object: VolumeObject): Promise<void> {
  const next = object.alarms.then(async () => {
    const { sql } = object.ctx.storage;
    if (batchesPending(sql)) {
      return;
    }
    object.clearAt ??= toMs(tunnelsClearNs(sql));
    object.clearing = object.clearAt !== null;
    const due = [nextGraceEnd(sql), object.clearAt].filter((at) => at !== null);
    await (due.length === 0 ? object.ctx.storage.deleteAlarm() : object.ctx.storage.setAlarm(Math.min(...due)));
  });
  object.alarms = next.catch(() => undefined);
  return next;
}

/**
 * Does whatever the one alarm is due for. It ends the Sessions whose grace
 * has ended (ADR 0040), and clears the old records of names files left
 * (history.ts), then runs the next batch of the garbage collection
 * run in progress (ADR 0022), its mark's (gc.ts) or a later phase's
 * (sweep.ts), or logs what the run found and did once it's finished. A
 * finished run is followed by a pass moving extent lists stored in the
 * old format (move.ts), then one migrating chunks stored in plaintext
 * (migrate.ts), if the Volume has any. It then sets the alarm
 * for the earliest of the next batch, the next grace's end and the next
 * clearing, or leaves none pending. It catches its own errors and tries a
 * failed batch of the run again a minute later, rather than relying on the
 * alarm's limited retries. A batch may run early, when a grace ends first:
 * that's harmless.
 */
export async function runAlarm(object: VolumeObject): Promise<void> {
  const { sql } = object.ctx.storage;
  endDueGraces(object);
  if (object.clearAt === null || Date.now() >= object.clearAt) {
    try {
      object.clearAt = toMs(object.ctx.storage.transactionSync(() => clearTunnels(sql, nowNs())));
    } catch (err) {
      // Tried again later, so it holds up nothing else the alarm is due for.
      object.clearAt = Date.now() + GC_RETRY_MS;
      console.error({ message: "clearing names left", error: err instanceof Error ? err.message : String(err) });
    }
  }
  // Before anything is awaited, so a call in the meantime that leaves the first name sets an alarm itself.
  object.clearing = object.clearAt !== null;
  const collectAt = await collectBatch(object);
  const graceEnd = nextGraceEnd(sql);
  for (const at of [collectAt, graceEnd, object.clearAt]) {
    if (at !== null) {
      await wake(object, at);
    }
  }
}

/** Ends the Sessions whose grace has ended (ADR 0040), and pushes what their Handles going changed. */
function endDueGraces(object: VolumeObject): void {
  const { sql } = object.ctx.storage;
  const since = lastSeq(sql);
  const ended = object.ctx.storage.transactionSync(() => endGraces(sql, Date.now(), nowNs()));
  if (ended.length > 0) {
    push(object, since, null);
  }
}

/**
 * Runs garbage collection's next batch, or that of a pass moving extent
 * lists or migrating chunks, if one is in progress.
 *
 * @returns When the next batch is due, in milliseconds since the epoch, or `null` if none is.
 */
async function collectBatch(object: VolumeObject): Promise<number | null> {
  const { sql } = object.ctx.storage;
  let report: RunReport | undefined;
  try {
    if (nextRunAt(sql) !== null) {
      if (moveInProgress(sql)) {
        annotate({ phase: "move extents" });
        return nextMoveBatch(object);
      }
      if (passInProgress(sql)) {
        annotate({ phase: "migrate chunks" });
        return await migrationBatch(object);
      }
      annotate({ phase: "none" });
      return null; // Otherwise no run in progress: an alarm for a grace, or left over from before.
    }
    if (marking(sql)) {
      annotate({ phase: "mark" });
      object.gcMark = object.ctx.storage.transactionSync(() => runBatch(sql, object.gcMark, nowNs(), object.gcLimits)).mark;
    } else {
      annotate({ phase: "sweep" });
      report = await nextSweepBatch(object);
    }
  } catch (err) {
    object.gcMark = null;
    object.gcListing = null;
    object.gcPages = null;
    console.error({ message: "garbage collection batch", error: err instanceof Error ? err.message : String(err) });
    return Date.now() + GC_RETRY_MS;
  }
  if (report === undefined) {
    return Date.now() + GC_BATCH_GAP_MS;
  }
  console.log({ message: "garbage collection", volume: object.ctx.id.name ?? object.ctx.id.toString(), ...report });
  pushLost(object, report);
  const { run } = report;
  object.ctx.storage.transactionSync(() => {
    if (needsMove(sql)) {
      startMove(sql, run, nowNs());
    }
    if (needsPass(sql)) {
      startPass(sql, run, nowNs());
    }
  });
  return batchesPending(sql) ? Date.now() + GC_BATCH_GAP_MS : null;
}

/**
 * Runs the next batch of the pass moving extent lists, and logs what the
 * pass did and what's left once it's finished. A batch that fails ends the
 * pass, which the next run's pass takes up again.
 *
 * @returns When the next batch is due, this pass's or that of one
 * migrating chunks, in milliseconds since the epoch, or `null` if none is.
 */
function nextMoveBatch(object: VolumeObject): number | null {
  const { sql } = object.ctx.storage;
  const volume = object.ctx.id.name ?? object.ctx.id.toString();
  try {
    const report = object.ctx.storage.transactionSync(() => moveBatch(sql, nowNs(), object.moveLimits));
    if (report !== null) {
      console.log({ message: "extent list migration", volume, ...report });
    }
  } catch (err) {
    object.ctx.storage.transactionSync(() => {
      endMove(sql);
    });
    console.error({ message: "extent list migration batch", volume, error: err instanceof Error ? err.message : String(err) });
  }
  return batchesPending(sql) ? Date.now() + GC_BATCH_GAP_MS : null;
}

/**
 * Runs the next batch of the run in progress after its mark, holding its
 * `Listing` while it does, and returns the run's report if the batch
 * finished it.
 */
async function nextSweepBatch(object: VolumeObject): Promise<RunReport | undefined> {
  const volume = object.ctx.id.name;
  if (volume === undefined) {
    throw new Error("the object wasn't given its Volume's ID as its name");
  }
  const held = holds(await object.settle(), nowNs());
  object.gcListing = listingFor(object.ctx.storage.sql, object.gcListing);
  const { report, listing, pages } = await sweepBatch(
    { bucket: object.env.CHUNKS, cipher: async () => (await object.volumeKeys()).cipher, volume, held },
    object.ctx.storage,
    object.gcListing,
    nowNs,
    object.sweepLimits,
    object.gcPages,
  );
  object.gcListing = listing;
  object.gcPages = pages;
  return report;
}

/**
 * Runs the next batch of the migration pass in progress, then schedules
 * the batch after it, or logs what the pass did and what's left once
 * it's finished. A batch that fails ends the pass, which the next run's
 * pass takes up again, rather than keep the object awake retrying.
 *
 * @returns When the next batch is due, in milliseconds since the epoch, or `null` if the pass is over.
 */
async function migrationBatch(object: VolumeObject): Promise<number | null> {
  const { sql } = object.ctx.storage;
  const volume = object.ctx.id.name;
  try {
    if (volume === undefined) {
      throw new Error("the object wasn't given its Volume's ID as its name");
    }
    const { cipher } = await object.volumeKeys();
    const report = await migrateBatch({ bucket: object.env.CHUNKS, cipher, volume }, object.ctx.storage, nowNs, object.migrationLimits);
    if (report === null) {
      return Date.now() + GC_BATCH_GAP_MS;
    }
    console.log({ message: "chunk migration", volume, ...report });
  } catch (err) {
    object.ctx.storage.transactionSync(() => {
      endPass(sql);
    });
    console.error({ message: "chunk migration batch", volume, error: err instanceof Error ? err.message : String(err) });
  }
  return null;
}

/**
 * Starts a garbage collection run if the last finished more than a day
 * ago, with its first batch in an alarm a second away (ADR 0022). Every
 * call checks, so a Volume nobody uses isn't collected, and a run starts
 * only while the object is awake.
 */
export function collect(object: VolumeObject): void {
  const { sql } = object.ctx.storage;
  const due = nextRunAt(sql);
  const now = nowNs();
  if (due === null || now < due) {
    return;
  }
  object.ctx.storage.transactionSync(() => {
    startRun(sql, now);
  });
  void wake(object, Date.now() + GC_START_MS);
}

/** Reports whether a garbage collection run, or a pass moving extent lists or migrating chunks, is in progress, which its alarms drive. */
export function batchesPending(sql: SqlStorage): boolean {
  return nextRunAt(sql) === null || moveInProgress(sql) || passInProgress(sql);
}

/** The first millisecond since the Unix epoch at or after `ns`, or `null` for `null`. */
export function toMs(ns: bigint | null): number | null {
  return ns === null ? null : Number((ns + 999_999n) / 1_000_000n);
}

/** The time now, in nanoseconds since the Unix epoch. */
export function nowNs(): bigint {
  return BigInt(Date.now()) * 1_000_000n;
}
