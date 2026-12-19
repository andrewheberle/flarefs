import { toHex } from "./cipher";
import { ChunkState } from "./chunks";
import { GRACE_NS, MARGIN_NS } from "./gc";
import { INCARNATION_LENGTH, incarnation } from "./incarnation";
import { closeSession } from "./sessions";

/**
 * The operator's Rollback of a Volume (ADR 0027), in the two steps the
 * Worker's admin route drives (admin.ts): the object goes back to a moment
 * in its point-in-time recovery and restarts, then {@link finishRollback}
 * marks the restored storage with a new Incarnation.
 *
 * Some rows mustn't go back with the rest, so the first step hands them to
 * the route ({@link carriedRows}) and the second puts them in place: the
 * Volume's key, each Device's cache key, and the revoked Grants.
 */

/**
 * The object's point-in-time recovery, behind an interface because
 * `wrangler dev` and the tests' workerd have none: the tests fake it.
 */
export interface Recovery {
  /** The bookmark of the storage as it was at `ms`, in milliseconds since the epoch. */
  bookmarkAt(ms: number): Promise<string>;
  /**
   * Has the object's next restart bring its storage back to `bookmark`.
   *
   * @returns The bookmark that undoes it: of the storage just before that restart.
   */
  restoreOnRestart(bookmark: string): Promise<string>;
  /** Restarts the object, closing every WebSocket. It ends the call that asks for it, so it never resolves. */
  restart(): Promise<void>;
}

/** The {@link Recovery} Cloudflare gives a deployed object. */
export function pointInTime(ctx: DurableObjectState): Recovery {
  return {
    bookmarkAt: (ms) => ctx.storage.getBookmarkForTime(ms),
    restoreOnRestart: (bookmark) => ctx.storage.onNextSessionRestoreBookmark(bookmark),
    async restart() {
      await ctx.storage.sync();
      ctx.abort("restarting for a Rollback");
    },
  };
}

/** Where a Rollback goes back to: a time, in milliseconds since the epoch, or a bookmark, such as an undo's. */
export type RollbackTarget = { readonly kind: "time"; readonly ms: number } | { readonly kind: "bookmark"; readonly bookmark: string };

/** The Volume's key as stored, still wrapped (keys.ts). Times are nanoseconds, as text. */
export interface VolumeKeyRow {
  readonly key_id: string;
  readonly wrapped: ArrayBuffer;
  readonly master_id: string;
  readonly created: string;
}

/** A Device's cache key as stored, still wrapped (devices.ts). */
export interface DeviceKeyRow {
  readonly device: string;
  readonly volume_key_id: string;
  readonly wrapped: ArrayBuffer;
  readonly created: string;
}

/** A revoked Grant's key, and until when it's kept. */
export interface RevokedGrantRow {
  readonly grant_key: string;
  readonly until_ms: number;
}

/** The rows a Rollback carries across the restore. */
export interface CarriedRows {
  readonly volumeKey: VolumeKeyRow | null;
  readonly deviceKeys: readonly DeviceKeyRow[];
  readonly revokedGrants: readonly RevokedGrantRow[];
}

/** What a Rollback's first step returns, for its second. */
export interface Begun {
  /** Names this Rollback, so the second step can tell whether the storage went back. */
  readonly attempt: string;
  /** The bookmark the storage goes back to. */
  readonly bookmark: string;
  /** The bookmark that undoes the Rollback. */
  readonly undo: string;
  readonly carried: CarriedRows;
}

/**
 * Notes that the Rollback `attempt` is about to restore the storage. The
 * note goes with the restore, so finding it afterwards means there was none.
 */
export function noteAttempt(sql: SqlStorage, attempt: string): void {
  sql.exec("UPDATE rollback SET begun = ?", attempt);
}

/** Reads the rows a Rollback carries across the restore. */
export function carriedRows(sql: SqlStorage): CarriedRows {
  return {
    volumeKey:
      sql
        .exec<{ key_id: string; wrapped: ArrayBuffer; master_id: string; created: string }>(
          "SELECT key_id, wrapped, master_id, CAST(created_ns AS TEXT) AS created FROM volume_key",
        )
        .toArray()[0] ?? null,
    deviceKeys: sql
      .exec<{ device: string; volume_key_id: string; wrapped: ArrayBuffer; created: string }>(
        "SELECT device, volume_key_id, wrapped, CAST(created_ns AS TEXT) AS created FROM device_keys",
      )
      .toArray(),
    revokedGrants: sql.exec<{ grant_key: string; until_ms: number }>("SELECT grant_key, until_ms FROM revoked_grants").toArray(),
  };
}

