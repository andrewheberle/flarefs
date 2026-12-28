import { env } from "cloudflare:workers";
import { adminSecretsStore, createExecutionContext, evictDurableObject, runInDurableObject, waitOnExecutionContext } from "cloudflare:test";
import { describe, expect, it } from "vitest";
import { serveAdmin, type AdminVolume, type MasterKeyReport } from "../src/admin";
import type { GrantStore, GrantView } from "../src/oauth";
import { chunkCipher } from "../src/volume/cipher";
import { recordChunk, sealedChunkKey } from "../src/volume/chunks";
import { readMasterKey, volumeKey } from "../src/volume/keys";
import worker from "../src/worker";
import { TEST_PREVIOUS_MASTER_KEY } from "./secrets";
import { devAuth } from "./key";
import { RETIRED_TOKEN, TEST_ADMIN_TOKEN } from "./token";

const REPORT_URL = "https://flarefs.test/v1/admin/master-keys";

/** A request as the Worker receives it, which is how its fetch handler types it. */
const IncomingRequest = Request<unknown, IncomingRequestCfProperties>;

async function send(request: Request): Promise<Response> {
  const ctx = createExecutionContext();
  const response = await worker.fetch(new IncomingRequest(request), env, ctx);
  await waitOnExecutionContext(ctx);
  return response;
}

/** Runs the master key report as the operator. */
async function report(): Promise<MasterKeyReport> {
  const response = await send(new Request(REPORT_URL, { method: "POST", headers: { Authorization: `Bearer ${TEST_ADMIN_TOKEN}` } }));
  expect(response.status).toBe(200);
  // The Worker answers with a MasterKeyReport; the tests check its fields.
  return response.json<MasterKeyReport>();
}

const dev = (): DurableObjectStub => env.VOLUMES.get(env.VOLUMES.idFromName("dev"));

/** 32 random bytes in base64, as a master key's secret holds them. */
const randomSecret = (): string => btoa(String.fromCharCode(...crypto.getRandomValues(new Uint8Array(32))));

/** The dev Volume's key row: which master key wraps it, and the wrapping. */
function keyRow(): Promise<{ master_id: string; wrapped: number[] } | undefined> {
  return runInDurableObject(dev(), (_, state) => {
    const row = state.storage.sql.exec<{ master_id: string; wrapped: ArrayBuffer }>("SELECT master_id, wrapped FROM volume_key").toArray()[0];
    return row && { master_id: row.master_id, wrapped: Array.from(new Uint8Array(row.wrapped)) };
  });
}

/** Sets the previous master key's secret to `value`, as binding another key there would. */
async function setPrevious(value: string): Promise<void> {
  using admin = adminSecretsStore(env.FLAREFS_MASTER_KEY_PREVIOUS);
  const entry = (await admin.list()).find((s) => s.name === "flarefs-master-key-previous");
  if (entry?.metadata === undefined) {
    throw new Error("the previous master key's secret isn't seeded");
  }
  await admin.update(value, entry.metadata.uuid);
}

/** For a Volume no test rolls back. */
const noRollback: AdminVolume["rollback"] = {
  begin: () => Promise.reject(new Error("unused")),
  restart: () => Promise.reject(new Error("unused")),
  finish: () => Promise.reject(new Error("unused")),
};

/** For a Volume no test gives Device settings. */
const noSettings: AdminVolume["settings"] = {
  put: () => Promise.reject(new Error("unused")),
  remove: () => Promise.reject(new Error("unused")),
  read: () => Promise.reject(new Error("unused")),
  devices: () => Promise.reject(new Error("unused")),
};

/** For a Volume no test repairs. */
const noLost: AdminVolume["lost"] = {
  page: () => Promise.reject(new Error("unused")),
  repair: () => Promise.reject(new Error("unused")),
  keys: { current: () => Promise.reject(new Error("unused")), refresh: () => Promise.reject(new Error("unused")) },
};

