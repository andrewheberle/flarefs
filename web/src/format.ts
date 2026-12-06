const UNITS = ["B", "KB", "MB", "GB", "TB"];

/** A file's size for display, in units of 1,024 bytes as file managers show it. */
export function formatSize(bytes: bigint): string {
  let value = Number(bytes);
  let unit = 0;
  while (value >= 1024 && unit < UNITS.length - 1) {
    value /= 1024;
    unit++;
  }
  const digits = unit === 0 || value >= 10 ? 0 : 1;
  return `${value.toFixed(digits)} ${UNITS[unit] ?? "B"}`;
}

const dates = new Intl.DateTimeFormat(undefined, { dateStyle: "medium", timeStyle: "short" });

/** A time in nanoseconds since the Unix epoch, for display in the user's locale. */
export function formatTime(ns: bigint): string {
  return dates.format(new Date(Number(ns / 1_000_000n)));
}
