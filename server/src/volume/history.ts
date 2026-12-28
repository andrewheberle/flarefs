import { recordFolderRecordGone, recordHistoryChange, recordNamesRemoved } from "./changes";
import { removeExtents } from "./extents";
import { nameKey } from "./names";

/**
 * Generation history (ADR 0022): a file's earlier Generations, captured
 * whenever its content is replaced, and kept with their extents. Like
 * volume.ts, the SQL here runs inside the caller's transaction.
 *
 * History follows the name in its folder rather than the file's ID, since
 * Office's saves remove the file that held the previous content. A file's
 * history belongs to its lineage: the ID of the file that started it. A
 * rename keeps a file's lineage, and a file that takes a name within
 * {@link TUNNEL_NS} of another file leaving it inherits that file's lineage,
 * as NTFS tunnels a file's creation time. A deleted file's history stays,
 * under its lineage and with the name it had, for retention to expire, and
 * a `departed` row records the delete: the file's last ID, its path and
 * when it went, so it can be listed and restored.
 *
 * An empty Generation is captured only as a file whose history holds
 * nothing is deleted, so the delete is recorded and the file can be
 * restored, and not if it was never saved and the Handle that created it is
 * the last to close (#714). Otherwise it holds no content, and the one an
 * overwrite at Open or a create makes is never content anyone saved. Each
 * Generation is kept with the file's attributes as it was superseded.
 *
 * Each Generation also records when it became current, by the object's
 * clock, and who made it: the Principal, Device and machine of the Session.
 * A `departed` row records who deleted the file the same way, and
 * `names_left` keeps each name a file leaves by a rename or a move, with
 * who and when, for {@link NAMES_LEFT_KEPT_NS} (#366).
 *
 * A folder has no history, but each one deleted has a `departed_folders`
 * row for {@link DELETED_KEPT_NS}, one for each path, so it can be listed
 * and made again with the attributes and times it had (#674).
 */

/** How long after a file leaves a name another taking it inherits its history: 15 seconds, as NTFS's tunneling. */
export const TUNNEL_NS = 15n * 1_000_000_000n;

/**
 * How long a record of a file leaving a name is kept at least: an hour, long
 * after it stops passing on history, so a deleted file's last ID still leads
 * to its history while a restore that tunneled into it is under way (see
 * {@link tunneledFrom}). The object's alarm removes older records
 * ({@link clearTunnels}), at most once each {@link TUNNEL_CLEAR_NS}, so one
 * is kept for up to about two hours.
 */
export const TUNNEL_KEPT_NS = 60n * 60n * 1_000_000_000n;

/**
 * The least time between two alarms set to clear the records that
 * {@link TUNNEL_KEPT_NS} keeps, which each read all of them: an hour. The
 * first alarm after the object starts clears them too, whatever it's for.
 */
export const TUNNEL_CLEAR_NS = 60n * 60n * 1_000_000_000n;

/**
 * Who made a change: the Principal, Device and machine of the Session that
 * made it. Each is `null` where it isn't known, as for a change from before
 * they were recorded, and the Device for a Session that named none, as the
 * web app's doesn't.
 */
export interface ChangedBy {
  readonly principal: string | null;
  readonly device: string | null;
  readonly machine: string | null;
}

/** A change nothing records the maker of. */
export const UNKNOWN: ChangedBy = { principal: null, device: null, machine: null };

/** A row's `principal`, `device` and `machine` as a {@link ChangedBy}. */
function byOf(row: { principal: string | null; device: string | null; machine: string | null }): ChangedBy {
  return { principal: row.principal, device: row.device, machine: row.machine };
}

/** A time read as text, or `null` where it isn't known. */
function nsOrNull(text: string | null): bigint | null {
  return text === null ? null : BigInt(text);
}

/** The known parts of `by`, as the optional fields of a message. */
export function byFields(by: ChangedBy): { principal?: string; device?: string; machine?: string } {
  return {
    ...(by.principal === null ? {} : { principal: by.principal }),
    ...(by.device === null ? {} : { device: by.device }),
    ...(by.machine === null ? {} : { machine: by.machine }),
  };
}

/** Returns who Session `session` acts for, or {@link UNKNOWN} if there's no such Session. */
export function sessionBy(sql: SqlStorage, session: string): ChangedBy {
  return (
    sql
      .exec<{ principal: string; device: string | null; machine: string }>(
        "SELECT principal, device, machine FROM sessions WHERE session = ?",
        session,
      )
      .toArray()[0] ?? UNKNOWN
  );
}

/**
 * The assignment that makes a file's current Generation Session `?`'s, as
 * of `CAST(? AS INTEGER)`, in an `UPDATE inodes SET`: first the Session's
 * ID, then the time, in nanoseconds on the object's clock.
 */
export const MADE_BY = `(principal, device, machine) = (SELECT principal, device, machine FROM sessions WHERE session = ?),
       became_ns = CAST(? AS INTEGER)`;

/** When a Generation became a file's content, and who made it. */
export interface Made {
  /** On the object's clock, or `null` where that isn't known. */
  readonly becameNs: bigint | null;
  readonly by: ChangedBy;
}

/** Returns when file `ino`'s current Generation became its content, and who made it. */
export function currentGeneration(sql: SqlStorage, ino: number): Made {
  const row = sql
    .exec<{ became: string | null; principal: string | null; device: string | null; machine: string | null }>(
      "SELECT CAST(became_ns AS TEXT) AS became, principal, device, machine FROM inodes WHERE ino = ?",
      ino,
    )
    .toArray()[0];
  return row === undefined
    ? { becameNs: null, by: UNKNOWN }
    : {
        becameNs: nsOrNull(row.became),
        by: byOf(row),
      };
}

/** How long a name a file left is kept: 30 days, as a deleted file's history is. */
export const NAMES_LEFT_KEPT_NS = 30n * 24n * 60n * 60n * 1_000_000_000n;

/**
 * Records that file `ino` left `name` in folder `parent` at `now`, by a
 * rename or a move that Session `session` made, for {@link NAMES_LEFT_KEPT_NS}.
 * It only adds a row, however many are kept: the table's key starts with the time.
 */