describe("the admin routes", () => {
  it.each<{ name: string; headers: Record<string, string> }>([
    { name: "no token", headers: {} },
    { name: "clients' retired shared token", headers: { Authorization: `Bearer ${RETIRED_TOKEN}` } },
    { name: "a wrong token", headers: { Authorization: "Bearer not-the-admin-token-0123456789abcdef" } },
  ])("refuse $name", async ({ headers }) => {
    const response = await send(new Request(REPORT_URL, { method: "POST", headers }));
    expect(response.status).toBe(401);
  });

  it("refuse a GET of the report, which re-wraps", async () => {
    const response = await send(new Request(REPORT_URL, { headers: { Authorization: `Bearer ${TEST_ADMIN_TOKEN}` } }));
    expect(response.status).toBe(405);
    expect(response.headers.get("Allow")).toBe("POST");
  });

  it("answer 404 for a path they don't serve", async () => {
    const response = await send(
      new Request("https://flarefs.test/v1/admin/nope", { method: "POST", headers: { Authorization: `Bearer ${TEST_ADMIN_TOKEN}` } }),
    );
    expect(response.status).toBe(404);
  });

  it("don't exist without an admin token", async () => {
    const response = await serveAdmin(new Request(REPORT_URL, { method: "POST", headers: { Authorization: "Bearer x" } }), null, []);
    expect(response.status).toBe(404);
  });
});

describe("the master key report (#189)", () => {
  it("counts a Volume it can't reach, and one without a key as done", async () => {
    const response = await serveAdmin(
      new Request(REPORT_URL, { method: "POST", headers: { Authorization: `Bearer ${TEST_ADMIN_TOKEN}` } }),
      TEST_ADMIN_TOKEN,
      [
        { id: "empty", keyStatus: () => Promise.resolve({ state: "none" }), closeSessions: () => Promise.resolve(0), rollback: noRollback, lost: noLost, settings: noSettings },
        { id: "gone", keyStatus: () => Promise.reject(new Error("object reset")), closeSessions: () => Promise.resolve(0), rollback: noRollback, lost: noLost, settings: noSettings },
      ],
    );
    expect(await response.json()).toEqual({
      volumes: [
        { volume: "empty", state: "none" },
        { volume: "gone", state: "error", master: "", error: "object reset" },
      ],
      remaining: 1,
    });
  });

  it("lists a key it can't re-wrap, changing nothing, then re-wraps it once its master key is bound as previous", async () => {
    // A Volume whose key a master key that isn't bound wraps, with a chunk
    // sealed under it.
    const oldSecret = randomSecret();
    const old = await readMasterKey({ get: () => Promise.resolve(oldSecret) });
    const bytes = crypto.getRandomValues(new Uint8Array(200));
    const hash = Array.from(new Uint8Array(await crypto.subtle.digest("SHA-256", bytes)), (b) => b.toString(16).padStart(2, "0")).join("");
    const { key } = await runInDurableObject(dev(), (_, state) => {
      state.storage.sql.exec("DELETE FROM volume_key");
      return volumeKey(state.storage.sql, { current: old, previous: () => Promise.resolve(null) }, 1n);
    });
    const cipher = await chunkCipher(key);
    await env.CHUNKS.put(sealedChunkKey("dev", await cipher.name(hash)), await cipher.seal(hash, bytes.buffer));
    await runInDurableObject(dev(), (_, state) => {
      recordChunk(state.storage.sql, hash, 200, 1n, true);
    });
    await evictDurableObject(dev());
    const before = await keyRow();

    const refused = await report();
    expect(refused.remaining).toBe(1);
    expect(refused.volumes).toEqual([
      { volume: "dev", state: "error", master: old.id, error: expect.stringContaining("FLAREFS_MASTER_KEY_PREVIOUS") as unknown },
    ]);
    expect(await keyRow()).toEqual(before);

    // The operator binds the old master key as previous; a deploy restarts
    // the object.
    await setPrevious(oldSecret);
    await evictDurableObject(dev());
    try {
      const current = await readMasterKey(env.FLAREFS_MASTER_KEY);
      const rewrapped = await report();
      expect(rewrapped).toEqual({
        volumes: [{ volume: "dev", state: "current", master: current.id, rewrappedFrom: old.id }],
        remaining: 0,
      });
      expect((await keyRow())?.master_id).toBe(current.id);

      // The chunk sealed before still opens.
      const response = await send(
        new Request(`https://flarefs.test/v1/volumes/dev/chunks/${hash}`, { headers: await devAuth() }),
      );
      expect(response.status).toBe(200);
      expect(new Uint8Array(await response.arrayBuffer())).toEqual(bytes);

      // Once re-wrapped, there's nothing left to do.
      expect(await report()).toEqual({
        volumes: [{ volume: "dev", state: "current", master: current.id, rewrappedFrom: null }],
        remaining: 0,
      });
    } finally {
      await setPrevious(TEST_PREVIOUS_MASTER_KEY);
    }
  });
});

