import { describe, expect, it } from "vitest";
import { Kind } from "../src/gen/flarefs/v1/flarefs_pb";
import { sortEntries, type Sort } from "../src/sort";
import { entry } from "./fake";

const entries = [
  entry(2, 1, "file10.txt", Kind.FILE, { size: 300n, writtenNs: 2n }),
  entry(3, 1, "File2.txt", Kind.FILE, { size: 100n, writtenNs: 3n }),
  entry(4, 1, "Zeta", Kind.FOLDER, { writtenNs: 1n }),
  entry(5, 1, "alpha", Kind.FOLDER, { writtenNs: 9n }),
  entry(6, 1, "b.txt", Kind.FILE, { size: 100n, writtenNs: 1n }),
];

describe("sortEntries", () => {
  it.each<{ sort: Sort; want: string[] }>([
    { sort: { key: "name", descending: false }, want: ["alpha", "Zeta", "b.txt", "File2.txt", "file10.txt"] },
    { sort: { key: "name", descending: true }, want: ["Zeta", "alpha", "file10.txt", "File2.txt", "b.txt"] },
    { sort: { key: "date", descending: false }, want: ["Zeta", "alpha", "b.txt", "file10.txt", "File2.txt"] },
    { sort: { key: "date", descending: true }, want: ["alpha", "Zeta", "File2.txt", "file10.txt", "b.txt"] },
    { sort: { key: "size", descending: false }, want: ["alpha", "Zeta", "b.txt", "File2.txt", "file10.txt"] },
    { sort: { key: "size", descending: true }, want: ["Zeta", "alpha", "file10.txt", "File2.txt", "b.txt"] },
  ])("sorts by $sort.key, descending $sort.descending, folders first", ({ sort, want }) => {
    expect(sortEntries(entries, sort).map((e) => e.name)).toEqual(want);
  });

  it("leaves its input as it was", () => {
    const before = entries.map((e) => e.name);
    sortEntries(entries, { key: "size", descending: true });
    expect(entries.map((e) => e.name)).toEqual(before);
  });
});
