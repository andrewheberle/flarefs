import { create, fromBinary, toBinary } from "@bufbuild/protobuf";
import { exports } from "cloudflare:workers";
import { describe, expect, it } from "vitest";
import {
  ClientMessageSchema,
  Code,
  ServerMessageSchema,
  type ServerMessage,
} from "../src/gen/flarefs/v1/flarefs_pb";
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
    { name: "no WebSocket upgrade", url: SESSION_URL, headers: AUTH, status: 426 },
  ])("refuses $name", async ({ url, headers, status }) => {
    const response = await sessionRequest(url, headers);
    expect(response.status).toBe(status);
    expect(response.webSocket).toBeNull();
  });

  it("exchanges envelope messages over a Session's WebSocket", async () => {
    const response = await sessionRequest(SESSION_URL, { ...UPGRADE, ...AUTH });
    expect(response.status).toBe(101);
    const ws = response.webSocket;
    if (ws === null) {
      throw new Error("no WebSocket in the response");
    }
    ws.accept();
    // Binary messages reach this end as Blobs, in the order they were sent.
    const blobs: Blob[] = [];
    const received = new Promise<void>((resolve) => {
      ws.addEventListener("message", (event) => {
        if (event.data instanceof Blob) {
          blobs.push(event.data);
        }
        if (blobs.length === 2) {
          resolve();
        }
      });
    });

    ws.send(toBinary(ClientMessageSchema, create(ClientMessageSchema, {
      id: 7n,
      call: { case: "hello", value: { protocolVersion: 1, machine: "test" } },
    })));
    ws.send(new Uint8Array([0xff, 0xff, 0xff]));
    await received;
    ws.close();
    const replies: ServerMessage[] = await Promise.all(
      blobs.map(async (b) => fromBinary(ServerMessageSchema, new Uint8Array(await b.arrayBuffer()))),
    );

    expect(replies.map((m) => m.kind.case === "reply" && m.kind.value)).toMatchObject([
      { id: 7n, result: { case: "error", value: { code: Code.UNIMPLEMENTED } } },
      { id: 0n, result: { case: "error", value: { code: Code.BAD_MESSAGE } } },
    ]);
  });
});
