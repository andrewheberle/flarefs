import { describe, expect, it } from "vitest";
import { keyring } from "../src/keyring";
import type { VolumeKey } from "../src/volume/cipher";

/** A Volume key with a random ID, as the object makes one. */
function newKey(): VolumeKey {
  const id = Array.from(crypto.getRandomValues(new Uint8Array(16)), (b) => b.toString(16).padStart(2, "0")).join("");
  return { id, key: crypto.getRandomValues(new Uint8Array(32)).buffer };
}

describe("keyring", () => {
  it("asks the object once, however many downloads want the key", async () => {
    let fetches = 0;
    const keys = keyring(`once-${crypto.randomUUID()}`, () => {
      fetches++;
      return Promise.resolve(newKey());
    });
    const [a, b] = await Promise.all([keys.current(), keys.current()]);
    expect(a).toBe(b);
    expect(await keys.current()).toBe(a);
    expect(fetches).toBe(1);
  });

  it("shares one fetch between downloads that refresh the same stale key together", async () => {
    let fetches = 0;
    const keys = keyring(`refresh-${crypto.randomUUID()}`, () => {
      fetches++;
      return Promise.resolve(newKey());
    });
    const stale = await keys.current();
    const [a, b] = await Promise.all([keys.refresh(stale), keys.refresh(stale)]);
    expect(a).toBe(b);
    expect(a.id).not.toBe(stale.id);
    expect(fetches).toBe(2);
  });

  it("tries again after a failed fetch", async () => {
    let fetches = 0;
    const keys = keyring(`retry-${crypto.randomUUID()}`, () => {
      fetches++;
      return fetches === 1 ? Promise.reject(new Error("object reset")) : Promise.resolve(newKey());
    });
    await expect(keys.current()).rejects.toThrow("object reset");
    await expect(keys.current()).resolves.toBeDefined();
    expect(fetches).toBe(2);
  });
});
