import { afterEach, describe, expect, it, vi } from "vitest";
import {
  ConfigError,
  oauthSettings,
  parseAccessTokenTtl,
  parseSessionGrace,
  parseAdminToken,
  parseOAuth,
  parseVolumes,
  parseWeb,
  roleOf,
  warnRetiredToken,
  webOriginOf,
} from "../src/config";

describe("parseVolumes", () => {
  it.each([
    { name: "one Volume", value: [{ id: "dev", label: "Dev" }], want: [{ id: "dev", label: "Dev" }] },
    {
      name: "a location hint",
      value: [{ id: "office-1", label: "Office", locationHint: "oc" }],
      want: [{ id: "office-1", label: "Office", locationHint: "oc" }],
    },
    {
      name: "two Volumes",
      value: [
        { id: "a", label: "A" },
        { id: "b", label: "B" },
      ],
      want: [
        { id: "a", label: "A" },
        { id: "b", label: "B" },
      ],
    },
    {
      name: "a users list, lower-casing its emails",
      value: [{ id: "dev", label: "Dev", users: ["Alice@Example.com", "*"] }],
      want: [{ id: "dev", label: "Dev", users: ["alice@example.com", "*"] }],
    },
    {
      name: "a users list naming service accounts",
      value: [{ id: "dev", label: "Dev", users: ["svc:ci", "svc:nightly-backup", "alice@example.com"] }],
      want: [{ id: "dev", label: "Dev", users: ["svc:ci", "svc:nightly-backup", "alice@example.com"] }],
    },
    {
      name: "an empty users list",
      value: [{ id: "dev", label: "Dev", users: [] }],
      want: [{ id: "dev", label: "Dev", users: [] }],
    },
    {
      name: "a viewers list without a users list, lower-casing its emails",
      value: [{ id: "dev", label: "Dev", viewers: ["Bob@Example.com", "svc:nightly", "*"] }],
      want: [{ id: "dev", label: "Dev", viewers: ["bob@example.com", "svc:nightly", "*"] }],
    },
    {
      name: "a viewers list that names some of everyone",
      value: [{ id: "dev", label: "Dev", users: ["*"], viewers: ["bob@example.com"] }],
      want: [{ id: "dev", label: "Dev", users: ["*"], viewers: ["bob@example.com"] }],
    },
    {
      name: "a users list and a location hint",
      value: [{ id: "dev", label: "Dev", locationHint: "oc", users: ["*"] }],
      want: [{ id: "dev", label: "Dev", users: ["*"], locationHint: "oc" }],
    },
    {
      name: "a size in bytes",
      value: [{ id: "dev", label: "Dev", size: 1_000_000 }],
      want: [{ id: "dev", label: "Dev", size: 1_000_000 }],
    },
    {
      name: "a size in bytes as text",
      value: [{ id: "dev", label: "Dev", size: "4096" }],
      want: [{ id: "dev", label: "Dev", size: 4096 }],
    },
    ...[
      { size: "1 KiB", bytes: 1024 },
      { size: "3MiB", bytes: 3 * 2 ** 20 },
      { size: "500 GiB", bytes: 500 * 2 ** 30 },
      { size: "2 TiB", bytes: 2 * 2 ** 40 },
    ].map(({ size, bytes }) => ({
      name: `a size of ${size}`,
      value: [{ id: "dev", label: "Dev", size }],
      want: [{ id: "dev", label: "Dev", size: bytes }],
    })),
    {
      name: "the list as JSON text, as wrangler dev --var gives it",
      value: '[{"id":"dev","label":"Dev","users":["*"]}]',
      want: [{ id: "dev", label: "Dev", users: ["*"] }],
    },
  ])("accepts $name", ({ value, want }) => {
    expect(parseVolumes(value)).toEqual(want);
  });

  it.each([
    { name: "a missing setting", value: undefined },
    ...[0, -1, 1.5, Number.MAX_SAFE_INTEGER + 1, "", "0", "1.5 GiB", "1 GB", "1 gib", "1  GiB", "GiB", "-1 KiB", "8192 TiB", null, true].map(
      (size) => ({ name: `a size of ${JSON.stringify(size)}`, value: [{ id: "dev", label: "Dev", size }] }),
    ),
    { name: "a string", value: "dev" },
    { name: "an empty list", value: [] },
    { name: "a non-object entry", value: ["dev"] },
    { name: "a missing ID", value: [{ label: "Dev" }] },
    { name: "an upper-case ID", value: [{ id: "Dev", label: "Dev" }] },
    { name: "an ID starting with a dash", value: [{ id: "-dev", label: "Dev" }] },
    { name: "an ID with a slash", value: [{ id: "a/b", label: "Dev" }] },
    { name: "a 64-character ID", value: [{ id: "a".repeat(64), label: "Dev" }] },
    { name: "a missing label", value: [{ id: "dev" }] },
    { name: "an empty label", value: [{ id: "dev", label: "" }] },
    { name: "a 33-character label", value: [{ id: "dev", label: "x".repeat(33) }] },
    { name: "an unknown location hint", value: [{ id: "dev", label: "Dev", locationHint: "mars" }] },
    { name: "a web list, the users list's retired name (#338)", value: [{ id: "dev", label: "Dev", web: ["*"] }] },
    { name: "an empty web list", value: [{ id: "dev", label: "Dev", web: [] }] },
    { name: "a users setting that isn't a list", value: [{ id: "dev", label: "Dev", users: "*" }] },
    { name: "a users entry that isn't an email", value: [{ id: "dev", label: "Dev", users: ["alice"] }] },
    { name: "a users entry with a space", value: [{ id: "dev", label: "Dev", users: ["a b@example.com"] }] },
    { name: "a users entry that isn't a string", value: [{ id: "dev", label: "Dev", users: [1] }] },
    { name: "both a users and a web list", value: [{ id: "dev", label: "Dev", users: ["*"], web: ["*"] }] },
    { name: "a service account without a name", value: [{ id: "dev", label: "Dev", users: ["svc:"] }] },
    { name: "a service account in upper case", value: [{ id: "dev", label: "Dev", users: ["svc:CI"] }] },
    { name: "a service account with a dot", value: [{ id: "dev", label: "Dev", users: ["svc:ci.example"] }] },
    { name: "a 33-character service account", value: [{ id: "dev", label: "Dev", users: [`svc:${"a".repeat(33)}`] }] },
    { name: "JSON text that isn't JSON", value: "[{" },
    {
      name: "a repeated ID",
      value: [
        { id: "dev", label: "A" },
        { id: "dev", label: "B" },
      ],
    },
  ])("refuses $name", ({ value }) => {
    expect(() => parseVolumes(value)).toThrow(ConfigError);
  });

  it.each([
    { name: "a viewers setting that isn't a list", lists: { viewers: "*" }, error: "FLAREFS_VOLUMES[0].viewers must be an array" },
    { name: "a viewers entry that isn't an email", lists: { viewers: ["*", "bob"] }, error: "FLAREFS_VOLUMES[0].viewers[1] must be an email" },
    { name: "a viewers entry that isn't a service account's name", lists: { viewers: ["svc:CI"] }, error: "FLAREFS_VOLUMES[0].viewers[0] must name a service account" },
    {
      name: "an email in both lists, in any case",
      lists: { users: ["alice@example.com", "bob@example.com"], viewers: ["Bob@Example.com"] },
      error: 'FLAREFS_VOLUMES[0].viewers[0], "bob@example.com", is also FLAREFS_VOLUMES[0].users[1]',
    },
    {
      name: "a service account in both lists",
      lists: { users: ["svc:ci"], viewers: ["*", "svc:ci"] },
      error: 'FLAREFS_VOLUMES[0].viewers[1], "svc:ci", is also FLAREFS_VOLUMES[0].users[0]',
    },
    {
      name: "everyone in both lists",
      lists: { users: ["*"], viewers: ["*"] },
      error: 'FLAREFS_VOLUMES[0].viewers[0], "*", is also FLAREFS_VOLUMES[0].users[0]',
    },
  ])("refuses $name, naming the entry", ({ lists, error }) => {
    const parse = (): unknown => parseVolumes([{ id: "dev", label: "Dev", ...lists }]);
    expect(parse).toThrow(ConfigError);
    expect(parse).toThrow(error);
  });
});