export function recordNameLeft(sql: SqlStorage, session: string, ino: number, parent: number, name: string, now: bigint): void {
  sql.exec(
    `INSERT OR REPLACE INTO names_left (left_ns, ino, parent, name, principal, device, machine)
     SELECT CAST(? AS INTEGER), ?, ?, ?, s.principal, s.device, s.machine
     FROM (SELECT 1) LEFT JOIN sessions s ON s.session = ?`,
    now.toString(),
    ino,
    parent,
    name,
    session,
  );
}

/**
 * Removes up to `limit` of the oldest names left before `before`, in the
 * order of the table's key, so it reads only the rows it removes.
 *
 * @returns How many it removed.
 */
export function expireNamesLeft(sql: SqlStorage, before: bigint, limit: number): number {
  return sql
    .exec(
      `DELETE FROM names_left WHERE (left_ns, ino, parent, name) IN
         (SELECT left_ns, ino, parent, name FROM names_left WHERE left_ns < CAST(? AS INTEGER)
          ORDER BY left_ns, ino, parent, name LIMIT ?)
       RETURNING ino`,
      before.toString(),
      limit,
    )
    .toArray().length;
}

/** An hour. A Backup's export has records of the names left in each. SQLite divides by it as an integer only if it's written in the query. */
export const HOUR_NS = 60n * 60n * 1_000_000_000n;

/**
 * Removes the names file `ino`, which was never saved, left at `times`, a
 * JSON array of each `left_ns`, and records which hours lost any. It finds
 * them by the table's key, without reading the names other files left.
 */
export function forgetNamesLeft(sql: SqlStorage, ino: number, times: string, now: bigint): void {
  const hours = sql
    .exec<{ hour: number }>(
      `DELETE FROM names_left WHERE left_ns IN (SELECT value FROM json_each(?)) AND ino = ?
       RETURNING left_ns / ${HOUR_NS.toString()} AS hour`,
      times,
      ino,
    )
    .toArray()
    .map((row) => row.hour);
  for (const hour of new Set(hours)) {
    recordNamesRemoved(sql, ino, hour, now);
  }
}

/** A name a file left, as {@link listNamesLeft} returns it. */
export interface NameLeft {
  /** On the object's clock. */
  readonly leftNs: bigint;
  /** The file's ID. */
  readonly id: number;
  /** The folder it was in. */
  readonly parent: number;
  readonly name: string;
  readonly by: ChangedBy;
}

/**
 * Returns the names left from `from` up to but not including `to`, oldest
 * first, after the first `offset`, at most `limit` of them.
 */
export function listNamesLeft(sql: SqlStorage, from: bigint, to: bigint, offset = 0, limit = -1): NameLeft[] {
  return sql
    .exec<{
      left: string;
      ino: number;
      parent: number;
      name: string;
      principal: string | null;
      device: string | null;
      machine: string | null;
    }>(
      `SELECT CAST(left_ns AS TEXT) AS left, ino, parent, name, principal, device, machine FROM names_left
       WHERE left_ns >= CAST(? AS INTEGER) AND left_ns < CAST(? AS INTEGER)
       ORDER BY left_ns, ino, parent, name LIMIT ? OFFSET ?`,
      from.toString(),
      to.toString(),
      limit,
      offset,
    )
    .toArray()
    .map((row) => ({
      leftNs: BigInt(row.left),
      id: row.ino,
      parent: row.parent,
      name: row.name,
      by: byOf(row),
    }));
}

/**
 * Captures file `ino`'s current Generation in its history, as superseded
 * at `now`, with the file's attributes, unless it's already captured or
 * it's empty. An empty one is captured too when `deleted`, as the file is
 * deleted, if its history holds nothing and no other file with a name has
 * it, so the delete has a Generation to record and restore. Its extents stay where they are, and garbage
 * collection's mark reads them with the rest.
 */
export function capture(sql: SqlStorage, ino: number, now: bigint, deleted = false): void {
  // A file with no name, which a POSIX delete or a replacing rename left
  // open, is recorded under the name its own last entry had, not that of
  // another file sharing its lineage.
  sql.exec(
    `INSERT OR IGNORE INTO history
       (lineage, ino, generation, size, btime_ns, mtime_ns, ctime_ns, superseded_ns, machine, parent, name, win_attrs,
        became_ns, principal, device)
     SELECT l.lineage, i.ino, i.generation, i.size, i.btime_ns, i.mtime_ns, i.ctime_ns, CAST(? AS INTEGER),
       i.machine,
       COALESCE(d.parent, (SELECT h.parent FROM history h WHERE h.lineage = l.lineage AND h.ino = i.ino
                           ORDER BY h.superseded_ns DESC LIMIT 1)),
       COALESCE(d.name, (SELECT h.name FROM history h WHERE h.lineage = l.lineage AND h.ino = i.ino
                         ORDER BY h.superseded_ns DESC LIMIT 1)),
       i.win_attrs, i.became_ns, i.principal, i.device
     FROM inodes i
     CROSS JOIN (SELECT COALESCE(lineage, ino) AS lineage FROM inodes WHERE ino = ?) l
     LEFT JOIN dirents d ON d.ino = i.ino
     WHERE i.ino = ? AND i.type = 1
       AND (i.size > 0 OR (? AND NOT EXISTS (SELECT 1 FROM history h WHERE h.lineage = l.lineage)
         -- A file that took the history's name, as an Office save renames one onto it, keeps the history.
         AND NOT EXISTS (SELECT 1 FROM inodes o JOIN dirents od ON od.ino = o.ino
                         WHERE ((o.ino = l.lineage AND o.lineage IS NULL) OR o.lineage = l.lineage) AND o.ino <> i.ino)))`,
    now.toString(),
    ino,
    ino,
    deleted ? 1 : 0,
  );
}

/**
 * Records that file `ino` left `name` in folder `parent` at `now`, so a file
 * taking the name in the next {@link TUNNEL_NS} inherits the history of
 * `lineage`: the file's own, unless {@link arrive} says otherwise. It reads
 * and writes the same rows however many records there are, as the object's
 * alarm removes the old ones ({@link clearTunnels}). A file that keeps a
 * name, as in a rename, needs its `renamed` set too (see {@link inherit}).
 */
export function leave(
  sql: SqlStorage,
  ino: number,
  parent: number,
  name: string,
  now: bigint,
  lineage: number | null = null,
): void {
  sql.exec(
    `INSERT OR REPLACE INTO tunnels (parent, name_key, lineage, left_ns, ino)
     SELECT ?, ?, COALESCE(?, lineage, ino), CAST(? AS INTEGER), ino FROM inodes WHERE ino = ?`,
    parent,
    nameKey(name),
    lineage,
    now.toString(),
    ino,
  );
}

