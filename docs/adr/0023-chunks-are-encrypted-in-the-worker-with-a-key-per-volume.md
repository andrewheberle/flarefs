# Chunks are encrypted in the Worker with a key per Volume

Status: built. Decided 6 December 2026.

R2 holds every chunk ever uploaded, in plaintext, named by the SHA-256 of that plaintext (ADR 0015). Cloudflare encrypts R2's disks with its own keys, but anyone who gets the objects through R2 credentials, a copy of the bucket or a misconfigured binding can read every file a **Volume** ever held, and can confirm whether a known file is stored by hashing it. From now on the Worker encrypts chunks with keys kept out of R2, so a copy of the bucket alone is worth almost nothing. The defence is against someone who holds the bucket's objects but not the Worker's secrets. It doesn't defend against Cloudflare or against code running in the Worker: that would need client-side encryption, which stays in Phase 5.

- **AES-256-GCM in the Worker and the Volume's object,** through Web Crypto.
  - The Worker encrypts a chunk as it's uploaded, before the object puts it to R2 (ADR 0020), and decrypts as it serves a download. *Revised in December 2026 (#516): the object used to encrypt. The Worker does it so that it holds the ciphertext, which it puts into the edge cache for the next download once the upload has stored it. The object still encrypts the chunks it migrates.*
  - Each chunk has its own key, derived from the **Volume**'s key and the chunk's hash with HKDF, and a random nonce.
  - The chunk's hash is the additional authenticated data, so one stored object can't be passed off as another.
  - R2's `sha256` check on the put covers the ciphertext, and the client still checks the plaintext's SHA-256 after a download.
  - Clients fetch whole chunks of about 256 KiB (ADR 0016), so range reads inside a chunk aren't needed.
  - The edge cache stores ciphertext, so its copies hold nothing readable either, and every download is decrypted in the Worker, including cache hits.
- **Envelope keys.**
  - **The master key** is a secret in the Secrets Store. The admin keeps a copy outside Cloudflare, because losing the master key loses every **Volume**.
  - **Each Volume's key** is random, created once by the **Volume**'s object, wrapped by the master key and stored in the object. Only the object reads the master key: once each time it wakes, and for a **Rollback**'s marker (ADR 0027).
  - A **Volume**'s key is never rotated routinely, because that would mean re-encrypting every chunk. Deleting a **Volume**'s key shreds its content.
- **The Worker gets the key from the Volume's object once per isolate.** The Worker serves downloads without the object (§3.2.6 of the design review), so the first download or upload of a **Volume** in an isolate asks the object for its unwrapped key. The isolate keeps it in memory as a non-extractable `CryptoKey`, and later ones pay nothing. The key never leaves Cloudflare.
  - The key carries an ID. A download that can't find or open its chunk under a cached key asks the object again. That covers a point-in-time restore to before the key was created, which makes the object create a new one. A **Rollback** (ADR 0027) brings the key with it, so it makes no new one.
  - An upload names the key its chunk was sealed under. The object refuses any other than its own, storing nothing, and the Worker asks for the key again and seals the chunk afresh. Without that check, a chunk sealed under a key from before a restore would be stored where nothing could open it.
- **R2 objects are named by a keyed hash:** `vol/<id>/c/<HMAC(Volume's key, sha256)>`.
  - A bucket listing then confirms nothing about known files.
  - The protocol, the client and the **Volume**'s object keep the plaintext SHA-256 as the chunk's identity, so MissingChunks, deduplication, the hold (ADR 0021) and garbage collection (ADR 0022) work unchanged. Only the code that maps a hash to an R2 key changes.
  - `If-None-Match: *` still keeps a put from overwriting a chunk, even though two encryptions of the same chunk differ.
- **Rotating the master key re-wraps, never re-encrypts.**
  - Each master key is a new secret, never an edit of the old one, because an edit would replace it in every Worker at once and strand Volume keys still wrapped by the old value.
  - A wrapped key records which master key wrapped it. Both secrets stay bound while each object re-wraps its key on its next wake.
  - An admin command or report lists the **Volumes** still on the old key, since one nobody wakes isn't re-wrapped. The old secret is removed once none remain.
  - FlareFS uses one of the account's 100 secrets, or two while a rotation runs.
- **Existing chunks are migrated** in batches, in a pass that follows a garbage collection run (ADR 0022).
  - Each run re-encrypts a batch of plaintext objects under their keyed names and marks their rows as encrypted.
  - A plaintext object is kept 30 days after its chunk migrates, under ADR 0022's rule, so a point-in-time restore to before the migration still finds it, then it's deleted. Protection is complete 30 days after a **Volume** finishes migrating.
  - A download that finds no object under the keyed name falls back to the plaintext name while that object still exists.

## Considered options

- **R2's customer-supplied keys (SSE-C),** with the Worker passing the **Volume**'s key on each request. It's less code, but its interaction with `onlyIf` and the `sha256` check isn't documented, and the key would travel to R2 on every request.
- **Clients encrypting with a key the server releases.** A departed person who kept the key could read any later copy of the bucket until the **Volume** was re-keyed, so every departure would mean re-keying, as in KBFS and Parsec. The server-side scheme lets no client hold the key.
- **Deriving each Volume's key from the master key,** with HKDF of the master key and the **Volume**'s ID. The Worker would need no call to the object, but rotating the master key would mean re-encrypting every chunk.
- **Sending downloads through the Volume's object.** It would make the object a bottleneck for every read.
- **A secret in the Worker's own environment** rather than the Secrets Store. The Secrets Store is in open beta, but its secrets can be bound to more than one Worker and rotated without a deploy, and its docs state no charge for reads.
- **Padding chunks** to hide their sizes. It costs storage, and keyed sizes alone haven't stopped fingerprinting attacks on other systems (ADR 0015).

## Consequences

- **Chunk sizes stay visible.** A small file is one chunk, so its size shows, and the pattern of sizes of a known file can be recognised (the 2025 papers in ADR 0015).
- **The master key is the one secret that can't be lost.** Its copy outside Cloudflare is the admin's to keep, and a backup of a **Volume** (#177) has to carry the wrapped **Volume** key with it.
- **Every download costs a decryption in the Worker,** a fraction of a millisecond for a 256 KiB chunk, and every upload an encryption. The first of either in an isolate costs a call to the object.
- **A chunk damaged in R2, or missing from it, can go unnoticed for longer where it was uploaded.** An upload caches a chunk only when it has just stored it, so the cached copy is what R2 accepted then. Damage after that is hidden from downloads through that data centre for up to 30 days, as it is behind a copy a download cached. A download elsewhere still finds it. Garbage collection's weekly listing finds an object that's missing or the wrong size, but not damage that keeps the size (ADR 0030): only a download that reads R2 finds that. An upload that finds the chunk already stored caches nothing, as the object checks only the size of what R2 has, and a good copy cached then could hide damage that's already there.
- **Garbage collection's deletes and sweeps (#182) work on keyed names,** and a point-in-time restore to before the migration downloads by the plaintext names for up to 30 days.
- **Built in three steps,** under the encryption-at-rest issue: encrypting new chunks with fallback to plaintext names; rotating the master key; then migrating existing chunks after #180.