describe("warnRetiredToken", () => {
  afterEach(() => {
    vi.restoreAllMocks();
  });

  it("warns once an isolate that the clients' shared token is still set (#338)", () => {
    const warn = vi.spyOn(console, "warn").mockImplementation(() => undefined);
    // A value no earlier test or request in this isolate has used.
    const token = crypto.randomUUID().repeat(2);
    warnRetiredToken(undefined);
    expect(warn).not.toHaveBeenCalled();
    warnRetiredToken(token);
    warnRetiredToken(token);
    expect(warn).toHaveBeenCalledTimes(1);
    expect(JSON.stringify(warn.mock.calls[0])).toContain("wrangler secret delete FLAREFS_TOKEN");
  });
});

describe("parseAdminToken", () => {
  it("turns the admin routes off when it isn't set", () => {
    expect(parseAdminToken(undefined)).toBeNull();
  });

  it("accepts a token of 32 characters or more, beside a different retired one", () => {
    expect(parseAdminToken("a".repeat(32))).toBe("a".repeat(32));
    expect(parseAdminToken("a".repeat(32), "b".repeat(32))).toBe("a".repeat(32));
  });

  it.each([
    { name: "a number", value: 42, retired: undefined },
    { name: "a 31-character token", value: "a".repeat(31), retired: undefined },
    // Machines that held the clients' shared token may still have it (#338).
    { name: "the clients' retired shared token", value: "a".repeat(32), retired: "a".repeat(32) },
  ])("refuses $name", ({ value, retired }) => {
    expect(() => parseAdminToken(value, retired)).toThrow(ConfigError);
  });
});