/**
 * Removes the records of files leaving names that are older than
 * {@link TUNNEL_KEPT_NS} at `now`, and of lineages joined before then, which
 * only those lead to. It reads both tables whole, so it's for the object's
 * alarm and not for a call.
 *
 * @returns When to do it again, as {@link tunnelsClearNs} gives it.
 */
export function clearTunnels(sql: SqlStorage, now: bigint): bigint | null {
  const before = (now - TUNNEL_KEPT_NS).toString();
  sql.exec("DELETE FROM tunnels WHERE left_ns < CAST(? AS INTEGER)", before);
  sql.exec("DELETE FROM joined_lineages WHERE joined_ns < CAST(? AS INTEGER)", before);
  return tunnelsClearNs(sql);
}

/**
 * Returns when {@link clearTunnels} is next due, {@link TUNNEL_CLEAR_NS}
 * after the oldest record may go, or `null` if there are none. It reads
 * both tables whole, as they have no index by time, which would cost two
 * rows written for every name left.
 */
export function tunnelsClearNs(sql: SqlStorage): bigint | null {
  const { oldest } = sql
    .exec<{ oldest: string | null }>(
      `SELECT CAST(MIN(at_ns) AS TEXT) AS oldest
       FROM (SELECT left_ns AS at_ns FROM tunnels UNION ALL SELECT joined_ns FROM joined_lineages)`,
    )
    .one();
  return oldest === null ? null : BigInt(oldest) + TUNNEL_KEPT_NS + TUNNEL_CLEAR_NS;
}

/** Whether there's anything for {@link clearTunnels} to remove, now or later. */
export function hasTunnels(sql: SqlStorage): boolean {
  return sql.exec("SELECT 1 FROM tunnels UNION ALL SELECT 1 FROM joined_lineages LIMIT 1").toArray().length > 0;
}

/** Returns the lineage that `lineage`, from a `tunnels` row, has joined since (see {@link inherit}), or itself if none. */
function joinedInto(sql: SqlStorage, lineage: number): number {
  // Ends, as a lineage that joined another has no file left, so nothing joins it.
  for (let at = lineage; ; ) {
    const next = sql.exec<{ into_lineage: number }>("SELECT into_lineage FROM joined_lineages WHERE lineage = ?", at).toArray()[0];
    if (next === undefined) {
      return at;
    }
    at = next.into_lineage;
  }
}

/**
 * Returns the lineage of a file that left `name` in folder `parent` within
 * {@link TUNNEL_NS} of `now`, or `null` if none did.
 */
export function tunneled(sql: SqlStorage, parent: number, name: string, now: bigint): number | null {
  const row = sql
    .exec<{ lineage: number }>(
      "SELECT lineage FROM tunnels WHERE parent = ? AND name_key = ? AND left_ns >= CAST(? AS INTEGER)",
      parent,
      nameKey(name),
      (now - TUNNEL_NS).toString(),
    )
    .toArray()[0];
  return row === undefined ? null : joinedInto(sql, row.lineage);
}

/** What a file gave up as it took over another's history. */
export interface Inherited {
  /** The record of the file being deleted whose history it was, which went (see {@link returned}), or `null` if there was none. */
  readonly departed: string | null;
  /**
   * The lineage a name the file left before leads to: the one it took over,
   * which its own history joined, or its old one, if another file still has
   * that.
   */
  readonly leftTo: number;
}

/**
 * Gives file `ino`, which has just taken `name` in folder `parent`, the
 * history of a file that left the name within {@link TUNNEL_NS}, if one did.
 * The file's own history joins it, and the records of departures that point
 * at that history lead to it from now on. If another file shares the
 * history, only the Generations `ino` itself made go, and the rest stay with
 * that file, as do those records.
 *
 * The name `ino` left to take this one is recorded after, with
 * {@link leave}, given the lineage this returns: its record is then written
 * once, rather than changed as the history joins the other.
 *
 * @returns What it gave up, or `null` if it inherited nothing.
 */
export function arrive(sql: SqlStorage, ino: number, parent: number, name: string, now: bigint): Inherited | null {
  const inherited = tunneled(sql, parent, name, now);
  return inherited === null ? null : inherit(sql, ino, inherited, now);
}

/**
 * Gives file `ino` the history of lineage `inherited`, as a file taking a
 * name another left moments ago gets it (see {@link arrive}), or a restore
 * of a deleted file to the path it had. A record of that history's file
 * being deleted goes, since a file with a name has it again. The caller
 * records the change to the file, and so to the history it now has, and this
 * records the one to the history it leaves.
 *
 * Names that led to the history it leaves lead to the one it joins, by one
 * `joined_lineages` row: finding their `tunnels` rows would read them all,
 * or cost an index that every name left writes to. It's written only if
 * there can be such names, so not for a file still in the history it
 * started that was never renamed, as most new files saved over another are:
 * others get that history only from a name the file left.
 *
 * @returns What it gave up, or `null` if it had that history already.
 */
export function inherit(sql: SqlStorage, ino: number, inherited: number, now: bigint): Inherited | null {
  const { lineage: own, led } = sql
    .exec<{ lineage: number; led: number }>(
      "SELECT COALESCE(lineage, ino) AS lineage, renamed OR lineage IS NOT NULL AS led FROM inodes WHERE ino = ?",
      ino,
    )
    .one();
  if (own === inherited) {
    return null;
  }
  const departed = returned(sql, inherited);
  sql.exec("UPDATE inodes SET lineage = ? WHERE ino = ?", inherited, ino);
  if (sql.exec("SELECT 1 FROM history WHERE lineage = ? LIMIT 1", own).toArray().length > 0) {
    recordHistoryChange(sql, ino, own, now);
  }
  const shared = sql
    .exec("SELECT 1 FROM inodes WHERE (ino = ? OR lineage = ?) AND ino <> ? LIMIT 1", own, own, ino)
    .toArray().length > 0;
  if (shared) {
    sql.exec("UPDATE history SET lineage = ? WHERE lineage = ? AND ino = ?", inherited, own, ino);
    return { departed, leftTo: own };
  }
  sql.exec("UPDATE history SET lineage = ? WHERE lineage = ?", inherited, own);
  if (led !== 0) {
    sql.exec(
      `INSERT OR REPLACE INTO joined_lineages (lineage, into_lineage, joined_ns)
       SELECT ?, ?, CAST(? AS INTEGER) WHERE EXISTS (SELECT 1 FROM tunnels)`,
      own,
      inherited,
      now.toString(),
    );
  }
  return { departed, leftTo: inherited };
}

