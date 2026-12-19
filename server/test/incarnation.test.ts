import { env } from "cloudflare:workers";
import { evictDurableObject, runInDurableObject } from "cloudflare:test";
import { describe, expect, it, vi } from "vitest";
import { Disposition, type HelloResult, type Resume } from "../src/gen/flarefs/v1/flarefs_pb";
import { setSessionHeaders } from "../src/mcp/session";
import { INCARNATION_LENGTH } from "../src/volume/incarnation";
import type { VolumeObject } from "../src/volume/object";
import { MIGRATIONS, migrate } from "../src/volume/schema";
import { TEST_PRINCIPAL, connect, type TestClient } from "./client";

/** A Volume's Incarnation, which each Hello's answer carries (ADR 0027). */

type Stub = DurableObjectStub<VolumeObject>;

function volume(): Stub {
  return env.VOLUMES.get(env.VOLUMES.idFromName(`incarnation-${crypto.randomUUID()}`));
}

/** Opens a Session on `stub`, offering `resume` if it's given. */
async function hello(stub: Stub, resume?: Pick<Resume, "session" | "secret" | "handles"> & { incarnation?: Uint8Array }): Promise<{ client: TestClient; result: HelloResult }> {
  const client = await connect({}, (request) => {
    const headers = new Headers(request.headers);
    setSessionHeaders(headers, { name: TEST_PRINCIPAL }, { label: "Incarnation" }, false);
    return stub.fetch(new Request(request, { headers }));
  });
  const reply = await client.call({ case: "hello", value: { protocolVersion: 1, machine: "laptop", ...(resume === undefined ? {} : { resume }) } });
  if (reply.result.case !== "hello") {
    throw new Error(`expected a HelloResult, got ${JSON.stringify(reply.result.value)}`);
  }
  return { client, result: reply.result.value };
}

/** Gives the Volume another Incarnation, as a Rollback will (#221). */
async function changeIncarnation(stub: Stub): Promise<void> {
  await runInDurableObject(stub, (_, { storage }) => {
    storage.sql.exec("UPDATE incarnation SET value = randomblob(16)");
  });
}

describe("a Volume's Incarnation", () => {
  it("is in every Hello's answer, the same after the object restarts", async () => {
    const stub = volume();
    const first = await hello(stub);
    expect(first.result.incarnation).toHaveLength(INCARNATION_LENGTH);
    first.client.close();
    const second = await hello(stub);
    expect(second.result.incarnation).toEqual(first.result.incarnation);
    second.client.close();
    await evictDurableObject(stub);
    const third = await hello(stub);
    expect(third.result.incarnation).toEqual(first.result.incarnation);
    third.client.close();
  });

  it("is random, so two Volumes' differ", async () => {
    const [a, b] = [await hello(volume()), await hello(volume())];
    expect(a.result.incarnation).not.toEqual(b.result.incarnation);
    a.client.close();
    b.client.close();
  });

  it("is made by the migration, for a Volume from before it", async () => {
    const stub = env.VOLUMES.get(env.VOLUMES.newUniqueId());
    const lengths = await runInDurableObject(stub, async (_, { storage }) => {
      await storage.deleteAll();
      migrate(storage, MIGRATIONS.slice(0, 21));
      migrate(storage, MIGRATIONS);
      return storage.sql.exec<{ n: number }>("SELECT length(value) AS n FROM incarnation").toArray();
    });
    expect(lengths).toEqual([{ n: INCARNATION_LENGTH }]);
  });
});

describe("resuming a Session", () => {
  it.each([
    { name: "that knew the Incarnation the Volume has", known: true, changed: false, resumed: true },
    { name: "from before a Rollback", known: true, changed: true, resumed: false },
    { name: "of a client from before Incarnations", known: false, changed: false, resumed: true },
  ])("$name: resumed $resumed", async ({ known, changed, resumed }) => {
    const stub = volume();
    const { client, result } = await hello(stub);
    const opened = await client.call({
      case: "open",
      value: { path: ["doc.docx"], disposition: Disposition.OPEN_IF, access: { read: true, write: true }, share: { read: true } },
    });
    if (opened.result.case !== "open") {
      throw new Error("the open was refused");
    }
    client.drop();
    await vi.waitFor(async () => {
      const connected = await runInDurableObject(stub, (_, { storage }) => storage.sql.exec<{ connected: number }>("SELECT connected FROM sessions").one().connected);
      expect(connected).toBe(0);
    });
    if (changed) {
      await changeIncarnation(stub);
    }
    const again = await hello(stub, {
      session: result.session,
      secret: result.resumeSecret,
      handles: [opened.result.value.handle],
      ...(known ? { incarnation: result.incarnation } : {}),
    });
    expect(again.result.resumed).toBe(resumed);
    expect(again.result.session === result.session).toBe(resumed);
    again.client.close();
  });
});
