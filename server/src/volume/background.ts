import { annotate } from "../tracing";
import { lastSeq } from "./changes";
import type { Extent } from "./extents";
import { clearUnreferenced, LIMITS, type Limits, type Mark, marking, nextRunAt, runBatch, startRun } from "./gc";
import { clearTunnels, hasTunnels, TUNNEL_CLEAR_NS, TUNNEL_KEPT_NS, tunnelsClearNs } from "./history";
import { endPass, migrateBatch, MIGRATION_LIMITS, type MigrationLimits, needsPass, passInProgress, startPass } from "./migrate";
import { endMove, MOVE_LIMITS, moveBatch, moveInProgress, type MoveLimits, needsMove, startMove } from "./move";
import type { VolumeObject } from "./object";
import type { PageSweep } from "./pages";
import { push, pushLost } from "./push";
import { holds } from "./rollback";
import { endGraces, nextGraceEnd } from "./sessions";
import { type Listing, listingFor, type RunReport, SWEEP_LIMITS, sweepBatch, type SweepLimits } from "./sweep";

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

/** How much a batch of each kind may do. Tests lower them. */
export interface BackgroundLimits {
  /** A garbage collection run's mark: {@link LIMITS}. */
  mark: Limits;
  /** The run's later phases: {@link SWEEP_LIMITS}. */
  sweep: SweepLimits;
  /** A pass moving extent lists: {@link MOVE_LIMITS}. */
  move: MoveLimits;
  /** A pass migrating chunks: {@link MIGRATION_LIMITS}. */
  migration: MigrationLimits;
}

/** Tells garbage collection that something now names the chunks of `extents`: see {@link Background.referencing}. */
export type Referenced = (extents: readonly Extent[]) => void;

/**
 * A Volume's work in the background: its one alarm, and the order of what
 * the alarm does. Each pass's own module has its work, and this one decides
 * when it runs:
 *
 * 1. A garbage collection run (ADR 0022), at most once a day, and only when
 *    the Volume is used: its mark (gc.ts), then its later phases (sweep.ts).
 * 2. A pass moving extent lists stored in the old format (move.ts, ADR 0039).
 * 3. A pass migrating chunks stored in plaintext (migrate.ts), only once the
 *    one before it has ended.
 *
 * Each runs one batch per alarm. The alarm also ends Sessions' graces (ADR
 * 0040) and clears the old records of names files left (history.ts).
 *
 * For garbage collection, the object says only that the Volume was
 * {@link used}, that it's {@link referencing} chunks, and that a chunk was
 * {@link stored}. What a run keeps in memory stays in here.
 */
export class Background {
  /** What the next batch of each may do. */
  readonly limits: BackgroundLimits = { mark: LIMITS, sweep: SWEEP_LIMITS, move: MOVE_LIMITS, migration: MIGRATION_LIMITS };

  /** The alarm changes in progress, one after another, so each reads what the last set. */
  private changes: Promise<void> = Promise.resolve();

  /**
   * Whether an alarm is known to be pending that clears the records of names
   * files left (history.ts), so {@link nameLeft} needn't check for one after
   * every rename and delete. `false` after a restart, though one may be.
   */
  private clearing = false;

  /**
   * When those records are next due to be cleared, in milliseconds since the
   * epoch, as last read from them, so that a garbage collection run's many
   * alarms don't each read them all. `null` if it hasn't been read since the
   * object started, or there were none.
   */
  private clearAt: number | null = null;

  /**
   * The garbage collection run's set of referenced chunks for its current
   * slice, which only memory holds (gc.ts). `null` between runs, and after a
   * restart or a failed batch, when the run starts its slice again.
   */
  private mark: Mark | null = null;

  /**
   * The names the garbage collection run's listing expects in R2 for its
   * current slice, which only memory holds (sweep.ts). {@link stored} adds
   * the names uploads record. `null` when the run isn't listing, and after a
   * restart or a failed batch, when the listing starts its slice again.
   */
  private listing: Listing | null = null;

  /** The run's set of the extent pages Generations name (ADR 0039), while it collects the rest. Lost on a restart, which starts that again. */
  private pages: PageSweep | null = null;

  constructor(private readonly object: VolumeObject) {}

  private get storage(): DurableObjectStorage {
    return this.object.ctx.storage;
  }

  /**
   * As the object starts, sets an alarm if something needs one and none is
   * pending. A run or migration pass in progress has one, and so do records
   * of names files left, unless the object stopped before scheduling it, or
   * the records are from before alarms cleared them.
   */
  start(): void {
    const { storage } = this;
    const batches = batchesPending(storage.sql);
    if (!batches && !hasTunnels(storage.sql)) {
      return;
    }
    void this.object.ctx.blockConcurrencyWhile(() =>
      this.change(async () => {
        if ((await storage.getAlarm()) === null) {
          // When the oldest record is due, at once if that has passed. The run's alarm clears them too.
          const clearAt = batches ? null : toMs(tunnelsClearNs(storage.sql));
          await storage.setAlarm(clearAt ?? Date.now() + GC_START_MS);
        }
      }),
    );
  }