/** Returns file `ino`'s lineage: the ID of the file whose history it has. */
export function lineageOf(sql: SqlStorage, ino: number): number {
  return sql.exec<{ lineage: number }>("SELECT COALESCE(lineage, ino) AS lineage FROM inodes WHERE ino = ?", ino).one()
    .lineage;
}

/** An earlier Generation a file's history keeps, as {@link listGenerations} returns it. */
export interface HistoricGeneration {
  /** The file whose Generation it was. */
  readonly id: number;
  readonly generation: number;
  readonly size: number;
  readonly createdNs: bigint;
  readonly writtenNs: bigint;
  readonly changedNs: bigint;
  /** On the object's clock. */
  readonly supersededNs: bigint;
  /** When it became the file's content, on the object's clock, or `null` where that isn't known. */
  readonly becameNs: bigint | null;
  /** The machine whose Session committed it, or `null` where that isn't known. */
  readonly machine: string | null;
  /** The Principal of the Session that made it, or `null` where that isn't known. */
  readonly principal: string | null;
  /** The Device of the Session that made it, or `null` where that isn't known or the Session had none. */
  readonly device: string | null;
  /** The name the file had when it was superseded, or "" if it had none. */
  readonly name: string;
}

/**
 * Returns the Generations the history of `lineage` keeps, newest first by
 * when each was superseded, or only the newest `limit`.
 */
export function listGenerations(sql: SqlStorage, lineage: number, limit = -1): HistoricGeneration[] {
  return sql
    .exec<{
      ino: number;
      generation: number;
      size: number;
      btime: string;
      mtime: string;
      ctime: string;
      superseded: string;
      became: string | null;
      machine: string | null;
      principal: string | null;
      device: string | null;
      name: string | null;
    }>(
      `SELECT ino, generation, size, CAST(btime_ns AS TEXT) AS btime, CAST(mtime_ns AS TEXT) AS mtime,
         CAST(ctime_ns AS TEXT) AS ctime, CAST(superseded_ns AS TEXT) AS superseded, CAST(became_ns AS TEXT) AS became,
         machine, principal, device, name
       FROM history WHERE lineage = ?
       ORDER BY superseded_ns DESC, ino DESC, generation DESC LIMIT ?`,
      lineage,
      limit,
    )
    .toArray()
    .map((row) => ({
      id: row.ino,
      generation: row.generation,
      size: row.size,
      createdNs: BigInt(row.btime),
      writtenNs: BigInt(row.mtime),
      changedNs: BigInt(row.ctime),
      supersededNs: BigInt(row.superseded),
      becameNs: nsOrNull(row.became),
      machine: row.machine,
      principal: row.principal,
      device: row.device,
      name: row.name ?? "",
    }));
}

/** What {@link keptGeneration} returns of a Generation a history keeps. */
export interface KeptGeneration {
  readonly size: number;
  readonly createdNs: bigint;
  readonly writtenNs: bigint;
  /** The file's Windows attributes when it was superseded, or `null` for a Generation captured before history kept them. */
  readonly attributes: number | null;
  readonly made: Made;
}

/**
 * Returns the size, times and attributes of Generation `generation` of
 * file `from`, if the history of `lineage` keeps it, or `null` if it doesn't.
 */
export function keptGeneration(sql: SqlStorage, lineage: number, from: number, generation: number): KeptGeneration | null {
  const row = sql
    .exec<{
      size: number;
      btime: string;
      mtime: string;
      win_attrs: number | null;
      became: string | null;
      principal: string | null;
      device: string | null;
      machine: string | null;
    }>(
      `SELECT size, CAST(btime_ns AS TEXT) AS btime, CAST(mtime_ns AS TEXT) AS mtime, win_attrs,
         CAST(became_ns AS TEXT) AS became, principal, device, machine
       FROM history WHERE lineage = ? AND ino = ? AND generation = ?`,
      lineage,
      from,
      generation,
    )
    .toArray()[0];
  return row === undefined
    ? null
    : {
        size: row.size,
        createdNs: BigInt(row.btime),
        writtenNs: BigInt(row.mtime),
        attributes: row.win_attrs,
        made: {
          becameNs: nsOrNull(row.became),
          by: byOf(row),
        },
      };
}

const NS_PER_DAY = 24n * HOUR_NS;

/** How many of a file's newest earlier Generations are kept whatever their age (ADR 0022). */
export const KEEP_NEWEST = 10;

/** How long a deleted file's history is kept after the delete: 30 days (ADR 0022). */
export const DELETED_KEPT_NS = 30n * NS_PER_DAY;

/**
 * Which earlier Generations the schedule keeps (ADR 0022), by how long ago
 * each was superseded: every one for a day, then the newest in each hour
 * up to 7 days, in each day up to 30, and in each week up to 180. Hours,
 * days and weeks count from the Unix epoch, so each nests in the next, and
 * a Generation kept as the newest of its day was kept as the newest of its
 * hour. A run therefore keeps the same Generations whether or not earlier
 * runs thinned the history.
 */
export const SCHEDULE: readonly { readonly until: bigint; readonly every: bigint }[] = [
  { until: NS_PER_DAY, every: 0n },
  { until: 7n * NS_PER_DAY, every: HOUR_NS },
  { until: 30n * NS_PER_DAY, every: NS_PER_DAY },
  { until: 180n * NS_PER_DAY, every: 7n * NS_PER_DAY },
];

/**
 * Returns which of a history's Generations have expired at `now`, given
 * when each was superseded, newest first. One expires when the
 * {@link SCHEDULE} doesn't keep it and it isn't among the
 * {@link KEEP_NEWEST}. A deleted file's history all expires
 * {@link DELETED_KEPT_NS} after `deleted`.
 */
