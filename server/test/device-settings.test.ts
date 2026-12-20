import { env } from "cloudflare:workers";
import { createExecutionContext, runInDurableObject, waitOnExecutionContext } from "cloudflare:test";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { SettingsAnswer, VolumeSettingsAnswer } from "../src/device-settings";
import { MAX_BODY_BYTES } from "../src/device-settings";
import { readSettings } from "../src/volume/settings";
import worker from "../src/worker";
import { connect, toVolume } from "./client";
import { devAuth } from "./key";
import { TEST_ADMIN_TOKEN } from "./token";
import { WEB_ORIGIN, send as sendWeb } from "./web";

/** The operator's routes for Device settings (ADR 0029). */

const ADMIN = { Authorization: `Bearer ${TEST_ADMIN_TOKEN}` };

/** A request as the Worker receives it, which is how its fetch handler types it. */
const IncomingRequest = Request<unknown, IncomingRequestCfProperties>;

afterEach(() => {
  vi.restoreAllMocks();
});

/** A Volume of the test's own, which the Worker serves. */
function fresh(): string {
  return `settings-${crypto.randomUUID()}`;
}

function newDevice(): string {
  return Array.from(crypto.getRandomValues(new Uint8Array(16)), (b) => b.toString(16).padStart(2, "0")).join("");
}

/** Sends a request to the Worker, configured to serve Volume `id`. */
async function send(id: string, path: string, init: Omit<RequestInit, "headers"> & { headers?: Record<string, string> } = {}): Promise<Response> {
  const ctx = createExecutionContext();
  const environment = { ...env, FLAREFS_VOLUMES: [{ id, label: "Settings", users: ["svc:dev"] }] };
  const request = new Request(`https://flarefs.test/v1/admin/volumes/${path}`, { ...init, headers: { ...ADMIN, ...init.headers } });
  // The generated type has wrangler.jsonc's own Volumes as literals.
  const response = await worker.fetch(new IncomingRequest(request), environment as unknown as Env, ctx);
  await waitOnExecutionContext(ctx);
  return response;
}

function put(id: string, path: string, body: unknown): Promise<Response> {
  return send(id, path, { method: "PUT", body: JSON.stringify(body) });
}

const FLEET = {
  traces: true,
  metrics: true,
  endpoint: "https://otlp.example.com/otlp",
  headers: { Authorization: "Basic fleet-secret" },
  traceMinDurationMs: 5,
};

function stored(id: string, device: string | null): Promise<unknown> {
  return runInDurableObject(env.VOLUMES.get(env.VOLUMES.idFromName(id)), (_, { storage }) => readSettings(storage.sql, device));
}

