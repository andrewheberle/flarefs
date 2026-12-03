import { env } from "cloudflare:workers";
import { evictDurableObject, runInDurableObject } from "cloudflare:test";
import { describe, expect, it } from "vitest";
import { MIGRATIONS, migrate, type Migration } from "../src/volume/schema";

// Test steps, applied to objects that are never restarted: a restart runs the
// real MIGRATIONS, which would rightly refuse storage these steps had moved on.
const STEPS: readonly Migration[] = [
  (sql) => sql.exec("CREATE TABLE things (n INTEGER NOT NULL)"),
  (sql) => sql.exec("INSERT INTO things (n) VALUES (1)"),
];

function storedVersion(storage: DurableObjectStorage): number | undefined {
  return storage.sql.exec<{ version: number }>("SELECT version FROM schema_version").toArray()[0]
    ?.version;
}

describe("migrate", () => {
  it("applies each step once", async () => {
    const stub = env.VOLUMES.get(env.VOLUMES.idFromName("migrate-once"));
    const result = await runInDurableObject(stub, (_, state) => ({
      applied: [migrate(state.storage, STEPS), migrate(state.storage, STEPS)],
      things: state.storage.sql.exec("SELECT n FROM things").toArray().length,
    }));
    expect(result).toEqual({ applied: [2, 0], things: 1 });
  });

  it("applies only the steps added since the last run", async () => {
    const stub = env.VOLUMES.get(env.VOLUMES.idFromName("migrate-added"));
    const applied = await runInDurableObject(stub, (_, state) => [
      migrate(state.storage, STEPS.slice(0, 1)),
      migrate(state.storage, STEPS),
    ]);
    expect(applied).toEqual([1, 1]);
  });

  it("refuses storage newer than the code", async () => {
    const stub = env.VOLUMES.get(env.VOLUMES.idFromName("migrate-newer"));
    await runInDurableObject(stub, (_, state) => {
      migrate(state.storage, STEPS);
      expect(() => migrate(state.storage, STEPS.slice(0, 1))).toThrow(/newer than this code/);
    });
  });
});

describe("a Volume's object", () => {
  it("is at the latest schema when it starts, and still after a restart", async () => {
    const stub = env.VOLUMES.get(env.VOLUMES.idFromName("restart"));
    expect(await runInDurableObject(stub, (_, state) => storedVersion(state.storage))).toBe(
      MIGRATIONS.length,
    );
    await evictDurableObject(stub);
    expect(await runInDurableObject(stub, (_, state) => storedVersion(state.storage))).toBe(
      MIGRATIONS.length,
    );
  });
});
