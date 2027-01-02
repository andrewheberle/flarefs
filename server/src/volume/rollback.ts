import { toHex } from "./cipher";
import { ChunkState } from "./chunks";
import { GRACE_NS, MARGIN_NS } from "./gc";
import { INCARNATION_LENGTH, incarnation } from "./incarnation";
import { masterKeyFor, type MasterKey, type MasterKeys } from "./keys";
import { closeSession } from "./sessions";

/**
 * The operator's Rollback of a Volume (ADR 0027), in two steps: the object
 * goes back to a moment in its point-in-time recovery and restarts, then
 * {@link finishRollback} marks the restored storage with a new Incarnation.
 *
 * The restored storage can't tell that it went back, so the first step
 * leaves a {@link Marker} in R2, which no restore touches. The restarted
 * object reads it before it opens a Session, makes a key or deletes a chunk,
 * and finishes the Rollback itself if nothing has. The marker also holds the
 * rows that mustn't go back with the rest: the Volume's key, each Device's
 * cache key, and the revoked Grants.
 *
 * The marker is signed with a key derived from the master key, as the
 * storage may go back to before the Volume had a key of its own. Only a
 * signed one, for this Volume and newer than the last Rollback it finished,
 * is applied ({@link checkMarker}).
 */

/**
 * The object's point-in-time recovery, behind an interface because
 * `wrangler dev` and the tests' workerd have none: the tests fake it.
 */
export interface Recovery {
  /** The bookmark of the storage as it was about `ms`, in milliseconds since the epoch. Cloudflare doesn't say how close it is, nor to which side. */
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
      // Storage that can't be written is no reason not to restart.
      await ctx.storage.sync().catch(() => undefined);
      ctx.abort("restarting for a Rollback");
    },
  };
}

/** Where a Rollback goes back to: a time, in milliseconds since the epoch, or a bookmark, such as an undo's. */
export type RollbackTarget = { readonly kind: "time"; readonly ms: number } | { readonly kind: "bookmark"; readonly bookmark: string };

/** The Volume's key as stored, still wrapped (keys.ts). Times are nanoseconds, as text, and bytes lowercase hex. */
export interface VolumeKeyRow {
  readonly keyId: string;
  readonly wrapped: string;
  readonly masterId: string;
  readonly created: string;
}

/** A Device's cache key as stored, still wrapped (devices.ts). */
export interface DeviceKeyRow {
  readonly device: string;
  readonly volumeKeyId: string;
  readonly wrapped: string;
  readonly created: string;
}

/** A revoked Grant's key, and until when it's kept, in milliseconds since the epoch. */
export interface RevokedGrantRow {
  readonly grant: string;
  readonly until: number;
}

/** The rows a Rollback carries across the restore. */
export interface CarriedRows {
  readonly volumeKey: VolumeKeyRow | null;
  readonly deviceKeys: readonly DeviceKeyRow[];
  readonly revokedGrants: readonly RevokedGrantRow[];
}

/** What a Rollback's first step leaves in R2, signed, until the next Rollback's replaces it. */
export interface Marker {
  /** Names the Rollback ({@link newAttempt}), so the storage can tell whether it went back, and whether the Rollback finished. */
  readonly attempt: string;
  /** Until when garbage collection deletes nothing, in nanoseconds since the epoch: see {@link holds}. */
  readonly keepUntil: bigint;
  readonly carried: CarriedRows;
}

/** Who signed a {@link Marker}, and its MAC. */
export interface Signature {
  /** The ID of the master key whose {@link MasterKey.markerSigningKey} made the MAC. */
  readonly masterId: string;
  /** The MAC of {@link signedBytes}, in lowercase hex. */
  readonly mac: string;
}

/** A {@link Marker} as read from R2, not checked yet. */
export interface StoredMarker extends Marker {
  /** `null` for a marker without one, as those from before v0.11.1 are. */
  readonly signed: Signature | null;
}

/** A marker that isn't applied, as it failed one of {@link checkMarker}'s checks. */
export class MarkerError extends Error {
  override readonly name = "MarkerError";
}

/** What a Rollback's first step returns. */
export interface Begun {
  /** Names this Rollback, for the calls after it. */
  readonly attempt: string;
  /** The bookmark the storage goes back to. */
  readonly bookmark: string;
  /** The bookmark that undoes the Rollback. */
  readonly undo: string;
}

