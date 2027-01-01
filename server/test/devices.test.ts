import { env } from "cloudflare:workers";
import { evictDurableObject, runInDurableObject } from "cloudflare:test";
import { afterEach, describe, expect, it, vi } from "vitest";
import { Code, type Reply } from "../src/gen/flarefs/v1/flarefs_pb";
import { CACHE_KEY_LENGTH, deviceKey, isDeviceId } from "../src/volume/devices";
import type { VolumeObject } from "../src/volume/object";
import { connect, toVolume } from "./client";

const dev = (): DurableObjectStub => env.VOLUMES.get(env.VOLUMES.idFromName("dev"));

/** A new device ID, as a client makes one. */
function newDevice(): string {
  return Array.from(crypto.getRandomValues(new Uint8Array(16)), (b) => b.toString(16).padStart(2, "0")).join("");
}

/** Says Hello on a new connection, with `deviceId` if it's given, and returns the reply. */
async function helloAs(deviceId?: string): Promise<Reply> {
  const client = await connect({}, toVolume("dev", undefined, undefined, deviceId));
  const reply = await client.call({ case: "hello", value: { protocolVersion: 1, machine: "test-machine", deviceId } });
  client.close();
  return reply;
}

function cacheKeyOf(reply: Reply): Uint8Array {
  if (reply.result.case !== "hello") {
    throw new Error(`expected a HelloResult, got ${JSON.stringify(reply.result.value)}`);
  }
  return reply.result.value.cacheKey;
}

