import { describe, expect, it } from "vitest";
import { decodeText, formatSize, sniff } from "../src/mcp/content";
import { imageSize } from "../src/mcp/image";

const utf8 = (s: string): Uint8Array => new TextEncoder().encode(s);

/** `s` in UTF-16, little-endian unless `be`, after a byte order mark. */
function utf16(s: string, be = false): Uint8Array {
  const codes = [0xfeff];
  for (let i = 0; i < s.length; i++) {
    codes.push(s.charCodeAt(i));
  }
  return new Uint8Array(codes.flatMap((u) => (be ? [u >> 8, u & 0xff] : [u & 0xff, u >> 8])));
}

describe("sniffing a file's type", () => {
  it.each([
    { name: "PNG", head: [0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a, 0], want: { kind: "image", type: "image/png" } },
    { name: "JPEG", head: [0xff, 0xd8, 0xff, 0xe0], want: { kind: "image", type: "image/jpeg" } },
    { name: "GIF", head: [...utf8("GIF89a")], want: { kind: "image", type: "image/gif" } },
    { name: "WebP", head: [...utf8("RIFF"), 0, 0, 0, 0, ...utf8("WEBP")], want: { kind: "image", type: "image/webp" } },
    { name: "a RIFF that isn't WebP", head: [...utf8("RIFF"), 0, 0, 0, 0, ...utf8("WAVE")], want: { kind: "maybe-text", encoding: "utf-8" } },
    { name: "PDF", head: [...utf8("%PDF-1.7")], want: { kind: "binary", type: "application/pdf" } },
    { name: "an Office document", head: [0x50, 0x4b, 0x03, 0x04, 0x14], want: { kind: "binary", type: "application/zip" } },
    { name: "text", head: [...utf8("hello")], want: { kind: "maybe-text", encoding: "utf-8" } },
    { name: "text that starts like a DOS executable", head: [...utf8("MZ notes")], want: { kind: "maybe-text", encoding: "utf-8" } },
    { name: "little-endian UTF-16", head: [...utf16("hello")], want: { kind: "maybe-text", encoding: "utf-16le" } },
    { name: "big-endian UTF-16", head: [...utf16("hello", true)], want: { kind: "maybe-text", encoding: "utf-16be" } },
  ])("tells $name", ({ head, want }) => {
    expect(sniff(new Uint8Array(head))).toEqual(want);
  });
});

/** A JPEG segment: its marker, its length and `data`. */
function segment(marker: number, data: readonly number[]): number[] {
  return [0xff, marker, (data.length + 2) >> 8, (data.length + 2) & 0xff, ...data];
}

/** A JPEG frame header's data, of 300 by 200 pixels in 3 components. */
const FRAME = [8, 0, 200, 300 >> 8, 300 & 0xff, 3, 1, 0x22, 0, 2, 0x11, 1, 3, 0x11, 1];

