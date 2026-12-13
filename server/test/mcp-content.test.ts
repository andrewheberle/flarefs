import { describe, expect, it } from "vitest";
import { decodeText, formatSize, sniff } from "../src/mcp/content";

const utf8 = (s: string): Uint8Array => new TextEncoder().encode(s);

describe("sniffing a file's type", () => {
  it.each([
    { name: "PNG", head: [0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a, 0], want: { kind: "image", type: "image/png" } },
    { name: "JPEG", head: [0xff, 0xd8, 0xff, 0xe0], want: { kind: "image", type: "image/jpeg" } },
    { name: "GIF", head: [...utf8("GIF89a")], want: { kind: "image", type: "image/gif" } },
    { name: "WebP", head: [...utf8("RIFF"), 0, 0, 0, 0, ...utf8("WEBP")], want: { kind: "image", type: "image/webp" } },
    { name: "a RIFF that isn't WebP", head: [...utf8("RIFF"), 0, 0, 0, 0, ...utf8("WAVE")], want: { kind: "maybe-text" } },
    { name: "PDF", head: [...utf8("%PDF-1.7")], want: { kind: "binary", type: "application/pdf" } },
    { name: "an Office document", head: [0x50, 0x4b, 0x03, 0x04, 0x14], want: { kind: "binary", type: "application/zip" } },
    { name: "text", head: [...utf8("hello")], want: { kind: "maybe-text" } },
    { name: "text that starts like a DOS executable", head: [...utf8("MZ notes")], want: { kind: "maybe-text" } },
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

describe("formatting a size", () => {
  it.each([
    { bytes: 12, want: "12 bytes" },
    { bytes: 1536, want: "1.5 KiB" },
    { bytes: 5 * 1024 * 1024, want: "5.0 MiB" },
  ])("formats $bytes", ({ bytes, want }) => {
    expect(formatSize(bytes)).toBe(want);
  });
});