describe("roleOf", () => {
  it.each([
    { name: "a Volume without a list", users: undefined, email: "alice@example.com", want: null },
    { name: "an empty list", users: [], email: "alice@example.com", want: null },
    { name: "everyone", users: ["*"], email: "anyone@example.com", want: "editor" },
    { name: "a listed email", users: ["alice@example.com"], email: "alice@example.com", want: "editor" },
    { name: "a listed email in another case", users: ["alice@example.com"], email: "Alice@Example.COM", want: "editor" },
    { name: "an email not listed", users: ["alice@example.com"], email: "bob@example.com", want: null },
    { name: "a listed service account", users: ["svc:ci"], email: "svc:ci", want: "editor" },
    { name: "a service account not listed", users: ["svc:ci"], email: "svc:other", want: null },
    { name: "a service account, with everyone", users: ["*"], email: "svc:ci", want: null },
    { name: "a Viewer, on a Volume without users", viewers: ["bob@example.com"], email: "bob@example.com", want: "viewer" },
    { name: "a Viewer in another case", viewers: ["bob@example.com"], email: "Bob@Example.COM", want: "viewer" },
    { name: "someone else, on a Volume with only viewers", viewers: ["bob@example.com"], email: "alice@example.com", want: null },
    { name: "a Viewer by name, though everyone is an Editor", users: ["*"], viewers: ["bob@example.com"], email: "bob@example.com", want: "viewer" },
    { name: "anyone else, when everyone is an Editor", users: ["*"], viewers: ["bob@example.com"], email: "alice@example.com", want: "editor" },
    { name: "an Editor by name, though everyone is a Viewer", users: ["alice@example.com"], viewers: ["*"], email: "alice@example.com", want: "editor" },
    { name: "anyone else, when everyone is a Viewer", users: ["alice@example.com"], viewers: ["*"], email: "bob@example.com", want: "viewer" },
    { name: "a service account listed as a Viewer", users: ["*"], viewers: ["svc:ci"], email: "svc:ci", want: "viewer" },
    { name: "a service account, when everyone is a Viewer", viewers: ["*"], email: "svc:ci", want: null },
  ])("answers $want for $name", ({ users, viewers, email, want }) => {
    expect(roleOf({ ...(users === undefined ? {} : { users }), ...(viewers === undefined ? {} : { viewers }) }, email)).toBe(want);
  });
});

describe("parseWeb", () => {
  const valid = { hostname: "flarefs-web.example.com" };

  it.each([
    { name: "no setting", value: undefined, want: null },
    { name: "an empty setting", value: "", want: null },
    { name: "an object", value: valid, want: valid },
    { name: "JSON text", value: JSON.stringify(valid), want: valid },
    {
      name: "Access's settings, which are ignored now",
      value: { ...valid, teamDomain: "https://team.cloudflareaccess.com", audience: "aud" },
      want: valid,
    },
    { name: "localhost as the hostname", value: { hostname: "localhost" }, want: { hostname: "localhost" } },
  ])("accepts $name", ({ value, want }) => {
    expect(parseWeb(value)).toEqual(want);
  });

  it.each([
    { name: "a number", value: 1 },
    { name: "text that isn't JSON", value: "{" },
    { name: "a missing hostname", value: { hostname: undefined } },
    { name: "a hostname with a port", value: { hostname: "example.com:8787" } },
    { name: "an upper-case hostname", value: { hostname: "Example.com" } },
    { name: "a URL as the hostname", value: { hostname: "https://example.com" } },
  ])("refuses $name", ({ value }) => {
    expect(() => parseWeb(value)).toThrow(ConfigError);
  });
});

describe("webOriginOf", () => {
  const provider = { issuer: "https://login.example.com", clientId: "flarefs", clientSecret: "s" };

  it.each([
    { name: "an https API hostname", origin: "https://flarefs.example.com", want: "https://web.example.com" },
    { name: "a loopback API hostname with a port", origin: "http://127.0.0.1:8788", want: "http://web.example.com:8788" },
  ])("gives the web hostname $name's scheme and port", ({ origin, want }) => {
    expect(webOriginOf({ origin, provider }, { hostname: "web.example.com" })).toBe(want);
  });
});

