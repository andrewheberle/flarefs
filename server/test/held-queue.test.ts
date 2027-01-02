import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { COMMIT_HOLD_MS, HeldQueue, type Left, MAX_HELD_EXTENTS } from "../src/volume/held";

/** The queue of held Commits by itself (ADR 0021). What the object does with it is in held.test.ts. */

beforeEach(() => {
  vi.useFakeTimers();
});

afterEach(() => {
  vi.useRealTimers();
});

/** A queue, and what has left it, in order. */
function newQueue(): { queue: HeldQueue; left: [string, Left][]; hold: (name: string, waiting: string[], options?: { session?: string; carries?: number }) => boolean } {
  const queue = new HeldQueue();
  const left: [string, Left][] = [];
  return {
    queue,
    left,
    hold: (name, waiting, { session = "s", carries = 1 } = {}) =>
      queue.hold({ session, waiting: new Set(waiting), carries, left: (how) => left.push([name, how]) }),
  };
}

const READY: Left = { kind: "ready" };
const DROPPED: Left = { kind: "dropped" };

describe("the queue of held Commits", () => {
  it("lets a Commit go once the last of its chunks is recorded, in whatever order they come", () => {
    const { queue, left, hold } = newQueue();
    expect(hold("a", ["x", "y", "z"])).toBe(true);
    queue.recorded("z");
    queue.recorded("x");
    queue.recorded("x");
    queue.recorded("other");
    expect(left).toEqual([]);
    queue.recorded("y");
    expect(left).toEqual([["a", READY]]);
  });

  it("lets those go that one chunk readies in the order they arrived, and no others", () => {
    const { queue, left, hold } = newQueue();
    hold("first", ["x"]);
    hold("elsewhere", ["y"]);
    hold("second", ["x", "y"]);
    hold("third", ["x"]);
    hold("fourth", ["x"]);
    queue.recorded("x");
    expect(left).toEqual([["first", READY], ["third", READY], ["fourth", READY]]);
    queue.recorded("y");
    expect(left.slice(3)).toEqual([["elsewhere", READY], ["second", READY]]);
  });

  it("holds none that waits for nothing", () => {
    const { left, hold } = newQueue();
    expect(hold("a", [])).toBe(false);
    vi.runAllTimers();
    expect(left).toEqual([]);
  });

  it("lets a Commit go as expired once it has been held for the limit, with how many chunks are missing", () => {
    const { queue, left, hold } = newQueue();
    hold("a", ["x", "y", "z"]);
    vi.advanceTimersByTime(1000);
    hold("b", ["x"]);
    queue.recorded("y");
    vi.advanceTimersByTime(COMMIT_HOLD_MS - 1001);
    expect(left).toEqual([]);
    vi.advanceTimersByTime(1);
    expect(left).toEqual([["a", { kind: "expired", lacking: 2 }]]);
    // It's gone, and the other is still there.
    queue.recorded("x");
    queue.recorded("z");
    expect(left.slice(1)).toEqual([["b", READY]]);
  });

  it("lets each go only once: one that's ready or dropped never expires", () => {
    const { queue, left, hold } = newQueue();
    hold("ready", ["x"]);
    hold("dropped", ["y"], { session: "gone" });
    queue.recorded("x");
    queue.drop("gone");
    expect(vi.getTimerCount()).toBe(0);
    queue.recorded("y");
    queue.drop("gone");
    expect(left).toEqual([["ready", READY], ["dropped", DROPPED]]);
  });

  it("drops a Session's Commits in the order they arrived, and leaves the others'", () => {
    const { queue, left, hold } = newQueue();
    hold("a1", ["x"], { session: "a" });
    hold("b1", ["x"], { session: "b" });
    hold("a2", ["y"], { session: "a" });
    queue.drop("a");
    expect(left).toEqual([["a1", DROPPED], ["a2", DROPPED]]);
    queue.recorded("x");
    expect(left.slice(2)).toEqual([["b1", READY]]);
  });

  it("doesn't let one go as ready that was dropped as an earlier one landed", () => {
    const { queue, left, hold } = newQueue();
    queue.hold({
      session: "first",
      waiting: new Set(["x"]),
      carries: 1,
      left: (how) => {
        left.push(["first", how]);
        queue.drop("second");
      },
    });
    hold("second", ["x"], { session: "second" });
    hold("third", ["x"], { session: "third" });
    queue.recorded("x");
    expect(left).toEqual([["first", READY], ["second", DROPPED], ["third", READY]]);
  });

  describe("its limit", () => {
    it("is one Commit's most extents", () => {
      const { hold } = newQueue();
      expect(hold("over", ["x"], { carries: MAX_HELD_EXTENTS + 1 })).toBe(false);
      expect(hold("all", ["x"], { carries: MAX_HELD_EXTENTS })).toBe(true);
      expect(hold("one more", ["x"])).toBe(false);
    });

    it("counts what a Commit carries, or the chunks it waits for if they're more", () => {
      const { queue, hold } = newQueue();
      queue.maxExtents = 5;
      expect(hold("carries 3, waits for 1", ["x"], { carries: 3 })).toBe(true);
      expect(hold("carries 1, waits for 3", ["x", "y", "z"])).toBe(false);
      expect(hold("carries 1, waits for 2", ["x", "y"])).toBe(true);
      expect(hold("no room", ["x"])).toBe(false);
    });

    it.each([
      {
        how: "ready",
        leave: (queue: HeldQueue): void => {
          queue.recorded("x");
        },
      },
      {
        how: "expired",
        leave: (): void => {
          vi.advanceTimersByTime(COMMIT_HOLD_MS);
        },
      },
      {
        how: "dropped",
        leave: (queue: HeldQueue): void => {
          queue.drop("s");
        },
      },
    ])("has the room back of one that's $how", ({ how, leave }) => {
      const { queue, left, hold } = newQueue();
      queue.maxExtents = 3;
      expect(hold("a", ["x"], { carries: 3 })).toBe(true);
      expect(hold("b", ["y"])).toBe(false);
      leave(queue);
      expect(left.map(([, { kind }]) => kind)).toEqual([how]);
      expect(hold("c", ["y"], { carries: 3 })).toBe(true);
      expect(hold("d", ["y"])).toBe(false);
    });
  });
});