export function expired(superseded: readonly bigint[], now: bigint, deleted: bigint | null): boolean[] {
  if (deleted !== null && now - deleted >= DELETED_KEPT_NS) {
    return superseded.map(() => true);
  }
  // The hours, days and weeks a newer Generation falls in, whichever tier
  // kept it, so a bucket that straddles two tiers keeps only its newest.
  const seen = new Set<string>();
  return superseded.map((at, i) => {
    const age = now - at;
    const every = SCHEDULE.find((t) => age < t.until)?.every;
    // Superseded times are after the epoch, so division floors.
    const bucket = (e: bigint): string => `${e.toString()}:${(at / e).toString()}`;
    const scheduled = every !== undefined && (every === 0n || !seen.has(bucket(every)));
    for (const t of SCHEDULE) {
      if (t.every > 0n) {
        seen.add(bucket(t.every));
      }
    }
    return !scheduled && i >= KEEP_NEWEST;
  });
}

/** How much one batch of expiry may do. */
export interface ExpiryLimits {
  /** The most files' histories one batch reads. */
  readonly expiryLineages: number;
  /** The most history rows one batch reads, past the first file's. */
  readonly expiryRows: number;
}

/**
 * Expires the earlier Generations the schedule no longer keeps (see
 * {@link expired}) in the histories after lineage `after`, in lineage
 * order: each goes with its extents. The run then deletes the pages only it
 * named (pages.ts), and the next mark finds its chunks unreferenced. A file is deleted once no file with a name has its
 * lineage, and counts from its delete as {@link depart} recorded it, even
 * while a Handle keeps it open without a name. Its record goes
 * with the last of its history. A file deleted before deletes were
 * recorded counts from when its history's newest Generation was
 * superseded, as a delete captures the file's content then, which dates
 * one emptied before its delete from when it was emptied.
 *
 * The extents of a Generation that's still a file's current one, as for a
 * file a POSIX delete left open, stay.
 *
 * `now` is what the schedule counts from: when the run started. `at` is when
 * this batch runs, which can be days later if the run had to wait, and is
 * what the `changes` log records, as trimming goes by it.
 *
 * @returns how many Generations expired, and the last lineage handled, or
 * `null` once every history is done.
 */
export function expireBatch(
  sql: SqlStorage,
  after: number,
  now: bigint,
  limits: ExpiryLimits,
  at: bigint = now,
): { expired: number; after: number | null } {
  const lineages = sql
    .exec<{ lineage: number }>(
      "SELECT DISTINCT lineage FROM history WHERE lineage > ? ORDER BY lineage LIMIT ?",
      after,
      limits.expiryLineages,
    )
    .toArray();
  let count = 0;
  let rows = 0;
  let last = after;
  for (const { lineage } of lineages) {
    if (rows >= limits.expiryRows) {
      return { expired: count, after: last };
    }
    const history = sql
      .exec<{ ino: number; generation: number; superseded: string }>(
        `SELECT ino, generation, CAST(superseded_ns AS TEXT) AS superseded FROM history WHERE lineage = ?
         ORDER BY superseded_ns DESC, ino DESC, generation DESC`,
        lineage,
      )
      .toArray();
    rows += history.length;
    last = lineage;
    const alive =
      sql
        .exec("SELECT 1 FROM inodes WHERE (ino = ? AND lineage IS NULL) OR lineage = ? LIMIT 1", lineage, lineage)
        .toArray().length > 0;
    const times = history.map((h) => BigInt(h.superseded));
    // A recorded delete counts even while a file it left open without a
    // name still has the history; that file's current pages stay below.
    const recorded = sql
      .exec<{ deleted: string }>("SELECT CAST(deleted_ns AS TEXT) AS deleted FROM departed WHERE lineage = ?", lineage)
      .toArray()[0];
    const deleted = recorded !== undefined ? BigInt(recorded.deleted) : alive ? null : (times[0] ?? null);
    const gone = expired(times, now, deleted);
    // While a file open without a name still holds the history, the record
    // stays, so what its close captures counts from the delete too.
    if (recorded !== undefined && !alive && gone.every(Boolean)) {
      sql.exec("DELETE FROM departed WHERE lineage = ?", lineage);
    }
    for (const [i, expiring] of gone.entries()) {
      const h = history[i];
      if (!expiring || h === undefined) {
        continue;
      }
      sql.exec("DELETE FROM history WHERE lineage = ? AND ino = ? AND generation = ?", lineage, h.ino, h.generation);
      const current = sql.exec("SELECT 1 FROM inodes WHERE ino = ? AND generation = ?", h.ino, h.generation).toArray().length > 0;
      if (!current) {
        removeExtents(sql, h.ino, h.generation);
      }
      count++;
    }
    if (gone.includes(true)) {
      recordHistoryChange(sql, lineage, lineage, at);
    }
  }
  return { expired: count, after: lineages.length < limits.expiryLineages ? null : last };
}

/** Where a file was as it left its name, for {@link depart}. */
export interface Departure {
  readonly ino: number;
  readonly lineage: number;
  /** From the root, one name per level. */
  readonly path: readonly string[];
  /** Who removed its name. */
  readonly by: ChangedBy;
}

/** Returns where file `ino` is, as it's about to leave its name, removed by `by`. */
export function departing(sql: SqlStorage, ino: number, by: ChangedBy): Departure {
  return { ino, lineage: lineageOf(sql, ino), path: pathOf(sql, ino), by };
}

/**
 * Records that the file that was at `departure` is deleted, at `now`, if
 * no file with a name has its history any more and it has some: history
 * already kept, or a file with the history that a Handle keeps without a
 * name, whose content joins the history when the Handle goes (see
 * {@link settle}). A rename that
 * replaces a file records it after the move, as the file renamed onto the
 * name can inherit the history.
 */
export function depart(sql: SqlStorage, departure: Departure | null, now: bigint): void {
  if (departure === null) {
    return;
  }
  const { lineage, ino, path, by } = departure;
  const named =
    sql
      .exec(
        `SELECT 1 FROM inodes i JOIN dirents d ON d.ino = i.ino
         WHERE (i.ino = ? AND i.lineage IS NULL) OR i.lineage = ? LIMIT 1`,
        lineage,
        lineage,
      )
      .toArray().length > 0;
  if (named) {
    return;
  }
  const kept =
    sql
      .exec(
        `SELECT 1 FROM history WHERE lineage = ?
         UNION ALL SELECT 1 FROM inodes WHERE (ino = ? AND lineage IS NULL) OR lineage = ? LIMIT 1`,
        lineage,
        lineage,
        lineage,
      )
      .toArray().length > 0;
  if (!kept) {
    return;
  }
  sql.exec(
    `INSERT OR REPLACE INTO departed (lineage, ino, path, path_key, deleted_ns, principal, device, machine)
     VALUES (?, ?, ?, ?, CAST(? AS INTEGER), ?, ?, ?)`,
    lineage,
    ino,
    path.join("/"),
    pathKey(path),
    now.toString(),
    by.principal,
    by.device,
    by.machine,
  );
}