/**
 * A name for a Rollback beginning at `now`, in milliseconds since the epoch.
 * It starts with that time, or a later one if the last Rollback finished on
 * this storage has it, so a clock that went back can't make it seem older.
 */
export function newAttempt(sql: SqlStorage, now: number): string {
  const finished = finishedLast(sql);
  const began = finished === null ? now : Math.max(now, beganAt(finished) + 1);
  return `${began.toString().padStart(13, "0")}-${crypto.randomUUID()}`;
}

/**
 * When the Rollback `attempt` began, in milliseconds since the epoch, or -1
 * if its name doesn't say, as from before v0.11.1, when it was a UUID alone.
 */
function beganAt(attempt: string): number {
  const time = /^([0-9]{13})-/.exec(attempt)?.[1];
  return time === undefined ? -1 : Number(time);
}

/** The marker for a Rollback beginning at `now`, with the rows as they are. */
export function newMarker(sql: SqlStorage, attempt: string, now: bigint): Marker {
  return { attempt, keepUntil: now + GRACE_NS + MARGIN_NS, carried: carriedRows(sql) };
}

/**
 * Reports whether `marker` keeps garbage collection from deleting anything
 * from R2 at `now`, as its Rollback can still be undone. Chunks stored since
 * the moment it went back to have no row in the restored storage, and others
 * there may be condemned that were used again later, so they'd be deleted
 * from under the undo, which needs them for the 30 days its bookmark lasts.
 */
export function holds(marker: Marker | null, now: bigint): boolean {
  return marker !== null && marker.keepUntil > now;
}

/**
 * The marker's key in R2. It's outside `vol/`, whose bucket lock (ADR 0030)
 * would keep the next Rollback from replacing it.
 */
export function markerKey(volume: string): string {
  return `rollback/${volume}`;
}

/** Signs `volume`'s marker with `master` and writes it, replacing the last Rollback's. */
export async function writeMarker(bucket: R2Bucket, volume: string, marker: Marker, master: MasterKey): Promise<void> {
  const mac = toHex(await crypto.subtle.sign("HMAC", master.markerSigningKey, signedBytes(volume, marker)));
  const signed: Signature = { masterId: master.id, mac };
  await bucket.put(markerKey(volume), JSON.stringify({ ...marker, keepUntil: marker.keepUntil.toString(), signed }));
}

/**
 * What a marker's MAC covers: `volume`'s ID and everything in the marker but
 * the signature. Lists in a fixed order, as JSON, so that no two markers
 * share an encoding.
 */
function signedBytes(volume: string, { attempt, keepUntil, carried }: Marker): Uint8Array {
  const { volumeKey: key, deviceKeys, revokedGrants } = carried;
  return new TextEncoder().encode(
    JSON.stringify([
      volume,
      attempt,
      keepUntil.toString(),
      key === null ? null : [key.keyId, key.wrapped, key.masterId, key.created],
      deviceKeys.map((row) => [row.device, row.volumeKeyId, row.wrapped, row.created]),
      revokedGrants.map((row) => [row.grant, row.until]),
    ]),
  );
}

/** Reports whether `marker`'s Rollback has yet to finish on this storage, which went back for it. */
export function unfinished(sql: SqlStorage, { attempt }: Marker): boolean {
  return finishedLast(sql) !== attempt && sql.exec("SELECT 1 FROM rollbacks_begun WHERE attempt = ?", attempt).toArray().length === 0;
}

/**
 * Checks that `marker`, whose Rollback is {@link unfinished}, may be applied
 * to `volume`: that one of the bound master keys signed it, for this Volume,
 * and that it's newer than the last Rollback finished on this storage.
 *
 * @throws MarkerError if it isn't.
 * @throws MasterKeyError if the master key that signed it isn't bound, or can't be read.
 */
export async function checkMarker(sql: SqlStorage, volume: string, marker: StoredMarker, masters: () => Promise<MasterKeys>): Promise<void> {
  const { signed } = marker;
  if (signed === null) {
    throw new MarkerError("the Rollback marker has no MAC");
  }
  const master = await masterKeyFor(await masters(), signed.masterId, "the Rollback marker is signed under");
  if (!(await crypto.subtle.verify("HMAC", master.markerSigningKey, fromHex(signed.mac), signedBytes(volume, marker)))) {
    throw new MarkerError("the Rollback marker's MAC is wrong");
  }
  const finished = finishedLast(sql);
  if (finished !== null && beganAt(marker.attempt) <= beganAt(finished)) {
    throw new MarkerError("the Rollback marker is from an older Rollback than the last one finished");
  }
}