describe("reading an image's size", () => {
  // The first bytes of images of 300 by 200 pixels ImageMagick wrote.
  it.each([
    { name: "a PNG", type: "image/png", head: "iVBORw0KGgoAAAANSUhEUgAAASwAAADIAQMAAABoEU4WAAAAA1BMVEX/AAAZ4gk3" },
    { name: "a GIF with a palette and an extension", type: "image/gif", head: "R0lGODlhLAHIAPAAAP8AAAAAACH5BAAAAAAALAAAAAAsAcgAAAL/hI+py+0Po5y0" },
    { name: "a lossy WebP", type: "image/webp", head: "UklGRt4AAABXRUJQVlA4INIAAACwEACdASosAcgAP5nM42s5Mi6pICgDIDMJaW7h" },
    { name: "a lossless WebP", type: "image/webp", head: "UklGRiQAAABXRUJQVlA4TBcAAAAvK8ExAAcQ/Y/+BwAU6f9/iuh/6v/XAAA=" },
    { name: "an extended WebP", type: "image/webp", head: "UklGRgoBAABXRUJQVlA4WAoAAAAQAAAAKwEAxwAAQUxQSBIAAAABB1DAiAgAKNL/" },
  ] as const)("reads $name, and refuses it cut short", ({ type, head }) => {
    const bytes = Uint8Array.fromBase64(head);
    expect(imageSize(bytes, type)).toEqual({ width: 300, height: 200 });
    expect(imageSize(bytes.subarray(0, 20), type)).toBeNull();
  });

  it.each([
    { name: "progressive", bytes: [0xff, 0xd8, ...segment(0xc2, FRAME)] },
    // A thumbnail in the camera's details has a frame header of its own.
    { name: "with a thumbnail first", bytes: [0xff, 0xd8, ...segment(0xe1, [0xff, 0xd8, ...segment(0xc0, [8, 0, 1, 0, 1, 1, 1, 0x11, 0])]), ...segment(0xc0, FRAME)] },
    { name: "with a table, fill and stray bytes first", bytes: [0xff, 0xd8, ...segment(0xc4, [0, 1, 2]), 0x00, 0x12, 0xff, 0x00, 0xff, 0xff, ...segment(0xc0, FRAME)] },
  ])("reads a JPEG $name", ({ bytes }) => {
    expect(imageSize(new Uint8Array(bytes), "image/jpeg")).toEqual({ width: 300, height: 200 });
  });

  it.each([
    { name: "that ends before its frame header", bytes: [0xff, 0xd8, ...segment(0xe0, [1, 2, 3])] },
    { name: "whose pixels come before its frame header", bytes: [0xff, 0xd8, ...segment(0xda, [0]), ...segment(0xc0, FRAME)] },
    { name: "whose frame header has the wrong length", bytes: [0xff, 0xd8, ...segment(0xc0, [...FRAME, 0])] },
    { name: "with a segment too short to be one", bytes: [0xff, 0xd8, 0xff, 0xe0, 0, 1, ...segment(0xc0, FRAME)] },
    { name: "cut short in its frame header", bytes: [0xff, 0xd8, ...segment(0xc0, FRAME).slice(0, 10)] },
    { name: "of no height", bytes: [0xff, 0xd8, ...segment(0xc0, [8, 0, 0, ...FRAME.slice(3)])] },
  ])("refuses a JPEG $name", ({ bytes }) => {
    expect(imageSize(new Uint8Array(bytes), "image/jpeg")).toBeNull();
  });

  /** `head`, a file's first bytes in base64, with `value` at `at`. */
  function changed(head: string, at: number, value: number): Uint8Array {
    const bytes = Uint8Array.fromBase64(head);
    bytes[at] = value;
    return bytes;
  }

  const PNG = "iVBORw0KGgoAAAANSUhEUgAAASwAAADIAQMAAABoEU4WAAAAA1BMVEX/AAAZ4gk3";
  const LOSSY = "UklGRt4AAABXRUJQVlA4INIAAACwEACdASosAcgAP5nM42s5Mi6pICgDIDMJaW7h";
  const LOSSLESS = "UklGRiQAAABXRUJQVlA4TBcAAAAvK8ExAAcQ/Y/+BwAU6f9/iuh/6v/XAAA=";

  it.each([
    { name: "a PNG whose first chunk isn't its header", type: "image/png", bytes: changed(PNG, 12, 0x4a) },
    { name: "a PNG cut short in its header's checksum", type: "image/png", bytes: Uint8Array.fromBase64(PNG).subarray(0, 32) },
    { name: "a PNG of an unknown colour type", type: "image/png", bytes: changed(PNG, 25, 1) },
    { name: "a PNG of a depth its colour type can't have", type: "image/png", bytes: changed(PNG, 24, 3) },
    { name: "a lossy WebP without its start code", type: "image/webp", bytes: changed(LOSSY, 23, 0) },
    { name: "a lossless WebP without its signature", type: "image/webp", bytes: changed(LOSSLESS, 20, 0) },
    { name: "a WebP of an unknown first chunk", type: "image/webp", bytes: changed(LOSSY, 15, 0x58 + 1) },
  ] as const)("refuses $name", ({ type, bytes }) => {
    expect(imageSize(bytes, type)).toBeNull();
  });

  /** A GIF's screen of 10 by 400, without a palette. */
  const SCREEN = [...utf8("GIF89a"), 10, 0, 0x90, 0x01, 0, 0, 0];
  /** An image of 1 by 1 at the screen's corner, with a palette of 2 colours, and its data. */
  const DOT = [0x2c, 0, 0, 0, 0, 1, 0, 1, 0, 0x80, 1, 2, 3, 4, 5, 6, 2, 2, 0x44, 0x01, 0];
  /** An image of 300 by 200 at 5, 6, and its data. */
  const WIDE = [0x2c, 5, 0, 6, 0, 0x2c, 0x01, 200, 0, 0, 2, 2, 0x44, 0x01, 0];

  it.each([
    { name: "whose first image reaches past its screen", bytes: [...SCREEN, ...WIDE, 0x3b], want: { width: 305, height: 400 } },
    { name: "whose later image reaches past its screen", bytes: [...SCREEN, ...DOT, 0x21, 0xf9, 1, 0, 0, ...WIDE, 0x3b], want: { width: 305, height: 400 } },
    { name: "cut short after its first image", bytes: [...SCREEN, ...DOT, 0x2c, 0], want: { width: 10, height: 400 } },
    { name: "cut short in the palette of a later image", bytes: [...SCREEN, ...DOT, 0x2c, 0, 0, 0, 0, 0x29, 0x23, 1, 0, 0x80], want: { width: 9001, height: 400 } },
    { name: "whose code size is too small", bytes: [...SCREEN, 0x2c, 0, 0, 0, 0, 1, 0, 1, 0, 0, 1, 0, 0x3b], want: null },
    { name: "whose code size is too large", bytes: [...SCREEN, 0x2c, 0, 0, 0, 0, 1, 0, 1, 0, 0, 9, 0, 0x3b], want: null },
    { name: "with no image", bytes: [...SCREEN, 0x3b], want: null },
    { name: "whose image has no width", bytes: [...SCREEN, 0x2c, 0, 0, 0, 0, 0, 0, 1, 0, 0, 2, 0, 0x3b], want: null },
    { name: "whose image's data can't be decoded", bytes: [...SCREEN, 0x2c, 0, 0, 0, 0, 1, 0, 1, 0, 0, 200, 0, 0x3b], want: null },
  ])("reads a GIF $name", ({ bytes, want }) => {
    expect(imageSize(new Uint8Array(bytes), "image/gif")).toEqual(want);
  });
});