/**
 * A Rollback's second step, on the restored storage: puts the `carried`
 * rows in place, ends every Session the restore brought back, has garbage
 * collection delete nothing until the Rollback can no longer be undone
 * ({@link deletionHeld}), and gives the Volume a new Incarnation, all in one
 * transaction. Run again for the same `attempt`, it changes nothing.
 *
 * `currentMaster` is the ID of the current master key, or `null` if it
 * can't be read.
 *
 * @returns The new Incarnation in hex, or `null` if the storage hasn't
 * gone back yet.
 */
export function finishRollback(
  storage: DurableObjectStorage,
  attempt: string,
  carried: CarriedRows,
  currentMaster: string | null,
  now: bigint,
): string | null {
  const { sql } = storage;
  return storage.transactionSync(() => {
    const { begun, finished } = sql.exec<{ begun: string | null; finished: string | null }>("SELECT begun, finished FROM rollback").one();
    if (begun === attempt) {
      return null;
    }
    if (finished === attempt) {
      return toHex(incarnation(sql));
    }
    carryKeys(sql, carried, currentMaster);
    for (const { grant_key, until_ms } of carried.revokedGrants) {
      sql.exec(
        `INSERT INTO revoked_grants (grant_key, until_ms) VALUES (?, ?)
         ON CONFLICT (grant_key) DO UPDATE SET until_ms = MAX(until_ms, excluded.until_ms)`,
        grant_key,
        until_ms,
      );
    }
    for (const { session } of sql.exec<{ session: string }>("SELECT session FROM sessions").toArray()) {
      closeSession(sql, session, now);
    }
    // A chunk the restored storage was deleting may be one the undone
    // storage uses, so it isn't deleted now. Condemned, an upload can use it
    // again, as one can a name no longer fenced.
    sql.exec(
      "UPDATE chunks SET state = ?, condemned_ns = CAST(? AS INTEGER) WHERE state = ?",
      ChunkState.CONDEMNED,
      now.toString(),
      ChunkState.DELETING,
    );
    sql.exec("DELETE FROM sweeping");
    sql.exec(
      "UPDATE rollback SET finished = ?, keep_until_ns = CAST(? AS INTEGER)",
      attempt,
      (now + GRACE_NS + MARGIN_NS).toString(),
    );
    sql.exec("UPDATE incarnation SET value = ?", crypto.getRandomValues(new Uint8Array(INCARNATION_LENGTH)).buffer);
    return toHex(incarnation(sql));
  });
}

/**
 * Puts the Volume's key and the Devices' cache keys in place. Those carried
 * are normally the newer rows of the same keys. Undoing a Rollback whose
 * second step never ran carries rows from storage that had gone back without
 * them, where keys may have been made again, so a different key only
 * replaces one made after it.
 */
function carryKeys(sql: SqlStorage, { volumeKey, deviceKeys }: CarriedRows, currentMaster: string | null): void {
  const restored = carriedRows(sql).volumeKey;
  const replaces =
    volumeKey !== null &&
    (restored === null ||
      (restored.key_id === volumeKey.key_id
        ? restored.master_id !== currentMaster
        : BigInt(volumeKey.created) < BigInt(restored.created)));
  if (replaces) {
    sql.exec(
      "INSERT OR REPLACE INTO volume_key (only, key_id, wrapped, master_id, created_ns) VALUES (1, ?, ?, ?, CAST(? AS INTEGER))",
      volumeKey.key_id,
      volumeKey.wrapped,
      volumeKey.master_id,
      volumeKey.created,
    );
  }
  const key = replaces ? volumeKey.key_id : restored?.key_id;
  for (const row of deviceKeys) {
    // One wrapped under another Volume key couldn't be opened.
    if (row.volume_key_id !== key) {
      continue;
    }
    sql.exec(
      `INSERT INTO device_keys (device, volume_key_id, wrapped, created_ns) VALUES (?, ?, ?, CAST(? AS INTEGER))
       ON CONFLICT (device) DO UPDATE SET volume_key_id = excluded.volume_key_id, wrapped = excluded.wrapped,
         created_ns = excluded.created_ns
       WHERE excluded.created_ns < created_ns OR volume_key_id != excluded.volume_key_id`,
      row.device,
      row.volume_key_id,
      row.wrapped,
      row.created,
    );
  }
}

/**
 * Reports whether garbage collection may delete nothing from R2 at `now`,
 * as a Rollback can still be undone. Chunks stored since the moment it went
 * back to have no row in the restored storage, and others there may be
 * condemned that were used again later, so they'd be deleted from under the
 * undo, which needs them for the 30 days its bookmark lasts.
 */
export function deletionHeld(sql: SqlStorage, now: bigint): boolean {
  return sql.exec("SELECT 1 FROM rollback WHERE keep_until_ns > CAST(? AS INTEGER)", now.toString()).toArray().length > 0;
}