/**
 * Reads `volume`'s marker, or returns `null` if it was never rolled back.
 * It checks only its shape: see {@link checkMarker}.
 *
 * @throws Error if R2 fails, or the marker is malformed.
 */
export async function readMarker(bucket: R2Bucket, volume: string): Promise<StoredMarker | null> {
  const stored = await bucket.get(markerKey(volume));
  if (stored === null) {
    return null;
  }
  const marker = parseMarker(JSON.parse(await stored.text()));
  if (marker === null) {
    throw new Error("malformed Rollback marker");
  }
  return marker;
}

function parseMarker(value: unknown): StoredMarker | null {
  const attempt = field(value, "attempt");
  const keepUntil = field(value, "keepUntil");
  const carried = field(value, "carried");
  const volumeKey = field(carried, "volumeKey");
  const deviceKeys = field(carried, "deviceKeys");
  const revokedGrants = field(carried, "revokedGrants");
  const signed = field(value, "signed");
  if (
    typeof attempt !== "string" ||
    !isInteger(keepUntil) ||
    !(volumeKey === null || isVolumeKeyRow(volumeKey)) ||
    !Array.isArray(deviceKeys) ||
    !deviceKeys.every(isDeviceKeyRow) ||
    !Array.isArray(revokedGrants) ||
    !revokedGrants.every(isRevokedGrantRow) ||
    !(signed === undefined || isSignature(signed))
  ) {
    return null;
  }
  return { attempt, keepUntil: BigInt(keepUntil), carried: { volumeKey, deviceKeys, revokedGrants }, signed: signed ?? null };
}

function field(value: unknown, name: string): unknown {
  return typeof value === "object" && value !== null ? (Reflect.get(value, name) as unknown) : undefined;
}

/** A whole number as text. */
function isInteger(value: unknown): value is string {
  return typeof value === "string" && /^[0-9]+$/.test(value);
}

function isHex(value: unknown): value is string {
  return typeof value === "string" && /^([0-9a-f]{2})+$/.test(value);
}

function isSignature(value: unknown): value is Signature {
  const masterId = field(value, "masterId");
  const mac = field(value, "mac");
  return typeof masterId === "string" && /^[0-9a-f]{16}$/.test(masterId) && typeof mac === "string" && /^[0-9a-f]{64}$/.test(mac);
}

function isVolumeKeyRow(value: unknown): value is VolumeKeyRow {
  return (
    typeof field(value, "keyId") === "string" &&
    isHex(field(value, "wrapped")) &&
    typeof field(value, "masterId") === "string" &&
    isInteger(field(value, "created"))
  );
}

function isDeviceKeyRow(value: unknown): value is DeviceKeyRow {
  return (
    typeof field(value, "device") === "string" &&
    typeof field(value, "volumeKeyId") === "string" &&
    isHex(field(value, "wrapped")) &&
    isInteger(field(value, "created"))
  );
}

function isRevokedGrantRow(value: unknown): value is RevokedGrantRow {
  return typeof field(value, "grant") === "string" && typeof field(value, "until") === "number";
}

/**
 * Notes that the Rollback `attempt` is about to restore the storage. The
 * note goes with the restore, so finding it afterwards means there was none.
 * Each is kept until a Rollback finishes, as one that fails to begin can
 * leave an earlier one's marker in R2.
 */
export function noteAttempt(sql: SqlStorage, attempt: string): void {
  sql.exec("INSERT INTO rollbacks_begun (attempt) VALUES (?)", attempt);
}