  /**
   * Starts a garbage collection run if the last finished more than a day
   * ago, with its first batch in an alarm a second away (ADR 0022). Every
   * call checks, so a Volume nobody uses isn't collected, and a run starts
   * only while the object is awake.
   */
  used(): void {
    const { sql } = this.storage;
    const due = nextRunAt(sql);
    const now = nowNs();
    if (due === null || now < due) {
      return;
    }
    this.storage.transactionSync(() => {
      startRun(sql, now);
    });
    void this.wake(Date.now() + GC_START_MS);
  }

  /**
   * Runs `write`, which stores extents, and gives it what to call with those
   * whose chunks it references. Called in the write's transaction, so that
   * garbage collection never sees one without the other (ADR 0022).
   *
   * A chunk referenced again is no longer on its way to deletion, so the
   * time it was found unreferenced is cleared at once. A run that's marking
   * may have read the file's pages already, so once `write` returns, the
   * chunks join the run's set. If it throws they don't, as nothing
   * references them.
   *
   * The write can leave out chunks that a Generation its file's history keeps
   * already names: the run finds those there.
   */
  referencing<T>(write: (referenced: Referenced) => T): T {
    const given: (readonly Extent[])[] = [];
    const result = write((extents) => {
      clearUnreferenced(this.storage.sql, extents);
      given.push(extents);
    });
    for (const extents of given) {
      this.mark?.note(extents);
    }
    return result;
  }

  /** Notes that an upload or a repair stored a chunk under `name` in R2, so that a run listing R2 doesn't take it for one without a row. */
  stored(name: string): void {
    this.listing?.note(name);
  }

  /** Notes that a file or folder left its name, whose record is to be cleared in time (history.ts). */
  nameLeft(): void {
    if (this.clearing) {
      return;
    }
    this.clearing = true;
    this.wake(Date.now() + TUNNEL_CLEAR_MS).catch((err: unknown) => {
      // The next name left tries again.
      this.clearing = false;
      console.error({ message: "scheduling the clearing of names left", error: err instanceof Error ? err.message : String(err) });
    });
  }

  /** Has the alarm end a Session's grace (ADR 0040) at `untilMs`. */
  graceStarted(untilMs: number): Promise<void> {
    return this.wake(untilMs);
  }

