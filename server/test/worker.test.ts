import { exports } from "cloudflare:workers";
import { describe, expect, it } from "vitest";
import { Code } from "../src/gen/flarefs/v1/flarefs_pb";
import { connect, hello } from "./client";
import { devAuth, devKey } from "./key";
import { RETIRED_TOKEN } from "./token";

const SESSION_URL = "https://flarefs.test/v1/volumes/dev/session";

function sessionRequest(url: string, headers: Record<string, string>): Promise<Response> {
  return exports.default.fetch(new Request(url, { headers }));
}

const UPGRADE = { Upgrade: "websocket" };

describe("the Worker", () => {
  it.each<{ name: string; url: string; headers: Record<string, string>; key?: boolean; status: number }>([
    { name: "no token", url: SESSION_URL, headers: UPGRADE, status: 401 },
    { name: "the wrong token", url: SESSION_URL, headers: { ...UPGRADE, Authorization: "Bearer nope" }, status: 401 },
    // Still configured, as a deployment that hasn't deleted the secret is (#338).
    { name: "the clients' retired shared token", url: SESSION_URL, headers: { ...UPGRADE, Authorization: `Bearer ${RETIRED_TOKEN}` }, status: 401 },
    { name: "an unknown Volume, without a token", url: "https://flarefs.test/v1/volumes/nope/session", headers: UPGRADE, status: 401 },
    { name: "an unknown Volume", url: "https://flarefs.test/v1/volumes/nope/session", headers: UPGRADE, key: true, status: 404 },
    { name: "an unknown path", url: "https://flarefs.test/", headers: UPGRADE, key: true, status: 404 },
    { name: "no WebSocket upgrade", url: SESSION_URL, headers: {}, key: true, status: 426 },
  ])("refuses $name", async ({ url, headers, key, status }) => {
    const response = await sessionRequest(url, key === true ? { ...headers, ...(await devAuth()) } : headers);
    expect(response.status).toBe(status);
    expect(response.webSocket).toBeNull();
  });

  it("opens a Session with a key, as the Device it names", async () => {
    const { key, device } = await devKey();
    const client = await connect({ Authorization: `Bearer ${key}` }, (request) => exports.default.fetch(request));
    const reply = await client.call({ case: "hello", value: { protocolVersion: 1, machine: "ci", deviceId: device } });
    client.close();
    expect(reply.result.case).toBe("hello");
  });

  it("exchanges envelope messages over a Session's WebSocket", async () => {
    const client = await connect();
    const replies = [await client.call(hello()), await client.sendRaw(new Uint8Array([0xff, 0xff, 0xff]))];
    client.close();
    expect(replies.map((r) => r.result.case)).toEqual(["hello", "error"]);
    expect(replies[1]?.result.value).toMatchObject({ code: Code.BAD_MESSAGE });
  });
});
