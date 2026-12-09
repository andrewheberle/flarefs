import { nameKey } from "./names";

/**
 * Generation history (ADR 0022): a file's earlier Generations, captured
 * whenever its content is replaced, and kept with their extent pages. Like
 * volume.ts, the SQL here runs inside the caller's transaction.
 *
 * History follows the name in its folder rather than the file's ID, since
 * Office's saves remove the file that held the previous content. A file's
 * history belongs to its lineage: the ID of the file that started it. A
 * rename keeps a file's lineage, and a file that takes a name within
 * {@link TUNNEL_NS} of another file leaving it inherits that file's lineage,
 * as NTFS tunnels a file's creation time. A deleted file's history stays,
 * under its lineage and with the name it had, for retention to expire.
 *
 * An empty Generation is never captured: it holds no content, and the one
 * an overwrite at Open or a create makes is never content anyone saved.
 */

/** How long after a file leaves a name another taking it inherits its history: 15 seconds, as NTFS's tunneling. */
export const TUNNEL_NS = 15n * 1_000_000_000n;

/**
 * Captures file `ino`'s current Generation in its history, as superseded
 * at `now`, unless it's empty or already captured. Its extent pages stay
 * where they are, and garbage collection's mark reads them with the rest.
 */
export function capture(sql: SqlStorage, ino: number, now: bigint): void {
  // A file with no name, which a POSIX delete or a replacing rename left
  // open, is recorded under the name its own last entry had, not that of
  // another file sharing its lineage.
  sql.exec(
    `INSERT OR IGNORE INTO history
       (lineage, ino, generation, size, btime_ns, mtime_ns, ctime_ns, superseded_ns, machine, parent, name)
     SELECT l.lineage, i.ino, i.generation, i.size, i.btime_ns, i.mtime_ns, i.ctime_ns, CAST(? AS INTEGER),
       i.machine,
       COALESCE(d.parent, (SELECT h.parent FROM history h WHERE h.lineage = l.lineage AND h.ino = i.ino
                           ORDER BY h.superseded_ns DESC LIMIT 1)),
       COALESCE(d.name, (SELECT h.name FROM history h WHERE h.lineage = l.lineage AND h.ino = i.ino
                         ORDER BY h.superseded_ns DESC LIMIT 1))
     FROM inodes i
     CROSS JOIN (SELECT COALESCE(lineage, ino) AS lineage FROM inodes WHERE ino = ?) l
     LEFT JOIN dirents d ON d.ino = i.ino
     WHERE i.ino = ? AND i.type = 1 AND i.size > 0`,
    now.toString(),
    ino,
    ino,
  );
}

/**
 * Records that file `ino` left `name` in folder `parent` at `now`, so a file
 * taking the name in the next {@link TUNNEL_NS} inherits its history. Drops
 * the records that have expired, so the table holds only the last few
 * seconds' departures.
 */
export function leave(sql: SqlStorage, ino: number, parent: number, name: string, now: bigint): void {
  sql.exec("DELETE FROM tunnels WHERE left_ns < CAST(? AS INTEGER)", (now - TUNNEL_NS).toString());
  sql.exec(
    `INSERT OR REPLACE INTO tunnels (parent, name_key, lineage, left_ns)
     SELECT ?, ?, COALESCE(lineage, ino), CAST(? AS INTEGER) FROM inodes WHERE ino = ?`,
    parent,
    nameKey(name),
    now.toString(),
    ino,
  );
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
  return row?.lineage ?? null;
}

/**
 * Gives file `ino`, which has just taken `name` in folder `parent`, the
 * history of a file that left the name within {@link TUNNEL_NS}, if one did.
 * The file's own history joins it, and so do the records of departures that
 * still point at that history. If another file shares the history, only the
 * Generations `ino` itself made go, and the rest stay with that file.
 */