describe("the Device settings routes", () => {
  it("replace the Volume's set, and show it with header values hidden", async () => {
    vi.spyOn(console, "log").mockImplementation(() => undefined);
    const id = fresh();
    const response = await put(id, `${id}/device-settings`, FLEET);
    expect(response.status).toBe(200);
    expect(response.headers.get("Cache-Control")).toBe("no-store");
    const shown = { ...FLEET, headers: { Authorization: "<set>" as const } };
    const text = await response.text();
    expect(text).not.toContain("fleet-secret");
    expect(JSON.parse(text)).toEqual({ volume: id, device: null, settings: shown });
    expect(await stored(id, null)).toEqual(FLEET);

    const get = await send(id, `${id}/device-settings`);
    expect(get.status).toBe(200);
    const body = await get.text();
    expect(body).not.toContain("fleet-secret");
    expect(JSON.parse(body)).toEqual({ volume: id, settings: shown, devices: [] } satisfies VolumeSettingsAnswer);

    // A PUT replaces the whole set.
    expect((await put(id, `${id}/device-settings`, { logs: true })).status).toBe(200);
    expect(await stored(id, null)).toEqual({ logs: true });
  });

  it("give a Device its own set, before its first Hello, and list it", async () => {
    vi.spyOn(console, "log").mockImplementation(() => undefined);
    const id = fresh();
    const [own, other] = [newDevice(), newDevice()];
    const response = await put(id, `${id}/device-settings/${own}`, { logs: true });
    expect(response.status).toBe(200);
    expect(await response.json<SettingsAnswer>()).toEqual({ volume: id, device: own, settings: { logs: true } });

    // Another Device says Hello, and so is seen.
    const before = Date.now();
    const client = await connect({}, toVolume(id, undefined, undefined, other));
    await client.call({ case: "hello", value: { protocolVersion: 1, machine: "laptop", deviceId: other } });
    client.close();

    const listing = await (await send(id, `${id}/device-settings`)).json<VolumeSettingsAnswer>();
    expect(listing.settings).toBeNull();
    const byId = new Map(listing.devices.map((d) => [d.device, d]));
    expect(byId.get(own)).toEqual({ device: own, firstHello: null, ownSettings: true });
    const seen = byId.get(other);
    expect(seen?.ownSettings).toBe(false);
    expect(Date.parse(seen?.firstHello ?? "")).toBeGreaterThanOrEqual(before - 1000);

    const device = await (await send(id, `${id}/device-settings/${other}`)).json<SettingsAnswer>();
    expect(device).toEqual({ volume: id, device: other, settings: null });
  });

  it("remove a set", async () => {
    vi.spyOn(console, "log").mockImplementation(() => undefined);
    const id = fresh();
    const device = newDevice();
    await put(id, `${id}/device-settings`, FLEET);
    await put(id, `${id}/device-settings/${device}`, { logs: true });
    expect((await send(id, `${id}/device-settings/${device}`, { method: "DELETE" })).status).toBe(204);
    expect(await stored(id, device)).toBeNull();
    expect(await stored(id, null)).toEqual(FLEET);
    expect((await send(id, `${id}/device-settings`, { method: "DELETE" })).status).toBe(204);
    expect(await stored(id, null)).toBeNull();
    // Removing what isn't there is no change.
    expect((await send(id, `${id}/device-settings`, { method: "DELETE" })).status).toBe(204);
  });

  it("log one line for each change, naming the fields, never a header's value", async () => {
    const log = vi.spyOn(console, "log").mockImplementation(() => undefined);
    const id = fresh();
    const device = newDevice();
    await put(id, `${id}/device-settings`, FLEET);
    await put(id, `${id}/device-settings`, { ...FLEET, headers: { Authorization: "Basic rotated-secret" } });
    await put(id, `${id}/device-settings`, { ...FLEET, headers: { Authorization: "Basic rotated-secret" } });
    await put(id, `${id}/device-settings/${device}`, { traces: false });
    await send(id, `${id}/device-settings/${device}`, { method: "DELETE" });
    await send(id, `${id}/device-settings/${device}`, { method: "DELETE" });
    // An empty set changes no field, but lists the Device.
    await put(id, `${id}/device-settings/${device}`, {});
    await put(id, `${id}/device-settings/${device}`, {});
    await send(id, `${id}/device-settings/${device}`, { method: "DELETE" });
    const lines = log.mock.calls.map(([line]) => line as unknown).filter((line) => (line as { message?: string }).message === "changed Device settings");
    expect(lines).toEqual([
      { message: "changed Device settings", volume: id, device: null, set: "created", changed: ["traces", "metrics", "endpoint", "headers", "traceMinDurationMs"] },
      { message: "changed Device settings", volume: id, device: null, changed: ["headers"] },
      { message: "changed Device settings", volume: id, device, set: "created", changed: ["traces"] },
      { message: "changed Device settings", volume: id, device, set: "removed", changed: ["traces"] },
      { message: "changed Device settings", volume: id, device, set: "created", changed: [] },
      { message: "changed Device settings", volume: id, device, set: "removed", changed: [] },
    ]);
    expect(JSON.stringify(log.mock.calls)).not.toMatch(/fleet-secret|rotated-secret/);
  });

  it("take the largest valid set, with every header value escaped in JSON", async () => {
    vi.spyOn(console, "log").mockImplementation(() => undefined);
    const id = fresh();
    const headers = Object.fromEntries(Array.from({ length: 16 }, (_, i) => [`X-${String(i).padStart(62, "0")}`, i % 2 === 0 ? '"'.repeat(4096) : "\\".repeat(4096)]));
    const largest = { traces: true, metrics: true, logs: true, endpoint: `https://otlp.example.com/${"a".repeat(2000)}`, headers, traceMinDurationMs: 3_600_000 };
    const body = JSON.stringify(largest, null, 2);
    expect(body.length).toBeGreaterThan(128 * 1024);
    const response = await send(id, `${id}/device-settings`, { method: "PUT", body });
    expect(response.status).toBe(200);
    expect(await stored(id, null)).toEqual(largest);
  });

  it.each<{ name: string; body: string; status: number }>([
    { name: "a body that isn't JSON", body: "{", status: 400 },
    { name: "a body that isn't an object", body: "[]", status: 400 },
    { name: "an unknown field", body: JSON.stringify({ resource: "x" }), status: 400 },
    { name: "an http endpoint", body: JSON.stringify({ endpoint: "http://otlp.example.com" }), status: 400 },
    { name: "headers without an endpoint", body: JSON.stringify({ headers: { Authorization: "Basic x" } }), status: 400 },
    { name: "a body too large", body: JSON.stringify({ endpoint: `https://o.example.com/${"a".repeat(MAX_BODY_BYTES)}` }), status: 413 },
  ])("refuse $name, and store nothing", async ({ body, status }) => {
    const id = fresh();
    const response = await send(id, `${id}/device-settings`, { method: "PUT", body });
    expect(response.status).toBe(status);
    expect(await stored(id, null)).toBeNull();
  });

  it("refuse an unknown Volume, a Device ID that isn't one, and other methods", async () => {
    const id = fresh();
    expect((await send(id, "other/device-settings")).status).toBe(404);
    expect((await send(id, `${id}/device-settings/NOT-A-DEVICE`)).status).toBe(400);
    expect((await send(id, `${id}/device-settings/${newDevice()}/more`)).status).toBe(404);
    const post = await send(id, `${id}/device-settings`, { method: "POST", body: "{}" });
    expect(post.status).toBe(405);
    expect(post.headers.get("Allow")).toBe("GET, PUT, DELETE");
  });

  it("refuse a missing or wrong admin token, and clients' credentials", async () => {
    const id = fresh();
    const headers: Record<string, string>[] = [{ Authorization: "" }, { Authorization: "Bearer not-the-admin-token-0123456789abcdef" }, await devAuth()];
    for (const h of headers) {
      const response = await send(id, `${id}/device-settings`, { method: "PUT", body: JSON.stringify(FLEET), headers: h });
      expect(response.status).toBe(401);
    }
    expect(await stored(id, null)).toBeNull();
  });

  it("aren't served on the web hostname", async () => {
    const url = `${WEB_ORIGIN}/v1/admin/volumes/dev/device-settings`;
    const put = await sendWeb(new Request(url, { method: "PUT", headers: { ...ADMIN, Origin: WEB_ORIGIN }, body: JSON.stringify(FLEET) }));
    expect(put.status).toBeGreaterThanOrEqual(400);
    expect(await stored("dev", null)).toBeNull();
    const get = await sendWeb(new Request(url, { headers: ADMIN }));
    expect(get.status).toBeGreaterThanOrEqual(400);
    expect(await get.text()).not.toContain("devices");
  });
});