/**
 * Drops the record of lineage `lineage`'s file being deleted, once the last
 * file holding its history without a name has gone, if that left no history.
 */
export function settle(sql: SqlStorage, lineage: number): void {
  sql.exec(
    `DELETE FROM departed WHERE lineage = ?
       AND NOT EXISTS (SELECT 1 FROM history WHERE lineage = ?)
       AND NOT EXISTS (SELECT 1 FROM inodes WHERE (ino = ? AND lineage IS NULL) OR lineage = ?)`,
    lineage,
    lineage,
    lineage,
    lineage,
  );
}

/**
 * Drops the record of lineage `lineage`'s file being deleted, as a file with
 * a name has its history again.
 *
 * @returns The record as JSON, which only {@link canReinstate} and
 * {@link reinstate} read, or `null` if there was none.
 */
export function returned(sql: SqlStorage, lineage: number): string | null {
  return (
    sql
      .exec<{ record: string }>(
        `DELETE FROM departed WHERE lineage = ?
         RETURNING json_object('lineage', lineage, 'ino', ino, 'path', path, 'path_key', path_key, 'deleted_ns', deleted_ns,
           'principal', principal, 'device', device, 'machine', machine) AS record`,
        lineage,
      )
      .toArray()[0]?.record ?? null
  );
}

/**
 * Whether `record`, from {@link returned}, still says how the history of
 * `lineage` was left, as file `ino` goes: it's that history's, and no other
 * file has added to it since the delete it records, or still can. Content
 * one has added is kept from its own delete, not the earlier one.
 */
export function canReinstate(sql: SqlStorage, record: string, lineage: number, ino: number): boolean {
  return (
    sql
      .exec(
        `SELECT 1 FROM (SELECT ? AS record) WHERE record ->> 'lineage' = ?
           AND NOT EXISTS (SELECT 1 FROM history
                           WHERE lineage = ? AND ino <> record ->> 'ino' AND superseded_ns > record ->> 'deleted_ns')
           AND NOT EXISTS (SELECT 1 FROM inodes
                           WHERE ((ino = ? AND lineage IS NULL) OR lineage = ?) AND ino <> ? AND ino <> record ->> 'ino')`,
        record,
        lineage,
        lineage,
        lineage,
        lineage,
        ino,
      )
      .toArray().length > 0
  );
}

/** Whether the history of `lineage` holds anything, or a file other than `ino` has it and may add to it. */
export function heldBesides(sql: SqlStorage, lineage: number, ino: number): boolean {
  return (
    sql
      .exec(
        `SELECT 1 FROM history WHERE lineage = ?
         UNION ALL SELECT 1 FROM inodes WHERE ((ino = ? AND lineage IS NULL) OR lineage = ?) AND ino <> ? LIMIT 1`,
        lineage,
        lineage,
        lineage,
        ino,
      )
      .toArray().length > 0
  );
}

/**
 * Puts back `record`, which {@link canReinstate} accepted, as file `ino`,
 * which took over its history with its name, has gone without being saved.
 * It's put in place of a record of the delete of `ino`. Nothing is put back if a
 * file with a name still has the history, another file's delete is recorded
 * since, or there's no history left and no file to add any.
 */
export function reinstate(sql: SqlStorage, record: string, ino: number): void {
  sql.exec(
    `INSERT OR REPLACE INTO departed (lineage, ino, path, path_key, deleted_ns, principal, device, machine)
     SELECT r.lineage, record ->> 'ino', record ->> 'path', record ->> 'path_key', record ->> 'deleted_ns',
       record ->> 'principal', record ->> 'device', record ->> 'machine'
     FROM (SELECT ?1 AS record, ?1 ->> 'lineage' AS lineage) r
     WHERE NOT EXISTS (SELECT 1 FROM departed o WHERE o.lineage = r.lineage AND o.ino <> ?2)
       AND NOT EXISTS (SELECT 1 FROM inodes i JOIN dirents d ON d.ino = i.ino
                       WHERE (i.ino = r.lineage AND i.lineage IS NULL) OR i.lineage = r.lineage)
       AND (EXISTS (SELECT 1 FROM history h WHERE h.lineage = r.lineage)
         OR EXISTS (SELECT 1 FROM inodes i WHERE (i.ino = r.lineage AND i.lineage IS NULL) OR i.lineage = r.lineage))`,
    record,
    ino,
  );
}

/** A deleted file's history, as {@link deletedHistory} finds it. */
export interface DeletedHistory {
  readonly lineage: number;
  /** The path the file had, as name keys joined by "/". */
  readonly pathKey: string;
}

/**
 * Returns the history of the deleted file whose last ID was `ino`, or
 * `null` if no deleted file had it.
 */
export function deletedHistory(sql: SqlStorage, ino: number): DeletedHistory | null {
  const row = sql
    .exec<{ lineage: number; path_key: string }>("SELECT lineage, path_key FROM departed WHERE ino = ?", ino)
    .toArray()[0];
  return row === undefined ? null : { lineage: row.lineage, pathKey: row.path_key };
}

/**
 * Returns the lineage of the file `ino` that left a name in the last
 * {@link TUNNEL_KEPT_NS}, as the `tunnels` table records, once no file has that ID,
 * or `null` if none did. A deleted file whose record went as a file took
 * its name, by tunneling, is found here, though it had no content of its own.
 * It reads the whole table, as {@link wasLastAt} does: only a restore, or a
 * listing of a history, by a deleted file's last ID gets here, and an index
 * by ID would cost two rows written for every name left.
 */
