# Backups are pulled outside the account as ciphertext

Status: built, except pruning a **Backup** in a bucket (#687). Decided 7 December 2026.

A **Backup** is a copy of a **Volume** outside the Cloudflare account, for the threats nothing inside it survives: losing the account or the bucket, or an admin deleting the **Volume**. A **Rollback** (ADR 0027) and **Generation history** (ADR 0022) cover the rest. `flarefs backup` takes it, run on a schedule from a machine outside Cloudflare.

- **Pulled from outside, not pushed from the account.**
  - `flarefs backup` signs in with the key of a **Service account** with the `backup` scope (ADR 0036). It can read the export and chunks, and change nothing. ADR 0036 replaced the read-only backup token, a Worker secret of its own, planned here first.
  - The destination is a local folder, or a bucket of any S3-compatible service (#224). Its credentials never enter the account, so whoever takes over the account can't delete the **Backups**.
- **What a Backup holds:**
  - chunks exactly as R2 stores them: ciphertext, under their keyed names (ADR 0023);
  - the **Volume**'s key, wrapped by the master key;
  - a metadata snapshot encrypted with the **Volume**'s key: the namespace, the extent pages and **Generation history**.

  Nothing in a **Backup** is readable without the master key, which ADR 0023 already has the admin keep outside Cloudflare. That keeps file names and content out of the clear in a copy that leaves the account.
- **The metadata is records the destination can manage without reading them** (`proto/flarefs/v1/export.proto`).
  - A record is a file or folder, a file's **Generation history**, a **Generation**'s extent list, an extent page (ADR 0039), the record of a deleted folder (ADR 0022), the names files left in an hour, or the list of the hours whose names are kept (#366). A long history takes several records, so that each is bounded. Each is sealed on its own with a key derived from the **Volume**'s, so a page that many lists share is stored once, and a run that follows another sends only what's new.
  - Beside its sealed content, each record has an opaque key (an HMAC), the keys of the records it needs, and the keyed names of the chunks it needs. Files, folders, histories, deleted folders' records and the list of hours are the roots of a snapshot; the rest is there for as long as a root needs it. So `flarefs backup` can merge runs, find the chunks to copy, prune, and check a destination, all without the master key.
  - It never gives names, paths, file times or content without the master key. But someone who holds a **Backup** can see more than a copy of the bucket shows (ADR 0023):
    - about how many files, folders and earlier **Generations** there are, and each file's size, from the sizes of its chunks;
    - roughly how long names are, from the sizes of records;
    - which files and **Generations** share chunks, so which are copies or successive saves;
    - whether it holds a large file they already have. Chunk boundaries follow content, so a file's chunks have a recognisable pattern of sizes, and a **Backup** lists each file's together.
  - Comparing runs also shows which records came, changed and went. A folder's record changes with the names in it, which hints at which files are together.
  - The export's cursors are sealed too, as they hold times, file IDs and the hashes of extent pages.
  - This is the price of a destination managed without the master key. It matters most where a third party stores the **Backup**.
- **A consistent snapshot, taken while calls go on, and incremental.** A **Volume** can be too large to export in one transaction.
  - The Worker serves it at `GET /v1/volumes/<volume ID>/backup/export`, a page at a time, and each chunk as R2 stores it at `/backup/chunks/<keyed name>`. Only a key with the `backup` scope is taken there, and it's refused everywhere else. A chunk still in plaintext from before ADR 0023, or kept after its migration, is answered as missing, so a backup key never reads content. It's told by the SHA-256 R2 keeps from its upload, which is its name, and which damage to its bytes doesn't change. So a bucket must be copied with its objects' checksums.
  - The export notes the `changes` sequence number, pages through the tables, then fetches again what the `changes` log says changed since, until a pass finds nothing new. The snapshot is consistent as of the last sequence number.
  - A chunk's answer carries the SHA-256 that R2 keeps of the stored bytes, in a `Repr-Digest` header, as `flarefs backup` can't check a chunk against its keyed name. It checks each download against it, and keeps it, so a destination can be checked for damage without the master key.
  - The next run starts from that number, so a daily run reads what changed rather than the whole **Volume**. If the log may have been trimmed past it (ADR 0022 keeps 30 days, and an export is refused from 29), or the **Volume** has been rolled back since, as its **Incarnation** tells, the run exports in full.
  - **Generation history** records its changes in the `changes` log, so its entries are caught up too.
- **Garbage collection is unchanged.** A snapshot taken at time T names chunks that are referenced at T. ADR 0022 keeps each of them for 30 days after its last reference, which ends at T or later. So a run that copies its snapshot's chunks within 30 days of starting finds every one.
  - An interrupted run is finished by the next, which goes on with the same snapshot. Once its export is 29 days old, the next run starts a new one, and keeps the chunks copied so far.
  - A chunk that's missing or damaged is an error, but it doesn't stop the run. The run copies the rest, marks the snapshot incomplete, names the missing chunks in its manifest and exits with a status of its own. The next run tries again those its own snapshot needs, so an earlier one may go on lacking a chunk that only it needs. Failing the whole run, as planned here first, would let one lost chunk (ADR 0030), or the chunks still waiting for migration, stop every later **Backup**.
- **The destination is laid out for any store** (#223). Nothing needs a rename or an append there, and a file is written once, except the keys. A checksum file is replaced by a new one when one of its chunks has to be copied again.
  - `backup.json` says which **Volume** it's for. Each destination holds one **Volume**, as chunks are keyed and encrypted per **Volume** and so never shared.
  - `keys/` holds the **Volume**'s key as each master key has wrapped it, in `<master key ID>.json`. A locked bucket can add more by the same master key, below.
  - `snapshots/` holds two files for each snapshot: its records, sorted by key, and a manifest. The records are complete in themselves, so no snapshot depends on another, at about 1 GB each for the README's office. The manifest can be read without the master key: the server, the **Volume**, times, key IDs, counts, and the keyed names of missing chunks.
  - `chunks/` holds each chunk once, and `checksums/` a list of SHA-256s for each few thousand copied, as `sha256sum --check` reads them. A chunk counts as copied once its checksum is written. One that's copied again has its old checksum removed first, as the server may have sealed it again, as other bytes.
- **A bucket holds the same files as a folder** (settled December 2026, in #224), so a copy of either works as the other. One small internal interface, with put, get, size, delete and list, is all a store has to give, and both implement it.
  - **The client is `github.com/minio/minio-go/v7`.** It does the signing, multipart uploads and listing, and sends the `Content-MD5` that a bucket with a default lock requires of each upload. It adds 13 modules, counting itself, and about 3 MB to the binary. FlareFS adds its own retries for longer outages, and goes on with a download whose connection was lost.
  - **Locking objects is left to the bucket.** FlareFS neither sets nor extends a lock, so its credentials need no right to, and one set of rules covers services whose locks differ. What a locked bucket refuses is harmless: a chunk that's there already is read, and its checksum recorded, and an unfinished snapshot's manifest that can't be removed no longer counts once a later snapshot has finished.
  - **A wrapped key that a locked bucket won't replace gets another beside it** (decided December 2026, from the review of #224). What's there can be damaged, or the same key wrapped another time, and a run can't tell which without the master key.
    - The run stores the server's copy as `keys/<master key ID>-<SHA-256 of the wrapping>.json`. The name is the same each time, so later runs add nothing. Each run still checks that some file has the server's copy byte for byte, and fails if it can't store one.
    - Whatever uses the master key tries each file for it, and one that's damaged is only logged if another opens. `verify` without the master key needs one that looks whole. A prune deletes all of an older master key's together.
    - A run tries the first name again each time, so it mends that file once its lock ends.
    - An older client tries only `<master key ID>.json`. So it can't open a copy of such a **Backup** in a folder if that file is damaged.
    - Accepting what's there if its IDs and length match was simpler, but a run would then succeed with a key that opens nothing. Stopping with an error would stop every later run until the lock ends.
  - **A run holds a lock made of small objects,** as a bucket has no lock that goes when a run dies, and not every service honours `If-None-Match`. It writes one in `locks/`, then looks for other runs' and stops if there's a live one. As listings show every object written before them, two that start together may both stop, but never both go on. It writes a new one every 5 minutes, since a locked bucket may refuse to replace the old, and looks again. A run that can't renew for 25 minutes stops, and others take a lock not renewed for 30 as dead. How old another run's lock is, is told by the times the bucket gives, so machines' clocks needn't agree. A run that ends says so in one more object if the bucket won't delete the rest.
  - **What a run reads at an offset is copied to a temporary file first:** a snapshot's records, about 1 GB each for the README's office. It's as encrypted there as in the bucket.
  - **A bucket that fails is never taken for a damaged Backup.** A run, a check or a restore stops with an error of its own, rather than exporting in full or reporting chunks as missing. That goes for a 403 too, though B2 and S3 answer one for a file that isn't there if the key may not learn that, so the error names the permission.
- **The destination prunes itself.** That works only for a folder so far, and #687 is for buckets. `flarefs backup prune` (#226) keeps a schedule of snapshots, by default one a day for 30 days and one a month for 12 months, set by flags. It then deletes the chunks no kept snapshot names. In a bucket, it will honour object locks, which are the defence against ransomware or a stolen credential there. Garbage collection in the account never touches a destination.
  - The newest complete snapshot always stays, and so does an unfinished one. For each day or month, in UTC, an incomplete snapshot counts only if none is complete (settled December 2026, from triaging #223).
  - It reads the records of every snapshot it keeps before it deletes anything, and deletes nothing if one can't be read, or if any manifest can't: what that snapshot needs isn't known then. If a snapshot can't be deleted, its chunks stay.
  - It takes a run's lock, as a run counts on the chunks it found.
- **A whole Backup is restored into a new Volume,** with a new object, key and IDs, by `flarefs restore <folder> / --to-volume` (settled December 2026, in #225). An admin then moves clients to the new **Volume**.
  - It's the same restore as a single file's, below, so there's no route for it, and the **Volume**'s key isn't carried over. This replaces the first plan, an operator route that would have wrapped the old key again.
  - It brings back every file and folder in the snapshot, but not **Generation history** or deleted files. The old destination still has its snapshots for those.
  - It's refused if the **Volume** has anything in it, unless `--into-existing` is given, so it can't put old files over a live **Volume** by mistake. Going on after an interrupted restore needs the flag too. To undo everything in a live **Volume**, a **Rollback** (ADR 0027) is the better tool.
  - For the README's office, it's estimated at about $20 once, nearly all of it R2 writes, which any way of restoring needs.
- **Single files and folders can go into an existing Volume** (added December 2026, from triaging #310). Otherwise getting one old file back means restoring everything.
  - `flarefs restore` runs on the operator's machine, which opens the snapshot with the master key. It saves each file through an ordinary **Session**, uploading only the chunks the **Volume** lacks. So there's no new route, and the **Volume**'s users list, size and **Share modes** apply.
  - The restored content is the file's next **Generation**, as a restore from its history is, so it can be undone. It can also go into a new file beside it. Files the snapshot doesn't name are left alone.
  - It can be another **Volume**, on the same server or another, which `--server` and `--volume` name: to fill a test **Volume**, or check a **Backup**. It isn't checked against the **Volume** that was backed up. Doing that would take a change to the protocol and the server, and a flag to skip it that anyone with such a use would always give. Instead the command prints which **Volume** it restores to before it starts. With a service key, where nobody may be watching, it takes neither name from the **Backup**'s folder, as that isn't authenticated.
  - The same command restores to a local folder without a server, which works when the account is gone. It never overwrites a file there.
  - Where it restores to has no default, so a mistyped command can't change a live **Volume**.
- **`flarefs backup` is for the Backup itself, and `flarefs restore` takes something out of it** (settled December 2026, in #501). So taking, listing, pruning and verifying one are `flarefs backup run`, `list`, `prune` and `verify`. Every restore is the one `flarefs restore` command, with a flag for where it goes. Putting lost chunks back (ADR 0030) is `flarefs repair`, as it's the **Volume** that it repairs.
- **The master key is used only where the operator works.** The commands that need it read it from a file or the environment, and never store it. The machine that takes the daily **Backup** never has it.
- **Reading a destination takes no lock.** Listing, checking and restoring from one work on a read-only copy, and never make a **Backup** fail. A prune can remove something they're reading, which they report.
- **A retired master key is kept until every destination has the new one's wrapping.** Rotating the master key re-wraps the **Volume**'s key, which itself never changes (ADR 0023). So the newest wrapped key opens every snapshot in a destination, however old. A retired master key can go once the rotation has reached the **Volume**, and every destination has had a successful run that started since. A run that finishes an interrupted snapshot fetches the wrapped key again, so that holds for it too. A run logs when the master key has changed.
- **Cost,** for the README's office of 1 TiB with a daily run, against the included amounts:
  - Worker requests rise from 23% to about 27%, and R2 Class B reads from 19% to about 23%: about 0.38M chunk reads a month, plus a few thousand export pages.
  - DO requests barely move. DO rows read add about 10M a month, plus about 6M for a full export, of 25 billion. An export writes no rows. Logging the changes to **Generation history** that no other change covers adds about 0.1M rows a month, each removed 30 days later, whether or not anyone takes **Backups**.
  - The first **Backup** copies every chunk, about 6M with history's. That's 6M Worker requests and Class B reads, once: inside what the office leaves of the included amounts, or about $4 if something else has used them.
  - The destination's storage, about 1.4 TB and 1 GB for each snapshot kept, is outside Cloudflare: free on a local disk, about $10 a month on B2, $27 on R2 and $34 on S3 (`docs/operating.md` has the rest).

## Considered options

- **A Worker on a cron pushing to S3.** Nothing outside Cloudflare is needed, but the destination's credentials would live in the account. It's safe only with write-only credentials and object locks at the destination. It may come later, as an option.
- **AWS's own SDK for Go,** instead of `minio-go`. It's the reference client, but the largest: 5.4 MB, with an update to consider most weeks. AWS warns that its defaults, made for S3 itself, may not suit other services.
- **Signing requests ourselves,** with AWS's signer alone. It's the smallest, but multipart uploads, retries and each service's quirks would be ours to keep right.
- **FlareFS locking each object,** and extending the locks of chunks that snapshots still need. It would cover a chunk for as long as it's needed, but R2 has no such call, and extending millions of them has a cost on every run.
- **Plaintext copies,** readable without the master key. Anyone who got the copy could read every file, which ADR 0023 exists to prevent.
- **Snapshots kept in the account,** referenced by GC. They don't survive losing the account, which is this ADR's whole purpose (#177 keeps them for later).
- **A full export every run.** Simpler, but it reads the whole **Volume** daily, and makes a large one slower to back up.
- **Restoring a whole Backup over the existing Volume,** without being told to. One wrong command could replace live work with old.
- **A server route that imports a whole Backup's records.** It would keep history and the **Volume**'s key, and copy chunks as they are. But it's a second way to write everything a **Volume** holds, past the rules a **Session** keeps, for something rarely used.
- **An admin route that restores single files,** given the sealed records. The operator's machine wouldn't need the master key, but the Worker would need a second way to save a file, past the rules a **Session** keeps.

## Consequences

- **The master key is required to restore,** so losing it loses every **Backup** as well as every **Volume**.
- **A machine must run `flarefs backup` on a schedule,** outside Cloudflare.
- **Backups wait for deletion and encryption.** Until deletion (#182), R2 keeps every chunk anyway, and until encryption (#188), a copy would hold plaintext.
- **Built in #177,** after the **Rollback** steps: the export API, `flarefs backup` to a local folder, S3-compatible destinations, restoring into a new **Volume**, and pruning the destination.
