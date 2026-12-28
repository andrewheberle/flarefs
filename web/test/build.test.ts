import { mkdtempSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { afterEach, beforeEach, describe, expect, it } from "vitest";
import { build } from "vite";

let outDir = "";

beforeEach(() => {
  outDir = mkdtempSync(join(tmpdir(), "flarefs-web-build-"));
});

afterEach(() => {
  rmSync(outDir, { recursive: true });
});

describe("the build", () => {
  it("refuses to leave a source map in what's deployed", async () => {
    await expect(build({ logLevel: "silent", build: { outDir, emptyOutDir: true, sourcemap: true } })).rejects.toThrow(
      /source maps mustn't be deployed: .*\.js\.map/,
    );
  }, 60_000);

  it("makes no source map by itself", async () => {
    await expect(build({ logLevel: "silent", build: { outDir, emptyOutDir: true } })).resolves.toBeDefined();
  }, 60_000);
});