/** Reads the rows a Rollback carries across the restore. */
export function carriedRows(sql: SqlStorage): CarriedRows {
  const key = sql
    .exec<{ key_id: string; wrapped: ArrayBuffer; master_id: string; created: string }>(
      "SELECT key_id, wrapped, master_id, CAST(created_ns AS TEXT) AS created FROM volume_key",
    )
    .toArray()[0];
  return {
    volumeKey: key === undefined ? null : { keyId: key.key_id, wrapped: toHex(key.wrapped), masterId: key.master_id, created: key.created },
    deviceKeys: sql
      .exec<{ device: string; volume_key_id: string; wrapped: ArrayBuffer; created: string }>(
        "SELECT device, volume_key_id, wrapped, CAST(created_ns AS TEXT) AS created FROM device_keys",
      )
      .toArray()
      .map((row) => ({ device: row.device, volumeKeyId: row.volume_key_id, wrapped: toHex(row.wrapped), created: row.created })),
    revokedGrants: sql
      .exec<{ grant_key: string; until_ms: number }>("SELECT grant_key, until_ms FROM revoked_grants")
      .toArray()
      .map((row) => ({ grant: row.grant_key, until: row.until_ms })),
  };
}

/** The last Rollback that finished on this storage, or `null` if there's none. */
function finishedLast(sql: SqlStorage): string | null {
  return sql.exec<{ finished: string | null }>("SELECT finished FROM rollback").one().finished;
}

/** The new Incarnation, in hex, of the Rollback `attempt`, if it was the last to finish on this storage, or `null`. */
export function finishedAs(sql: SqlStorage, attempt: string): string | null {
  return finishedLast(sql) === attempt ? toHex(incarnation(sql)) : null;
}

/**
 * A Rollback's second step, if the storage needs it: if it went back for
 * `marker`'s Rollback, which hasn't finished. The caller has checked the
 * marker ({@link checkMarker}). It puts the carried rows in
 * place, ends every Session the restore brought back, and gives the Volume a
 * new Incarnation, all in one transaction.
 *
 * @returns Whether the storage needed it.
 */
export function finishRollback(storage: DurableObjectStorage, marker: Marker, now: bigint): boolean {
  const { sql } = storage;
  const { attempt, carried } = marker;
  return storage.transactionSync(() => {
    if (!unfinished(sql, marker)) {
      return false;
    }
    const { volumeKey, deviceKeys, revokedGrants } = carried;
    if (volumeKey !== null) {
      sql.exec(
        "INSERT OR REPLACE INTO volume_key (only, key_id, wrapped, master_id, created_ns) VALUES (1, ?, ?, ?, CAST(? AS INTEGER))",
        volumeKey.keyId,
        fromHex(volumeKey.wrapped),
        volumeKey.masterId,
        volumeKey.created,
      );
    }
    for (const row of deviceKeys) {
      sql.exec(
        "INSERT OR REPLACE INTO device_keys (device, volume_key_id, wrapped, created_ns) VALUES (?, ?, ?, CAST(? AS INTEGER))",
        row.device,
        row.volumeKeyId,
        fromHex(row.wrapped),
        row.created,
      );
    }
    for (const { grant, until } of revokedGrants) {
      // One revoked again on the restored storage is kept for longer.
      sql.exec(
        `INSERT INTO revoked_grants (grant_key, until_ms) VALUES (?, ?)
         ON CONFLICT (grant_key) DO UPDATE SET until_ms = MAX(until_ms, excluded.until_ms)`,
        grant,
        until,
      );
    }
    for (const { session } of sql.exec<{ session: string }>("SELECT session FROM sessions").toArray()) {
      closeSession(sql, session, now);
    }
    // A chunk the restored storage was deleting may be one the undone
    // storage uses, so it isn't deleted now ({@link holds}). Condemned, an
    // upload can use it again, as one can a name no longer fenced.
    sql.exec(
      "UPDATE chunks SET state = ?, condemned_ns = CAST(? AS INTEGER) WHERE state = ?",
      ChunkState.CONDEMNED,
      now.toString(),
      ChunkState.DELETING,
    );
    sql.exec("DELETE FROM sweeping");
    sql.exec("UPDATE rollback SET finished = ?", attempt);
    sql.exec("DELETE FROM rollbacks_begun");
    sql.exec("UPDATE incarnation SET value = ?", crypto.getRandomValues(new Uint8Array(INCARNATION_LENGTH)).buffer);
    return true;
  });
}

/** Decodes lowercase hex, already checked. */
function fromHex(hex: string): ArrayBuffer {
  return Uint8Array.from(hex.match(/../g) ?? [], (h) => Number.parseInt(h, 16)).buffer;
}
