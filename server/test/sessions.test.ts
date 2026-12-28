import { env, exports } from "cloudflare:workers";
import { evictDurableObject, runInDurableObject } from "cloudflare:test";
import { describe, expect, it, vi } from "vitest";
import { Code, type Reply } from "../src/gen/flarefs/v1/flarefs_pb";
import { EXPIRED_CLOSE } from "../src/volume/object";
import { graceSessionsExcept, isValidMachine } from "../src/volume/sessions";
import { TEST_PRINCIPAL, connect, hello } from "./client";
import { devKey } from "./key";

const dev = (): DurableObjectStub => env.VOLUMES.get(env.VOLUMES.idFromName("dev"));

function sessionRow(id: string): Promise<{ principal: string; machine: string } | null> {
  return runInDurableObject(dev(), (_, state) => {
    const row = state.storage.sql
      .exec<{ principal: string; machine: string }>(
        "SELECT principal, machine FROM sessions WHERE session = ?",
        id,
      )
      .toArray()[0];
    return row ?? null;
  });
}

function sessionOf(reply: Reply): string {
  if (reply.result.case !== "hello") {
    throw new Error(`expected a HelloResult, got ${JSON.stringify(reply.result.value)}`);
  }
  return reply.result.value.session;
}

function codeOf(reply: Reply): Code | undefined {
  return reply.result.case === "error" ? reply.result.value.code : undefined;
}

describe("Hello", () => {
  it("starts a Session, recorded with its principal and machine", async () => {
    const client = await connect();
    const reply = await client.call(hello("DESKTOP-1"));
    const session = sessionOf(reply);
    expect(session).toMatch(/^[0-9a-f-]{36}$/);
    expect(reply.result.value).toMatchObject({ volumeLabel: "FlareFS dev" });
    expect(await sessionRow(session)).toEqual({ principal: TEST_PRINCIPAL, machine: "DESKTOP-1" });
    client.close();
  });

  it("ignores identity headers sent by the client", async () => {
    // Through the Worker, which sets them.
    const { key, device } = await devKey();
    const client = await connect(
      {
        Authorization: `Bearer ${key}`,
        "X-FlareFS-Principal": "someone-else",
        "X-FlareFS-Volume-Label": "Forged",
      },
      (request) => exports.default.fetch(request),
    );
    const reply = await client.call({ case: "hello", value: { protocolVersion: 1, machine: "test-machine", deviceId: device } });
    expect(reply.result.value).toMatchObject({ volumeLabel: "FlareFS dev" });
    expect(await sessionRow(sessionOf(reply))).toMatchObject({ principal: "svc:dev" });
    client.close();
  });

  it.each([
    { name: "another protocol version", call: { case: "hello" as const, value: { protocolVersion: 2, machine: "m" } }, code: Code.UNSUPPORTED_PROTOCOL },
    { name: "no protocol version", call: { case: "hello" as const, value: { machine: "m" } }, code: Code.UNSUPPORTED_PROTOCOL },
    { name: "an empty machine name", call: hello(""), code: Code.INVALID_ARGUMENT },
    { name: "a 256-character machine name", call: hello("m".repeat(256)), code: Code.INVALID_ARGUMENT },
  ])("refuses $name, and starts no Session", async ({ call, code }) => {
    const client = await connect();
    expect(codeOf(await client.call(call))).toBe(code);
    // The WebSocket can still start a Session afterwards.
    expect((await client.call(hello())).result.case).toBe("hello");
    client.close();
  });

  it("refuses a second Hello on the same WebSocket", async () => {
    const client = await connect();
    const first = sessionOf(await client.call(hello()));
    expect(codeOf(await client.call(hello()))).toBe(Code.SESSION_EXISTS);
    expect(await sessionRow(first)).not.toBeNull();
    client.close();
  });
});

describe("a Session", () => {
  it("ends when its WebSocket closes", async () => {
    const client = await connect();
    const session = sessionOf(await client.call(hello()));
    client.close();
    await vi.waitFor(async () => {
      expect(await sessionRow(session)).toBeNull();
    });
  });

  it.each([
    ["1000, as at unmount", 1000],
    ["1001, as a browser leaving the page", 1001],
    ["4401, as its sign-in has ended", EXPIRED_CLOSE],
  ])("is answered when its client closes the WebSocket with %s", async (_, code) => {
    const client = await connect();
    await client.call(hello());
    client.closeWith(code);
    expect(await client.closed).toBe(code);
  });

  it("is answered when its client closes the WebSocket with no code", async () => {
    const client = await connect();
    await client.call(hello());
    client.drop();
    // What a close frame without a code is reported as.
    expect(await client.closed).toBe(1005);
  });

  it("keeps working after the object hibernates", async () => {
    const client = await connect();
    const session = sessionOf(await client.call(hello()));
    await evictDurableObject(dev());
    expect(await sessionRow(session)).not.toBeNull();
    // The WebSocket still knows its Session, so a second Hello is refused.
    expect(codeOf(await client.call(hello()))).toBe(Code.SESSION_EXISTS);
    client.close();
  });

  it("is ended when the object starts and its WebSocket is gone", async () => {
    await runInDurableObject(dev(), (_, state) => {
      state.storage.sql.exec(
        "INSERT INTO sessions (session, principal, machine, connected) VALUES ('stale', 'p', 'm', 1)",
      );
    });
    await evictDurableObject(dev());
    expect(await sessionRow("stale")).toBeNull();
  });
});

describe("isValidMachine", () => {
  it.each([
    { machine: "DESKTOP-EXAMPLE", ok: true },
    { machine: "m".repeat(255), ok: true },
    { machine: "", ok: false },
    { machine: "m".repeat(256), ok: false },
    { machine: "tab\there", ok: false },
    { machine: "del\u007f", ok: false },
  ])("$machine.length characters: $ok", ({ machine, ok }) => {
    expect(isValidMachine(machine)).toBe(ok);
  });

  it.each([
    { name: "a C1 control", character: "\u0085" },
    { name: "a line separator", character: "\u2028" },
    { name: "a paragraph separator", character: "\u2029" },
    { name: "a right-to-left override", character: "\u202e" },
    { name: "a direction isolate", character: "\u2066" },
    { name: "a right-to-left mark", character: "\u200f" },
  ])("refuses $name", ({ character }) => {
    expect(isValidMachine(`DESK${character}TOP`)).toBe(false);
  });

  it.each([
    { name: "Hebrew", machine: "מחשב-של-דנה" },
    { name: "Arabic", machine: "حاسوب-ليلى" },
    { name: "a zero-width joiner", machine: "\u{1f469}\u200d\u{1f4bb}" },
  ])("accepts $name", ({ machine }) => {
    expect(isValidMachine(machine)).toBe(true);
  });
});

describe("graceSessionsExcept", () => {
  it("deals only with the connected Sessions not listed, ending those without Handles", async () => {
    const stub = env.VOLUMES.get(env.VOLUMES.idFromName("close-except"));
    const left = await runInDurableObject(stub, (_, state) => {
      const { sql } = state.storage;
      for (const id of ["a", "b", "c"]) {
        sql.exec("INSERT INTO sessions (session, principal, machine, connected) VALUES (?, 'p', 'm', 1)", id);
      }
      const ended = graceSessionsExcept(sql, new Set(["b"]), 1000, 0n);
      return {
        ended: ended.sort(),
        left: sql.exec<{ session: string }>("SELECT session FROM sessions").toArray().map((r) => r.session),
      };
    });
    expect(left).toEqual({ ended: ["a", "c"], left: ["b"] });
  });
});
