import { Kind, type Entry } from "./gen/flarefs/v1/flarefs_pb";

/** What a listing can be sorted by. */
export type SortKey = "name" | "date" | "size";

/** A listing's order. */
export interface Sort {
  readonly key: SortKey;
  readonly descending: boolean;
}

const names = new Intl.Collator(undefined, { numeric: true, sensitivity: "base" });

/**
 * Returns `entries` in `sort`'s order, folders before files whichever way
 * it runs, as file managers list them. Folders have no size, so sorting by
 * size orders them by name. Ties fall back to the name.
 */
export function sortEntries(entries: readonly Entry[], sort: Sort): Entry[] {
  const sign = sort.descending ? -1 : 1;
  return [...entries].sort((a, b) => {
    const folders = Number(b.kind === Kind.FOLDER) - Number(a.kind === Kind.FOLDER);
    if (folders !== 0) {
      return folders;
    }
    const byName = names.compare(a.name, b.name);
    switch (sort.key) {
      case "name":
        return sign * byName;
      case "date":
        return sign * (compare(a.writtenNs, b.writtenNs) || byName);
      case "size":
        return a.kind === Kind.FOLDER ? sign * byName : sign * (compare(a.size, b.size) || byName);
      default: {
        const unhandled: never = sort.key;
        throw new Error(`unhandled sort key ${String(unhandled)}`);
      }
    }
  });
}

function compare(a: bigint, b: bigint): number {
  return a < b ? -1 : a > b ? 1 : 0;
}
