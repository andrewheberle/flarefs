import { describe, expect, it } from "vitest";
import { ConfigError, allowed, parseAdminToken, parseOAuth, parseToken, parseVolumes, parseWeb } from "../src/config";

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
      name: "a web list, lower-casing its emails",
      value: [{ id: "dev", label: "Dev", web: ["Alice@Example.com", "*"] }],
      want: [{ id: "dev", label: "Dev", users: ["alice@example.com", "*"] }],
    },
    {
      name: "a users list, lower-casing its emails",
      value: [{ id: "dev", label: "Dev", users: ["Alice@Example.com", "*"] }],
      want: [{ id: "dev", label: "Dev", users: ["alice@example.com", "*"] }],
    },
    {
      name: "an empty web list",
      value: [{ id: "dev", label: "Dev", web: [] }],
      want: [{ id: "dev", label: "Dev", users: [] }],
    },
    {
      name: "a web list and a location hint",
      value: [{ id: "dev", label: "Dev", locationHint: "oc", web: ["*"] }],
      want: [{ id: "dev", label: "Dev", users: ["*"], locationHint: "oc" }],
    },
    {
      name: "the list as JSON text, as wrangler dev --var gives it",
      value: '[{"id":"dev","label":"Dev","web":["*"]}]',
      want: [{ id: "dev", label: "Dev", users: ["*"] }],
    },
  ])("accepts $name", ({ value, want }) => {
    expect(parseVolumes(value)).toEqual(want);
  });

  it.each([
    { name: "a missing setting", value: undefined },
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
    { name: "a web setting that isn't a list", value: [{ id: "dev", label: "Dev", web: "*" }] },
    { name: "a web entry that isn't an email", value: [{ id: "dev", label: "Dev", web: ["alice"] }] },
    { name: "a web entry with a space", value: [{ id: "dev", label: "Dev", web: ["a b@example.com"] }] },
    { name: "a web entry that isn't a string", value: [{ id: "dev", label: "Dev", web: [1] }] },
    { name: "a users entry that isn't an email", value: [{ id: "dev", label: "Dev", users: ["alice"] }] },
    { name: "both a users and a web list", value: [{ id: "dev", label: "Dev", users: ["*"], web: ["*"] }] },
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
});

describe("parseToken", () => {
  it("accepts a token of 32 characters or more", () => {
    expect(parseToken("t".repeat(32))).toBe("t".repeat(32));
  });

  it.each([
    { name: "a missing token", value: undefined },
    { name: "a number", value: 42 },
    { name: "a 31-character token", value: "t".repeat(31) },
  ])("refuses $name", ({ value }) => {
    expect(() => parseToken(value)).toThrow(ConfigError);
  });
});

describe("parseAdminToken", () => {
  const client = "c".repeat(32);

  it("turns the admin routes off when it isn't set", () => {
    expect(parseAdminToken(undefined, client)).toBeNull();
  });

  it("accepts a token of 32 characters or more that differs from clients'", () => {
    expect(parseAdminToken("a".repeat(32), client)).toBe("a".repeat(32));
  });

  it.each([
    { name: "a number", value: 42 },
    { name: "a 31-character token", value: "a".repeat(31) },
    { name: "clients' token", value: client },
  ])("refuses $name", ({ value }) => {
    expect(() => parseAdminToken(value, client)).toThrow(ConfigError);
  });
});

describe("allowed", () => {
  it.each([
    { name: "a Volume without a list", web: undefined, email: "alice@example.com", want: false },
    { name: "an empty list", web: [], email: "alice@example.com", want: false },
    { name: "everyone", web: ["*"], email: "anyone@example.com", want: true },
    { name: "a listed email", web: ["alice@example.com"], email: "alice@example.com", want: true },
    { name: "a listed email in another case", web: ["alice@example.com"], email: "Alice@Example.COM", want: true },
    { name: "an email not listed", web: ["alice@example.com"], email: "bob@example.com", want: false },
  ])("answers $want for $name", ({ web, email, want }) => {
    const volume = web === undefined ? { id: "dev", label: "Dev" } : { id: "dev", label: "Dev", users: web };
    expect(allowed(volume, email)).toBe(want);
  });
});

describe("parseWeb", () => {
  const valid = { hostname: "flarefs-web.example.com", teamDomain: "https://team.cloudflareaccess.com", audience: "aud" };

  it.each([
    { name: "no setting", value: undefined, want: null },
    { name: "an empty setting", value: "", want: null },
    { name: "an object", value: valid, want: valid },
    { name: "JSON text", value: JSON.stringify(valid), want: valid },
    {
      name: "a team domain with a trailing slash",
      value: { ...valid, teamDomain: "https://team.cloudflareaccess.com/" },
      want: valid,
    },
    {
      name: "an http team domain on a loopback address",
      value: { ...valid, teamDomain: "http://127.0.0.1:8790" },
      want: { ...valid, teamDomain: "http://127.0.0.1:8790" },
    },
    { name: "localhost as the hostname", value: { ...valid, hostname: "localhost" }, want: { ...valid, hostname: "localhost" } },
  ])("accepts $name", ({ value, want }) => {
    expect(parseWeb(value)).toEqual(want);
  });

  it.each([
    { name: "a number", value: 1 },
    { name: "text that isn't JSON", value: "{" },
    { name: "a missing hostname", value: { ...valid, hostname: undefined } },
    { name: "a hostname with a port", value: { ...valid, hostname: "example.com:8787" } },
    { name: "an upper-case hostname", value: { ...valid, hostname: "Example.com" } },
    { name: "a URL as the hostname", value: { ...valid, hostname: "https://example.com" } },
    { name: "a missing audience", value: { ...valid, audience: undefined } },
    { name: "an empty audience", value: { ...valid, audience: "" } },
    { name: "a missing team domain", value: { ...valid, teamDomain: undefined } },
    { name: "a team domain that isn't a URL", value: { ...valid, teamDomain: "team.cloudflareaccess.com" } },
    { name: "an http team domain", value: { ...valid, teamDomain: "http://team.cloudflareaccess.com" } },
    { name: "a team domain with a path", value: { ...valid, teamDomain: "https://team.cloudflareaccess.com/cdn-cgi" } },
  ])("refuses $name", ({ value }) => {
    expect(() => parseWeb(value)).toThrow(ConfigError);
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