describe("decoding a window of text", () => {
  it("decodes a whole file", () => {
    expect(decodeText(utf8("héllo"), 0, true)).toEqual({ text: "héllo", start: 0, end: 6 });
  });

  it("leaves a character the window's end cuts for the next window", () => {
    // "aé€" is 61 c3a9 e282ac; cut inside the euro sign.
    const bytes = utf8("aé€").subarray(0, 5);
    expect(decodeText(bytes, 0, false)).toEqual({ text: "aé", start: 0, end: 3 });
  });

  it("keeps a whole character that ends the window", () => {
    expect(decodeText(utf8("aé€"), 0, false)).toEqual({ text: "aé€", start: 0, end: 6 });
  });

  it("skips a character the window's start cuts", () => {
    // From byte 2, inside the é, of "aéb".
    const bytes = utf8("aéb");
    expect(decodeText(bytes.subarray(2), 2, true, bytes.subarray(0, 2))).toEqual({ text: "b", start: 3, end: 4 });
  });

  it("refuses a window starting with a continuation byte no character before it begins", () => {
    // "ab" then a stray continuation byte at offset 2.
    expect(decodeText(new Uint8Array([0x80, 0x63]), 2, true, utf8("ab"))).toBeNull();
  });

  it.each([
    { name: "invalid UTF-8", bytes: new Uint8Array([0x61, 0xff, 0x62]) },
    { name: "a NUL", bytes: new Uint8Array([0x61, 0x00, 0x62]) },
    { name: "a continuation byte at the file's start", bytes: new Uint8Array([0x80, 0x4f, 0x4b]) },
  ])("refuses $name", ({ bytes }) => {
    expect(decodeText(bytes, 0, true)).toBeNull();
  });
});

describe("decoding a window of UTF-16 text", () => {
  // "a😀b" is a, a surrogate pair, b: units at bytes 2, 4-7 and 8 after the mark.
  const le = utf16("a😀b");

  it.each([
    { name: "little-endian", bytes: utf16("héllo"), encoding: "utf-16le" as const },
    { name: "big-endian", bytes: utf16("héllo", true), encoding: "utf-16be" as const },
  ])("decodes a whole $name file, leaving out the byte order mark", ({ bytes, encoding }) => {
    expect(decodeText(bytes, 0, true, undefined, encoding)).toEqual({ text: "héllo", start: 2, end: 12 });
  });

  it("leaves a surrogate pair the window's end cuts for the next window", () => {
    expect(decodeText(le.subarray(0, 6), 0, false, undefined, "utf-16le")).toEqual({ text: "a", start: 2, end: 4 });
  });

  it("leaves a unit the window's end cuts for the next window", () => {
    expect(decodeText(le.subarray(0, 5), 0, false, undefined, "utf-16le")).toEqual({ text: "a", start: 2, end: 4 });
  });

  it("skips a surrogate pair the window's start cuts", () => {
    expect(decodeText(le.subarray(6), 6, true, le.subarray(3, 6), "utf-16le")).toEqual({ text: "b", start: 8, end: 10 });
  });

  it("refuses a window starting with a lone low surrogate", () => {
    // "a", a low surrogate with no high one before it, then "b".
    const bytes = utf16("a\udc00b");
    expect(decodeText(bytes.subarray(4), 4, true, bytes.subarray(1, 4), "utf-16le")).toBeNull();
  });

  it("starts a window at an odd offset on the next unit", () => {
    expect(decodeText(le.subarray(3), 3, true, le.subarray(0, 3), "utf-16le")).toEqual({ text: "😀b", start: 4, end: 10 });
  });

  it("skips a surrogate pair cut at an odd offset", () => {
    expect(decodeText(le.subarray(5), 5, true, le.subarray(2, 5), "utf-16le")).toEqual({ text: "b", start: 8, end: 10 });
  });

  it.each([
    { name: "a NUL", bytes: utf16("a\0b") },
    { name: "a lone surrogate", bytes: utf16("a\ud800b") },
    { name: "an odd byte at the file's end", bytes: new Uint8Array([...utf16("ab"), 0x61]) },
    { name: "UTF-32", bytes: new Uint8Array([0xff, 0xfe, 0, 0, 0x61, 0, 0, 0]) },
  ])("refuses $name", ({ bytes }) => {
    expect(decodeText(bytes, 0, true, undefined, "utf-16le")).toBeNull();
  });
});

describe("formatting a size", () => {
  it.each([
    { bytes: 12, want: "12 bytes" },
    { bytes: 1536, want: "1.5 KiB" },
    { bytes: 5 * 1024 * 1024, want: "5.0 MiB" },
  ])("formats $bytes", ({ bytes, want }) => {
    expect(formatSize(bytes)).toBe(want);
  });
});