  /**
   * After a resume ends a grace: moves the alarm to the next grace's end or
   * clearing of names left, or deletes it, if nothing else needs it, so a
   * reconnect within its grace costs no alarm. A garbage collection run or
   * migration pass in progress keeps the alarm as it is.
   */
  graceEnded(): Promise<void> {
    return this.change(async () => {
      const { sql } = this.storage;
      if (batchesPending(sql)) {
        return;
      }
      this.clearAt ??= toMs(tunnelsClearNs(sql));
      this.clearing = this.clearAt !== null;
      const due = [nextGraceEnd(sql), this.clearAt].filter((at) => at !== null);
      await (due.length === 0 ? this.storage.deleteAlarm() : this.storage.setAlarm(Math.min(...due)));
    });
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
  async run(): Promise<void> {
    const { sql } = this.storage;
    this.endDueGraces();
    if (this.clearAt === null || Date.now() >= this.clearAt) {
      try {
        this.clearAt = toMs(this.storage.transactionSync(() => clearTunnels(sql, nowNs())));
      } catch (err) {
        // Tried again later, so it holds up nothing else the alarm is due for.
        this.clearAt = Date.now() + GC_RETRY_MS;
        console.error({ message: "clearing names left", error: err instanceof Error ? err.message : String(err) });
      }
    }
    // Before anything is awaited, so a call in the meantime that leaves the first name sets an alarm itself.
    this.clearing = this.clearAt !== null;
    const collectAt = await this.nextBatch();
    const graceEnd = nextGraceEnd(sql);
    for (const at of [collectAt, graceEnd, this.clearAt]) {
      if (at !== null) {
        await this.wake(at);
      }
    }
  }

  /**
   * Has the alarm go off by `atMs`: sets it there, unless it's already set
   * sooner, so no task's wake-up postpones another's. Garbage collection,
   * migration passes, graces and clearing the records of names files left
   * share the one alarm, and {@link run} does whatever is due. An alarm
   * already past is still pending, and goes off soon, setting the next: so it
   * stays, as moving it would postpone what's due. While {@link run} runs,
   * `getAlarm()` returns `null`, so its own wake-ups set the next.
   */
  private wake(atMs: number): Promise<void> {
    return this.change(async () => {
      const current = await this.storage.getAlarm();
      if (current === null || atMs < current) {
        await this.storage.setAlarm(atMs);
      }
    });
  }

  /** Makes a change to the alarm once those before it are done. */
  private change(make: () => Promise<void>): Promise<void> {
    const next = this.changes.then(make);
    this.changes = next.catch(() => undefined);
    return next;
  }

  /** Ends the Sessions whose grace has ended (ADR 0040), and pushes what their Handles going changed. */
  private endDueGraces(): void {
    const { sql } = this.storage;
    const since = lastSeq(sql);
    const ended = this.storage.transactionSync(() => endGraces(sql, Date.now(), nowNs()));
    if (ended.length > 0) {
      push(this.object, since, null);
    }
  }

  /**
   * Runs garbage collection's next batch, or that of a pass moving extent
   * lists or migrating chunks, if one is in progress.
   *
   * @returns When the next batch is due, in milliseconds since the epoch, or `null` if none is.
   */
  private async nextBatch(): Promise<number | null> {
    const { sql } = this.storage;
    let report: RunReport | undefined;
    try {
      if (nextRunAt(sql) !== null) {
        if (moveInProgress(sql)) {
          annotate({ phase: "move extents" });
          return this.nextMoveBatch();
        }
        if (passInProgress(sql)) {
          annotate({ phase: "migrate chunks" });
          return await this.nextMigrationBatch();
        }
        annotate({ phase: "none" });
        return null; // Otherwise no run in progress: an alarm for a grace, or left over from before.
      }
      if (marking(sql)) {
        annotate({ phase: "mark" });
        this.mark = this.storage.transactionSync(() => runBatch(sql, this.mark, nowNs(), this.limits.mark)).mark;
      } else {
        annotate({ phase: "sweep" });
        report = await this.nextSweepBatch();
      }
    } catch (err) {
      this.mark = null;
      this.listing = null;
      this.pages = null;
      console.error({ message: "garbage collection batch", error: err instanceof Error ? err.message : String(err) });
      return Date.now() + GC_RETRY_MS;
    }
    if (report === undefined) {
      return Date.now() + GC_BATCH_GAP_MS;
    }
    console.log({ message: "garbage collection", volume: this.object.ctx.id.name ?? this.object.ctx.id.toString(), ...report });
    pushLost(this.object, report);
    const { run } = report;
    this.storage.transactionSync(() => {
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
  private nextMoveBatch(): number | null {
    const { sql } = this.storage;
    const volume = this.object.ctx.id.name ?? this.object.ctx.id.toString();
    try {
      const report = this.storage.transactionSync(() => moveBatch(sql, nowNs(), this.limits.move));
      if (report !== null) {
        console.log({ message: "extent list migration", volume, ...report });
      }
    } catch (err) {
      this.storage.transactionSync(() => {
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
  private async nextSweepBatch(): Promise<RunReport | undefined> {
    const volume = this.object.ctx.id.name;
    if (volume === undefined) {
      throw new Error("the object wasn't given its Volume's ID as its name");
    }
    const held = holds(await this.object.settle(), nowNs());
    this.listing = listingFor(this.storage.sql, this.listing);
    const { report, listing, pages } = await sweepBatch(
      { bucket: this.object.env.CHUNKS, cipher: async () => (await this.object.volumeKeys()).cipher, volume, held },
      this.storage,
      this.listing,
      nowNs,
      this.limits.sweep,
      this.pages,
    );
    this.listing = listing;
    this.pages = pages;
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
  private async nextMigrationBatch(): Promise<number | null> {
    const { sql } = this.storage;
    const volume = this.object.ctx.id.name;
    try {
      if (volume === undefined) {
        throw new Error("the object wasn't given its Volume's ID as its name");
      }
      const { cipher } = await this.object.volumeKeys();
      const report = await migrateBatch({ bucket: this.object.env.CHUNKS, cipher, volume }, this.storage, nowNs, this.limits.migration);
      if (report === null) {
        return Date.now() + GC_BATCH_GAP_MS;
      }
      console.log({ message: "chunk migration", volume, ...report });
    } catch (err) {
      this.storage.transactionSync(() => {
        endPass(sql);
      });
      console.error({ message: "chunk migration batch", volume, error: err instanceof Error ? err.message : String(err) });
    }
    return null;
  }
}

/** Reports whether a garbage collection run, or a pass moving extent lists or migrating chunks, is in progress, which its alarms drive. */
function batchesPending(sql: SqlStorage): boolean {
  return nextRunAt(sql) === null || moveInProgress(sql) || passInProgress(sql);
}

/** The first millisecond since the Unix epoch at or after `ns`, or `null` for `null`. */
function toMs(ns: bigint | null): number | null {
  return ns === null ? null : Number((ns + 999_999n) / 1_000_000n);
}

/** The time now, in nanoseconds since the Unix epoch. */
export function nowNs(): bigint {
  return BigInt(Date.now()) * 1_000_000n;
}