describe("parseOAuth", () => {
  const provider = { issuer: "https://login.example.com", clientId: "flarefs" };
  const valid = { origin: "https://flarefs.example.com", provider };

  it("is off without a setting", () => {
    expect(parseOAuth(undefined, undefined)).toBeNull();
    expect(parseOAuth("", "secret")).toBeNull();
  });

  it.each([
    { name: "an object", value: valid },
    { name: "JSON text", value: JSON.stringify(valid) },
    { name: "an origin with a trailing slash", value: { ...valid, origin: "https://flarefs.example.com/" } },
    { name: "a loopback origin and issuer", value: { origin: "http://localhost:8787", provider: { ...provider, issuer: "http://127.0.0.1:9000/oidc" } } },
    { name: "one Entra tenant", value: { ...valid, provider: { ...provider, issuer: "https://login.microsoftonline.com/1b6c4f6e-0000-4000-8000-000000000000/v2.0" } } },
  ])("accepts $name", ({ value }) => {
    const config = parseOAuth(value, "the secret");
    expect(config?.origin).toBe(typeof value === "string" ? valid.origin : new URL(value.origin).origin);
    expect(config?.provider.clientSecret).toBe("the secret");
  });

  it.each([
    { name: "a value that isn't an object", value: 1, secret: "s" },
    { name: "no secret", value: valid, secret: undefined },
    { name: "an empty secret", value: valid, secret: "" },
    { name: "an http origin", value: { ...valid, origin: "http://flarefs.example.com" }, secret: "s" },
    { name: "an origin with a path", value: { ...valid, origin: "https://flarefs.example.com/x" }, secret: "s" },
    { name: "no provider", value: { origin: valid.origin }, secret: "s" },
    { name: "an http issuer", value: { ...valid, provider: { ...provider, issuer: "http://login.example.com" } }, secret: "s" },
    { name: "an issuer with a query", value: { ...valid, provider: { ...provider, issuer: "https://login.example.com/?x=1" } }, secret: "s" },
    { name: "no client ID", value: { ...valid, provider: { issuer: provider.issuer } }, secret: "s" },
    ...["common", "organizations", "consumers", "Common", "{tenantid}"].map((tenant) => ({
      name: `Entra's ${tenant} issuer`,
      value: { ...valid, provider: { ...provider, issuer: `https://login.microsoftonline.com/${tenant}/v2.0` } },
      secret: "s",
    })),
  ])("refuses $name", ({ value, secret }) => {
    expect(() => parseOAuth(value, secret)).toThrow(ConfigError);
  });
});

describe("parseAccessTokenTtl", () => {
  it.each([
    { setting: undefined, ttl: undefined },
    { setting: "", ttl: undefined },
    { setting: "60", ttl: 60 },
    { setting: 3600, ttl: 3600 },
  ])("takes $setting", ({ setting, ttl }) => {
    expect(parseAccessTokenTtl(setting)).toBe(ttl);
  });

  it.each(["59", 3601, "1.5", 90.5, "-60", "an hour", true])("refuses %s, as only 60-3600 s shortens the hour", (setting) => {
    expect(() => parseAccessTokenTtl(setting)).toThrow(ConfigError);
  });
});

describe("oauthSettings", () => {
  const settings: Record<string, unknown> = {
    FLAREFS_OIDC: { origin: "https://flarefs.example.com", provider: { issuer: "https://idp.example.com", clientId: "flarefs" } },
    FLAREFS_OIDC_CLIENT_SECRET: "secret",
  };

  it("is null with signing in off, whatever the lifetime", () => {
    expect(oauthSettings((name) => (name === "FLAREFS_ACCESS_TOKEN_TTL" ? "60" : undefined))).toBeNull();
  });

  it("gives the web origin and the lifetime when they're set", () => {
    const config = oauthSettings((name) => ({ ...settings, FLAREFS_WEB: { hostname: "files.example.com" }, FLAREFS_ACCESS_TOKEN_TTL: "120" })[name]);
    expect(config).toMatchObject({ origin: "https://flarefs.example.com", web: "https://files.example.com", accessTokenTtl: 120 });
  });

  it("leaves the lifetime out when it isn't set", () => {
    expect(oauthSettings((name) => settings[name])).not.toHaveProperty("accessTokenTtl");
  });
});

describe("parseSessionGrace", () => {
  it.each([
    { setting: undefined, grace: undefined },
    { setting: "", grace: undefined },
    { setting: "1", grace: 1 },
    { setting: "90", grace: 90 },
    { setting: 5, grace: 5 },
  ])("reads $setting as $grace", ({ setting, grace }) => {
    expect(parseSessionGrace(setting)).toBe(grace);
  });

  it.each(["0", "91", "1.5", "-1", "ten", 0.5, true])("refuses %s", (setting) => {
    expect(() => parseSessionGrace(setting)).toThrow(ConfigError);
  });
});