describe("revoking Grants", () => {
  const grant: GrantView = { id: "g1", principal: "pat@example.com", client: "cli", kind: null, clientUrl: null, redirectHost: null, device: null, resource: null, created: 0, expires: null, key: "k1" };

  it("leaves the Grants in place when closing their Sessions fails, so a retry finds them", async () => {
    const revoked: string[] = [];
    const store: GrantStore = {
      principals: () => Promise.reject(new Error("unused")),
      clientNames: () => Promise.reject(new Error("unused")),
      byPrincipal: () => Promise.resolve(revoked.includes(grant.id) ? [] : [grant]),
      byDevice: () => Promise.resolve([]),
      revoke: (g) => {
        revoked.push(g.id);
        return Promise.resolve();
      },
    };
    let calls = 0;
    const volume: AdminVolume = {
      id: "dev",
      keyStatus: () => Promise.reject(new Error("unused")),
      closeSessions: () => (++calls === 1 ? Promise.reject(new Error("the Volume couldn't be reached")) : Promise.resolve(1)),
      rollback: noRollback,
      lost: noLost,
      settings: noSettings,
    };
    const request = (): Request =>
      new Request("https://flarefs.test/v1/admin/grants?principal=pat@example.com", { method: "DELETE", headers: { Authorization: `Bearer ${TEST_ADMIN_TOKEN}` } });

    await expect(serveAdmin(request(), TEST_ADMIN_TOKEN, [volume], store)).rejects.toThrow("couldn't be reached");
    expect(revoked).toEqual([]);
    const retried = await serveAdmin(request(), TEST_ADMIN_TOKEN, [volume], store);
    expect(await retried.json()).toEqual({ revoked: 1, sessionsClosed: 1 });
    expect(revoked).toEqual(["g1"]);
  });

  it("refuses Sessions with every chosen Grant before revoking any, so a revocation that fails partway leaves none reachable", async () => {
    const second: GrantView = { ...grant, id: "g2", key: "k2" };
    const revoked: string[] = [];
    let failOnce = true;
    const store: GrantStore = {
      principals: () => Promise.reject(new Error("unused")),
      clientNames: () => Promise.reject(new Error("unused")),
      byPrincipal: () => Promise.resolve([grant, second].filter((g) => !revoked.includes(g.id))),
      byDevice: () => Promise.resolve([]),
      revoke: (g) => {
        if (g.id === "g2" && failOnce) {
          failOnce = false;
          return Promise.reject(new Error("KV failed"));
        }
        revoked.push(g.id);
        return Promise.resolve();
      },
    };
    const refused: string[][] = [];
    const volume: AdminVolume = {
      id: "dev",
      keyStatus: () => Promise.reject(new Error("unused")),
      closeSessions: (keys) => {
        refused.push([...keys]);
        return Promise.resolve(0);
      },
      rollback: noRollback,
      lost: noLost,
      settings: noSettings,
    };
    const request = (): Request =>
      new Request("https://flarefs.test/v1/admin/grants?principal=pat@example.com", { method: "DELETE", headers: { Authorization: `Bearer ${TEST_ADMIN_TOKEN}` } });

    await expect(serveAdmin(request(), TEST_ADMIN_TOKEN, [volume], store)).rejects.toThrow("KV failed");
    // Both keys were refused before the first revocation.
    expect(refused).toEqual([["k1", "k2"]]);
    expect(revoked).toEqual(["g1"]);
    expect(await (await serveAdmin(request(), TEST_ADMIN_TOKEN, [volume], store)).json()).toEqual({ revoked: 1, sessionsClosed: 0 });
    expect(revoked).toEqual(["g1", "g2"]);
  });
});
