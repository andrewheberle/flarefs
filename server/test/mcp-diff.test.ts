import { describe, expect, it } from "vitest";
import { changedLines, diffLines, hunks, splitLines, type Change } from "../src/mcp/diff";

/** Applies `list` to `a`, taking inserted lines from `b`. */
function apply(a: readonly string[], b: readonly string[], list: readonly Change[]): string[] {
  const out: string[] = [];
  let i = 0;
  for (const c of list) {
    out.push(...a.slice(i, c.a), ...b.slice(c.b, c.b + c.bLength));
    i = c.a + c.aLength;
  }
  return [...out, ...a.slice(i)];
}

/** The fewest lines a diff can change, from the longest common subsequence, by dynamic programming. */
function fewestChanges(a: readonly string[], b: readonly string[]): number {
  let row = new Array<number>(b.length + 1).fill(0);
  for (const line of a) {
    const next = [0];
    for (let j = 1; j <= b.length; j++) {
      next.push(line === b[j - 1] ? (row[j - 1] ?? 0) + 1 : Math.max(row[j] ?? 0, next[j - 1] ?? 0));
    }
    row = next;
  }
  return a.length + b.length - 2 * (row[b.length] ?? 0);
}

/** A small seeded generator, so a failing case can be run again. */
function random(seed: number): () => number {
  let state = seed;
  return () => {
    state = (state * 1_103_515_245 + 12_345) % 2_147_483_648;
    return state / 2_147_483_648;
  };
}

describe("splitting text into lines", () => {
  it.each([
    { name: "empty text", text: "", want: [] },
    { name: "lines with endings", text: "a\nb\n", want: ["a\n", "b\n"] },
    { name: "a last line without one", text: "a\nb", want: ["a\n", "b"] },
    { name: "CRLF endings, kept", text: "a\r\nb\r\n", want: ["a\r\n", "b\r\n"] },
    { name: "empty lines", text: "\n\n", want: ["\n", "\n"] },
  ])("splits $name", ({ text, want }) => {
    expect(splitLines(text)).toEqual(want);
  });
});

describe("comparing lines", () => {
  it.each([
    { name: "identical sides", a: ["a", "b", "c"], b: ["a", "b", "c"], want: [] },
    { name: "an empty side before", a: [], b: ["a", "b"], want: [{ a: 0, aLength: 0, b: 0, bLength: 2 }] },
    { name: "an empty side after", a: ["a", "b"], b: [], want: [{ a: 0, aLength: 2, b: 0, bLength: 0 }] },
    { name: "a changed line", a: ["a", "b", "c"], b: ["a", "X", "c"], want: [{ a: 1, aLength: 1, b: 1, bLength: 1 }] },
    { name: "an inserted line", a: ["a", "c"], b: ["a", "b", "c"], want: [{ a: 1, aLength: 0, b: 1, bLength: 1 }] },
    { name: "a deleted line", a: ["a", "b", "c"], b: ["a", "c"], want: [{ a: 1, aLength: 1, b: 1, bLength: 0 }] },
    {
      name: "two runs",
      a: ["a", "b", "c", "d", "e", "f"],
      b: ["a", "X", "c", "d", "e", "Y"],
      want: [
        { a: 1, aLength: 1, b: 1, bLength: 1 },
        { a: 5, aLength: 1, b: 5, bLength: 1 },
      ],
    },
  ])("finds $name", ({ a, b, want }) => {
    expect(diffLines(a, b, 100)).toEqual(want);
  });

  it("finds a shortest edit script, which turns one side into the other", () => {
    const next = random(1);
    for (let run = 0; run < 300; run++) {
      const side = (): string[] => Array.from({ length: Math.floor(next() * 30) }, () => "abcd"[Math.floor(next() * 4)] ?? "a");
      const a = side();
      const b = side();
      const list = diffLines(a, b, 1000);
      expect(list).not.toBeNull();
      expect(apply(a, b, list ?? [])).toEqual(b);
      expect(changedLines(list ?? [])).toBe(fewestChanges(a, b));
    }
  });

  it.each([
    { name: "at the limit", limit: 4, want: true },
    { name: "past it", limit: 3, want: false },
  ])("stops when more lines change than the limit allows: $name", ({ limit, want }) => {
    // Two lines replaced: two deleted and two inserted.
    expect(diffLines(["a", "b", "c", "d"], ["a", "X", "Y", "d"], limit) !== null).toBe(want);
  });

  it("stops early on sides that share nothing", () => {
    const a = Array.from({ length: 100_000 }, (_, i) => `a${String(i)}\n`);
    const b = Array.from({ length: 100_000 }, (_, i) => `b${String(i)}\n`);
    expect(diffLines(a, b, 5000)).toBeNull();
  });

  it("compares two 1 MiB sides quickly enough on workerd", () => {
    // About 1 MiB a side, in 40-byte lines, with 2,400 lines replaced,
    // which is 4,800 changed lines, near the most the tool shows, spread
    // through the file.
    const a = Array.from({ length: 26_000 }, (_, i) => `${String(i).padStart(8, "0")} ${"x".repeat(30)}\n`);
    const b = a.map((l, i) => (i % 10 === 5 && i < 24_000 ? `changed ${l}` : l));
    const began = performance.now();
    const list = diffLines(a, b, 5000);
    const ms = performance.now() - began;
    expect(list).not.toBeNull();
    // About 200 ms on a laptop: well inside a Worker's CPU time, so 1 MiB a
    // side stands. A tenfold slowdown fails here.
    expect(ms).toBeLessThan(2_000);
  });
});

