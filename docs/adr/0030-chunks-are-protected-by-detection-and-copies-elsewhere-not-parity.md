# Chunks are protected by detection and copies elsewhere, not parity

Each chunk is one object in R2, and nothing in FlareFS holds a second copy of it. We considered adding parity, such as PAR2 or Reed-Solomon, so that a damaged chunk could be rebuilt. We decided against it. R2 is designed for eleven nines of annual durability through redundancy inside it, so silent bit rot is R2's job, and is negligible for us. The losses that remain likely are ones parity stored beside the chunk can't survive:

- **FlareFS's own bugs,** such as garbage collection deleting a chunk still referenced, or a migration writing the wrong bytes.
- **An operator's mistake,** such as deleting objects through the dashboard, wrangler or an S3 client.
- **Losing the account or the bucket,** which Backups (ADR 0028) cover.

The first two delete or damage the parity along with the chunk. So FlareFS detects damage, which it already does on every read, finds lost objects without reading them, and repairs from copies held elsewhere.

- **Detection on read, as today.** A sealed chunk's AES-GCM tag binds it to its hash (ADR 0023), the client hashes every download again, and the edge cache deletes a copy that fails. A damaged object reaches nobody as wrong bytes, only as an error.
  - When a download fails its integrity check, the Worker answers so that the client fails at once with an I/O error, instead of retrying for `--reconnect-timeout`. The Worker has already read R2 again and asked for the key again before it answers.
  - The Worker also tells the **Volume**'s object, which marks the chunk lost.
- **Garbage collection's listing finds lost objects.** The sweep of objects without a row (ADR 0022, #182) already lists the **Volume**'s chunk prefix, at most once every 7 days. The same listing also reports the reverse: rows whose object is missing, and objects whose size doesn't match their row, which is the plaintext length plus the 29 bytes sealing adds. Those chunks are marked lost too. The listing gives each object's size, so neither check reads an object.
- **No scrub.** A pass that reads and opens every object would catch damage that keeps an object's size. For the README's office, that's about 5M Class B reads a month, which would take the account's usage to 7-9M of the 10M included. Bugs and mistakes delete or truncate objects, which the listing sees, and anything else is caught the first time the chunk is read. We'll reconsider if the listing's reports ever show damage it can't see. *Revised in December 2026 (#516): a read answered from the edge cache doesn't reach R2. Since #516 an upload that stores a chunk caches it, so in that data centre the first read to reach R2 can come up to 30 days later (ADR 0023).*
- **Lost chunks heal from clients, best effort.**
  - `MissingChunks` lists a lost chunk as missing, so a client committing a file that uses it uploads it again.
  - After each garbage collection run, the **Volume** sends every connected **Session** the hashes of its lost chunks, at most 1,000. A client that holds one in its chunk cache uploads it. Nothing records which **Device** was asked, as the answer doesn't change; a **Device** that's offline gets the next run's list.
  - Past 1,000 lost chunks, the **Volume** sends nothing, and logs that a restore from a **Backup** is needed: that many is a catastrophe that clients' caches won't fix.
  - An upload of a lost chunk writes its object even if one exists, which is the only time an upload overwrites. It then makes the chunk live again.
- **Lost chunks are repaired from a Backup.** A **Backup** holds each chunk exactly as R2 stores it, ciphertext under its keyed name (ADR 0028), and the **Volume**'s key doesn't change. So putting a lost chunk back is a PUT of the **Backup**'s bytes. A repair writes only the objects of chunks marked lost, and never touches metadata or a healthy object. That keeps it safe against the mistake ADR 0028 guards against by restoring a whole **Backup** only into a new **Volume**: replacing live work with old.
  - The operator runs it with the admin token (ADR 0027), through routes that list the lost chunks and take a sealed one. It needs no master key, as the bytes go back as they are. (Added December 2026, from triaging #311.)
  - The server opens each chunk and checks its hash before it writes the object, so a damaged **Backup** can't make a lost chunk look healthy.
  - The operator names the server, as for a service key (ADR 0028): the admin token isn't sent to the address in the **Backup**'s folder, which isn't authenticated. The **Volume** is the one the folder names, checked by its key's ID.
  - If the bucket lock refuses the write, the server reads the object it keeps. One that's whole, as when the **Volume**'s object stopped between writing it and recording it, makes the chunk live with no write.
  - The list gives each chunk's keyed name, with its SHA-256 sealed under the **Volume**'s key, which the upload hands back. A keyed name can't be turned back into a SHA-256, which the **Volume**'s object finds the chunk by, and the plain one would confirm a known file (ADR 0023). (These three added December 2026, in #311.)
- **A bucket lock covers chunks not yet in a Backup.** The deploy adds an R2 bucket lock on `vol/` that keeps each object for 7 days after it's written. It also blocks emptying the bucket.
  - An indefinite lock would stop garbage collection from ever deleting.
  - A lock shorter than 31 days never blocks garbage collection's deletes, which take only chunks unreferenced for 31 days and so written at least that long ago, nor migration's deletes of plaintext objects, which are older still.
  - R2 refuses any put to a locked object with the lock's error, even one with `If-None-Match: *`, which would otherwise answer that the object exists. So a put that only creates, such as a new chunk's upload or migration's, takes that error to mean the object is there, and checks its size as usual. An upload that overwrites a lost chunk still fails. (Added January 2027, in #1103.)
  - 7 days should be at least the interval between **Backups**, and is revisited when #177 sets it.

## Considered options

- **Parity per chunk,** a few parity blocks stored with each chunk or as a second object beside it. It repairs bit rot that R2 already prevents, and is lost along with the chunk to a delete. At 10% it would add about 230 GB, $3.45 a month, to the README's office, plus a PUT and Worker CPU for every chunk.
- **Erasure coding across chunks,** stripes of k chunks with m parity objects. It survives losing a whole object, but a stripe's parity changes whenever garbage collection deletes one of its chunks, so deletion would mean rewriting parity. Deduplication means a stripe mixes chunks of unrelated files with unrelated lifetimes.
- **A second copy in another bucket,** in R2 or elsewhere in the account. It doubles storage, and doesn't survive losing the account. A **Backup** is that copy, outside the account.
- **Asking each Device, and remembering which were asked,** for a lost chunk. It needs a row per **Device** per chunk, which writes grow with damage; sending a capped list to whoever is connected needs no state.

## Consequences

- **Billable usage doesn't change in normal running.** The listing is the sweep's, the bucket lock is free, and the **Volume** sends a list only when chunks are lost. Outgoing WebSocket messages aren't billed. Each chunk found lost costs a row write, and each healed chunk an upload.
- **The sweep of objects without a row waits past the lock.** ADR 0022 deletes them once they're 24 hours old. Under a 7-day lock, that delete would be refused, so the sweep takes objects more than 8 days old instead. Each holds about 256 KiB for a week longer.
- **A damaged object under 7 days old can't be overwritten** until its lock expires, so it heals on a later run.
- **Built in:** the listing's checks with deletion (#182), the repair from a **Backup** with #177, healing (#249) and the fail-fast answer (#248).
