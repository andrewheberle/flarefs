# A Device's caches are sealed with a key the Volume releases at each Hello

Status: built, except a setting to refuse older clients (#1089). Decided 6 December 2026.

A **Device** keeps a **Volume**'s content on its disk: up to 10 GiB of cached chunks named by their SHA-256, **Working copies** with their `.json` state holding full paths, and failed **Recovered copies**, which are kept until they succeed. A small document is often a single chunk, so a person who leaves with their laptop leaves with a trove of the **Volume**'s files. Encrypting with a key stored on the laptop doesn't help, and neither do DPAPI, EFS or a TPM: each stops someone who doesn't know the user's password or own the machine, and a departed person does. So the key comes from the **Volume** and stops coming once access is revoked.

- **Each Device has a cache key per Volume.**
  - The key is random, created at the **Device**'s first `Hello` and stored in the **Volume**'s object, wrapped by the **Volume**'s key (ADR 0023). It's separate from the key that encrypts chunks in R2.
  - The client keeps a random device ID on disk. The ID isn't secret: it names a **Device**, and doesn't prove it. The cache key it's given is of use only to someone who also has that **Device**'s cache folder, so hiding the ID would add little there. What the ID alone does give, to someone who can already use the **Volume**, is the **Device**'s own settings (ADR 0029).
  - *Amended by #597:* the ID is one for each user account on a machine, kept apart from every cache folder, in `~/.local/state/flarefs` on Linux and `%LocalAppData%\flarefs\state` on Windows. It's the machine's identity, not cache, so deleting a cache doesn't lose it.
    - It was first kept in the cache folder, so each `--cache-dir` was a **Device** of its own. That cost nothing while every client shared one token. Once a sign-in was tied to its **Device** (ADR 0034), a person had to sign in to one server again for each cache folder, and each sign-in replaced the one before.
    - Cache folders of one **Device** are sealed with the same key for each **Volume**, as those of a **Service account** already were. Nonces are random, and each **Working copy** has a key of its own, so sharing it is safe.
    - It isn't kept in the config folder, which on Windows can roam to another machine.
  - Nothing may rely on the ID being unknown. If a **Device** ever has to prove itself, that takes a separate credential.
  - The key is released at every `Hello`, and the client holds it in memory only.
  - There's no offline lease, as Microsoft's Rights Management offers, because mounting already needs the server.
- **Revoking access stops the key being released.**
  - When this was decided, every client shared one token, so revoking meant rotating it, and every client given the new token kept its cache.
  - Each person and **Service account** now has credentials of their own (ADRs 0034 and 0036), so one **Device** can be cut off on its own.
  - *Amended by #791:* revoking is what cuts a **Device** off, and keys aren't deleted. This first said that deleting a **Device**'s key would make its caches unreadable, but nothing was built to delete one.
    - Revoking the **Grants** made on a **Device** (ADR 0034), or its **Service account**'s keys (ADR 0036), stops its key being given out. Its caches then stay sealed once its client has stopped. A client still running holds the key in memory.
      - *Amended 2027-01-02 (#943):* such a client goes on answering from its caches only while its sign-in can be renewed. If the server can be reached, a refused renewal ends that at the next call after the sign-in expires. If it can't, it ends 24 hours after the expiry (ADR 0041). That limits only the client as it ships: the key is still in memory, and someone who controls the machine can copy files beforehand, set the clock back or change the client. A mount with a **Service account**'s key has no limit while it's cut off.
    - What remains is that the **Volume** keeps the key, and gives it out again to someone who signs in, with access to the **Volume**, as that **Device**. With the **Device**'s disk too, they can open its caches.
    - Deleting the key would close only that, and gain little. Someone who can sign in can read the **Volume** anyway, so the old caches add only that **Device**'s unsaved changes, and cached content the **Volume** no longer has. Deleting the wrong **Device**'s key would destroy someone's unsaved work.
- **What the client seals, with only Go's standard library:**
  - **Cached chunks** are sealed whole with AES-256-GCM, and each file is named by an HMAC of the chunk's hash under a key derived from the cache key.
  - **Working copies and their snapshots at Commit** are written at any offset, so they're stored in 4 KiB blocks, each sealed with AES-GCM and a fresh nonce on every write. That adds about 0.7% to their size. A write covering only part of a block reads, re-seals and writes back that block. Each file has its own key, derived from the cache key, so GCM's limit on random nonces applies per file rather than per **Device**.
  - **The `.json` state files** are sealed whole.
- **A revoked Device loses what it never committed.**
  - A **Working copy** or **Pending commit** not committed before revocation becomes unreadable, until someone with access to the **Volume** signs in again as that **Device**. *(Before #791, this said for good.)*
  - **Recovered copies** are made only after a `Hello` succeeds, so a **Device** without access makes none.
  - The client never wipes its caches when it's refused. Encryption already makes them unreadable, and a wipe after a server mistake, or after a token rotated before the **Device** was given the new one, would destroy unsaved work.
- **Logs and traces keep names out by default.**
  - Logs follow the rule spans already follow (`tracing.SetName`): a name appears only as its extension, unless the mount has `--trace-names`, one flag for both.
  - Warnings about **Conflicted copies**, **Recovered copies** and leftover **Working copies** follow it too, and so does error text in spans (#185).
  - Log and trace files themselves stay unencrypted, because they go to tools and system logs FlareFS doesn't control. An admin who turns names on accepts them in plaintext.
- **Upgrading a Device that holds plaintext:**
  - The client deletes its plaintext chunk cache at its first start with encryption. Chunks are fetched again as needed.
  - Once the first `Hello` gives the client its key, each plaintext leftover is sealed in place, then recovered as before.
  - *Amended 2026-12-29 (#924):* from v0.11.1, a leftover **Working copy** whose state or content isn't sealed is no longer sealed or recovered. It's kept as it is, with the warning for one that can't be read. Only v0.1.0 wrote them, and [operating.md](../operating.md#upgrading-from-older-versions) says how to recover one before the upgrade. Content that's missing or empty beside a sealed state, as a crash can leave it, is treated as before.
- **Clients and servers on different versions:**
  - `Hello` gains the device ID, and `HelloResult` gains the cache key, which is sent only to a client that sends a device ID.
  - An older client still mounted, with its caches unencrypted, until the shared token was retired (#338). Every native sign-in now belongs to a **Device**, so a client that sends no device ID is refused. A server setting to refuse older clients can follow. (Note: [ADR 0055](0055-client-and-server-work-with-each-others-last-two-releases.md) has since settled which clients a server works with. The setting is #1089, not built yet.)
  - A new client refuses to mount when the server sends no key, so it fails closed.

## Considered options

- **One cache key per Volume,** shared by every **Device**. It's simpler, but one leaked key reads every laptop's cache, and no single **Device** can be cut off.
- **Deriving each Device's key** from the **Volume**'s key and the device ID. Anyone with valid credentials could derive any **Device**'s key, and no one **Device**'s key could be withdrawn.
- **An offline lease,** with the key stored on disk for a few days. Nothing works offline to need it, and it would delay revocation by the length of the lease.
- **A key protected by the operating system** (DPAPI, the Keychain or a TPM). The departed person still knows their password and owns the machine.
- **A cache key for each Principal on a Device,** so that claiming another **Device**'s ID gives a different key (#532). The server could do it alone, but a user whose email changes, or who switches accounts, could no longer open their unsaved **Working copies**, and existing keys would need migrating.
- **A key pair that proves the Device** (#532). Kept beside the ID, it's copied with it. Kept in the operating system's credential store or a TPM, it needs a protocol change, storage for each platform, and rules for lost keys and existing IDs, and still doesn't stop whoever controls the user's account on the machine.
- **A secret device ID** (#532). It would protect only the **Device**'s own settings. The ID is a name in the `mounted` log line, telemetry's `service.instance.id`, the Worker's logs, the admin routes and the sign-in URL, so each would need a second, public ID.
- **Wiping the caches when the server refuses the client.** Encryption makes the wipe unnecessary, and a wrong refusal would lose work.
- **Encrypting log files.** The system's own logs (the systemd journal and the Windows event log) and ordinary tools couldn't read them.

## Consequences

- **Some things remain out of reach:**
  - a person who copies files while they still have access;
  - a memory dump, or a hibernation or swap file, taken before revocation, which holds the cache key;
  - the number and sizes of cached chunks, as in R2;
  - Cloudflare, and code running in the Worker, since this isn't end-to-end encryption.
- **A sign-in can claim another Device's ID, which is accepted** (#532). `flarefs login` ties a **Grant** to the ID the client gives, unproven, so a **Principal** with access to the **Volume** can be given another **Device**'s cache key.
  - With a copy of that **Device**'s cache folder too, they could read its unsaved **Working copies**. They can already read everything else in the **Volume**.
  - Someone whose access is revoked is given no key, whichever ID they claim. A **Service account**'s key works only as its own **Device** (ADR 0036), and a sign-in tied to no **Device**, such as the web app's, can't name one.
  - Two changes would reopen this: **Device settings** holding a secret that can do more than write telemetry, or permissions within a **Volume** finer than reading all of it, such as per folder. A borrowed cache key could then open committed content its borrower can't otherwise read.
- **A client that can't reach the server can't read its own caches,** which matches today: it can't mount without the server.
- **Working copies cost a little more to write,** since a small write re-seals a 4 KiB block.
- **Rotating the shared token cuts off every Device that isn't given the new token,** including any that hold unsaved work. (Note: #338 retired the shared token; revoking a sign-in or a key now cuts off only its own Device.)
- **Built in four steps,** under the encryption-at-rest issue: the device ID and cache key at `Hello`; sealing the chunk cache; sealing **Working copies** and their state; and logs without names.
