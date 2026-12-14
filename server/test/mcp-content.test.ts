import { describe, expect, it } from "vitest";
import { decodeText, formatSize, sniff } from "../src/mcp/content";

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