export function tunneledFrom(sql: SqlStorage, ino: number): number | null {
  if (sql.exec("SELECT 1 FROM inodes WHERE ino = ?", ino).toArray().length > 0) {
    return null;
  }
  const row = sql.exec<{ lineage: number }>("SELECT lineage FROM tunnels WHERE ino = ? LIMIT 1", ino).toArray()[0];
  return row === undefined ? null : joinedInto(sql, row.lineage);
}

/**
 * Whether `name` in folder `parent` is where file `ino`, which has lost its
 * name, last had one: the newer of what its newest named Generation in the
 * history of `lineage` and the `tunnels` table record. Neither is enough alone, as a
 * file emptied before its delete has no Generation captured by it, and
 * another file leaving the same name replaces the `tunnels` row. A folder is
 * compared by its ID, so one that has moved since still counts.
 */
export function wasLastAt(sql: SqlStorage, ino: number, lineage: number, parent: number, name: string): boolean {
  const last = sql
    .exec<{ parent: number | null; name_key: string | null; name: string | null }>(
      `SELECT parent, name_key, name FROM (
         SELECT * FROM (SELECT parent, NULL AS name_key, name, superseded_ns AS at_ns, 1 AS captured
                        FROM history WHERE lineage = ? AND ino = ? AND name IS NOT NULL
                        ORDER BY generation DESC LIMIT 1)
         UNION ALL
         SELECT parent, name_key, NULL, left_ns, 0 FROM tunnels WHERE ino = ?
       ) ORDER BY at_ns DESC, captured DESC LIMIT 1`,
      lineage,
      ino,
      ino,
    )
    .toArray()[0];
  return last?.parent === parent && (last.name_key ?? nameKey(last.name ?? "")) === nameKey(name);
}

/**
 * Returns the lineage whose history keeps Generations of file `ino`, once
 * no file has that ID, or `null` while one does or if no history keeps
 * any. A file's Generations are all in one history. Without an index by
 * file, it reads the whole history to find none, so it's only for an ID
 * that neither a file nor a deleted file's record has.
 */
export function historyHolding(sql: SqlStorage, ino: number): number | null {
  if (sql.exec("SELECT 1 FROM inodes WHERE ino = ?", ino).toArray().length > 0) {
    return null;
  }
  return (
    sql.exec<{ lineage: number }>("SELECT lineage FROM history WHERE ino = ? LIMIT 1", ino).toArray()[0]?.lineage ?? null
  );
}

/**
 * Returns the path, as name keys joined by "/", that the deleted file with
 * lineage `lineage` had, or `null` if no file with that history is deleted.
 */
export function deletedPathKey(sql: SqlStorage, lineage: number): string | null {
  return (
    sql.exec<{ path_key: string }>("SELECT path_key FROM departed WHERE lineage = ?", lineage).toArray()[0]?.path_key ??
    null
  );
}

/** What a deleted folder is recorded with. */
export interface FolderRecord {
  /** Its ID, which no other folder or file ever has. */
  readonly id: number;
  /** From the root, one name per level. */
  readonly path: readonly string[];
  readonly attributes: number;
  readonly createdNs: bigint;
  /** When a name in it last changed, or a client set it: the delete of what it held moved it. */
  readonly writtenNs: bigint;
  /** On the object's clock. */
  readonly deletedNs: bigint;
  readonly deletedBy: ChangedBy;
}

/** Selects a {@link FolderRecord}'s columns, from `departed_folders`. */
const FOLDER_COLUMNS = `ino, path, win_attrs, CAST(btime_ns AS TEXT) AS btime, CAST(mtime_ns AS TEXT) AS mtime,
  CAST(deleted_ns AS TEXT) AS deleted, principal, device, machine`;

/** A row of {@link FOLDER_COLUMNS}. */
interface FolderRow extends Record<string, SqlStorageValue> {
  ino: number;
  path: string;
  win_attrs: number;
  btime: string;
  mtime: string;
  deleted: string;
  principal: string | null;
  device: string | null;
  machine: string | null;
}

function toFolderRecord(row: FolderRow): FolderRecord {
  return {
    id: row.ino,
    path: row.path.split("/"),
    attributes: row.win_attrs,
    createdNs: BigInt(row.btime),
    writtenNs: BigInt(row.mtime),
    deletedNs: BigInt(row.deleted),
    deletedBy: byOf(row),
  };
}

/** Records a folder being deleted, in place of any recorded at its path before. */
export function departFolder(sql: SqlStorage, folder: FolderRecord): void {
  const key = pathKey(folder.path);
  const earlier = sql.exec<{ ino: number }>("SELECT ino FROM departed_folders WHERE path_key = ?", key).toArray()[0];
  if (earlier !== undefined) {
    recordFolderRecordGone(sql, earlier.ino, folder.deletedNs);
  }
  sql.exec(
    `INSERT OR REPLACE INTO departed_folders
       (path_key, ino, path, win_attrs, btime_ns, mtime_ns, deleted_ns, principal, device, machine)
     VALUES (?, ?, ?, ?, CAST(? AS INTEGER), CAST(? AS INTEGER), CAST(? AS INTEGER), ?, ?, ?)`,
    key,
    folder.id,
    folder.path.join("/"),
    folder.attributes,
    folder.createdNs.toString(),
    folder.writtenNs.toString(),
    folder.deletedNs.toString(),
    folder.deletedBy.principal,
    folder.deletedBy.device,
    folder.deletedBy.machine,
  );
}

/** Returns the record of the folder last deleted at `path`, or `null` if there's none. */
export function folderDeletedAt(sql: SqlStorage, path: readonly string[]): FolderRecord | null {
  const row = sql.exec<FolderRow>(`SELECT ${FOLDER_COLUMNS} FROM departed_folders WHERE path_key = ?`, pathKey(path)).toArray()[0];
  return row === undefined ? null : toFolderRecord(row);
}

/**
 * Returns the records of the deleted folders that had the IDs `ids`, by ID,
 * leaving out those with none. It reads every record, once.
 */
export function deletedFolders(sql: SqlStorage, ids: readonly number[]): Map<number, FolderRecord> {
  return new Map(
    sql
      .exec<FolderRow>(`SELECT ${FOLDER_COLUMNS} FROM departed_folders WHERE ino IN (SELECT value FROM json_each(?))`, JSON.stringify(ids))
      .toArray()
      .map((row) => [row.ino, toFolderRecord(row)]),
  );
}

