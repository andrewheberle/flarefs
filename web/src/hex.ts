/** Writes `bytes` as lowercase hex, as a chunk's URL names it. */
export function hex(bytes: Uint8Array): string {
  return Array.from(bytes, (b) => b.toString(16).padStart(2, "0")).join("");
}
