import { exports } from "cloudflare:workers";
import { describe, expect, it } from "vitest";
import { Code } from "../src/gen/flarefs/v1/flarefs_pb";
import { connect, hello } from "./client";
import { TEST_TOKEN } from "./token";

const SESSION_URL = "https://flarefs.test/v1/volumes/dev/session";

function sessionRequest(url: string, headers: Record<string, string>): Promise<Response> {
  return exports.default.fetch(new Request(url, { headers }));
}

const AUTH = { Authorization: `Bearer ${TEST_TOKEN}` };
const UPGRADE = { Upgrade: "websocket" };

describe("the Worker", () => {
  it.each([
    { name: "no token", url: SESSION_URL, headers: UPGRADE, status: 401 },
    { name: "the wrong token", url: SESSION_URL, headers: { ...UPGRADE, Authorization: "Bearer nope" }, status: 401 },
    { name: "an unknown Volume, without a token", url: "https://flarefs.test/v1/volumes/nope/session", headers: UPGRADE, status: 401 },
    { name: "an unknown Volume", url: "https://flarefs.test/v1/volumes/nope/session", headers: { ...UPGRADE, ...AUTH }, status: 404 },
    { name: "an unknown path", url: "https://flarefs.test/", headers: { ...UPGRADE, ...AUTH }, status: 404 },
    // `flarefs login` checks a token at /v1/, relying on 401 before 404.
    { name: "the login check, with the wrong token", url: "https://flarefs.test/v1/", headers: { Authorization: "Bearer nope" }, status: 401 },
    { name: "the login check", url: "https://flarefs.test/v1/", headers: AUTH, status: 404 },
    { name: "no WebSocket upgrade", url: SESSION_URL, headers: AUTH, status: 426 },
  ])("refuses $name", async ({ url, headers, status }) => {
    const response = await sessionRequest(url, headers);
    expect(response.status).toBe(status);
    expect(response.webSocket).toBeNull();
  });

  it("exchanges envelope messages over a Session's WebSocket", async () => {
    const client = await connect();
    const replies = [await client.call(hello()), await client.sendRaw(new Uint8Array([0xff, 0xff, 0xff]))];
    client.close();
    expect(replies.map((r) => r.result.case)).toEqual(["hello", "error"]);
    expect(replies[1]?.result.value).toMatchObject({ code: Code.BAD_MESSAGE });
  });
});
