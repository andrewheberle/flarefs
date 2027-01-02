# FlareFS: design review and feasibility assessment

*Reviewed November 2026. Covers the design in `README.md` (commit `c3efee1`) and the current state of the Go code. Platform limits and prices were checked against Cloudflare's documentation at the time of writing (sources at the end).*

---

## 1. Summary

| Question | Answer |
|---|---|
| **Is the Cloudflare platform a good fit?** | **Yes, a better fit than when the design was written.** SQLite-backed Durable Objects (GA, 10 GB each, point-in-time recovery), hibernating WebSockets, and R2 with atomic conditional writes give you the main parts of a "metadata server + object store" filesystem. |
| **Is the README design sound?** | **No, not as written.** It keys everything on full paths and spreads one namespace across many Durable Objects (DOs), with two central DOs on every request. That combination makes rename, locking and crash consistency very hard to get right. It needs restructuring, and the restructure is *simpler*: it removes the Path Registry DO, the Locking DO and the journalling. |
| **Is the existing code worth keeping?** | **No. Start from scratch** (agreed: the repo is private, so breaking changes are fine). There is no Worker or DO code. Everything runs in-process, metadata is lost on unmount, and several paths deadlock or panic. The chunked `ReadAt` logic and the FUSE handler skeleton are useful only as reference. See §6 for the clean-slate layout. |
| **Where is the real risk?** | **The client, not the cloud side.** Spike S3 (December 2026) retired the biggest unknown: a Go client on WinFsp enforces share modes across machines, and Word, Excel and PowerPoint show "locked for editing" and save correctly (§4.4). What remains is getting caching and locking to behave well over 50 ms or more of WAN latency, which is where products in this space spend years. Without a metadata cache, opening a Word document at 60 ms took ~27 s in S3 (§5.4). |
| **Running cost?** | **Very low.** A 25-user, 1 TB volume works out to about US$25/month (§5.3). Cost is not what decides feasibility; engineering effort is. |
| **Overall** | **Feasible, and a good personal project.** With the decisions in §7 (personal project, Office-centric, distributed locking, online-only), the revised design fits well and build-vs-buy no longer decides anything. Spikes S1, S2 and S3 all passed (December 2026), so the plan moves on to Phase 2 (§6). |

---

## 2. Current state of the code (brief)

