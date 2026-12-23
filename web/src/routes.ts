/** What a page's URL shows. */
export type Route =
  | { readonly page: "start" }
  | { readonly page: "folder"; readonly volume: string; readonly path: readonly string[] }
  | { readonly page: "unknown" };

const FOLDER = /^\/v\/([^/]+)(\/.*)?$/;

/**
 * Reads a page's path: `/` for the start page, and
 * `/v/<volume ID>/<name>/<name>/…` for a folder, each name URL-encoded.
 */
export function routeOf(pathname: string): Route {
  if (pathname === "/" || pathname === "") {
    return { page: "start" };
  }
  const match = FOLDER.exec(pathname);
  if (match?.[1] === undefined) {
    return { page: "unknown" };
  }
  try {
    const path = (match[2] ?? "").split("/").filter((name) => name !== "").map(decodeURIComponent);
    return { page: "folder", volume: decodeURIComponent(match[1]), path };
  } catch {
    // A malformed escape.
    return { page: "unknown" };
  }
}

/** The page path of `path`, in Volume `volume`. */
export function folderHref(volume: string, path: readonly string[]): string {
  return `/v/${encodeURIComponent(volume)}/${path.map((name) => `${encodeURIComponent(name)}/`).join("")}`;
}

/** Where a file's current Generation downloads from (ADR 0025). */
export function fileHref(volume: string, id: bigint): string {
  return `/v1/volumes/${encodeURIComponent(volume)}/files/${id.toString()}`;
}

/** Where the web app renews the sign-in of a Session on Volume `volume` (ADR 0041). */
export function renewPath(volume: string): string {
  return `/v1/volumes/${encodeURIComponent(volume)}/session/renew`;
}

/** Where the web app uploads the chunk whose SHA-256 is `hash`, in hex (ADR 0025). */
export function chunkPath(volume: string, hash: string): string {
  return `/v1/volumes/${encodeURIComponent(volume)}/chunks/${hash}`;
}

/** The URL of Volume `volume`'s Session WebSocket, on the page's own origin. */
export function sessionUrl(location: { protocol: string; host: string }, volume: string): string {
  const scheme = location.protocol === "https:" ? "wss:" : "ws:";
  return `${scheme}//${location.host}/v1/volumes/${encodeURIComponent(volume)}/session`;
}
