import * as content from "../src/volume/content";
import { clearUnreferenced } from "../src/volume/gc";
import type { Entry } from "../src/volume/volume";

/**
 * `commit` and `createFile` as a Volume's object calls them, for tests that
 * work on its storage directly, while no garbage collection run is marking.
 */
export function commit(sql: SqlStorage, request: content.CommitRequest, now: bigint): Entry {
  return content.commit(sql, request, now, (extents) => {
    clearUnreferenced(sql, extents);
  });
}

/** See {@link commit}. */
export function createFile(sql: SqlStorage, request: content.CreateFileRequest, now: bigint): Entry {
  return content.createFile(sql, request, now, (extents) => {
    clearUnreferenced(sql, extents);
  });
}
