import { env } from "cloudflare:workers";
import { runInDurableObject } from "cloudflare:test";
import { beforeAll, describe, expect, it } from "vitest";
import type { RevocationReport } from "../src/admin";
import type { Principal } from "../src/auth";
import { Disposition, type Reply } from "../src/gen/flarefs/v1/flarefs_pb";
import { setSessionHeaders } from "../src/mcp/session";
import { accountSessionKeyOf, sessionKeyOf } from "../src/service";
import type { VolumeObject } from "../src/volume/object";
import { connect, hello, type TestClient } from "./client";
import { ORIGIN, oauthEnv, signInCli, standInForProvider, type Provider, type Tokens } from "./oidc";
import { TEST_ADMIN_TOKEN } from "./token";
import { send } from "./web";

/** The Volume the tests' Sessions open, which everyone who signs in may use. */
const open = (): DurableObjectStub<VolumeObject> => env.VOLUMES.get(env.VOLUMES.idFromName("open"));

let provider: Provider;

beforeAll(async () => {
  provider = await standInForProvider();
});

/** A Device of the test's own. */
function newDevice(): string {
  return crypto.randomUUID().replaceAll("-", "");
}

/** Someone of the test's own, as KV and the Volume outlive it. */
function newEmail(): string {
  return `${crypto.randomUUID()}@example.com`;
}

/** Opens a Session on the open Volume with `tokens`, through the Worker, as a client that renews. */
async function mount(tokens: Tokens, device: string): Promise<TestClient> {
  const client = await connect({ Authorization: `Bearer ${tokens.access_token}` }, (request) =>
    send(new Request(`${ORIGIN}/v1/volumes/open/session`, request), oauthEnv()),
  );
  const reply = await client.call({ case: "hello", value: { protocolVersion: 1, machine: "revoking", deviceId: device, renewsSignIn: true } });
  expect(reply.result.case).toBe("hello");
  return client;
}

/** Opens a WebSocket straight to the open Volume's object, from `principal`, as the Worker does once it has authenticated it. */
function connectAs(principal: Principal): Promise<TestClient> {
  return connect({}, (request) => {
    const headers = new Headers(request.headers);
    setSessionHeaders(headers, principal, { label: "Open" });
    return open().fetch(new Request(request, { headers }));
  });
}

/** Opens `name` through `client`, shared with no one, creating it if `create`. */
function openAlone(client: TestClient, name: string, create = false): Promise<Reply> {
  return client.call({
    case: "open",
    value: { path: [name], disposition: create ? Disposition.CREATE : Disposition.OPEN, access: { read: true, write: true }, share: {} },
  });
}

/** Deletes `email`'s Grant that issued `tokens` from the store, as KV does once it expires unused. */
async function expireGrant(email: string, tokens: Tokens): Promise<void> {
  const [userId, grantId] = tokens.refresh_token.split(":");
  expect(userId).toBe(encodeURIComponent(email));
  const key = `grant:${String(userId)}:${String(grantId)}`;
  expect(await env.OAUTH_KV.get(key)).not.toBeNull();
  await env.OAUTH_KV.delete(key);
}

/** Revokes by `query` as the operator. */
async function revoke(query: string): Promise<RevocationReport> {
  const response = await send(
    new Request(`${ORIGIN}/v1/admin/grants?${query}`, { method: "DELETE", headers: { Authorization: `Bearer ${TEST_ADMIN_TOKEN}` } }),
    oauthEnv(),
  );
  expect(response.status).toBe(200);
  return response.json<RevocationReport>();
}

/** The key of the Grant that `device`'s Session carries. */
async function grantKeyOf(device: string): Promise<string> {
  const keys = await runInDurableObject(open(), (_, state) =>
    state.getWebSockets().flatMap((ws) => {
      const a: unknown = ws.deserializeAttachment();
      return typeof a === "object" && a !== null && Reflect.get(a, "device") === device ? [String(Reflect.get(a, "grant"))] : [];
    }),
  );
  expect(keys).toHaveLength(1);
  return keys[0] ?? "";
}

