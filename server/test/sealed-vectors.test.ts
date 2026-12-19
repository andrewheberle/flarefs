import { env } from "cloudflare:workers";
import { runInDurableObject } from "cloudflare:test";
import { describe, expect, it } from "vitest";
import { chunkCipher, type ChunkCipher } from "../src/volume/cipher";
import { readMasterKey, volumeKey } from "../src/volume/keys";
import vectors from "./sealed-vectors.json";

/**
 * What a Backup holds has to open for as long as the Backup is kept, and
 * `flarefs backup` opens it with code of its own. So these vectors never
 * change: the client's tests open the same ones (cipher_test.go).
 */
describe("sealed vectors", () => {
  /** The cipher for the vectors' Volume key, unwrapped as the object does. */
  const opened = async (): Promise<ChunkCipher> => {
    const master = await readMasterKey({ get: () => Promise.resolve(vectors.masterKey) });
    expect(master.id).toBe(vectors.masterKeyID);
    const { key } = await runInDurableObject(env.VOLUMES.get(env.VOLUMES.newUniqueId()), (_, { storage }) => {
      storage.sql.exec(
        "INSERT INTO volume_key (only, key_id, wrapped, master_id, created_ns) VALUES (1, ?, ?, ?, 1)",
        vectors.volumeKey.id,
        Uint8Array.fromBase64(vectors.volumeKey.wrapped).buffer,
        master.id,
      );
      return volumeKey(storage.sql, { current: master, previous: () => Promise.resolve(null) }, 1n);
    });
    return chunkCipher(key);
  };

  it.each(vectors.records)("names and opens the record $label", async ({ label, key, value, sealed }) => {
    const cipher = await opened();
    const name = await cipher.recordName(label);
    expect(name.toHex()).toBe(key);
    expect((await cipher.openRecord(name, Uint8Array.fromBase64(sealed)))?.toBase64()).toBe(value);
  });

  it("names and opens the chunk", async () => {
    const cipher = await opened();
    const { sha256, name, content, sealed } = vectors.chunk;
    expect(await cipher.name(sha256)).toBe(name);
    expect((await cipher.open(sha256, Uint8Array.fromBase64(sealed).buffer))?.toBase64()).toBe(content);
  });
});
