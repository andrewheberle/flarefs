import { env } from "cloudflare:workers";
import { runInDurableObject } from "cloudflare:test";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { DeviceSettings, Reply } from "../src/gen/flarefs/v1/flarefs_pb";
import { MAX_HEADERS, deleteSettings, mergeSettings, parseSettings, putSettings, readSettings, SettingsError, type Settings } from "../src/volume/settings";
import { connect, toVolume } from "./client";

/** Device settings (ADR 0029): stored per Volume and Device, and given at Hello. */

afterEach(() => {
  vi.restoreAllMocks();
});

/** A new device ID, as a client makes one. */
function newDevice(): string {
  return Array.from(crypto.getRandomValues(new Uint8Array(16)), (b) => b.toString(16).padStart(2, "0")).join("");
}

/** A Volume of its own for one test. */
function fresh(): string {
  return `settings-${crypto.randomUUID()}`;
}

function stubOf(volume: string): DurableObjectStub {
  return env.VOLUMES.get(env.VOLUMES.idFromName(volume));
}

/** Puts `settings` for `device`, or the Volume's own if it's `null`, straight into Volume `volume`'s storage. */
async function put(volume: string, device: string | null, settings: Settings): Promise<void> {
  await runInDurableObject(stubOf(volume), (_, { storage }) => {
    putSettings(storage.sql, device, settings);
  });
}

/** Says Hello to Volume `volume`, with `deviceId` if it's given, and returns the Device settings it got. */
async function hello(volume: string, deviceId?: string): Promise<DeviceSettings | undefined> {
  const client = await connect({}, toVolume(volume, undefined, undefined, deviceId));
  const reply: Reply = await client.call({ case: "hello", value: { protocolVersion: 1, machine: "test-machine", deviceId } });
  client.close();
  if (reply.result.case !== "hello") {
    throw new Error(`expected a HelloResult, got ${JSON.stringify(reply.result.value)}`);
  }
  return reply.result.value.deviceSettings;
}

const FLEET: Settings = {
  traces: true,
  metrics: true,
  endpoint: "https://otlp.example.com/otlp",
  headers: { Authorization: "Basic fleet-secret" },
  traceMinDurationMs: 5,
};

describe("Device settings at Hello", () => {
  it("aren't given by default", async () => {
    expect(await hello(fresh(), newDevice())).toBeUndefined();
  });

  it("give the Volume's set to every Device", async () => {
    const volume = fresh();
    await put(volume, null, FLEET);
    for (const device of [newDevice(), newDevice()]) {
      const settings = await hello(volume, device);
      expect(settings?.telemetry).toMatchObject({
        traces: true,
        metrics: true,
        endpoint: "https://otlp.example.com/otlp",
        headers: { Authorization: "Basic fleet-secret" },
        traceMinDurationMs: 5,
      });
      expect(settings?.telemetry?.logs).toBeUndefined();
    }
  });

  it("give a Device its own set alone, and not another Device", async () => {
    const volume = fresh();
    const [mine, other] = [newDevice(), newDevice()];
    await put(volume, mine, { logs: true });
    expect((await hello(volume, mine))?.telemetry).toMatchObject({ logs: true, headers: {} });
    expect(await hello(volume, other)).toBeUndefined();
  });

  it("merge a Device's own set over the Volume's field by field", async () => {
    const volume = fresh();
    const device = newDevice();
    await put(volume, null, FLEET);
    await put(volume, device, { traces: false, logs: true });
    const telemetry = (await hello(volume, device))?.telemetry;
    expect(telemetry).toMatchObject({
      traces: false,
      metrics: true,
      logs: true,
      endpoint: FLEET.endpoint,
      headers: FLEET.headers,
      traceMinDurationMs: 5,
    });
  });

  it("take the endpoint and its headers as one pair: a Device's endpoint never gets the Volume's headers", async () => {
    const volume = fresh();
    const device = newDevice();
    await put(volume, null, FLEET);
    await put(volume, device, { endpoint: "https://collector.example.net" });
    const telemetry = (await hello(volume, device))?.telemetry;
    expect(telemetry?.endpoint).toBe("https://collector.example.net");
    expect(telemetry?.headers).toEqual({});
    // The other fields still come from the Volume's set.
    expect(telemetry?.traces).toBe(true);
  });

  it("keep a header named __proto__, from storage to the HelloResult", async () => {
    const volume = fresh();
    const device = newDevice();
    const settings: unknown = JSON.parse('{"endpoint": "https://otlp.example.com", "headers": {"__proto__": "kept", "X-Auth": "also"}}');
    await runInDurableObject(stubOf(volume), (_, { storage }) => {
      putSettings(storage.sql, null, settings);
      expect(Object.entries(readSettings(storage.sql, null)?.headers ?? {})).toEqual([
        ["__proto__", "kept"],
        ["X-Auth", "also"],
      ]);
    });
    const headers = (await hello(volume, device))?.telemetry?.headers ?? {};
    expect(Object.entries(headers)).toEqual([
      ["__proto__", "kept"],
      ["X-Auth", "also"],
    ]);
  });

  it("aren't given to a Hello that names no Device", async () => {
    const volume = fresh();
    await put(volume, null, FLEET);
    expect(await hello(volume)).toBeUndefined();
  });

  it("leave out a stored set that isn't valid, without logging its values, and still answer", async () => {
    const error = vi.spyOn(console, "error").mockImplementation(() => undefined);
    const volume = fresh();
    const device = newDevice();
    await put(volume, device, { logs: true });
    await runInDurableObject(stubOf(volume), (_, { storage }) => {
      storage.sql.exec(
        "INSERT INTO device_settings (device, settings) VALUES ('', ?)",
        JSON.stringify({ headers: { Authorization: "Basic leaked-secret" } }),
      );
    });
    expect((await hello(volume, device))?.telemetry).toMatchObject({ logs: true, headers: {} });
    expect(error).toHaveBeenCalledWith(expect.objectContaining({ message: "a stored set of Device settings isn't valid" }));
    expect(JSON.stringify(error.mock.calls)).not.toContain("leaked-secret");
  });
});