*Historical: this original code was removed in December 2026 (PR #20). This section records what was found.*

The aim here is to set expectations, not to review the implementation.

- **No backend exists.** There is no Worker, no Durable Object and no `wrangler` config. The "registry" is an in-memory map (`pkg/memory`), and the "chunk store" is a local cache directory (`pkg/filecache`).
- **Metadata is not persisted.** A hard-coded test file is injected into `/` at startup (`pkg/nimbus/nimbus.go:67-79`).
- **The write path is whole-file:** download every chunk into a temp file on open-for-write, then re-chunk and upload on close (`pkg/chunked/chunked.go`). This is the right instinct (see §4.4).
- **Known breakages:**
  - `LocalLocker.Lock` calls `TryLock()` (which acquires the lock) and then `Lock()` again (`pkg/locker/locker.go:40-45`). Every write-open hangs, while holding the locker-wide mutex.
  - `Releasedir` panics: `Release` calls `handle.File.IsWritable()` on a nil `File` (`pkg/locker/locker.go:226`).
  - `Create` of a new file passes a nil `*Metadata` into `Writable()` and panics (`pkg/nimbus/file.go:116`). The new entry is also never added to the parent directory.
  - `Size()` indexes `chunks[len-1]` and panics for zero-length files (`pkg/chunked/chunked.go:144`, `pkg/nimbus/metadata/metadata.go:92`).
- **Tests:** `pkg/locker` and `pkg/chunked` tests fail. The locker tests have drifted from the API, and the chunked tests read a `.cache/` directory that isn't in the repo.
- **Naming drift:** the README says *FlareFS*, while the code says *nimbus* / `nimbusfs`.
- **Platform hint:** the code uses `cgofuse` (WinFsp on Windows) and Windows `FILE_ATTRIBUTE_RECALL_ON_OPEN` flags, so Windows clients were clearly in scope. That matters a lot for the design (§3.2.9).

---

## 3. Review of the README design

### 3.1 What the design gets right (keep these)

1. **Separating metadata from data.** Strongly consistent metadata in DOs and immutable bulk data in R2 is the right split. It is the same architecture as JuiceFS, LucidLink and most cloud filesystems.
2. **Content-addressed, CDC-chunked data.** Immutable chunks keyed by hash need no locking to upload, dedupe naturally, are safe to cache anywhere (including Cloudflare's edge), and make old versions nearly free to keep.
3. **Using DO SQLite for metadata.** Single-threaded, transactional, strongly consistent storage is exactly what a namespace needs.
4. **A smart client.** Caching and chunking on the client is the only way to make a WAN filesystem usable.
5. **Leases and WebSockets for coordination.** Pushing state to clients over a persistent connection is the right mechanism. It is just pointed at the wrong job (§3.2.4).
6. **Honest scope.** The design explicitly says no `chown`/`chmod` and no xattrs.

### 3.2 Fundamental issues, most important first

#### 3.2.1 Identity is the path, so rename becomes a distributed bulk update

Every structure is keyed by path or name: `do_map.full_path`, `entries.name`, `chunks.name` and `locks.path`. Renaming a directory with 10,000 descendants means rewriting 10,000 registry rows, and locks held on paths beneath it silently stop matching. Open file handles and client caches keyed by path go stale too. The README's "O(1) path resolution" claim pays for itself with O(subtree) renames.

**Fix:** give every file and directory a **stable inode ID** that never changes. Directory entries map `(parent_ino, name) → ino`, so a rename is a single row update whatever the subtree size. Handles, caches and anything else that refers to a file all key on the inode ID.

#### 3.2.2 One namespace split across many DOs, plus two central DOs

The design has a DO per directory (to spread load), but every operation also goes through a *central* Path Registry DO and a *central* Locking DO. You get the costs of both approaches and the benefits of neither:

- **No atomicity.** Durable Objects have no cross-object transactions. `mkdir` touches the parent's DO, a new DO and the registry. A cross-directory rename touches two directory DOs and the registry. The README acknowledges this ("must be journaled") but doesn't say *who* runs the journal. A client-driven journal is lost when the client crashes mid-operation, leaving orphans or duplicate entries.
- **No scale-out.** The registry and the lock DO sit on every request, so throughput is capped at roughly one DO's capacity anyway. The documented soft limit is about 1,000 requests per second per object.
- **Two sources of truth.** A subdirectory exists both as an entry in its parent's DO and as a row in `do_map`, kept in sync non-atomically.
- **Three serial round trips per operation** (registry, then lock, then metadata DO), each one a WAN hop to wherever those DOs live.

**Fix:** use **one Durable Object per volume**, holding the whole namespace in its SQLite database. Every metadata operation, including cross-directory rename, becomes a local SQLite transaction. That means no journal, no registry and no separate lock DO. You scale by having many volumes, which suits multi-tenant use (one or more volumes per client or team). §5.2 shows a single volume DO has plenty of headroom for small-business-sized volumes. If a volume ever outgrows one DO, mount a subtree as its own volume and return `EXDEV` for renames across the boundary, exactly as POSIX does across mount points.

Path resolution then becomes a walk over `(parent, name)`. It costs O(depth) work but **one round trip**, because the walk runs inside the DO (microseconds of local SQLite) or is served from the client's dentry cache.

#### 3.2.3 The locking model doesn't match filesystem semantics

- **Mandatory locks on the read path.** Every `open`, `read` and `readdir` acquires a lease from the Locking DO first. POSIX filesystems don't lock on open or read, and adding a WAN round trip to *every read* will make the system feel extremely slow.
- **Shared locks on `readdir` block writers.** If a directory listing holds a shared lease while a file manager window is open, nobody can create a file in that folder. The README doesn't say whether creating a file needs an exclusive lock on the parent.
- **The `locks` table can't represent shared locks.** `path` is the primary key with a single `client_id`, so there is one holder per path and multiple readers can't hold a shared lock.
- **Deadlock risk.** Rename locks both source and destination with no defined lock ordering. It also doesn't lock the parent directories, whose contents are what actually change.
- **Locks and the namespace live in different DOs,** so "delete this file unless someone has it open with deny-delete" can't be checked atomically.

**Fix:** separate three concerns that the design merges into one:

| Concern | Mechanism |
|---|---|
| Namespace atomicity (create, rename, unlink) | SQLite transactions inside the volume DO. No client locks at all. |
| File content consistency | **Close-to-open** semantics (as in NFS and AFS) with a per-inode **generation number**. A commit succeeds only if the client's base generation is current; otherwise it is a conflict. |
| Application locks: Windows share modes (which Office relies on), and `flock`/`fcntl` | **Handles** registered in the volume DO and owned by the client's **Session** (its WebSocket). Released on close, or after a grace period on disconnect. Taken only when a file is opened in a way that could conflict, never on plain reads. **A core requirement; designed in §4.4.** |

#### 3.2.4 Cache coherence is too weak, and contradicts the locking

"TTL-based metadata cache + invalidation on lock denial" means stale reads for up to the TTL. Invalidation only happens when you *fail* to get a lock. And if every read takes a lock first, the client must re-fetch metadata after locking anyway, so the cache saves nothing.

**Fix:** use the WebSocket that's already planned for push **invalidations**. Every mutation appends to a `changes` table with a volume-wide sequence number, and the DO broadcasts `{seq, ino, parent}` to connected sessions. Clients can then cache metadata aggressively and drop entries when told. On reconnect, a client asks for "changes since seq N", or flushes its cache if N has been trimmed. This also gives Windows Explorer live folder refresh, and lets Office's `~$file.docx` owner files show up promptly on other machines. With the WebSocket Hibernation API, idle connections incur no duration charges.

**Pushes carry entries.** A change that adds a name or changes a file is pushed with the file's entry, as it is when the push is sent. A client updates its cached entry and its cached listings of the folder in place, rather than dropping them and listing the whole folder again, which costs every machine browsing a large folder a round trip after each save elsewhere. A removal takes the name out of the cached listing. A change without an entry, from an older server, is dropped as before. *Added for #126, December 2026.*

#### 3.2.5 "Multi-user" has no identity, authorisation or tenancy

The README never mentions authentication. Permissions are explicitly out of scope, yet the goal is a multi-user system. At minimum, decide:

- **AuthN:** who is the user? For users in a Microsoft 365 environment, **Entra ID** is the natural identity provider. The Go client logs in with device-code or browser (PKCE) flow, and the Worker validates the JWT (or puts Cloudflare Access in front with Entra as the identity provider).
- **AuthZ:** start with per-volume ACLs that reference Entra groups (read-only or read-write). Folder-level ACLs can come later; design the schema so they can be added.
- **Tenancy:** a small control plane (D1 is fine, and it is off the hot path) holding tenants, volumes and ACLs. Chunks are namespaced per volume (`vol/<id>/c/<hash>`) so there is no cross-tenant dedupe. Cross-tenant dedupe would let one tenant confirm whether another holds a given file, which is a data-leak oracle.
- **Unix identity:** with no `chown`/`chmod`, present every file as owned by the local mounting user (as rclone and sshfs do), and store the real author identity for display and audit.

**For a personal project (§7),** simplify. Put **Cloudflare Access** in front of the Worker (any identity provider works, including Entra ID or a one-time PIN) and have the Worker validate the Access JWT. Keep volume permissions in a small config file, and skip the D1 control plane until there are more than a handful of users. Keep the per-volume chunk namespacing anyway; it costs nothing.

#### 3.2.6 The data path: chunk size, upload correctness and routing

- **Chunk size.** FastCDC with 32/64 KiB chunks is tuned for backup dedupe, not for an object store billed and rate-limited per request. A 100 MB file becomes about 1,600 R2 GETs, and the chunk map for 1 TB of data becomes about 16 million metadata rows (§5.2). **Recommendation:** FastCDC with roughly a 1 MiB average (256 KiB minimum, 4 MiB maximum). That gives 16× fewer requests and rows. Dedupe is slightly worse, which matters little for office documents. If small-chunk dedupe is ever needed, pack chunks into larger "pack" objects and use R2 range reads. **Superseded by spike S4 (December 2026):** a 256 KiB average (64 KiB minimum, 1 MiB maximum), because uploading a save is limited by the uplink and 256 KiB uploads the least, at the cost of slower cold reads (ADR 0016, `docs/spikes/s4-chunks/FINDINGS.md`).
- **The conditional upload in the README is wrong.** `onlyIf: { uploadedBefore: NOW }` means "perform the put if the existing object was uploaded before now", which overwrites existing chunks: the opposite of what's intended. The correct create-once primitive is `If-None-Match: *`, which R2 documents as evaluated atomically. Better still, have the client ask the volume DO which hashes it already knows and upload only the missing ones, so duplicate bytes never leave the client.
- **Verify content on upload.** With BLAKE3 hashes the server can't cheaply check that a chunk's key matches its bytes, so a buggy or malicious client could poison a chunk shared by other files. **Use SHA-256 as the chunk address.** It is hardware-accelerated on modern CPUs, and R2's `put()` accepts a `sha256` option and rejects the upload if the body doesn't match.
- **Routing.** The draft protobuf has `ReadResponse.data`, implying file bytes flow through metadata RPCs. Keep data separate: **metadata over the session channel, chunks over plain HTTP** (`GET/PUT /v/<vol>/c/<sha256>`). Start with the Worker proxying chunks: it can check authorisation per chunk, uses an R2 binding with no client credentials, and chunks are far below Worker body limits. Because chunks are immutable, the Worker can also serve them from Cloudflare's **edge cache** after the authorisation check. Presigned direct-to-R2 URLs are a later optimisation.

**The chunk endpoints, as decided in the milestone 2 grilling (December 2026):**
- **URL:** `/v1/volumes/<volume ID>/chunks/<sha256>`, alongside the **Session**'s `/v1/volumes/<volume ID>/session`, with the hash as 64 lowercase hex characters. The R2 key is `vol/<volume ID>/c/<sha256>`, in one bucket for every **Volume**, so deduplication stays inside a **Volume**. The bucket is created with the `oc` location hint, near Perth and the **Volume** objects in Melbourne.
- **`PUT`** needs a `Content-Length` from 1 B to 1 MiB, the largest chunk the client cuts. The Worker buffers the body (spike S4 found streaming it no faster) and checks its SHA-256 against the hash. It then seals the chunk (ADR 0023) and passes the ciphertext to the **Volume**'s object, which writes it to R2 with the `sha256` option and `If-None-Match: *` and records the chunk in its `chunks` table (ADR 0020). It returns 201 when it created the chunk and 200 when the chunk already existed, so a retry is harmless. After a 201 it puts the ciphertext into the edge cache for the next download, but not after a 200, as a copy cached then could hide damage R2's copy has (ADR 0030). A row there means the chunk is in R2, so a **Commit** naming a hash without one is refused (ADR 0013). *Revised for ADR 0020, December 2026: the Worker used to write to R2 itself, and took up to 4 MiB.*
- **`GET`** checks the token, then serves the chunk from the edge cache (`caches.default`) or from R2, keyed by the URL alone. The cache holds ciphertext, which the Worker decrypts on every download, and R2 names chunks by a keyed hash rather than their SHA-256 (ADR 0023). The Worker is served from a custom domain. The cache is per data centre, with no tiered caching. Whether it still works behind a hostname-based Access application is one of Phase 3's open questions.

#### 3.2.7 The write and commit protocol is undefined

The README's "File Write" section has no create step, no conflict handling, and doesn't say *when* metadata is committed (per `write()`? on `close()`? on `fsync()`?). Proposed:

1. While the file is open, writes go to a local cache file (as the current code does).
2. On `close`/`fsync`: chunk it, hash it, ask the DO which hashes are missing, and upload those (in parallel) through the Worker with `sha256` and `If-None-Match: *`.
3. Send `CommitFile(ino, base_generation, extents[], size, mtime)`. In one DO transaction: check the generation, write the new extents, bump the generation, append to `changes`, and broadcast the invalidation.
4. **On a generation mismatch,** follow a defined policy: write a "conflicted copy" next to the file (as Dropbox does), or fail the close. Pick one and document it.

Uploads before the commit are harmless if the client crashes: they are just unreferenced chunks for GC to collect.

#### 3.2.8 Garbage collection is deferred, but must be designed for now

Every save of an edited document produces new chunks, so storage grows without bound. Deferring the *implementation* is fine, but the data model has to support it from day one. With one DO per volume this is easy, because the DO knows the complete live set:

- **Mark-and-sweep:** list `vol/<id>/c/` in R2 and delete objects that are neither referenced nor younger than a grace period.
- The grace period covers uploads in progress (step 2 above). **Set it to at least 30 days.**

That pairs well with DO SQLite's **point-in-time recovery (30 days)**. If metadata can be rolled back 30 days and chunks are kept that long, you get **whole-volume restore to any point in the last month**, which is a strong ransomware-recovery story. Per-file version history needs its own table. PITR restores the whole DO, not single files. *Settled in the #177 grilling, December 2026: an operator rolls a **Volume** back and clients notice by its **Incarnation** (ADR 0027), and **Backups** are pulled outside the account as ciphertext (ADR 0028).*

**The grace period runs from a chunk's last reference, not its age** (ADR 0022). A chunk stored long ago and dropped yesterday is still needed by a restore to yesterday. Garbage collection marks the chunks the extent pages reference, condemns the rest, and deletes a chunk 30 days after it was last referenced. It records the deletion in the **Volume**'s object before touching R2, so an upload or **Commit** racing it is refused rather than left naming a missing chunk. **Generation history** and, later, snapshots keep their chunks for as long as they're kept. *Decided in the #178 grilling, December 2026.*

#### 3.2.9 Windows semantics aren't addressed

Since Windows is clearly a target, these decisions are baked into the schema and need making up front:

- **Case-insensitive, case-preserving names.** Store the name as typed, plus a normalised key (Unicode NFC, then case-folded) with a uniqueness constraint on `(parent, name_key)`. Decide now whether Linux clients see case-insensitive behaviour too. They will have to, if Windows clients share the volume.
- **Reserved names and characters** (`CON`, `NUL`, trailing dots or spaces, `<>:"|?*`): reject them on create from any client, or Windows clients won't be able to open files created on Linux.
- **Share modes and Office.** Office relies on Windows share modes and owner files to stop two people editing the same document. WinFsp enforces share modes **only on the local machine**, so cross-machine enforcement has to be built. §4.4 covers the design and the client-API question it raises: probably WinFsp's native API rather than `cgofuse`.
- **Windows attributes** (hidden, read-only, archive), timestamps with 100 ns resolution, and file IDs (map to inode IDs).
- **Cloud Files API: ruled out.** The Windows Cloud Files API (the OneDrive model: placeholders, hydrate on open, offline pinning) gives native Explorer integration and offline support. But it is sync-based, so it can't provide live cross-machine share-mode locking, and offline use isn't needed (§7). Stay with a live WinFsp filesystem and drop the `FILE_ATTRIBUTE_RECALL_ON_OPEN` experiment.

### 3.3 Smaller errors and inconsistencies in the README

| Where | Issue |
|---|---|
| Title | "Distributed Objects" should be **Durable** Objects. |
| Path Registry schema | `idx_full_path` duplicates the `PRIMARY KEY` index; the same applies to `idx_entries_name`. |
| Metadata DO schema | `chunks` has no offset or sequence column, so chunk order can't be reconstructed. It has no primary key, and `name` breaks on rename. `entries` has no inode, mode, generation or version, and no symlink type. |
| Locking DO schema | One row per path (`path` is the PK), so shared locks with several holders are impossible. `type` (file/dir) is redundant. |
| Client Behaviour vs Path Resolution Flow | Client Behaviour locks *before* reading metadata; the ReadDir example routes to the Metadata DO *then* takes the lock. |
| Communication table | Says the client talks to the Path Registry over WebSocket ("possibly"); the flow section says the Worker queries it. |
| Rename example | "Update mappings in Path Registry DO" for a *file*, but the registry maps directories to DO IDs. It is unclear whether files are in the registry at all. |
| File Read | Re-resolves the path and re-acquires the lock on *every read*, even after `open`. |
| File Rename across directories | "Copy metadata" also needs to copy the chunk rows. |
| Caching table | "Workers: optional cache of DO ID" isn't needed: `getByName()` / `idFromName()` derives the ID deterministically. |
| R2 conditional upload | `uploadedBefore: NOW` overwrites rather than skips (§3.2.6). |
| Not covered at all | `truncate`, `fsync`, `statfs`, `utimens`, symlinks, hard links, quotas, offline or disconnected behaviour, and crash recovery. |
| Summary | Claims the design is "optimized for scalability" despite the two central DOs. |

---

## 4. Proposed revised architecture

### 4.1 Shape

```
  Client                            Cloudflare
 ┌─────────────────────┐   HTTPS   ┌──────────────────────┐         ┌───────────────────────────┐
 │ FUSE / WinFsp       │──────────►│ Worker (stateless)   │  RPC /  │ VolumeDO (one per Volume) │
 │  metadata cache ◄───┼── WS ────►│  authN: Access JWT   │◄──WS───►│  SQLite: inodes, dirents, │
 │  chunk cache (disk) │           │  authZ: volume perms │         │  extents, chunks, handles,│
 │  FastCDC + SHA-256  │──chunks──►│  route by volume     │         │  sessions, changes        │
 └─────────────────────┘           │  chunk proxy + edge  │         └───────────────────────────┘
                                   │  cache               │──────►  R2: vol/<id>/c/<sha256>
                                   └──────────────────────┘
```

- **One WebSocket per mount session** to the volume DO, using the Hibernation API. It carries metadata RPCs (protobuf envelopes with request IDs) and server pushes (invalidations). Incoming WebSocket messages are billed at 1/20th of a request, and the Worker hop disappears after connect. Use the WebSocket for metadata RPCs from the start, rather than first using request/response over HTTP with [Connect RPC](https://connectrpc.com/) as this review originally suggested: in spike S1, from Perth, its p99 was 54-80 ms against 85-91 ms over HTTP (§5.4). *Updated after spikes S1 and S2, December 2026.*
- **Chunks over HTTP** through the Worker (§3.2.6).
- **The backend language will be TypeScript.** DOs run on the Workers runtime (JS/TS, with Python also supported). Go via Wasm is possible but awkward. Plan for a Go client plus a TS backend sharing protobuf schemas.

### 4.2 Volume DO schema (sketch)

```sql
CREATE TABLE inodes (
  ino        INTEGER PRIMARY KEY,          -- stable, never reused; root = 1
  type       INTEGER NOT NULL,             -- 1 file, 2 dir (no symlinks: §5.5)
  mode       INTEGER NOT NULL,
  size       INTEGER NOT NULL DEFAULT 0,
  generation INTEGER NOT NULL DEFAULT 0,   -- bumped on every content commit
  mtime_ns   INTEGER NOT NULL,
  ctime_ns   INTEGER NOT NULL,
  btime_ns   INTEGER NOT NULL,
  win_attrs  INTEGER NOT NULL DEFAULT 0,   -- hidden / readonly / archive ...
  delete_pending INTEGER NOT NULL DEFAULT 0, -- classic delete waiting on open Handles (ADR 0007)
  author     TEXT                          -- identity of last writer (display/audit)
);

CREATE TABLE dirents (
  parent   INTEGER NOT NULL,
  name_key TEXT    NOT NULL,               -- NFC + per-character upper case (ADR 0011)
  name     TEXT    NOT NULL,               -- as typed: display
  ino      INTEGER NOT NULL,
  PRIMARY KEY (parent, name_key)
) WITHOUT ROWID;
CREATE INDEX dirents_by_ino ON dirents (ino);

CREATE TABLE generations (                 -- file content = ordered chunk list per generation (ADR 0039)
  ino        INTEGER NOT NULL,
  generation INTEGER NOT NULL,
  paged      INTEGER NOT NULL,             -- 1 if `extents` is an index of pages
  extents    BLOB    NOT NULL,             -- one page's packed extents, or (page hash, extent count, bytes) for each page
  PRIMARY KEY (ino, generation)
) WITHOUT ROWID;

CREATE TABLE pages (                       -- extent pages, shared by every generation that names them
  hash    BLOB    PRIMARY KEY,             -- SHA-256 of `extents`
  run     INTEGER NOT NULL,                -- the garbage collection run when it was last written
  extents BLOB    NOT NULL                 -- 64 to 4,096 packed (len, 32-byte SHA-256), cut by content
) WITHOUT ROWID;

CREATE TABLE chunks (                      -- chunks in R2 (ADR 0013): "what's missing?" + GC
  hash       BLOB PRIMARY KEY,
  len        INTEGER NOT NULL,
  first_seen INTEGER NOT NULL
) WITHOUT ROWID;

CREATE TABLE changes (                     -- invalidation feed + reconnect catch-up
  seq    INTEGER PRIMARY KEY AUTOINCREMENT,
  ino    INTEGER NOT NULL,
  parent INTEGER,
  kind   INTEGER NOT NULL,
  at_ns  INTEGER NOT NULL
);

CREATE TABLE sessions (                    -- one per mounted client (its WebSocket)
  session     TEXT PRIMARY KEY,            -- generated by the server at Hello
  principal   TEXT    NOT NULL,            -- who, for diagnostics
  machine     TEXT    NOT NULL,            -- the client's machine name, for display
  connected   INTEGER NOT NULL,            -- 1 while the WebSocket is up
  grace_until INTEGER,                     -- set at a drop, for a Session holding handles; ended after this (ADR 0040)
  resume_hash BLOB,                        -- SHA-256 of the secret its client resumes it with
  device      TEXT                         -- the Device its Hello named, which a resume must name too
);

CREATE TABLE handles (                     -- open handles taking part in share checks (§4.4)
  session TEXT    NOT NULL,
  handle  INTEGER NOT NULL,                -- assigned by the server at Open
  ino     INTEGER NOT NULL,
  access  INTEGER NOT NULL,                -- bitmask: read | write | delete
  share   INTEGER NOT NULL,                -- bitmask: read | write | delete
  PRIMARY KEY (session, handle)
) WITHOUT ROWID;
CREATE INDEX handles_by_ino ON handles (ino);
```

**Files that have lost their name.** An inode stays after its last `dirents` row is gone for as long as any `handles` row refers to it, and is removed, with its extents, when the last of those is deleted. Linux clients need this: deleting a file removes its name at once, while programs that have it open carry on. A Windows client's classic delete instead leaves the name in place, marked *delete pending* (a flag on the inode, not a new table), until the last Handle closes. See §4.4 for which applies when. *Added after the #13/#14 grilling, December 2026.*

**Extent lists are stored in packed pages** rather than a row per chunk, as this sketch first had. *Decided in the Phase 2 grilling, December 2026 (ADR 0012).* The pages are cut by content, at about 1,024 extents each, and shared between **Generations**, so a **Commit** writes only the pages around what it changed. *Decided in the #372 grilling, December 2026 (ADR 0039).*

### 4.3 Operation sketch

The calls over the **Session**'s WebSocket, as decided in the Phase 2 grilling (December 2026, ADR 0010). Every call that changes something appends a `changes` row in the same transaction, and the DO pushes it to the other **Sessions** (from Phase 2; §4.4). A change that adds a name or changes a file is pushed with the file's entry, so their caches update in place (§3.2.4).

| Call | Round trips (uncached) | What happens in the DO |
|---|---|---|
| `Hello` | 1 per **Session** | Checks the protocol version, creates the **Session** and returns its ID, with the **Device**'s cache key (ADR 0024) and the **Volume**'s **Incarnation** (ADR 0027) |
| `Lookup` (by path) | 1 (0 if cached) | Indexed reads along the path. Fills the client's cache, which answers `GetSecurityByName` |
| `ReadDir` (by folder ID, with attributes) | 1 | One range scan on `dirents` joined to `inodes` |
| `Open` (by path: file or folder, disposition, access, **Share mode**, classic or POSIX) | 1, or 0 for an open that only reads and shares everything (ADR 0006) | One transaction: resolve the path, create the file or folder or apply an overwrite (which truncates the file to its next **Generation**), check the **Share mode** against other **Sessions**' **Handles**, insert a `handles` row, and read the file's extents for a client that asks, as `GetExtents` does (#512); or refuse with a **Sharing violation** (§4.4) |
| `Release` (a **Handle**) | 1 (can be async) | Delete the `handles` row, and remove a **Delete pending** file whose last **Handle** this was |
| `SetInfo` (by ID: attributes, times) | 1 | One transaction |
| `SetDelete` (a **Handle** with delete access) | 1 | Mark or unmark the file **Delete pending** (a classic delete) |
| `Rename` (classic: a **Handle**; POSIX: parent and name) | 1 | One transaction, under ADR 0007's rules |
| `Unlink` (POSIX: parent and name) | 1 | Remove the name, unless a **Handle** on the file denies delete |
| `GetExtents` (by ID, no **Handle**) | 1 (0 if cached for the **Generation**, or if it came with the `Open`) | Read the current **Generation**'s extent pages: its **Generation**, size and extent list, or only what changed since a **Generation** the client holds (ADR 0039) |
| `read` | 0 (cache) or chunk GETs | Not involved |
| `MissingChunks`, then `Commit` (a **Handle** with write access, base **Generation**, extents, size, explicit times, an overwrite's attributes) | 1 + chunk PUTs + 1 | "Which hashes are missing?", the uploads, then one transaction: generation check, new extent pages, next **Generation**, `changes` row |

**File content, as decided in the milestone 2 grilling (December 2026):**
- **`GetExtents`** is how a client learns which chunks to read. It needs no **Handle**, because an open that only reads and shares everything registers none (ADR 0006), and it returns only the current **Generation**. A client still reading an older **Generation** finds its chunks in R2, which garbage collection keeps for 30 days after their last reference (§3.2.8, ADR 0022).
- **Extents** are `(sha256, length)` in file order, contiguous and without holes, so their offsets are implied. A **Commit** carries at most 400,000, which is about 100 GiB at 256 KiB chunks (ADR 0016) and the largest file a **Volume** takes. Against the deployed Worker, a **Commit** of 400,000 took 8 s and one of 800,000 (on a test build) 15 s; the 32 MiB message limit, not the **Volume** object, is the ceiling (spike S4). Each costs about 150 bytes of the **Volume** object's 128 MB while a call is decoded: measured under `wrangler dev` with V8's heap capped, 800,000 (near the 32 MiB message limit) only just fit in 128 MB, and 400,000 fit in 64 MB. *Measured while building #74, December 2026.* A **Commit** is refused unless the lengths add up to the size, each from 1 B to 4 MiB, and every hash has a `chunks` row of the same length (ADR 0013). The server stores no offsets either; its index of a file's pages holds how many bytes each covers (ADR 0039).
- **A stale base Generation** is refused with its own code, and the client makes the **Conflicted copy**. A **Commit** may carry the creation, written and changed times, as the client holds times set on a file with changes until its **Commit** (#135), and an overwrite's attributes (#557); a written or changed time it doesn't carry comes from the server's clock.
- **Overwrite and supersede truncate at `Open`,** as on NTFS: in the `Open`'s transaction, the file's size becomes 0 and it moves to its next **Generation**, which is the base for its next **Commit**. *Changed by #557, December 2026: the client now empties the file on the machine and sends the overwrite with its next **Commit**, so other **Sessions** see the old content until then. ADR 0010 has the cases where it still sends the overwrite as an `Open`.*
- **A change to content has its own kind** in the change feed, so a client can tell "drop the file's cached content and extents" from "refresh its attributes".
- A **Commit** through a **Handle** on a **Delete pending** file, or on one that has lost its name, is allowed. A file's extent pages go with it when it's removed, and its chunks are left for garbage collection.

`flock` and `fcntl` locks on Linux, like byte-range locks on Windows, stay on the machine that takes them (ADR 0009).

**What Office and Explorer actually ask for (spike S3, measured without a cache).** Each user action sent 120-370 calls to the server: opening a Word document 338-368, saving 146-186, closing 122-126, and browsing a 50-file folder with thumbnails 197-319. About three-quarters of the calls in opening, saving and closing were lookups of the same handful of paths (opening looked up 7-9 paths about 270 times), and nearly half of all calls were WinFsp's `GetSecurityByName`, made before every open. Only 3-16 calls per action changed anything. **So the client's metadata cache is required from Phase 2, not an optimisation.** It must answer `GetSecurityByName`, lookups and attributes locally, including "not found" (56-59 per run, mostly Explorer's `Thumbs.db`), which should leave roughly 5-25 calls per action. Details in `docs/spikes/s3-windows/FINDINGS.md`. *Added after spike S3, December 2026.*

### 4.4 Distributed locking for Office

Cross-machine locking is a core requirement (§7). This section designs it around what Office actually does.

**What Office relies on.** On a Windows file share, Word, Excel and PowerPoint don't make explicit lock calls during normal editing. They rely on:

1. **Share modes at open.** Opening a document for editing asks for read/write access and denies write to everyone else. A second user's open-for-write then fails with a sharing violation. That specific error is what makes Office show "locked for editing by …" with *Read-Only* and *Notify* options.
2. **Owner files.** A hidden `~$name.docx` holding the editor's name, which the second user's Office reads to say *who* has the document.
3. **Save by temp file and rename.** A save writes a new temp file and renames it over the original, while the editing handle keeps its share mode.
4. **Notify.** Word and Excel retry until the document is free; spike S3 saw Word try to open it for writing every 15 s. PowerPoint has no *Notify*: its "file in use" dialog offers only *Read-Only*.

Byte-range locks (`LockFileEx`) matter for Access databases and legacy shared workbooks. They work between processes on one machine, but aren't shared across machines (ADR 0009). So "distributed locking" here mainly means **enforcing Windows share-access checks across machines**, and making sure owner files appear promptly everywhere.

**Design**

- **Opens that could conflict are registered in the volume DO before they succeed.** The client sends `(ino, handle, access, share)`. The DO runs the standard Windows share-access check against every Handle on that inode held by *another* Session (read, write and delete, in both directions), then either inserts a `handles` row or returns a sharing violation. Closing the handle deletes the row. Handles key on the inode, so they follow the file through Office's renames: in spike S3 a document stayed **Locked** through every Word, Excel and PowerPoint save.
- **The kernel's local check comes after ours.** WinFsp enforces share modes between handles on the same machine itself, but only after the client's Open has returned success. That's why the DO checks only *other* Sessions' Handles. If the kernel then refuses an open locally, the client receives a Close with no Cleanup, and must release the Handle it has just registered. Opens that overwrite or supersede a file count as also asking for write or delete access, as they do in the kernel.
- **Namespace changes check handles in the same transaction.** It happens atomically, because handles and the namespace live in the same SQLite database. This is the main payoff of not having a separate Locking DO. Each delete or rename is judged by the semantics of its request (decided for #13/#14, December 2026):
  - **Classic requests** (Windows clients, as on a Windows file server): renaming onto a file, or renaming a folder, fails with access denied if another Session has a Handle on the target or on anything inside the folder. A delete marks the file delete pending: other Sessions' opens fail with `STATUS_DELETE_PENDING`, and it's removed when the last Handle in any Session closes.
  - **POSIX requests** (Linux and macOS clients, or Windows clients that opt in later through WinFsp's POSIX unlink and rename support): delete removes the name at once and renaming onto a file replaces it, unless a Handle on the file denies delete, in which case it fails.
  - **Linux and macOS opens** register Handles that share read, write and delete, since those systems have no Share modes. So a Linux user can't delete, or rename over, a document a Windows user has open in Office, whose Handle denies delete, and Linux users never block each other.
  - Spike S3 implemented the classic rules only, and they matched NTFS in all 192 rename and delete cases.
- **The DO re-checks on every change** (commits, renames, attribute changes). That is the fencing mechanism: a client whose handles have expired can't overwrite someone else's work, because the DO, as the single point of serialisation, refuses. No separate fencing tokens are needed.
- **Not every open needs a round trip.** An open that is read-only *and* shares everything (Explorer previews, thumbnailers, antivirus) can't conflict with Office's deny-write opens, so the client skips registering it. The documented deviation is that such opens aren't blocked by another machine's deny-*read* open, which is rare. Every other open costs one round trip that writes a `handles` row: about 65-75 ms from Perth, measured in spikes S1 and S2 (§5.4). That's acceptable at open time. In spike S3, browsing a 50-file folder with thumbnails and the preview pane registered no Handles at all, and this rule accounted for all 120 differences from NTFS in 12,288 pairs of opens.
- **Sessions and a grace period.** Handles belong to the client's session (its WebSocket). If the connection drops, the DO keeps that session's handles for a grace period (say 60-120 s), so a Wi-Fi blip doesn't release a document mid-edit. A client that reconnects in time resumes its session with handles intact, much like SMB durable handles. After the grace period the handles are released and others can open the file. Liveness comes from an application-level ping that the DO answers automatically without waking from hibernation; `getWebSocketAutoResponseTimestamp()` tells a DO alarm when each session last pinged. *Built for #414 (ADR 0040), December 2026: 90 s, only for a Session holding Handles, and resumed with a secret its last `HelloResult` gave. Liveness comes from the client's own ping, which gives up on a silent connection, and the WebSocket closing; the object's alarm ends a grace that runs out. In Phase 2 a Session's Handles were released as soon as its WebSocket closed, and the client registered them again when it reconnected.*
- **A client that has lost its handles** has its next change refused. If nobody else touched the file in the meantime, it re-registers and carries on. If someone did, the save fails much as it would on an SMB share after a durable-handle timeout (Office reports the file is in use and offers *Save As*), and the client keeps its data as a conflicted copy, so nothing is lost.
- **Owner files stay fresh.** When the DO refuses an open with a sharing violation, the client drops its cached entries for that directory before returning. Office's follow-up lookup of the `~$` file then sees the current owner.
- **Handles double as cache rights,** like SMB oplocks. A client holding a write handle while everyone else is denied write knows nobody else can change the file, so it can cache that file's data and attributes without waiting for invalidations.
- **The generation check stays as a backstop** for applications that don't use share modes, such as editors that open, read and close a file, then rewrite it later. They get a conflicted copy instead of a silent overwrite. *Spike S3 left it out: the last Commit wins there (decided for #12, December 2026). The generation check and conflicted copies come back in the real client.*
- **Linux and macOS clients:** their opens register Handles that share everything (ADR 0007), though a file open for writing can't be written, deleted or replaced from another Session (ADR 0043), and `flock` and `fcntl` locks stay on the machine that takes them (ADR 0009). LibreOffice's `.~lock.<name>#` files work as long as they appear promptly. Byte-range locks across machines are out of scope.

**Can the Windows client see and enforce share modes? Yes: confirmed on Windows with Office by spike S3 (December 2026).** The client needs the access and share masks from every open, and must return exactly `STATUS_SHARING_VIOLATION`, since that is the error Office looks for. A read of the WinFsp and `go-winfsp` sources (November 2026) found the following, and S3 confirmed each point on Windows:

- **Returning the error works.** A `go-winfsp` Open/Create callback that returns `windows.STATUS_SHARING_VIOLATION` gets that status back to the application unchanged.
- **Reading the share mask works, but indirectly.** It isn't among the callback's arguments. It can be read by calling WinFsp's exported `FspFileSystemGetOperationContext` from inside the Open/Create callback, which returns the raw create request: on x64, `DesiredAccess` is at byte offset 48 and `ShareAccess` at 56. `go-winfsp` already uses this mechanism to find the caller's process ID. For the access side of the check, use the callback's granted access, since that's what the kernel checks.
- **`cgofuse` can't do it.** WinFsp's FUSE layer maps no errno to `STATUS_SHARING_VIOLATION`, and only tells the filesystem that a handle closed at Close, not at Cleanup.

So the Windows client uses **WinFsp's native API through `go-winfsp`** (§4.5). Spike S3 confirmed that it works with Office: 0 mismatches against NTFS in 12,480 cases, and on two machines Word, Excel and PowerPoint showed "locked for editing by <name>" and saved repeatedly while **Locked** (`docs/spikes/s3-windows/FINDINGS.md`).

*Not needed after S3:* had share masks been unreachable, the degraded fallback was to treat Office's `~$` owner file as the lock: another machine's open-for-write is refused while the owner file exists, at the cost of a less helpful error dialog.

### 4.5 Client framework options

`cgofuse` was chosen for Go familiarity and for one API across platforms. Now that Windows needs share modes, the single-API benefit mostly disappears, so it's worth choosing per platform. Staying with Go is still the right call.

**Recommended shape:** a platform-neutral Go core (metadata cache, chunking, commits, sessions) behind an internal filesystem interface modelled on **Windows** semantics: create with access mask, share mode and disposition; separate cleanup and close; delete-on-close. Windows is the richer model. POSIX maps onto it easily (open flags become the access mask, and the share mode is "share everything"), whereas mapping the other way loses information. Then two thin adapters:

| Platform | Adapter | Why |
|---|---|---|
| Windows | **WinFsp native API from Go, without cgo** | Gives the share mask (via the operation context), direct NTSTATUS returns such as `STATUS_SHARING_VIOLATION`, a veto on deletes (`CanDelete`/`SetDelete`), single-name lookups (`GetDirInfoByName`, which saves round trips), Windows attributes, and case-insensitive, case-preserving names. Loading the WinFsp DLL and registering callbacks without cgo is exactly how `cgofuse` already works on Windows, so the technique is proven. **`github.com/winfsp/go-winfsp`** (originally `aegistudio/go-winfsp`, now under the WinFsp organisation) is an MIT-licensed native binding built this way. It is actively maintained (v1.0.6, October 2026) with CI on Windows, and supports network-drive mounting and case-insensitive names. Gaps to fill with an upstream change later: a helper for reading the request context, cache-timeout options, change notifications, and returning a normalized name from Open (without it, WinFsp's own tests show a file's final path keeping the opener's case). Spike S3 used it unmodified, without a fork. |
| Linux | **`hanwen/go-fuse` v2** | Pure Go, with no cgo and no libfuse headers (the current build fails without them). Mature, and one of rclone's mount backends. `cgofuse` works here too, but brings no advantage once Windows isn't using it. |
| macOS | Out of scope for now | If ever wanted: macFUSE or FUSE-T. |

**Alternatives considered**

| Option | Verdict |
|---|---|
| **Keep `cgofuse` on Windows** and read the operation context from inside its open handler | Ruled out by the source. WinFsp's FUSE layer maps no errno to `STATUS_SHARING_VIOLATION`, and only reports a closed handle at Close, not at Cleanup. |
| **C#/.NET Windows client** (WinFsp's official .NET binding) | The fallback if the Go binding proves painful. The share mask still has to be read from the raw request, so .NET's main advantage is a maintained binding, at the cost of a second language and codebase. |
| **Rust** (the `winfsp` / `winfsp_wrs` crates on Windows, `fuser` on Linux) | Good bindings on both platforms. `winfsp_wrs` is maintained by Scille for Parsec, their encrypted collaborative filesystem, which makes it a useful reference. Only worth it if you want to learn Rust. |
| **Dokany** | An older alternative to WinFsp, with no clear advantage. WinFsp's published benchmarks favour it, and it's the usual choice for Go and Rust projects. Older Dokany releases didn't pass share flags to user mode (current versions would need checking), and the only Go binding (Keybase's) is archived. |
| **A local SMB server** that Windows mounts over loopback | Architecturally appealing: Office speaks SMB natively, so share modes, byte-range locks and leases all arrive at your server. No driver install is needed, and macOS and Linux clients could use the same gateway. But Windows can only reach an SMB server on a non-standard port from **Windows 11 24H2 / Server 2025** onwards (port 445 is taken by Windows itself, and Group Policy can block alternative ports). 24H2 also requires SMB signing by default, so you'd need NTLM authentication and signing, and there's no mature Go SMB server library. A big detour for a personal project, but worth knowing about. |
| **ProjFS or the Cloud Files API** | Ruled out. Both hydrate files onto local NTFS, so share modes are only ever enforced on the local machine. |
| **WebDAV** | Ruled out: Microsoft has deprecated the Windows WebDAV client (the WebClient service). |
| **Own kernel driver** | Ruled out: driver signing alone makes it impractical for a personal project. |

---

## 5. Feasibility assessment

### 5.1 Platform fit

| Need | Cloudflare primitive | Verdict |
|---|---|---|
| Strongly consistent, transactional namespace | SQLite-backed DO: single-threaded, 10 GB per object, unlimited objects | ✅ Excellent fit |
| Metadata backup and rollback | DO point-in-time recovery (30 days) | ✅ Built in |
| Push to clients, Sessions, Handles | Hibernatable WebSockets (32 MiB messages; no duration charge while idle) | ✅ Good fit |
| Bulk data | R2: no egress fees, atomic `If-None-Match: *`, `sha256`-verified puts, range reads | ✅ Good fit |
| Stateless auth, routing and chunk proxy | Workers (on paid plans, 30 s of CPU and 10,000 subrequests a request by default, which FlareFS's config raises to 5 min and 1,000,000 for large web downloads) | ✅ |
| Hot-chunk caching near users | Workers Cache API (immutable, content-addressed keys) | ✅ Nice bonus |
| Control plane (if ever needed beyond a config file) | D1 | ✅ |
| Durable background jobs (GC, restores) | DO alarms, Workflows, Queues | ✅ |
| **Australian data residency guarantee** | DO jurisdictions are EU, US and FedRAMP only. Location hints (including `oc`, Oceania) are best effort. | ⚠️ **Check whether any intended user needs this.** Also check R2's options. |
| Very hot single volume (build trees, thousands of ops/s) | One DO is documented at about 1,000 requests/s (soft limit). Spike S2 sustained ≥1,200 ops/s of a realistic mix at 5 M inodes without overload (§5.2). | ⚠️ Declare out of scope, or split volumes |

### 5.2 Single-volume capacity

*Updated after spikes S1 and S2, December 2026. Details in `docs/spikes/s1s2-do/FINDINGS.md`.*

**Size (measured).** With §4.2's schema and ~1 MiB extents, a Volume takes about **300 bytes per file**, including its dirent and ~1.9 extent rows: 1.52 GB at 5 M inodes, growing linearly. The spike left out the `chunks` and `sessions` tables. Counting `chunks` at an estimated 70 bytes per distinct chunk gives ~430 bytes per file. The original estimate, below, was 300-400 bytes per file plus about 120 bytes per chunk reference.

| Average chunk size | Chunk metadata per TB of data | Data one 10 GB DO can map (few large files) | Files one 10 GB DO can hold (small files) |
|---|---|---|---|
| 64 KiB (current) | ≈ 2 GB | ≈ 4-5 TB | ~10-20 M |
| 1 MiB (proposed) | ≈ 125 MB | file count becomes the limit, not data | ~20-30 M (from S2's measured size) |
| 256 KiB (chosen after S4, ADR 0016) | ≈ 500 MB | ≈ 20 TB | ~20-30 M |

**Throughput (measured).** With a realistic mix (lookups 45%, file information 15%, listings 15%, Handle registering and releasing 15%, create/rename/delete 5%, Commits 5%), one DO sustained **at least ~1,200 operations a second at 5 M inodes, with no overload and no errors** at any concurrency up to 256. The real ceiling wasn't found. At ~440 operations a second, p50 latency was only ~10 ms above the unloaded latency. Results were the same at 100 k, 1 M and 5 M inodes.

**Time inside the DO (measured).** Reads (lookup, getattr, a 20-entry listing) take under 1 ms. A 5,000-entry listing takes ~10 ms. Every write (registering a Handle, create, rename, delete, a Commit) takes **~13 ms whatever its size**, but that's spent waiting for storage to confirm the write, not keeping the DO busy, so writes cost latency rather than capacity.

So a 25-50 person office, generating tens of uncached metadata operations per second, is far inside one DO's capacity. Bulk imports (copying 50,000 small files in) at hundreds of operations per second also fit, though batching creates and Commits still saves ~13 ms of write latency per operation. **The 10 GB storage limit (~20-30 M files) will bind before throughput does.**

### 5.3 Running cost (example)

> The README's **Estimated running cost** section now keeps the cost model, with every meter and the current design. This section is the original example.

Example: a 25-user office, 1 TB live plus about 20% retained old versions, 2 M files, 100 GB written and 500 GB read from R2 per month (after the client cache), about 8 M metadata requests per month. Prices from Cloudflare's published rates, in USD.

| Item | Calculation | ≈ $/month |
|---|---|---|
| Workers Paid base | includes 10 M Worker requests, which covers this example | 5.00 |
| R2 storage | 1,200 GB × $0.015 | 18.00 |
| R2 Class A (PUT), 256 KiB chunks | ~0.4 M, inside the 1 M free | 0.00 |
| R2 Class B (GET), 256 KiB chunks | ~2 M, inside the 10 M free | 0.00 |
| DO requests | (8 M − 1 M included) × $0.15/M | 1.05 |
| DO duration | one DO awake 24/7 ≈ 332 k GB-s, inside the 400 k included | 0.00 |
| DO SQLite rows and storage | S2 measured ~7.5 rows read and ~0.8 written per operation: ~60 M read and ~6 M written, plus ~1 GB stored for 2 M files, all inside the included amounts | 0.00 |
| **Total** | | **≈ 24** |

Chunk size matters for cost only at scale. At 10 TB written and 50 TB read per month: 64 KiB chunks cost about $733 (PUT) + $295 (GET), versus about $46 + $18 with 1 MiB chunks, and about $184 + $72 with the 256 KiB chunks S4 chose.

### 5.4 Latency

A DO lives in **one** data centre, chosen near its first request (or by location hint) and it never moves. For clients far from Cloudflare's larger regions, the nearest DO-hosting location may be some distance away; check with [where.durableobjects.live](https://where.durableobjects.live/).

**Measured from Perth (spike S1, home and office, December 2026):**

| Placement | DO in | WebSocket p50 | WebSocket p99 |
|---|---|---|---|
| **No location hint** | **Melbourne** | **51-58 ms** | **54-80 ms** |
| `oc` | Sydney | 60-83 ms | 63-94 ms |
| `apac` | Singapore | 53-70 ms | 56-85 ms |

- **Placement: no location hint by default.** Perth hosts no DOs, and a DO created from Perth with no hint lands in Melbourne, closer than either hint reaches. Because a DO is placed by its first request, **a Volume must be created from near its users** (not from CI or a machine overseas), unless whoever creates it chooses a location hint instead (ADR 0003).
- **Transport: the Session's WebSocket** for metadata RPCs (§4.1). Its tail is much tighter than HTTP's (p99 54-80 ms against 85-91 ms).
- **Latency budget: 60 ms per uncached round trip at p50 and 80 ms at p99, plus ~13 ms for any operation that writes** (§5.2). So a read costs ~55-60 ms, and a write, including registering a Handle, ~65-75 ms. The Worker alone is ~9 ms, so nearly all of it is the trip from Perth to Melbourne. The first call of a Session costs 100-300 ms to set up.

Opening, saving or closing one Office document sent 120-370 calls to the server in spike S3, with nothing cached (§4.3). At 60 ms that took ~27 s to open a Word document, ~13 s to save it and ~8 s to close it. So the design only works if:

- the steady state is served from the client cache (invalidations make that safe), including `GetSecurityByName`, lookups and "not found" results, which were about three-quarters of S3's calls,
- `readdir` returns attributes in one call,
- nothing on the plain read path needs a server round trip (no read locks),
- commits are batched and asynchronous wherever semantics allow.

### 5.5 Where the risk actually is

1. **Caching over WAN latency.** Spike S3 retired the previous top risk: Share modes on the Windows client work with Office, including its save patterns and Explorer's thumbnails and previews (§4.4). The risk now is the metadata cache. Without it, Office actions took 8-27 s at 60 ms (§5.4). With it, nothing may be stale for more than a second or two, and Office's owner files and saves must still appear promptly on other machines. Antivirus scanning every file it sees adds to the same load. *Highest risk; build and measure the cache early in Phase 2.*
2. **Flaky networks.** Offline use is out of scope (§7), but laptops still sleep and connections still drop. The session grace period and lost-handle behaviour in §4.4 have to be solid, because that's where data gets lost.
3. **Crash consistency of the client cache:** never lose a save, never commit a torn file.
4. **Workloads FlareFS isn't built for** (revised in the Phase 2 grilling, December 2026; ADR 0009). A database or disk image used from one machine at a time (SQLite, PST, Access, MYOB or QuickBooks company files in single-user mode, VM disks) must still work correctly, though not fast. The same file open for writing on two machines at once isn't supported: one **Session** at a time writes a file, and the second is refused (ADR 0043), as a conflicted copy of a database can't be merged. Also left out: hard links and junctions (ADR 0042), symlinks (#91; so build trees that need them, such as pnpm's, won't work), alternate data streams, byte-range locks across machines, and permissions finer than per-Volume.
5. **Ongoing ownership:** client auto-update, signing, support across Windows versions and WinFsp releases. This is a product commitment, not a one-off build.

### 5.6 Build vs buy: alternatives to weigh

| Option | What it is | Fit |
|---|---|---|
| **JuiceFS** (open source) | A POSIX filesystem over object storage (supports R2) with a pluggable metadata engine (Redis, SQL, TiKV, …). Has Windows support via WinFsp. | Essentially the revised architecture, already built. Worth a spike either way: (a) JuiceFS on R2 with a small hosted metadata DB, or (b) whether a DO could act as its metadata engine. Expect chatty metadata transactions that are latency-sensitive over a WAN. |
| **rclone mount** + R2 | A single-user FUSE view of a bucket | No multi-user coherence or locking. Fine for personal use only. |
| **LucidLink** (commercial) | A streaming cloud filesystem with global locking and client-side encryption | The closest product to this goal. A useful benchmark for UX and price. |
| **Azure Files** (with Entra Kerberos) or **SharePoint/OneDrive** | What most Microsoft 365 small businesses use today | Mature and supported: the realistic alternative for anyone choosing a file share today. |

**As a personal project (§7),** this comparison no longer decides anything. JuiceFS is still worth reading as a reference for how a mature implementation handles chunking, caching and Windows, but spike S5 is optional.

### 5.7 Verdict

- **Feasible on Cloudflare:** yes, with the revised single-DO-per-volume, inode-based design. The platform is not the limiting factor, and the running costs are trivial. Spikes S1 and S2 confirmed it (December 2026): one DO per Volume sustained ≥1,200 operations a second at 5 M inodes, and a round trip from Perth is 51-58 ms at p50 (§5.2, §5.4).
- **Effort (rough, order of magnitude):** a solid single-volume prototype is roughly **2-3 months** of focused work for one experienced developer. Cross-machine Office locking adds significantly on top, mostly in the Windows client and in testing failure cases. For a personal project, phase milestones matter more than dates.
- **Recommendation:** worth building as a personal project with the revised design. Spike S3 passed (December 2026): Office locking works, and the Go WinFsp binding is good enough to keep the whole client in Go (§4.5). Start Phase 2.

---

## 6. Suggested plan

### Starting point: a clean slate

Nothing depended on the original code, so the plan is to start fresh rather than refactor. The original packages were removed in December 2026 (PR #20); git history keeps them for reference.

**Proposed layout: one repo, two languages, one schema.**

```
proto/              API schema, inode-based (buf → Go + TypeScript codegen)
server/             TypeScript, deployed with wrangler
  src/worker.ts       auth, routing, the WebSocket upgrade; chunk proxy + edge cache (milestone 2)
  src/config.ts       the Volume list, validated (a static config at first)
  src/volume/         the Volume DO: object.ts (the class; thin), its parts in
                      connect.ts, attachment.ts, calls.ts, commit.ts,
                      held.ts, push.ts, background.ts and logged-name.ts,
                      volume.ts (the rules, over SQLite), share.ts, names.ts, schema.ts
  src/gen/            generated from proto/
  test/               vitest + @cloudflare/vitest-plugin (real workerd, SQLite, R2)
client/             Go module: the client (§4.5)
  cmd/flarefs/
  internal/vfs/       platform-neutral filesystem interface, modelled on Windows semantics
  internal/winfsp/    Windows adapter: WinFsp native API, no cgo; thin, no logic
  internal/gofuse/    Linux adapter: hanwen/go-fuse; thin, no logic
  internal/meta/      metadata cache, invalidation handling, session/RPC
  internal/data/      FastCDC (~256 KiB average) + SHA-256, chunk cache, transfers
  internal/commit/    close-to-open commit, conflict policy
spikes/             throwaway harnesses for S1-S5, deleted once finished; their findings move to docs/spikes/
docs/
```

**What carries over, as reference rather than code:**
- The chunk-overlap arithmetic in `chunked.File.ReadAt`. Rewrite it with table tests that include zero-length files and EOF.
- The whole-file, temp-file write approach.
- The test image `test/testdata/SekienAkashita.jpg`. Its recorded chunk hashes assume BLAKE3 and 32 KiB chunks, so regenerate them.
- The lesson that FUSE handlers must stay thin: all state changes belong in the server.

**What the clean slate changes:**
- **Local development runs the real backend.** `wrangler dev` runs the Worker, the VolumeDO (with SQLite) and an emulated R2 on the laptop. "Running locally" then means running the actual system, not a separate in-memory imitation, so the old in-memory registry, locker and directory manager go away entirely.
- **The protobuf API is redesigned around inodes:** `Hello`, `Lookup`, `ReadDir`, `Open`, `Release`, `SetInfo`, `SetDelete`, `Rename`, `Unlink`, `GetExtents`, `MissingChunks`, `Commit`, and `ChangesSince` in Phase 3 (§4.3, ADR 0010; built as part of `Hello` instead, ADR 0048). The current path-based `getattr`/`mkdir`/`readdir`/`read` messages are dropped.
- **Server logic is testable on its own.** The VolumeDO is plain TypeScript + SQL. `@cloudflare/vitest-plugin` (formerly `vitest-pool-workers`) runs it on real workerd with SQLite, and its DO eviction helpers can check that state survives a DO restart.
- **The client is tested against the real server running locally,** behind a fault-injecting proxy (added latency, dropped connections). Spike S3 needs the same harness.

**Sequencing:** the server is the same whichever way the Windows spike (S3) goes. Share-access checks, versioned commits, the change feed and the chunk store all live server-side, whether the Windows client ends up on `cgofuse`, WinFsp's native API or .NET. So server work can start once S1 and S2 pass, without waiting for S3. **S1 and S2 passed in December 2026** (`docs/spikes/s1s2-do/FINDINGS.md`), so server work can start. S3 passed too (`docs/spikes/s3-windows/FINDINGS.md`), so the client can start as well.

### Phase 0: decisions (no code)
- [x] **Purpose:** personal project.
- [x] **Target workload:** knowledge-worker files, with Microsoft Office a priority.
- [x] **Consistency contract:** cross-machine share-mode locking for Office (§4.4); close-to-open plus a generation check as the backstop; conflicted copies rather than lost work.
- [x] **Offline:** not required. Online-only, with a local read cache.
- [x] **Data residency:** assumed irrelevant for a personal project.
- [x] **Target clients:** Windows first (for Office), and Linux, which is also the development platform. macOS is out of scope.
- [x] **Client stack:** a Go core, with `go-winfsp` (WinFsp's native API) on Windows and `go-fuse` on Linux (§4.5). Confirmed in practice by S3 (December 2026).
- [x] **Explicit non-goals:** §5.5 item 4, revised into two tiers in the Phase 2 grilling (ADR 0009).
- [x] **Name:** FlareFS.

### Phase 1: spikes (about 2-4 weeks; each answers one question)
| Spike | Question | Go/no-go signal |
|---|---|---|
| **S3: Windows client** ✅ done | A throwaway Go client on WinFsp's native API (`go-winfsp`, no cgo) plus an in-memory Go server, on two Windows 11 VMs. Three stages: (1) a PowerShell script tries every access and Share mode combination across two mounts on one VM and compares the results with NTFS; (2) Office on two VMs: does B see "locked for editing by <A>", do Read-Only and Notify work, and do Word, Excel and PowerPoint saves work with Handles tracked by file ID; (3) operation counts per user action at 0 and 60 ms. The detailed plan is in the S3 spec, [issue #10](https://github.com/andrewheberle/flarefs/issues/10). | Stop and reassess if stage 1 isn't working after about two days. If Office misbehaves, fall back to using the `~$` owner file as the lock (§4.4). If the operation counts look unusable even allowing for caching, rethink the caching design. **Result:** all three questions pass, with 0 mismatches against NTFS. Uncached operation counts are high, but about three-quarters are lookups a metadata cache can answer (§4.3), so the caching design stands. |
| **S1: Latency** ✅ done | Deploy a trivial DO (with and without `locationHint: "oc"`); measure RTT from the places the client will run, such as an office and home broadband. | Sets the latency budget for everything else. **Result:** no location hint (Melbourne), over the WebSocket; 60 ms per round trip at p50, 80 ms at p99 (§5.4). |
| **S2: DO throughput** ✅ done | Run a realistic metadata operation mix against 100 k / 1 M / 5 M inodes; record p50/p99 and the overload point. | Confirms that one DO per volume holds up. **Result:** it does: ≥1,200 operations a second at 5 M inodes with no overload; reads <1 ms and writes ~13 ms inside the DO (§5.2). |
| **S4: Chunk path** ✅ done, in Phase 2 | Worker-proxied put with `sha256` + `If-None-Match: *`; parallel GET throughput from the client's location at 256 KiB / 1 MiB / 4 MiB chunks; edge-cache hit behaviour. | Picks the chunk size. Runs in Phase 2's milestone 2, against the real chunk endpoints, with a throwaway measuring tool. Until then the server accepts chunks up to 4 MiB. **Method, from the milestone 2 grilling:** two parts. Transport on random data: `PUT` and `GET` throughput at each chunk size and 1-16 in parallel, for new and existing chunks and for edge-cache hits and misses, from home and the office. Deduplication on real files: saved versions of a Word document, an Excel workbook, a PST and a VM disk, chunked with FastCDC at each average, counting new bytes per save (the files stay local). Together they estimate the time to **Commit** a real save at each size. **Result:** a 256 KiB average. From the office's ~1 MiB/s uplink, a Word save uploads in 0.3-1.1 s against 1.7-3.3 s at 1 MiB; cold reads are about 3× slower. The VM disk was skipped and the PST untested; SQLite stood in for single-user databases (ADR 0016, `docs/spikes/s4-chunks/FINDINGS.md`). |
| **S5: JuiceFS baseline** (optional) | Mount JuiceFS on R2 with a small metadata DB; repeat S3's measurements. | Reference only, not a go/no-go. |

### Phase 2: single-user prototype
Build the Volume DO (schema in §4.2), the Worker, the protobuf API over the Session's WebSocket, and a client with a metadata cache, whole-file local cache and close-to-open commits, on Linux and Windows. Each Volume's DO is created from near its users with no location hint, unless its creator chooses one (§5.4). The metadata cache answers `GetSecurityByName`, lookups and "not found" results locally from the start (§4.3). **Route every open through the server's share-access check from the start**, even with one user (two mounts on one machine are enough to exercise it), so locking isn't bolted on later.

Planned in the Phase 2 grilling (December 2026): server first, in three milestones.

1. **Metadata.** `proto/`, the Worker and the Volume DO: Sessions, the namespace, Handles and the Share mode check, classic and POSIX deletes and renames, and the change feed pushed to other Sessions (the client's cache relies on it from the start). Tested with vitest on workerd, directly and through the WebSocket, and run only locally. The server's CI (lint, test, build, `buf lint`, `buf breaking` and a check that the generated code is current) comes with the scaffold.
2. **Content.** The chunk endpoints in the Worker, `MissingChunks`, and `Commit` with the generation check, storing extent lists in packed pages (ADR 0012). Spike S4 runs here, which is the first deploy. For now the Worker is deployed by hand with `wrangler deploy`, on a custom domain, with its account config kept out of git; a deploy from CI waits for #51.
3. **The client,** against `wrangler dev`. Which platform comes first is decided then.

Also decided:
- One shared bearer token, a Worker secret, authenticates clients until Access arrives in Phase 3.
- Volumes are listed in the Worker's config. The Worker refuses unknown Volume IDs, so a typo can't create a DO in the wrong place, and a Volume's DO creates its schema and root folder on first use.
- A Session starts with a `Hello` and ends when its WebSocket closes, releasing its Handles. There's no grace period until Phase 3.
- Calls are variants of one protobuf `oneof` envelope in package `flarefs.v1`, and each refusal has its own error code, which the client maps to an NTSTATUS or errno.
- The server stamps file times from its own clock. Times an application sets explicitly are stored as given, and a `Commit` can carry them.
- Names follow Windows' rules for every client (ADR 0011).

**Exit criteria:** you can use it as your own drive for a week, and it survives `kill -9` mid-save and network loss mid-upload.

### Phase 3: multi-user and Office locking
Cloudflare Access auth, per-volume permissions, session grace and reconnect (with `ChangesSince` to catch up), lost-handle handling, and conflicted copies. **Exit criteria, on two machines:** the second person to open a document gets Office's "locked for editing by …" dialog, and Notify works. A Wi-Fi drop shorter than the grace period keeps the lock. A longer drop releases it, and the first person's later save becomes a conflicted copy rather than lost work. No view is stale for longer than a second or two.

**Session grace and resume are built** (#414, ADR 0040). So is catching up after a reconnect (#555, ADR 0048), as part of `Hello` rather than a `ChangesSince` call, and after a restart, from the folder listings kept at the last unmount (#556).

**Web access comes first for browsers.** A web app for a **Volume** (#209) signs browsers in through Access on a hostname of its own, with per-**Volume** email lists, ahead of the rest of this phase (ADR 0026). It's a client that opens a **Session**, with downloads streamed by the Worker (ADR 0025). Its read-only slice can ship before encryption at rest, and its uploads come after #188 and #179. The open questions below concern native clients; a browser's WebSocket carries Access's cookie to the same origin, which the web app's first slice confirms. *Added in the web access grilling, December 2026.*

**Open question: how the client gets its Access token.** Access has a sign-in for non-browser clients: `cloudflared access login` opens a browser and stores a token, the client sends it as `cf-access-token`, and Access passes the Worker the validated JWT as `Cf-Access-Jwt-Assertion`. cloudflared is open-source Go, so the client could sign in the same way itself, and unattended machines would use a service token. Access policies set on the Worker itself don't support WebSockets, so the Worker needs a hostname-based Access application. Whether the Worker receives `Cf-Access-Jwt-Assertion` on the WebSocket upgrade is unconfirmed.

**Open question: the edge cache behind Access.** The chunk endpoints serve downloads from the Cache API (§3.2.6). Cloudflare's docs used to call it unavailable for Workers behind Access. They were corrected in December 2026 ([cloudflare-docs PR 36096](https://github.com/cloudflare/cloudflare-docs/pull/36096)), after a test showed `cache.put` and `cache.match` working behind a Worker-level Access policy on `workers.dev`. FlareFS needs a hostname-based Access application instead (above), so check that downloads still hit the cache behind one when the move to Access is made, along with the WebSocket question.

The Worker checks the caller's access to the **Volume** before it looks in the cache, so a hit can't skip that check. Workers Caching is different: it answers a hit without running the Worker, and its cache key leaves out request headers, so a hit would skip the check. It would be safe only behind a gateway Worker that checks access and passes the **Volume** in `ctx.props`, which is part of the key. *Added in the milestone 2 grilling, December 2026; revised in December 2026, after Cloudflare corrected its docs.*

### Phase 4: operations
GC sweep, plus per-file version history (**Generation history**) and PITR restore tooling, as ADR 0022 and #178 plan them. With version history in place, revisit ADR 0014: recovered changes could then be committed to the file itself when its **Generation** hasn't changed, rather than saved as a **Recovered copy**. Later, if wanted: quotas, metrics, client auto-update.

### Phase 5: only if needed
Volume splitting and junctions, presigned direct-to-R2 transfers, packed small-chunk storage, and client-side encryption (which would also have to protect chunk names and sizes; see ADR 0015). Encryption at rest, against a copy of the bucket and against a departed person's **Device**, isn't client-side encryption and comes sooner: ADR 0023 encrypts chunks in the Worker and ADR 0024 seals a **Device**'s caches. Spike S2 suggests a Volume will need splitting only past ~20-30 M files (the 10 GB storage limit), not for throughput.

---

## 7. Decisions

| Question | Decision | Effect on the design |
|---|---|---|
| Purpose | Personal project | Build-vs-buy no longer decides anything (§5.6). Simpler auth and no multi-tenant control plane (§3.2.5). |
| Workload | Knowledge workers; Microsoft Office matters | Windows first. Spike S3 is the go/no-go. |
| Concurrent edits | Distributed locking | Cross-machine share-mode enforcement becomes core (§4.4); conflicted copies are only a backstop. |
| Offline | Not required | Online-only with a local read cache; no offline queue or reconciliation. Rules out the Cloud Files API approach (§3.2.9). |
| Data residency | Not asked; assumed irrelevant for personal use | Location hints are for latency only. |

Phase 0 is closed (Phase 2 grilling, December 2026): Windows and Linux clients with macOS out of scope, the workloads and features in §5.5 item 4, and the name FlareFS.

The architecture decisions settled by spikes S1-S3 are recorded as ADRs in `docs/adr/` (0001-0007): one Durable Object per Volume, stable file IDs, placement without a location hint by default, metadata calls over the Session's WebSocket, the WinFsp native client, Share mode checks against other Sessions, and request-based delete and rename rules. The Phase 2 grilling added 0009-0012: databases and disk images working from one machine at a time, opens by path and later calls by ID and Handle, Windows' name rules for every client, and packed extent pages. The milestone 2 grilling added 0013: a chunk is known to a Volume only once it is in R2. (0008 is the Go toolchain.) Where an ADR and this review disagree, the ADR wins.

---

## Sources

- Durable Objects limits (10 GB per object, ~1,000 requests/s soft limit, 32 MiB WebSocket messages, CPU limits): <https://developers.cloudflare.com/durable-objects/platform/limits/>
- Durable Objects pricing (requests, duration, SQLite rows and storage, WebSocket 20:1 billing, hibernation): <https://developers.cloudflare.com/durable-objects/platform/pricing/>
- SQLite storage billing start (January 2026): <https://developers.cloudflare.com/changelog/post/2025-12-12-durable-objects-sqlite-storage-billing/>
- DO SQLite storage API and point-in-time recovery (30 days): <https://developers.cloudflare.com/durable-objects/api/sqlite-storage-api/>
- DO data location, location hints and jurisdictions: <https://developers.cloudflare.com/durable-objects/reference/data-location/>
- R2 pricing: <https://developers.cloudflare.com/r2/pricing/>
- R2 Workers API: conditional operations (`onlyIf`) and checksums: <https://developers.cloudflare.com/r2/api/workers/workers-api-reference/>
- R2 consistency and atomic conditional writes (`If-None-Match: *`): <https://developers.cloudflare.com/r2/reference/consistency/>
- Workers limits (request body size by plan, CPU): <https://developers.cloudflare.com/workers/platform/limits/>
- Workers subrequest limit change (10,000 default): <https://developers.cloudflare.com/changelog/post/2026-02-11-subrequests-limit/>
- DO state API: WebSocket auto-response and `getWebSocketAutoResponseTimestamp`: <https://developers.cloudflare.com/durable-objects/api/state/>
- WinFsp maintainer on reading the share access in a user-mode filesystem: <https://groups.google.com/g/winfsp/c/lyPg7_kdz3I>
- `cgofuse` (no-cgo build on Windows): <https://github.com/winfsp/cgofuse>
- `go-winfsp` native binding (module `github.com/winfsp/go-winfsp`, v1.0.6): <https://github.com/winfsp/go-winfsp>
- WinFsp sources read for §4.4: `inc/winfsp/winfsp.h`, `inc/winfsp/fsctl.h`, `src/dll/fsop.c`, `src/dll/fuse/`, `src/sys/create.c` at <https://github.com/winfsp/winfsp>
- Dokany share-flag discussion: <https://groups.google.com/g/dokan/c/Pc6ZZ5KJONQ>; Keybase Go binding (archived): <https://awesome.ecosyste.ms/projects/github.com%2Fkeybase%2Fdokan-go>
- SMB alternative ports (Windows 11 24H2 / Server 2025): <https://learn.microsoft.com/en-us/windows-server/storage/file-server/smb-ports>
