import { MAX_EXTENTS } from "./content";

/**
 * How long the object holds a Commit for its chunks before refusing it
 * (ADR 0021): longer than the client's 30 s of retrying a chunk's upload.
 */
export const COMMIT_HOLD_MS = 60_000;

/**
 * The most extents the object holds across all its held Commits: one
 * Commit's most. Each costs about 150 bytes while held, and the object has
 * 128 MB. A Commit that would hold more is answered at once instead.
 */
export const MAX_HELD_EXTENTS = MAX_EXTENTS;

/**
 * How a held Commit left the queue: every chunk it waited for is recorded,
 * or it was held for {@link HeldQueue.holdMs} and is still `lacking` that
 * many, or its Session ended or lost its connection.
 */
export type Left = { readonly kind: "ready" } | { readonly kind: "expired"; readonly lacking: number } | { readonly kind: "dropped" };

/** What {@link HeldQueue.hold} is asked to hold. */
export interface ToHold {
  readonly session: string;
  /** The chunks it waits for, as lowercase hex. The queue takes the set over, and removes each as it's recorded. */
  readonly waiting: Set<string>;
  /** How many extents and splices it carries. */
  readonly carries: number;
  /** Called once, as it leaves the queue, which by then no longer counts it. */
  readonly left: (how: Left) => void;
}

/** A Commit in the queue. */
interface Held extends ToHold {
  /** What it counts towards {@link HeldQueue.maxExtents}: what it carries, or the chunks it waits for if they're more. */
  readonly charge: number;
  readonly timer: ReturnType<typeof setTimeout>;
}

/**
 * The Commits held until the chunks they name are recorded (ADR 0021). It
 * knows only which chunks each waits for, and tells it how it left: what a
 * Commit then does is up to commit.ts. Nothing here awaits, so a Commit
 * lands in the same step as its last chunk is recorded.
 */
export class HeldQueue {
  /** In the order they arrived. */
  private readonly held = new Set<Held>();

  /**
   * Those waiting for each chunk (lowercase hex), in the order they
   * arrived, so an upload visits only those waiting for it.
   */
  private readonly waiters = new Map<string, Held[]>();

  /** Their {@link Held.charge}s between them. */
  private extents = 0;

  /** How long a Commit is held: {@link COMMIT_HOLD_MS}. Tests shorten it. */
  holdMs = COMMIT_HOLD_MS;

  /** The most extents held at once: {@link MAX_HELD_EXTENTS}. Tests lower it. */
  maxExtents = MAX_HELD_EXTENTS;

  /**
   * Holds a Commit until its chunks are recorded.
   *
   * @returns whether it's held: `false` if it waits for no chunk, or holding
   * it would pass {@link maxExtents}.
   */
  hold(commit: ToHold): boolean {
    const { waiting, carries } = commit;
    // A whole list names every chunk it waits for, but a delta can wait for
    // lost chunks its base holds, which it doesn't carry.
    const charge = Math.max(carries, waiting.size);
    if (waiting.size === 0 || this.extents + charge > this.maxExtents) {
      return false;
    }
    const held: Held = {
      ...commit,
      charge,
      timer: setTimeout(() => {
        this.remove(held);
        held.left({ kind: "expired", lacking: waiting.size });
      }, this.holdMs),
    };
    this.held.add(held);
    this.extents += charge;
    for (const hash of waiting) {
      const list = this.waiters.get(hash);
      if (list === undefined) {
        this.waiters.set(hash, [held]);
      } else {
        list.push(held);
      }
    }
    return true;
  }

  /**
   * Lets each Commit go that was waiting only for the chunk `hash`, in the
   * order they arrived, each before the next.
   */
  recorded(hash: string): void {
    const list = this.waiters.get(hash);
    if (list === undefined) {
      return;
    }
    this.waiters.delete(hash);
    for (const held of list) {
      held.waiting.delete(hash);
      // One before it can have ended this one's Session as it landed.
      if (held.waiting.size === 0 && this.held.has(held)) {
        this.remove(held);
        held.left({ kind: "ready" });
      }
    }
  }

  /**
   * Drops Session `session`'s Commits, when it ends or its connection goes:
   * their replies have nowhere to go, and the client commits again once it
   * has reconnected.
   */
  drop(session: string): void {
    for (const held of [...this.held].filter((h) => h.session === session)) {
      this.remove(held);
      held.left({ kind: "dropped" });
    }
  }

  /** Stops holding `held`. */
  private remove(held: Held): void {
    this.held.delete(held);
    clearTimeout(held.timer);
    this.extents -= held.charge;
    for (const hash of held.waiting) {
      const list = this.waiters.get(hash)?.filter((h) => h !== held) ?? [];
      if (list.length === 0) {
        this.waiters.delete(hash);
      } else {
        this.waiters.set(hash, list);
      }
    }
  }
}