export function arrive(sql: SqlStorage, ino: number, parent: number, name: string, now: bigint): void {
  const inherited = tunneled(sql, parent, name, now);
  if (inherited === null) {
    return;
  }
  const own = lineageOf(sql, ino);
  if (own === inherited) {
    return;
  }
  sql.exec("UPDATE inodes SET lineage = ? WHERE ino = ?", inherited, ino);
  const shared = sql
    .exec("SELECT 1 FROM inodes WHERE (ino = ? OR lineage = ?) AND ino <> ? LIMIT 1", own, own, ino)
    .toArray().length > 0;
  if (shared) {
    sql.exec("UPDATE history SET lineage = ? WHERE lineage = ? AND ino = ?", inherited, own, ino);
    return;
  }
  sql.exec("UPDATE history SET lineage = ? WHERE lineage = ?", inherited, own);
  // A name this file left moments ago, as it did this one, keeps leading to its history.
  sql.exec("UPDATE tunnels SET lineage = ? WHERE lineage = ?", inherited, own);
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
  /** The machine whose Session committed it, or `null` where that isn't known. */
  readonly machine: string | null;
  /** The name the file had when it was superseded, or "" if it had none. */
  readonly name: string;
}

/**
 * Returns the Generations file `ino`'s history keeps, newest first by when
 * each was superseded. The caller has checked that `ino` is a file.
 */
export function listGenerations(sql: SqlStorage, ino: number): HistoricGeneration[] {
  return sql
    .exec<{
      ino: number;
      generation: number;
      size: number;
      btime: string;
      mtime: string;
      ctime: string;
      superseded: string;
      machine: string | null;
      name: string | null;
    }>(
      `SELECT ino, generation, size, CAST(btime_ns AS TEXT) AS btime, CAST(mtime_ns AS TEXT) AS mtime,
         CAST(ctime_ns AS TEXT) AS ctime, CAST(superseded_ns AS TEXT) AS superseded, machine, name
       FROM history WHERE lineage = ?
       ORDER BY superseded_ns DESC, ino DESC, generation DESC`,
      lineageOf(sql, ino),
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
      machine: row.machine,
      name: row.name ?? "",
    }));
}

/**
 * Returns the size of Generation `generation` of file `from`, if file
 * `ino`'s history keeps it, or `null` if it doesn't.
 */
export function keptGeneration(sql: SqlStorage, ino: number, from: number, generation: number): { size: number } | null {
  return (
    sql
      .exec<{ size: number }>(
        "SELECT size FROM history WHERE lineage = ? AND ino = ? AND generation = ?",
        lineageOf(sql, ino),
        from,
        generation,
      )
      .toArray()[0] ?? null
  );
}

const NS_PER_HOUR = 60n * 60n * 1_000_000_000n;
const NS_PER_DAY = 24n * NS_PER_HOUR;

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
  { until: 7n * NS_PER_DAY, every: NS_PER_HOUR },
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
 * order: each goes with its extent pages, whose chunks the next mark then
 * finds unreferenced. A file is deleted when no file has its lineage, and
 * its history's newest Generation was superseded by the delete, as a
 * delete captures the file's content then. A file emptied before its
 * delete counts from when it was emptied.
 *
 * The pages of a Generation that's still a file's current one, as for a
 * file a POSIX delete left open, stay.
 *
 * @returns how many Generations expired, and the last lineage handled, or
 * `null` once every history is done.
 */
export function expireBatch(
  sql: SqlStorage,
  after: number,
  now: bigint,
  limits: ExpiryLimits,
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
    const deleted = alive ? null : (times[0] ?? null);
    for (const [i, gone] of expired(times, now, deleted).entries()) {
      const h = history[i];
      if (!gone || h === undefined) {
        continue;
      }
      sql.exec("DELETE FROM history WHERE lineage = ? AND ino = ? AND generation = ?", lineage, h.ino, h.generation);
      sql.exec(
        `DELETE FROM extent_pages WHERE ino = ? AND generation = ?
           AND NOT EXISTS (SELECT 1 FROM inodes WHERE ino = ? AND generation = ?)`,
        h.ino,
        h.generation,
        h.ino,
        h.generation,
      );
      count++;
    }
  }
  return { expired: count, after: lineages.length < limits.expiryLineages ? null : last };
}
