import { env } from "cloudflare:workers";
import { runInDurableObject } from "cloudflare:test";
import { describe, expect, it } from "vitest";
import { chunkCipher } from "../src/volume/cipher";
import {
  MasterKeyError,
  readMasterKey,
  readPreviousMasterKey,
  volumeKey,
  type MasterKey,
  type MasterKeys,
} from "../src/volume/keys";
import { TEST_MASTER_KEY } from "./secrets";

/** A stand-in for a Secrets Store binding holding `value`. */
const secret = (value: string): { get: () => Promise<string> } => ({ get: () => Promise.resolve(value) });

const fresh = (): DurableObjectStub => env.VOLUMES.get(env.VOLUMES.newUniqueId());

describe("readMasterKey", () => {
  it("reads the bound secret, and gives it an ID that doesn't reveal it", async () => {
    const master = await readMasterKey(env.FLAREFS_MASTER_KEY);
    expect(master.id).toMatch(/^[0-9a-f]{16}$/);
    expect(TEST_MASTER_KEY).not.toContain(master.id);
    expect((await readMasterKey(secret(TEST_MASTER_KEY))).id).toBe(master.id);
    expect(master.key.extractable).toBe(false);
    expect(master.markerSigningKey.extractable).toBe(false);
  });

  it("derives the key that signs Rollback markers from the secret, for that alone", async () => {
    const message = new TextEncoder().encode("flarefs master key id v1");
    const sign = async (binding: unknown): Promise<string> => {
      const { markerSigningKey } = await readMasterKey(binding);
      return Buffer.from(await crypto.subtle.sign("HMAC", markerSigningKey, message)).toString("hex");
    };
    const mac = await sign(env.FLAREFS_MASTER_KEY);
    expect(await sign(secret(TEST_MASTER_KEY))).toBe(mac);
    expect(await sign(env.FLAREFS_MASTER_KEY_PREVIOUS)).not.toBe(mac);
    // The master key itself, as an HMAC key, gives its ID.
    expect(mac.slice(0, 16)).not.toBe((await readMasterKey(env.FLAREFS_MASTER_KEY)).id);
  });

  it("ignores whitespace around the secret", async () => {
    expect((await readMasterKey(secret(`${TEST_MASTER_KEY}\n`))).id).toBe((await readMasterKey(secret(TEST_MASTER_KEY))).id);
  });

  it.each([
    { name: "no binding", binding: undefined },
    { name: "a plain string", binding: TEST_MASTER_KEY },
    { name: "a secret that isn't base64", binding: secret("not base64!") },
    { name: "a secret of 16 bytes", binding: secret(btoa("0123456789abcdef")) },
    { name: "an empty secret", binding: secret("") },
    { name: "a secret that can't be read", binding: { get: () => Promise.reject(new Error("not found")) } },
  ])("refuses $name", async ({ binding }) => {
    await expect(readMasterKey(binding)).rejects.toThrow(MasterKeyError);
  });
});