describe("a Device's cache key", () => {
  afterEach(() => {
    vi.restoreAllMocks();
  });

  it("is made at the Device's first Hello, and the same one is given at every Hello after", async () => {
    const device = newDevice();
    const first = cacheKeyOf(await helloAs(device));
    expect(first).toHaveLength(CACHE_KEY_LENGTH);
    expect(cacheKeyOf(await helloAs(device))).toEqual(first);
    // Kept in storage, not only in the object's memory.
    await evictDurableObject(dev());
    expect(cacheKeyOf(await helloAs(device))).toEqual(first);
  });

  it("differs from Device to Device", async () => {
    const [a, b] = [newDevice(), newDevice()];
    expect(cacheKeyOf(await helloAs(a))).not.toEqual(cacheKeyOf(await helloAs(b)));
  });

  it("isn't stored if that's refused while it's being made, and one that's stored is still read", async () => {
    const volumeKey = { id: "1".repeat(32), key: crypto.getRandomValues(new Uint8Array(32)).buffer };
    const device = newDevice();
    await runInDurableObject(env.VOLUMES.get(env.VOLUMES.newUniqueId()), async (_, { storage: { sql } }) => {
      let refuse = false;
      const beforeStoring = (): void => {
        if (refuse) {
          throw new Error("not now");
        }
      };
      const making = deviceKey(sql, volumeKey, device, 1n, beforeStoring);
      refuse = true;
      await expect(making).rejects.toThrow("not now");
      expect(sql.exec("SELECT device FROM device_keys").toArray()).toEqual([]);
      refuse = false;
      const made = await deviceKey(sql, volumeKey, device, 2n, beforeStoring);
      refuse = true;
      expect(await deviceKey(sql, volumeKey, device, 3n, beforeStoring)).toEqual(made);
    });
  });

  it("is given to two Hellos from one Device at once as one key", async () => {
    const device = newDevice();
    const [a, b] = await Promise.all([helloAs(device), helloAs(device)]);
    expect(cacheKeyOf(a)).toEqual(cacheKeyOf(b));
    const rows = await runInDurableObject(dev(), (_, state) =>
      state.storage.sql.exec("SELECT device FROM device_keys WHERE device = ?", device).toArray().length,
    );
    expect(rows).toBe(1);
  });

  it("isn't given to a sign-in tied to no Device, such as the web app's, whose Hello can't name one", async () => {
    const client = await connect();
    const reply = await client.call({ case: "hello", value: { protocolVersion: 1, machine: "test-machine", deviceId: newDevice() } });
    client.close();
    expect(reply.result.case === "error" ? reply.result.value.code : undefined).toBe(Code.ACCESS_DENIED);
  });

  it("isn't given without a device ID, so an older client still mounts", async () => {
    expect(cacheKeyOf(await helloAs())).toHaveLength(0);
  });

  it("is stored wrapped, not as the key itself", async () => {
    const device = newDevice();
    const key = cacheKeyOf(await helloAs(device));
    const wrapped = await runInDurableObject(dev(), (_, state) =>
      state.storage.sql.exec<{ wrapped: ArrayBuffer }>("SELECT wrapped FROM device_keys WHERE device = ?", device).one().wrapped,
    );
    const hex = (b: Uint8Array): string => Array.from(b, (x) => x.toString(16).padStart(2, "0")).join("");
    expect(hex(new Uint8Array(wrapped))).not.toContain(hex(key));
  });

  it.each([
    { name: "upper case", id: newDevice().toUpperCase() },
    { name: "too short", id: newDevice().slice(1) },
    { name: "too long", id: `${newDevice()}0` },
    { name: "not hex", id: `${newDevice().slice(1)}g` },
  ])("refuses a device ID that's $name", async ({ id }) => {
    const reply = await helloAs(id);
    expect(reply.result.case === "error" ? reply.result.value.code : undefined).toBe(Code.INVALID_ARGUMENT);
  });

  it("starts no Session for a WebSocket that closed while its Hello waited for the key", async () => {
    // A fresh start, so the Hello waits for the Volume's key.
    await runInDurableObject(dev(), () => undefined);
    await evictDurableObject(dev());
    const machine = `closed-${crypto.randomUUID()}`;
    const device = newDevice();
    const client = await connect({}, toVolume("dev", undefined, undefined, device));
    void client.call({ case: "hello", value: { protocolVersion: 1, machine, deviceId: device } });
    client.close();
    // Long enough for the key to load and the Hello to finish.
    await new Promise((resolve) => setTimeout(resolve, 200));
    const sessions = await runInDurableObject(dev(), (_, state) =>
      state.storage.sql.exec("SELECT session FROM sessions WHERE machine = ?", machine).toArray().length,
    );
    expect(sessions).toBe(0);
  });

  it("closes the WebSocket when the Volume's key can't be had, rather than answer without one", async () => {
    const error = vi.spyOn(console, "error").mockImplementation(() => undefined);
    const stub: DurableObjectStub<VolumeObject> = env.VOLUMES.get(env.VOLUMES.idFromName("dev"));
    await stub.chunkKey(); // So the Volume has its key.
    const saved = await runInDurableObject(stub, (_, state) => {
      const row = state.storage.sql.exec<{ master_id: string }>("SELECT master_id FROM volume_key").one();
      // Wrapped by a master key that isn't bound.
      state.storage.sql.exec("UPDATE volume_key SET master_id = '0000000000000000'");
      return row.master_id;
    });
    await evictDurableObject(stub);
    try {
      const device = newDevice();
      const client = await connect({}, toVolume("dev", undefined, undefined, device));
      void client.call({ case: "hello", value: { protocolVersion: 1, machine: "test-machine", deviceId: device } });
      expect(await client.closed).toBe(1011);
      expect(error).toHaveBeenCalledWith(expect.objectContaining({ message: "a Device's cache key" }));
    } finally {
      await runInDurableObject(stub, (_, state) => {
        state.storage.sql.exec("UPDATE volume_key SET master_id = ?", saved);
      });
      await evictDurableObject(stub);
    }
  });
});

describe("isDeviceId", () => {
  it("accepts 32 lowercase hex characters only", () => {
    expect(isDeviceId("0123456789abcdef0123456789abcdef")).toBe(true);
    expect(isDeviceId("")).toBe(false);
  });
});