/** Returns the records of the deleted folders with an ID above `after`, in order. It reads every record. */
export function* foldersAfter(sql: SqlStorage, after: number): Generator<FolderRecord> {
  for (const row of sql.exec<FolderRow>(`SELECT ${FOLDER_COLUMNS} FROM departed_folders WHERE ino > ? ORDER BY ino`, after)) {
    yield toFolderRecord(row);
  }
}

/** Drops the record of a deleted folder that's made again at its path, at `now`. */
export function folderReturned(sql: SqlStorage, folder: FolderRecord, now: bigint): void {
  sql.exec("DELETE FROM departed_folders WHERE path_key = ?", pathKey(folder.path));
  recordFolderRecordGone(sql, folder.id, now);
}

/**
 * Removes up to `limit` of the records of folders deleted
 * {@link DELETED_KEPT_NS} or longer before `started`, when the garbage
 * collection run did. `now` is what the `changes` log records.
 *
 * @returns How many it removed.
 */
export function expireFolders(sql: SqlStorage, started: bigint, limit: number, now: bigint): number {
  const gone = sql
    .exec<{ ino: number }>(
      `DELETE FROM departed_folders WHERE path_key IN
         (SELECT path_key FROM departed_folders WHERE deleted_ns <= CAST(? AS INTEGER) LIMIT ?)
       RETURNING ino`,
      (started - DELETED_KEPT_NS).toString(),
      limit,
    )
    .toArray();
  for (const { ino } of gone) {
    recordFolderRecordGone(sql, ino, now);
  }
  return gone.length;
}

/** A deleted file, as {@link listDeleted} returns it. */
export interface DeletedFile {
  readonly kind: "file";
  /** Its last ID. */
  readonly id: number;
  /** From the root, one name per level. */
  readonly path: readonly string[];
  /** On the object's clock. */
  readonly deletedNs: bigint;
  /** Who deleted it. */
  readonly deletedBy: ChangedBy;
  /** The newest Generation its history keeps. */
  readonly newest: HistoricGeneration;
}

/** A deleted folder, as {@link listDeleted} returns it. */
export interface DeletedFolder extends FolderRecord {
  readonly kind: "folder";
}

/** What {@link listDeleted} lists. */
export type Deleted = DeletedFile | DeletedFolder;

/** Where a page of {@link listDeleted} starts. */
export interface DeletedPage {
  /** From the root, one name per level; empty for the whole Volume. */
  readonly prefix: readonly string[];
  readonly limit: number;
  /** The last file or folder of the previous page, or `null` for the first. */
  readonly after: { readonly deletedNs: bigint; readonly id: number } | null;
  /** Whether to list deleted folders among the files. */
  readonly folders: boolean;
}

/**
 * Returns a page of the deleted files at or under path `prefix`, and of the
 * deleted folders if the page has them, newest first by when each was
 * deleted, then by ID, and whether more follow.
 * It reads every record of a delete, which is cheaper than an index by time
 * would be to write.
 */
export function listDeleted(sql: SqlStorage, page: DeletedPage): { files: Deleted[]; more: boolean } {
  const conditions: string[] = [];
  const params: (string | number)[] = [];
  if (page.prefix.length > 0) {
    const key = pathKey(page.prefix);
    // "0" follows "/", so the range holds every path below the prefix.
    conditions.push("(path_key = ? OR (path_key > ? AND path_key < ?))");
    params.push(key, `${key}/`, `${key}0`);
  }
  if (page.after !== null) {
    const after = page.after.deletedNs.toString();
    conditions.push("(deleted_ns < CAST(? AS INTEGER) OR (deleted_ns = CAST(? AS INTEGER) AND ino < ?))");
    params.push(after, after, page.after.id);
  }
  // The two tables' rows are put in order together, so a page ends at the
  // same place whichever of them its last row is from. An ID is only ever
  // one file's or folder's, so no two rows compare equal.
  const where = (first: string): string => [first, ...conditions].join(" AND ");
  // A record without history yet, for a file a Handle keeps open, isn't listed.
  const files = `SELECT lineage, ino, path, 0 AS win_attrs, '0' AS btime, '0' AS mtime, deleted_ns, principal, device, machine FROM departed
    WHERE ${where("EXISTS (SELECT 1 FROM history h WHERE h.lineage = departed.lineage)")}`;
  const folders = `UNION ALL SELECT NULL, ino, path, win_attrs, CAST(btime_ns AS TEXT), CAST(mtime_ns AS TEXT), deleted_ns, principal, device, machine
    FROM departed_folders WHERE ${where("TRUE")}`;
  const rows = sql
    .exec<FolderRow & { lineage: number | null }>(
      `SELECT lineage, ino, path, win_attrs, btime, mtime, CAST(deleted_ns AS TEXT) AS deleted, principal, device, machine
       FROM (${files} ${page.folders ? folders : ""})
       ORDER BY deleted_ns DESC, ino DESC LIMIT ?`,
      ...params,
      ...(page.folders ? params : []),
      page.limit + 1,
    )
    .toArray();
  const listed: Deleted[] = [];
  for (const row of rows.slice(0, page.limit)) {
    if (row.lineage === null) {
      listed.push({ kind: "folder", ...toFolderRecord(row) });
      continue;
    }
    const newest = listGenerations(sql, row.lineage, 1)[0];
    if (newest !== undefined) {
      listed.push({
        kind: "file",
        id: row.ino,
        path: row.path.split("/"),
        deletedNs: BigInt(row.deleted),
        deletedBy: byOf(row),
        newest,
      });
    }
  }
  return { files: listed, more: rows.length > page.limit };
}

/** Returns the path of the file or folder `ino` from the root, one name per level. */
export function pathOf(sql: SqlStorage, ino: number): string[] {
  return sql
    .exec<{ name: string }>(
      `WITH RECURSIVE up(ino, parent, name, depth) AS (
         SELECT ino, parent, name, 0 FROM dirents WHERE ino = ?
         UNION ALL
         SELECT d.ino, d.parent, d.name, up.depth + 1 FROM dirents d JOIN up ON d.ino = up.parent
       )
       SELECT name FROM up ORDER BY depth DESC`,
      ino,
    )
    .toArray()
    .map((row) => row.name);
}

/** A path's names as their keys (ADR 0011), joined by "/", which no name can hold. */
export function pathKey(path: readonly string[]): string {
  return path.map(nameKey).join("/");
}
