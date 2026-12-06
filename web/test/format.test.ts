import { describe, expect, it } from "vitest";
import { formatSize } from "../src/format";

describe("formatSize", () => {
  it.each([
    { bytes: 0n, want: "0 B" },
    { bytes: 1023n, want: "1023 B" },
    { bytes: 1024n, want: "1.0 KB" },
    { bytes: 1536n, want: "1.5 KB" },
    { bytes: 10n * 1024n, want: "10 KB" },
    { bytes: 5n * 1024n ** 3n, want: "5.0 GB" },
    { bytes: 2048n * 1024n ** 4n, want: "2048 TB" },
  ])("shows $bytes bytes as $want", ({ bytes, want }) => {
    expect(formatSize(bytes)).toBe(want);
  });
});
