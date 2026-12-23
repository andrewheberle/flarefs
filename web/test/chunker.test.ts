import { readFileSync } from "node:fs";
import { describe, expect, it } from "vitest";
import { chunk } from "../src/chunker";
import { hex } from "../src/hex";

/** Content, as the recipe to make it, and the chunks the Go client's chunker cuts it into. */
interface Vector {
  readonly name: string;
  readonly seed: number;
  readonly mask: number;
  readonly size: number;
  readonly chunks: readonly { readonly length: number; readonly sha256: string }[];
}

/** The cases the Go chunker's own test checks too (client/internal/work/chunk_vectors_test.go). */
function vectors(): Vector[] {
  const text = readFileSync(new URL("../../client/internal/work/testdata/chunks.json", import.meta.url), "utf8");
  // Written by the Go test, from a struct of this shape.
  return (JSON.parse(text) as { cases: Vector[] }).cases;
}

/** Makes a case's content: the top byte of each step of xorshift32, masked. */
function contentOf({ seed, mask, size }: Vector): Uint8Array<ArrayBuffer> {
  const bytes = new Uint8Array(size);
  let x = seed;
  for (let i = 0; i < size; i++) {
    x ^= x << 13;
    x ^= x >>> 17;
    x ^= x << 5;
    bytes[i] = (x >>> 24) & mask;
  }
  return bytes;
}

describe("chunk", () => {
  it.each(vectors())("cuts what the Go chunker does: $name", async (vector) => {
    const chunks = [];
    let offset = 0;
    for await (const piece of chunk(new Blob([contentOf(vector)]))) {
      expect(piece.offset).toBe(offset);
      offset += piece.length;
      chunks.push({ length: piece.length, sha256: hex(piece.hash) });
    }
    expect(chunks).toEqual(vector.chunks);
  });
});