describe("formatting hunks", () => {
  const lines = (s: string): string[] => splitLines(s);

  it("gives a hunk with context around a change", () => {
    const a = lines("1\n2\n3\n4\n5\n6\n7\n");
    const b = lines("1\n2\n3\nX\n5\n6\n7\n");
    expect(hunks(a, b, diffLines(a, b, 100) ?? [], 2)).toEqual(["@@ -2,5 +2,5 @@\n 2\n 3\n-4\n+X\n 5\n 6\n"]);
  });

  it("joins changes closer than twice the context, and splits those further apart", () => {
    const a = lines("1\n2\n3\n4\n5\n6\n7\n8\n9\n");
    const near = lines("X\n2\n3\nY\n5\n6\n7\n8\n9\n");
    const far = lines("X\n2\n3\n4\n5\n6\n7\n8\nY\n");
    expect(hunks(a, near, diffLines(a, near, 100) ?? [], 1)).toHaveLength(1);
    expect(hunks(a, far, diffLines(a, far, 100) ?? [], 1)).toEqual(["@@ -1,2 +1,2 @@\n-1\n+X\n 2\n", "@@ -8,2 +8,2 @@\n 8\n-9\n+Y\n"]);
  });

  it("names the line before an empty range, as the unified format does", () => {
    const a = lines("1\n2\n");
    const b = lines("1\nX\n2\n");
    expect(hunks(a, b, diffLines(a, b, 100) ?? [], 0)).toEqual(["@@ -1,0 +2 @@\n+X\n"]);
  });

  it("marks a line without a line ending", () => {
    const a = lines("1\n2");
    const b = lines("1\n2\n");
    expect(hunks(a, b, diffLines(a, b, 100) ?? [], 3)).toEqual(["@@ -1,2 +1,2 @@\n 1\n-2\n\\ No newline at end of file\n+2\n"]);
  });

  it("gives no context with a context of 0", () => {
    const a = lines("1\n2\n3\n");
    const b = lines("1\nX\n3\n");
    expect(hunks(a, b, diffLines(a, b, 100) ?? [], 0)).toEqual(["@@ -2 +2 @@\n-2\n+X\n"]);
  });
});
