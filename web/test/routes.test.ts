import { describe, expect, it } from "vitest";
import { fileHref, folderHref, routeOf, sessionUrl } from "../src/routes";

describe("routeOf", () => {
  it.each([
    { path: "/", want: { page: "start" } },
    { path: "/v/dev", want: { page: "folder", volume: "dev", path: [] } },
    { path: "/v/dev/", want: { page: "folder", volume: "dev", path: [] } },
    { path: "/v/dev/Docs/Q%231%20report/", want: { page: "folder", volume: "dev", path: ["Docs", "Q#1 report"] } },
    { path: "/v/dev/Caf%C3%A9", want: { page: "folder", volume: "dev", path: ["Café"] } },
    { path: "/v/dev/%E0%A4%A", want: { page: "unknown" } },
    { path: "/v/", want: { page: "unknown" } },
    { path: "/elsewhere", want: { page: "unknown" } },
  ])("reads $path", ({ path, want }) => {
    expect(routeOf(path)).toEqual(want);
  });

  it("reads back what folderHref writes", () => {
    const path = ["Docs", "a/b?c#d", "100% done", "Café"];
    expect(routeOf(folderHref("dev", path))).toEqual({ page: "folder", volume: "dev", path });
  });
});

describe("hrefs", () => {
  it("names a file's download by its ID", () => {
    expect(fileHref("dev", 42n)).toBe("/v1/volumes/dev/files/42");
  });

  it.each([
    { protocol: "https:", host: "web.example.com", want: "wss://web.example.com/v1/volumes/dev/session" },
    { protocol: "http:", host: "localhost:8788", want: "ws://localhost:8788/v1/volumes/dev/session" },
  ])("opens the Session on $protocol//$host", ({ protocol, host, want }) => {
    expect(sessionUrl({ protocol, host }, "dev")).toBe(want);
  });
});
