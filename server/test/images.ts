/** Images for the tests: real ones of a single pixel, and PNGs of any size by their header alone. */

/** A real image of one pixel of each kind the MCP tools return, as ImageMagick writes it. */
export const ONE_PIXEL: readonly { readonly name: string; readonly mimeType: string; readonly what: string; readonly bytes: Uint8Array<ArrayBuffer> }[] = [
  { name: "PNG", mimeType: "image/png", what: "PNG", bytes: Uint8Array.fromBase64("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABAQMAAAAl21bKAAAAA1BMVEX/AAAZ4gk3AAAACklEQVQI12NgAAAAAgAB4iG8MwAAAABJRU5ErkJggg==") },
  {
    name: "JPEG",
    mimeType: "image/jpeg",
    what: "JPEG",
    bytes: Uint8Array.fromBase64(
      "/9j/4AAQSkZJRgABAQAAAQABAAD/2wBDABALDA4MChAODQ4SERATGCgaGBYWGDEjJR0oOjM9PDkzODdASFxOQERXRTc4UG1RV19iZ2hnPk1xeXBkeFxlZ2P/2wBDARESEhgVGC8aGi9jQjhCY2NjY2NjY2NjY2NjY2NjY2NjY2NjY2NjY2NjY2NjY2NjY2NjY2NjY2NjY2NjY2NjY2P/wAARCAABAAEDASIAAhEBAxEB/8QAFQABAQAAAAAAAAAAAAAAAAAAAAX/xAAUEAEAAAAAAAAAAAAAAAAAAAAA/8QAFQEBAQAAAAAAAAAAAAAAAAAABQb/xAAUEQEAAAAAAAAAAAAAAAAAAAAA/9oADAMBAAIRAxEAPwCKALXj/9k=",
    ),
  },
  { name: "GIF", mimeType: "image/gif", what: "GIF", bytes: Uint8Array.fromBase64("R0lGODlhAQABAPAAAP8AAAAAACH5BAAAAAAALAAAAAABAAEAAAICRAEAOw==") },
  {
    name: "lossy WebP",
    mimeType: "image/webp",
    what: "WebP",
    bytes: Uint8Array.fromBase64("UklGRjgAAABXRUJQVlA4ICwAAACQAQCdASoBAAEAAsBMJaACdLoAA5gA/u5DH+5sc4twV/9tD/9aH/60P+lAAA=="),
  },
  { name: "lossless WebP", mimeType: "image/webp", what: "WebP", bytes: Uint8Array.fromBase64("UklGRhwAAABXRUJQVlA4TA8AAAAvAAAAAAcQ/Y/+ByKi/wEA") },
  {
    name: "extended WebP",
    mimeType: "image/webp",
    what: "WebP",
    bytes: Uint8Array.fromBase64("UklGRlQAAABXRUJQVlA4WAoAAAAQAAAAAAAAAAAAQUxQSAIAAAAAgFZQOCAsAAAAkAEAnQEqAQABAALATCWgAnS6AAOYAP7uQx/ubHOLcFf/bQ//Wh/+tD/pQAA="),
  },
];

/** A PNG of `length` bytes whose header says it's `width` by `height` pixels, with zeros for its pixels. */
export function pngOf(width: number, height: number, length: number): Uint8Array<ArrayBuffer> {
  const bytes = new Uint8Array(length);
  bytes.set([0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a, 0, 0, 0, 13, 0x49, 0x48, 0x44, 0x52]);
  const view = new DataView(bytes.buffer);
  view.setUint32(16, width);
  view.setUint32(20, height);
  // 8 bits a channel, in RGB.
  bytes.set([8, 2, 0, 0, 0], 24);
  return bytes;
}