describe("storing Device settings", () => {
  it("replaces a set, reads it back, and deletes it", async () => {
    const device = newDevice();
    await runInDurableObject(stubOf(fresh()), (_, { storage }) => {
      const { sql } = storage;
      expect(readSettings(sql, device)).toBeNull();
      putSettings(sql, device, FLEET);
      putSettings(sql, device, { logs: false });
      expect(readSettings(sql, device)).toEqual({ logs: false });
      expect(readSettings(sql, null)).toBeNull();
      expect(deleteSettings(sql, device)).toBe(true);
      expect(deleteSettings(sql, device)).toBe(false);
      expect(readSettings(sql, device)).toBeNull();
    });
  });

  it("refuses a device ID that isn't one", async () => {
    await runInDurableObject(stubOf(fresh()), (_, { storage }) => {
      expect(() => putSettings(storage.sql, "NOT-A-DEVICE", {})).toThrow(SettingsError);
      expect(() => putSettings(storage.sql, "", {})).toThrow(SettingsError);
    });
  });

  it("refuses an invalid set and stores nothing", async () => {
    const device = newDevice();
    await runInDurableObject(stubOf(fresh()), (_, { storage }) => {
      expect(() => putSettings(storage.sql, device, { endpoint: "http://insecure.example.com" })).toThrow(SettingsError);
      expect(readSettings(storage.sql, device)).toBeNull();
    });
  });
});

describe("parseSettings", () => {
  const manyHeaders = Object.fromEntries(Array.from({ length: MAX_HEADERS + 1 }, (_, i) => [`x-h${String(i)}`, "v"]));
  it.each([
    { name: "not an object", value: [] },
    { name: "an unknown field", value: { resource: "x" } },
    { name: "a switch that isn't a boolean", value: { traces: "yes" } },
    { name: "an http endpoint", value: { endpoint: "http://otlp.example.com" } },
    { name: "an endpoint that isn't a URL", value: { endpoint: "otlp.example.com" } },
    { name: "an endpoint holding credentials", value: { endpoint: "https://user:pass@otlp.example.com" } },
    { name: "an endpoint too long", value: { endpoint: `https://otlp.example.com/${"a".repeat(2048)}` } },
    { name: "headers without an endpoint", value: { headers: { Authorization: "Bearer x" } } },
    { name: "a header name that isn't a token", value: { endpoint: "https://o.example.com", headers: { "bad name": "x" } } },
    { name: "a header value with a control character", value: { endpoint: "https://o.example.com", headers: { A: "x\ny" } } },
    { name: "a header value that isn't ASCII", value: { endpoint: "https://o.example.com", headers: { A: "\xe9" } } },
    { name: "an empty header value", value: { endpoint: "https://o.example.com", headers: { A: "" } } },
    { name: "a header given twice", value: { endpoint: "https://o.example.com", headers: { A: "x", a: "y" } } },
    { name: "too many headers", value: { endpoint: "https://o.example.com", headers: manyHeaders } },
    { name: "a negative minimum duration", value: { traceMinDurationMs: -1 } },
    { name: "a fractional minimum duration", value: { traceMinDurationMs: 1.5 } },
  ])("refuses $name", ({ value }) => {
    expect(() => parseSettings(value)).toThrow(SettingsError);
  });

  it("never puts a header's value in its error", () => {
    let caught: unknown;
    try {
      parseSettings({ endpoint: "https://o.example.com", headers: { Authorization: "Basic secret\x01" } });
    } catch (err) {
      caught = err;
    }
    expect(caught).toBeInstanceOf(SettingsError);
    expect(caught instanceof Error ? caught.message : "").not.toContain("secret");
  });

  it("accepts an empty set, and a full one with spaces inside a header value", () => {
    expect(parseSettings({})).toEqual({});
    expect(parseSettings(FLEET)).toEqual(FLEET);
    expect(parseSettings({ traceMinDurationMs: 0 })).toEqual({ traceMinDurationMs: 0 });
  });
});

describe("mergeSettings", () => {
  it.each<{ name: string; volume: Settings | null; device: Settings | null; want: Settings }>([
    { name: "neither", volume: null, device: null, want: {} },
    { name: "the Volume's alone", volume: FLEET, device: null, want: FLEET },
    { name: "the Device's alone", volume: null, device: { logs: true }, want: { logs: true } },
    {
      name: "the Device's endpoint without headers over the Volume's pair",
      volume: { endpoint: "https://a.example.com", headers: { A: "1" } },
      device: { endpoint: "https://b.example.com" },
      want: { endpoint: "https://b.example.com" },
    },
    {
      name: "the Volume's pair when the Device gives no endpoint",
      volume: { endpoint: "https://a.example.com", headers: { A: "1" } },
      device: { traces: false },
      want: { traces: false, endpoint: "https://a.example.com", headers: { A: "1" } },
    },
    {
      name: "a Device's off over the Volume's on",
      volume: { traces: true, traceMinDurationMs: 5 },
      device: { traces: false, traceMinDurationMs: 0 },
      want: { traces: false, traceMinDurationMs: 0 },
    },
  ])("merges $name", ({ volume, device, want }) => {
    expect(mergeSettings(volume, device)).toEqual(want);
  });
});
