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