describe("revoking by Principal or Device, once a Grant has expired (#453)", () => {
  it.each([
    { by: "principal", query: (email: string) => `principal=${email}` },
    { by: "device", query: (_: string, device: string) => `device=${device}` },
  ])("closes the Session by $by, releasing its Handles, and refuses its Grant's key", async ({ query }) => {
    const email = newEmail();
    const device = newDevice();
    const tokens = await signInCli(provider, device, { email });
    const a = await mount(tokens, device);
    expect((await openAlone(a, `held-${device}`, true)).result.case).toBe("open");
    const other = await connectAs({ name: newEmail() });
    await other.call(hello("other"));
    expect((await openAlone(other, `held-${device}`)).result.case).toBe("error");
    const grant = await grantKeyOf(device);
    await expireGrant(email, tokens);

    expect(await revoke(query(email, device))).toEqual({ revoked: 0, sessionsClosed: 1 });
    expect(await a.closed).toBe(1008);
    expect((await openAlone(other, `held-${device}`)).result.case).toBe("open");
    // Should KV's listing only have missed the Grant, it can't come straight back.
    await expect(connectAs({ name: email, grant, device })).rejects.toThrow("HTTP 401");
    other.close();
  });

  it("closes a Session whose Grant has gone along with one whose Grant is still there, counting each once", async () => {
    const email = newEmail();
    const [laptop, desktop] = [newDevice(), newDevice()];
    const live = await signInCli(provider, laptop, { email });
    const gone = await signInCli(provider, desktop, { email });
    const a = await mount(live, laptop);
    const b = await mount(gone, desktop);
    await expireGrant(email, gone);

    expect(await revoke(`principal=${email}`)).toEqual({ revoked: 1, sessionsClosed: 2 });
    expect(await Promise.all([a.closed, b.closed])).toEqual([1008, 1008]);
  });

  it("leaves service accounts' Sessions, and other Principals' and Devices', open", async () => {
    const email = newEmail();
    const device = newDevice();
    const account: Principal = { name: "svc:bystander", grant: sessionKeyOf(newDevice()), device };
    const robot = await connectAs(account);
    const theirs = newDevice();
    const otherDevice = await connectAs({ name: email, grant: crypto.randomUUID(), device: theirs });
    await otherDevice.call({ case: "hello", value: { protocolVersion: 1, machine: "bystander", deviceId: theirs } });
    const anotherDevice = newDevice();
    const otherPrincipal = await connectAs({ name: newEmail(), grant: crypto.randomUUID(), device: anotherDevice });

    // The account's Device, and its name.
    expect(await revoke(`device=${device}`)).toEqual({ revoked: 0, sessionsClosed: 0 });
    expect(await revoke("principal=svc:bystander")).toEqual({ revoked: 0, sessionsClosed: 0 });
    // Only the one Principal's.
    expect(await revoke(`principal=${email}`)).toEqual({ revoked: 0, sessionsClosed: 1 });
    expect(await otherDevice.closed).toBe(1008);
    for (const { client, deviceId } of [
      { client: robot, deviceId: device },
      { client: otherPrincipal, deviceId: anotherDevice },
    ]) {
      const reply = await client.call({ case: "hello", value: { protocolVersion: 1, machine: "bystander", deviceId } });
      expect(reply.result.case).toBe("hello");
      client.close();
    }
    // Its own route still closes it.
    const again = await connectAs(account);
    await again.call({ case: "hello", value: { protocolVersion: 1, machine: "bystander", deviceId: device } });
    expect(await open().closeSessions([accountSessionKeyOf(device)])).toBeGreaterThanOrEqual(1);
    expect(await again.closed).toBe(1008);
  });

  it("also closes a WebSocket that hasn't said Hello, without counting it as a Session, and a Session with no Grant", async () => {
    const email = newEmail();
    const grant = crypto.randomUUID();
    const waiting = await connectAs({ name: email, grant });
    const ungranted = await connectAs({ name: email });
    expect((await ungranted.call(hello())).result.case).toBe("hello");

    expect(await revoke(`principal=${email}`)).toEqual({ revoked: 0, sessionsClosed: 1 });
    expect(await Promise.all([waiting.closed, ungranted.closed])).toEqual([1008, 1008]);
    await expect(connectAs({ name: email, grant })).rejects.toThrow("HTTP 401");
  });

  it("closes nothing for one Grant that has gone, though its Principal has a Session open", async () => {
    const email = newEmail();
    const device = newDevice();
    const tokens = await signInCli(provider, device, { email });
    const a = await mount(tokens, device);
    await expireGrant(email, tokens);

    const grantId = tokens.refresh_token.split(":")[1];
    expect(await revoke(`principal=${email}&grant=${String(grantId)}`)).toEqual({ revoked: 0, sessionsClosed: 0 });
    expect((await openAlone(a, `still-${device}`, true)).result.case).toBe("open");
    a.close();
  });

  it("answers with zeros when there are no Grants and no Sessions", async () => {
    expect(await revoke(`principal=${newEmail()}`)).toEqual({ revoked: 0, sessionsClosed: 0 });
    expect(await revoke(`device=${newDevice()}`)).toEqual({ revoked: 0, sessionsClosed: 0 });
  });
});