describe("volumeKey", () => {
  /** The master keys with `current` alone bound. */
  const only = (current: MasterKey): MasterKeys => ({ current, previous: () => Promise.resolve(null) });

  /** The master keys with `current` and `previous` bound, as during a rotation. */
  const rotating = (current: MasterKey, previous: MasterKey): MasterKeys => ({ current, previous: () => Promise.resolve(previous) });

  /** A master key no binding holds. */
  const stray = async (): Promise<MasterKey> =>
    readMasterKey(secret(btoa(String.fromCharCode(...crypto.getRandomValues(new Uint8Array(32))))));

  /** The Volume's key row. */
  const keyRow = (sql: SqlStorage): { key_id: string; master_id: string; wrapped: number[] } => {
    const row = sql.exec<{ key_id: string; master_id: string; wrapped: ArrayBuffer }>("SELECT key_id, master_id, wrapped FROM volume_key").one();
    return { key_id: row.key_id, master_id: row.master_id, wrapped: Array.from(new Uint8Array(row.wrapped)) };
  };

  it("wraps the key it creates, so storage alone doesn't hold it", async () => {
    const master = await readMasterKey(env.FLAREFS_MASTER_KEY);
    const { made, wrapped } = await runInDurableObject(fresh(), async (_, state) => {
      const made = await volumeKey(state.storage.sql, only(master), 1n);
      const row = state.storage.sql.exec<{ wrapped: ArrayBuffer }>("SELECT wrapped FROM volume_key").one();
      return { made, wrapped: new Uint8Array(row.wrapped) };
    });
    expect(made.rewrappedFrom).toBeNull();
    expect(made.key.key.byteLength).toBe(32);
    expect(Buffer.from(wrapped).includes(Buffer.from(made.key.key))).toBe(false);
    await expect(chunkCipher(made.key)).resolves.toBeDefined();
  });

  it("creates one key when two calls race", async () => {
    const master = await readMasterKey(env.FLAREFS_MASTER_KEY);
    const [a, b, rows] = await runInDurableObject(fresh(), async (_, state) => {
      const [x, y] = await Promise.all([
        volumeKey(state.storage.sql, only(master), 1n),
        volumeKey(state.storage.sql, only(master), 2n),
      ]);
      return [x, y, state.storage.sql.exec("SELECT * FROM volume_key").toArray().length] as const;
    });
    expect(a.key).toEqual(b.key);
    expect(rows).toBe(1);
  });

  it("stores no new key if that's refused while it's being made, and still reads one that's stored", async () => {
    const master = await readMasterKey(env.FLAREFS_MASTER_KEY);
    await runInDurableObject(fresh(), async (_, state) => {
      const { sql } = state.storage;
      let refuse = false;
      const beforeStoring = (): void => {
        if (refuse) {
          throw new Error("not now");
        }
      };
      const making = volumeKey(sql, only(master), 1n, beforeStoring);
      refuse = true;
      await expect(making).rejects.toThrow("not now");
      expect(sql.exec("SELECT * FROM volume_key").toArray()).toEqual([]);
      refuse = false;
      const made = await volumeKey(sql, only(master), 2n, beforeStoring);
      refuse = true;
      expect(await volumeKey(sql, only(master), 3n, beforeStoring)).toEqual(made);
    });
  });

  it("re-wraps a key the previous master key wraps, keeping the key itself", async () => {
    const current = await readMasterKey(env.FLAREFS_MASTER_KEY);
    const previous = await readMasterKey(env.FLAREFS_MASTER_KEY_PREVIOUS, "FLAREFS_MASTER_KEY_PREVIOUS");
    await runInDurableObject(fresh(), async (_, state) => {
      const before = await volumeKey(state.storage.sql, only(previous), 1n);
      const after = await volumeKey(state.storage.sql, rotating(current, previous), 2n);
      expect(after.key).toEqual(before.key);
      expect(after.rewrappedFrom).toBe(previous.id);
      expect(keyRow(state.storage.sql)).toMatchObject({ key_id: before.key.id, master_id: current.id });

      // Now the current key alone opens it.
      const again = await volumeKey(state.storage.sql, only(current), 3n);
      expect(again).toEqual({ key: before.key, rewrappedFrom: null });
    });
  });

  it("re-wraps once when two calls race", async () => {
    const current = await readMasterKey(env.FLAREFS_MASTER_KEY);
    const previous = await readMasterKey(env.FLAREFS_MASTER_KEY_PREVIOUS, "FLAREFS_MASTER_KEY_PREVIOUS");
    await runInDurableObject(fresh(), async (_, state) => {
      const before = await volumeKey(state.storage.sql, only(previous), 1n);
      const [a, b] = await Promise.all([
        volumeKey(state.storage.sql, rotating(current, previous), 2n),
        volumeKey(state.storage.sql, rotating(current, previous), 2n),
      ]);
      expect(a.key).toEqual(before.key);
      expect(b.key).toEqual(before.key);
      expect(await volumeKey(state.storage.sql, only(current), 3n)).toEqual({ key: before.key, rewrappedFrom: null });
    });
  });

  it("reads the previous master key only for a key it wraps", async () => {
    const current = await readMasterKey(env.FLAREFS_MASTER_KEY);
    let reads = 0;
    const masters: MasterKeys = {
      current,
      previous: () => {
        reads++;
        return Promise.resolve(null);
      },
    };
    await runInDurableObject(fresh(), async (_, state) => {
      await volumeKey(state.storage.sql, masters, 1n);
      await volumeKey(state.storage.sql, masters, 2n);
    });
    expect(reads).toBe(0);
  });

  it.each([
    { name: "no previous master key is bound", previousBound: false },
    { name: "the previous master key is another", previousBound: true },
  ])("refuses a key neither bound master key wraps when $name, changing nothing", async ({ previousBound }) => {
    const current = await readMasterKey(env.FLAREFS_MASTER_KEY);
    const previous = await readMasterKey(env.FLAREFS_MASTER_KEY_PREVIOUS, "FLAREFS_MASTER_KEY_PREVIOUS");
    const other = await stray();
    await runInDurableObject(fresh(), async (_, state) => {
      await volumeKey(state.storage.sql, only(other), 1n);
      const row = keyRow(state.storage.sql);
      await expect(
        volumeKey(state.storage.sql, previousBound ? rotating(current, previous) : only(current), 2n),
      ).rejects.toThrow(MasterKeyError);
      expect(keyRow(state.storage.sql)).toEqual(row);
    });
  });

  it("refuses a wrapped key that's been altered", async () => {
    const master = await readMasterKey(env.FLAREFS_MASTER_KEY);
    await runInDurableObject(fresh(), async (_, state) => {
      await volumeKey(state.storage.sql, only(master), 1n);
      state.storage.sql.exec("UPDATE volume_key SET key_id = ?", "0".repeat(32));
      await expect(volumeKey(state.storage.sql, only(master), 2n)).rejects.toThrow();
    });
  });
});

