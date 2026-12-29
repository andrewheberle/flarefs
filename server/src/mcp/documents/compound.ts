/**
 * Reads the names of the top-level streams in a compound file, the container of the
 * older Office formats (.doc, .xls, .ppt), and of new ones protected by a
 * password. Only the directory is read: never a stream's content.
 */

const FREE = 0xffffffff;
const END_OF_CHAIN = 0xfffffffe;

/** The most directory sectors followed, far more than an Office file has. */
const MAX_DIRECTORY_SECTORS = 4096;

/** An entry of the directory that names no other. */
const NO_ENTRY = 0xffffffff;
/** The type of an entry that's a stream, rather than a storage, which holds entries of its own. */
const STREAM = 2;

/** An entry of the directory. Those of one storage are a binary tree, which `child` of the storage's own entry leads to. */
interface DirectoryEntry {
  readonly name: string;
  readonly type: number;
  readonly left: number;
  readonly right: number;
  readonly child: number;
}

/**
 * The names of the streams at the top level of `bytes`, a whole compound
 * file: not those of a document embedded in it, which are in a storage.
 *
 * @returns the names, or `null` if the file is too damaged to read them.
 */
export function compoundStreams(bytes: Uint8Array): string[] | null {
  if (bytes.length < 512) {
    return null;
  }
  const view = new DataView(bytes.buffer, bytes.byteOffset, bytes.byteLength);
  const shift = view.getUint16(0x1e, true);
  if (shift !== 9 && shift !== 12) {
    return null;
  }
  const sectorSize = 1 << shift;
  const sectorAt = (sector: number): number => (sector + 1) * sectorSize;
  // The whole sectors after the header, which takes the first sector's place.
  const sectors = Math.floor(bytes.length / sectorSize) - 1;
  // The FAT's own sectors: the first 109 are listed in the header, and the
  // rest in a chain of DIFAT sectors.
  const fatSectors: number[] = [];
  const fatCount = view.getUint32(0x2c, true);
  for (let i = 0; i < 109 && fatSectors.length < fatCount; i++) {
    fatSectors.push(view.getUint32(0x4c + i * 4, true));
  }
  let difat = view.getUint32(0x44, true);
  for (let hops = 0; difat !== END_OF_CHAIN && difat !== FREE && fatSectors.length < fatCount; hops++) {
    if (difat >= sectors || hops > sectors) {
      return null;
    }
    const at = sectorAt(difat);
    const per = sectorSize / 4 - 1;
    for (let i = 0; i < per && fatSectors.length < fatCount; i++) {
      fatSectors.push(view.getUint32(at + i * 4, true));
    }
    difat = view.getUint32(at + per * 4, true);
  }
  const next = (sector: number): number | null => {
    const per = sectorSize / 4;
    const fat = fatSectors[Math.floor(sector / per)];
    if (fat === undefined || fat >= sectors) {
      return null;
    }
    return view.getUint32(sectorAt(fat) + (sector % per) * 4, true);
  };
  // By their place in the directory, with `null` for one that isn't used.
  const entries: (DirectoryEntry | null)[] = [];
  let sector = view.getUint32(0x30, true);
  for (let hops = 0; sector !== END_OF_CHAIN; hops++) {
    if (sector >= sectors || hops >= MAX_DIRECTORY_SECTORS) {
      return null;
    }
    const at = sectorAt(sector);
    for (let entry = at; entry + 128 <= at + sectorSize; entry += 128) {
      const length = view.getUint16(entry + 0x40, true);
      const type = bytes[entry + 0x42] ?? 0;
      if (type === 0 || length < 2 || length > 64) {
        entries.push(null);
        continue;
      }
      let name = "";
      for (let i = 0; i < length / 2 - 1; i++) {
        name += String.fromCharCode(view.getUint16(entry + i * 2, true));
      }
      entries.push({
        name,
        type,
        left: view.getUint32(entry + 0x44, true),
        right: view.getUint32(entry + 0x48, true),
        child: view.getUint32(entry + 0x4c, true),
      });
    }
    const following = next(sector);
    if (following === null) {
      return null;
    }
    sector = following;
  }
  return topLevelStreams(entries);
}

/** The names of the streams in the root storage, the first of `entries`, or `null` if the entries' links are damaged. */
function topLevelStreams(entries: readonly (DirectoryEntry | null)[]): string[] | null {
  const names: string[] = [];
  const seen = new Set<number>();
  const waiting = [entries[0]?.child ?? NO_ENTRY];
  for (let index = waiting.pop(); index !== undefined; index = waiting.pop()) {
    if (index === NO_ENTRY) {
      continue;
    }
    const entry = entries[index];
    if (entry === undefined || entry === null || seen.has(index)) {
      return null;
    }
    seen.add(index);
    if (entry.type === STREAM) {
      names.push(entry.name);
    }
    waiting.push(entry.left, entry.right);
  }
  return names;
}
