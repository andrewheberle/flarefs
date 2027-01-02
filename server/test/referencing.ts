import * as content from "../src/volume/content";
import type { Extent } from "../src/volume/extents";
import { clearUnreferenced, type Mark } from "../src/volume/gc";
import type { Entry } from "../src/volume/volume";

/** What `Background.referencing` does, for a run's `mark` if there's one. */
function referencing(sql: SqlStorage, mark: Pick<Mark, "note"> | null): (extents: readonly Extent[]) => void {
  return (extents) => {
    clearUnreferenced(sql, extents);
    mark?.note(extents);
  };
}

/**
 * `commit` as a Volume's object calls it, for tests that work on its storage
 * directly. A test with a garbage collection run marking gives its `mark`.
 */
export function commit(sql: SqlStorage, request: content.CommitRequest, now: bigint, mark: Pick<Mark, "note"> | null = null): Entry {
  return content.commit(sql, request, now, referencing(sql, mark));
}

/** `createFile`, as {@link commit} is. */
export function createFile(sql: SqlStorage, request: content.CreateFileRequest, now: bigint): Entry {
  return content.createFile(sql, request, now, referencing(sql, null));
}