describe("readPreviousMasterKey", () => {
  it("returns null when nothing is bound", async () => {
    expect(await readPreviousMasterKey(undefined)).toBeNull();
  });

  it("reads a bound secret, naming its binding when it can't", async () => {
    expect(await readPreviousMasterKey(env.FLAREFS_MASTER_KEY_PREVIOUS)).not.toBeNull();
    await expect(readPreviousMasterKey(secret("nope"))).rejects.toThrow("FLAREFS_MASTER_KEY_PREVIOUS");
  });
});

describe("chunkCipher", () => {
  const key = { id: "1".repeat(32), key: crypto.getRandomValues(new Uint8Array(32)).buffer };
  const hash = "cd".repeat(32);

  it("opens what it seals, only for the chunk it was sealed for", async () => {
    const cipher = await chunkCipher(key);
    const plaintext = crypto.getRandomValues(new Uint8Array(100));
    const sealed = await cipher.seal(hash, plaintext.buffer);
    expect(await cipher.open(hash, sealed.buffer)).toEqual(plaintext);
    expect(await cipher.open("ef".repeat(32), sealed.buffer)).toBeNull();
  });

  it("seals one chunk differently each time", async () => {
    const cipher = await chunkCipher(key);
    const plaintext = new Uint8Array(100).buffer;
    expect(await cipher.seal(hash, plaintext)).not.toEqual(await cipher.seal(hash, plaintext));
  });

  it("refuses to open under another key", async () => {
    const sealed = await (await chunkCipher(key)).seal(hash, new Uint8Array(10).buffer);
    const other = await chunkCipher({ id: "2".repeat(32), key: crypto.getRandomValues(new Uint8Array(32)).buffer });
    expect(await other.open(hash, sealed.buffer)).toBeNull();
  });

  it.each([
    { name: "a key of 16 bytes", volumeKey: { id: "1".repeat(32), key: new ArrayBuffer(16) } },
    { name: "a malformed ID", volumeKey: { id: "nope", key: new ArrayBuffer(32) } },
  ])("refuses $name", async ({ volumeKey: bad }) => {
    await expect(chunkCipher(bad)).rejects.toThrow();
  });
});
