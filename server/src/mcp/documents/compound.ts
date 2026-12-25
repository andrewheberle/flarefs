/**
 * Reads the names of the streams in a compound file, the container of the
 * older Office formats (.doc, .xls, .ppt), and of new ones protected by a
 * password. Only the directory is read: never a stream's content.
 */

const FREE = 0xffffffff;
const END_OF_CHAIN = 0xfffffffe;

/** The most directory sectors followed, far more than an Office file has. */
const MAX_DIRECTORY_SECTORS = 4096;

/**
 * The names of the entries in `bytes`' directory, a whole compound file.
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
  const names: string[] = [];
  let sector = view.getUint32(0x30, true);
  for (let hops = 0; sector !== END_OF_CHAIN; hops++) {
    if (sector >= sectors || hops >= MAX_DIRECTORY_SECTORS) {
      return null;
    }
    const at = sectorAt(sector);
    for (let entry = at; entry + 128 <= at + sectorSize; entry += 128) {
      const length = view.getUint16(entry + 0x40, true);
      const type = bytes[entry + 0x42];
      if (type === 0 || length < 2 || length > 64) {
        continue;
      }
      let name = "";
      for (let i = 0; i < length / 2 - 1; i++) {
        name += String.fromCharCode(view.getUint16(entry + i * 2, true));
      }
      names.push(name);
    }
    const following = next(sector);
    if (following === null) {
      return null;
    }
    sector = following;
  }
  return names;
}
