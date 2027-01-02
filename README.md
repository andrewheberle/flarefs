<h1>
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/brand/lockups/flarefs-horizontal-reversed-transparent.svg">
    <img src="docs/brand/lockups/flarefs-horizontal.svg" alt="FlareFS" height="64">
  </picture>
</h1>

[![Client](https://github.com/andrewheberle/flarefs/actions/workflows/client.yml/badge.svg)](https://github.com/andrewheberle/flarefs/actions/workflows/client.yml)
[![Server](https://github.com/andrewheberle/flarefs/actions/workflows/server.yml/badge.svg)](https://github.com/andrewheberle/flarefs/actions/workflows/server.yml)
[![tag](https://img.shields.io/github/v/tag/andrewheberle/flarefs)](https://github.com/andrewheberle/flarefs/tags)
[![GitHub License](https://img.shields.io/github/license/andrewheberle/flarefs)](https://github.com/andrewheberle/flarefs/blob/main/LICENSE)
[![codecov](https://codecov.io/gh/andrewheberle/flarefs/graph/badge.svg?token=GH2YQ34EFV)](https://codecov.io/gh/andrewheberle/flarefs)


A multi-user file system on Cloudflare Workers, Durable Objects and R2, which Windows and Linux machines mount and agents read over MCP. Several machines mount the same **Volume** as a drive, and a document open for editing on one machine shows as *locked for editing* on the others. The MCP server is read-only.

> **Status: beta.** The server, the Linux and Windows clients, the web app and the MCP server work, with per-user sign-in, encryption at rest, file history and crash recovery, and 0.x releases are published as pre-releases. A 0.x release can still make breaking changes, and its client and server are released together, so keep copies of anything that matters.

## Features

✅ works  ·  🚧 planned  ·  ➖ not planned  ·  ❌ not supported, by design

| Feature | Status | Notes |
|---|:---:|---|
| **Platforms** | | |
| Windows client, at a drive letter or UNC name | ✅ | Through WinFsp, installed separately |
| Linux client | ✅ | Through FUSE 3 |
| Web access in the browser | ✅ | Browse, download, upload, create folders, rename, move and delete, signed in through the Worker's own OAuth server |
| Agents (MCP Access) | ✅ | Read-only, at `/mcp`, signed in through the Worker's own OAuth server, or with a service account's key. Agents can read text files and images. If the operator turns it on, they can also read PDF, Word, Excel and OpenDocument text files, which Workers AI converts to text. The conversion can miss parts of a document, such as comments and text in pictures ([docs/using.md](docs/using.md#agents-the-mcp-server)) |
| Windows mount at sign-in, with "Map network drive" | ✅ | Through the WinFsp Launcher, registered by the MSI, or for the zip with [client/contrib/windows](client/contrib/windows/README.md) |
| Windows installer (MSI) and code signing | ✅ | An amd64 MSI that needs WinFsp, and Authenticode-signed exes (ADR 0033) |
| macOS | ➖ | Out of scope |
| Offline use | ➖ | Out of scope |
| **Sharing and Office** | | |
| Office's "locked for editing" across machines | ✅ | **Share modes** checked against other machines |
| Finding who has a file open | ✅ | `flarefs holders`, by email and machine |
| Changes from other machines appear promptly | ✅ | Pushed to every machine, refreshing Explorer |
| Two saves of the same file keep both versions | ✅ | The second becomes a **Conflicted copy** |
| Locks kept through a brief network drop | ✅ | A dropped **Session** keeps its **Handles** for 90 s, and the client resumes it on reconnect (ADR 0040) |
| Sessions kept open as their sign-in renews | ✅ | Renewed in place, with no reconnect (ADR 0041): over the WebSocket for mounts, and through a Worker route for the web app |
| Databases and disk images from one machine | ✅ | Correct, though not fast |
| The same database written from two machines at once | ❌ | Refused: one machine at a time has a file open for writing (ADR 0043) |
| Hard links and junctions | ❌ | A file has one name (ADR 0042) |
| Symlinks | ❌ | Waiting for a real use, in [#91](https://github.com/andrewheberle/flarefs/issues/91) |
| Alternate data streams | ❌ | |
| **Safety** | | |
| Changes left by a crash recovered at the next mount | ✅ | As a **Recovered copy** |
| Rides out network drops and retries saves | ✅ | |
| Encryption at rest, in R2 and on each machine | ✅ | Keys per **Volume**, rotatable master key |
| Space reclaimed from deleted files | ✅ | Chunks are deleted at least 31 days after their last reference, and history keeps earlier **Generations** on a schedule |
| Earlier versions of files, listed and restored | ✅ | `flarefs history`, in place or beside the file, and deleted files and folders for 30 days; not Explorer's Previous Versions tab |
| Lost chunks healed | ✅ | From clients whose chunk cache still holds them, and from a Backup with `flarefs repair` (ADR 0030) |
| A whole **Volume** rolled back to any moment in the last 30 days | ✅ | By the operator, and it can be undone (ADR 0027) |
| Backups outside Cloudflare | ✅ | `flarefs backup run` to a folder or an S3-compatible bucket, daily if scheduled, `flarefs backup verify` to check it, `flarefs backup prune` to delete old snapshots from a folder, and `flarefs restore` for a file, a folder or a whole **Volume** (ADR 0028); pruning a bucket in [#687](https://github.com/andrewheberle/flarefs/issues/687) |
| **Access** | | |
| Per-user sign-in through one identity provider | ✅ | The Worker's own OAuth server (ADR 0034), for `flarefs login`, the web app and agents |
| Per-**Volume** lists of who may use it | ✅ | Each **Volume**'s `users` and `viewers` lists, for every client that signs in |
| Service accounts for mounts in CI, scripts and servers | ✅ | Keys the operator issues, scoped and expiring (ADR 0036), taken by `flarefs mount`, `flarefs history`, `flarefs holders` and `flarefs restore --to-volume` |
| Service accounts for agents | ✅ | Keys with the `mcp` scope, given to an MCP client as a bearer header |
| Service accounts for backups | ✅ | Keys with the `backup` scope, which read a **Volume**'s encrypted export and chunks, and nothing else (ADR 0028) |
| Agents signing in over OAuth | ✅ | The Worker's own OAuth server (ADR 0034), after a consent page for each new client |
| Read-only users | ✅ | A `viewers` list for each **Volume**, held to by the server (ADR 0053). Mounts and the web app don't show it yet |
| Permissions finer than per **Volume** | ❌ | |
| **Operations** | | |
| Traces and Prometheus metrics from the client | ✅ | File names kept out unless asked for |
| Metrics and logs pushed over OTLP | ✅ | `--metrics` and `--logs`, or the **Volume**'s **Device settings** |
| Telemetry settings managed per **Volume** | ✅ | **Device settings** the operator sets for every **Device** or for one, which a machine's own flags override (ADR 0029) |
| A size per **Volume**, with free space shown on every client | ✅ | Counted in the bytes of live files (ADR 0037) |
| A tray app showing each mount's state, and signing the user back in | 🚧 | [#444](https://github.com/andrewheberle/flarefs/issues/444) (ADR 0044); today an ended sign-in is only in the mount's log, and the mount refuses every call until the user signs in again |

[What works](#what-works) and [Known limitations](#known-limitations) give the detail, and the [Roadmap](#roadmap) gives the order of what's planned.

## How it works

```mermaid
flowchart LR
  subgraph machine["Each machine"]
    client["<b>FlareFS client</b> (Go)<br/>WinFsp or FUSE<br/>Working copies, chunk cache"]
  end
  browser["<b>Browser</b><br/>web app"]
  subgraph cloudflare["Cloudflare"]
    worker["<b>Worker</b><br/>sign-in, routing,<br/>chunk checks"]
    volume[("<b>Volume</b> Durable Object<br/>SQLite: files, folders,<br/>Handles, Sessions")]
    r2[("<b>R2</b><br/>encrypted chunks")]
  end
  client <-- "Session (WebSocket)" --> worker
  client -- "chunks (HTTPS)" --> worker
  browser <-- "Session and downloads" --> worker
  worker <-- RPC --> volume
  volume -- "writes chunks" --> r2
  r2 -- "serves downloads" --> worker
```

- **One Durable Object per Volume** holds the whole namespace in SQLite, so creating, renaming and deleting are single transactions, with no distributed locking between objects.
- **File content lives in R2** as immutable, content-addressed chunks of about 256 KiB, cut with FastCDC so a small edit to a large file uploads only the chunks it changed.
- **Close-to-open consistency.** A client works on a local **Working copy** of an open file, and other machines see the changes once they're **committed**, when the file is closed or flushed, in the opens they make after that: a file kept open shows it as it was when it was opened. Each change is pushed to the other machines' **Sessions**, so their caches stay current.
- **Cross-machine Share modes for Office.** Opens that could conflict are checked against other machines' open **Handles**, so a second editor gets Office's "locked for editing" dialog rather than a silent overwrite.
- **Go client.** On Windows it uses WinFsp's native API, through a fork of [go-winfsp](https://github.com/winfsp/go-winfsp) with no cgo; on Linux it uses [go-fuse](https://github.com/hanwen/go-fuse). WinFsp - Windows File System Proxy, Copyright (C) Bill Zissimopoulos, https://github.com/winfsp/winfsp

The terms in bold are defined in [GLOSSARY.md](GLOSSARY.md).

## What works

- **The server:** the Worker and the **Volume**'s Durable Object, with **Sessions**, the namespace, **Handles** and the **Share mode** check across **Sessions**, Windows and POSIX deletes and renames, and changes pushed to the other **Sessions**, each with the file's entry. Chunks are uploaded through the Worker, which checks and seals them, and downloads are served from Cloudflare's edge cache, which uploads that store a chunk fill too.
- **The Linux client:** `flarefs mount` over FUSE, with names, attributes, listings and file content, creating, renaming and removing files and folders, writing and truncating them, `touch` and `chmod -w`.
- **The Windows client:** a **Volume** at a drive letter and a UNC name through WinFsp, with **Share modes** enforced across machines, change notifications that refresh Explorer, and a one-second metadata cache in WinFsp. "Map network drive" mounts a **Volume** through the WinFsp Launcher, and "Reconnect at sign-in" mounts it again at each sign-in, with the sign-in `flarefs login` stored.
- **Caching:** a metadata cache that answers repeated lookups, including "not found", without a call, and a chunk cache on disk, with readahead for sequential reads.
- **Saving safely:**
  - A **Commit** can go alongside its chunk uploads rather than after them.
  - When two machines save the same document, the second save becomes a **Conflicted copy**, and its application is told the save failed, except when it saves by closing the file on Windows, which can't report an error then. That isn't enough for a database, as [Known limitations](#known-limitations) says.
  - Changes left by a crash are saved at the next mount as a **Recovered copy**.
  - A save interrupted by a network drop retries within `--reconnect-timeout`.
- **Riding out a blip:** the client notices a silent drop within about 10 s, reconnects, sends read-only calls again, and keeps answering from its cache meanwhile. A dropped **Session** keeps its **Handles** for 90 s, so another machine still finds a document locked, and the client resumes the **Session** when it reconnects, so its save lands on the file itself (ADR 0040). A Worker deploy keeps them the same way.
- **Encryption at rest:**
  - Chunks are sealed in R2 with a key per **Volume**, wrapped by a master key in the Secrets Store, which can be rotated without re-encrypting anything. Chunks stored before then are sealed by a migration pass.
  - A **Device**'s chunk cache and **Working copies** are sealed with a cache key the **Volume** gives it at each `Hello`, held only in memory.
  - Logs, like traces and metrics, name files only by their extension unless `--trace-names` is given.
- **Garbage collection:** once a day, each **Volume** finds which chunks nothing references, condemns them, and deletes them from R2 once they've been condemned for 31 days. Once a week it lists R2, deletes objects an abandoned upload left without a row, and reports chunks whose object is missing or the wrong size. Uploads and **Commits** are fenced against each step.
- **History:** `flarefs history` lists a file's earlier **Generations** and restores one, in place or beside the file, and restores deleted files, and deleted folders without their contents, for 30 days (ADR 0022).
- **Rollback and Backups:** the operator can roll a whole **Volume** back to any moment in the last 30 days (ADR 0027). `flarefs backup` copies a **Volume**, still encrypted, to a folder or an S3-compatible bucket outside its Cloudflare account, and lists and checks those copies, and prunes a folder's. `flarefs restore` brings back a file, a folder or a whole **Volume**, and `flarefs repair` puts back lost chunks (ADRs 0028 and 0030).
- **Volume sizes:** a **Volume** can have a size, counted in the bytes of its live files, and every client shows the free space (ADR 0037).
- **Web access:** a file manager in the browser on a hostname of its own, signed in through the Worker's own OAuth server and the deployment's identity provider, with each **Volume** on the web only for the emails it lists. It browses folders, which update as other machines change them, sorts them, leaves out hidden files and dotfiles until asked to show them, and downloads files. It creates folders, and renames, moves and deletes files and folders, one or several at a time, with a file that's open elsewhere shown as **Locked**. It uploads files, chosen or dragged onto a folder, sending only the chunks the **Volume** lacks, and asks before it replaces one.
- **Agents, read-only:** an MCP server at `/mcp` that lists **Volumes** and folders, reads text and images, and, where the operator turns it on, the text of PDF, Word, Excel and OpenDocument text files converted by Workers AI, shows earlier **Generations** and what changed between two of them, and shows deleted files and who has a file **Locked**, each call as the signed-in user, or a **Service account** with the `mcp` scope, through a short-lived **Session** (ADR 0035, ADR 0036).
- **Observability:** OpenTelemetry traces (`--trace`, `--trace-file`), metrics, served for Prometheus (`--metrics-addr`) or pushed over OTLP (`--metrics`), and logs pushed over OTLP beside the local log (`--logs`), which name files only by their extension unless `--trace-names` is given. An operator can turn each on for a **Volume**'s machines with **Device settings** (ADR 0029).
- **Testing:**
  - Integration tests run on Linux and Windows against a local server, behind a proxy that adds latency and drops connections.
  - Share modes are checked against NTFS.
  - A scenario suite replays Office saves and other actions, and fails when the number of server calls an action makes changes.
  - stress-ng and pjdfstest on Linux, and WinFsp's own winfsp-tests on Windows, run against a mount in CI, for races and wrong errors. They report without gating a merge, and leave out or list as expected what FlareFS refuses by design and the bugs still open.

`client/README.md`, `server/README.md` and `web/README.md` cover the details and the flags.

## Performance

CI runs a suite of scenarios, such as listing a folder, renaming a file or saving a Word document, against mounts through a proxy that adds the round trips measured from Perth, and records the fastest time each action took in every run on `main` (`client/README.md`).

[![Scenario times on Linux](https://flarefs-bench.hebswebdesign.workers.dev/scenarios-linux.svg)](https://flarefs-bench.hebswebdesign.workers.dev/)

[![Scenario times on Windows](https://flarefs-bench.hebswebdesign.workers.dev/scenarios-windows.svg)](https://flarefs-bench.hebswebdesign.workers.dev/)

Every action's history is on the [dashboard](https://flarefs-bench.hebswebdesign.workers.dev/).

## Known limitations

- **Roles cover a whole Volume** (ADR 0053): whoever its lists let in is an **Editor**, who can change everything, or a **Viewer**, who only reads. None covers just some folders. Mounts ([#772](https://github.com/andrewheberle/flarefs/issues/772)) and the web app ([#773](https://github.com/andrewheberle/flarefs/issues/773)) don't show a Viewer's role yet, so a Viewer finds out when a change is refused.
- **A connection down for more than 90 s releases its Session's Handles** (ADR 0040), so another machine can then open a document mid-edit. The client registers them again when it reconnects, and a save that can't becomes a **Conflicted copy**. A machine shut or unplugged with a document open holds it for those 90 s, and so does one unmounted while its connection is down. A client that can't resume its **Session** within the 90 s, as one restarted, is blocked by its old **Session** until they end: a file it opens then is refused as in use, and one it had open can't be registered again, so reads and writes through it fail until the program opens it again, and its unsaved changes go to a **Conflicted copy**. A reconnect that resumes keeps every open file as it was.
- **One machine at a time writes a file** (ADR 0043). While a file is open for writing on one machine, another can read it, but can't open it for writing, delete it or replace it: the program sees the file as in use. A program that keeps a file open for writing without writing, or a log several machines keep open, blocks the others.
- **Not supported, by design** (ADR 0009 and design review §5.5):
  - databases shared by several machines at once, as byte-range locks stay on the machine that takes them;
  - hard links and junctions (ADR 0042), and symlinks unless a real use appears ([#91](https://github.com/andrewheberle/flarefs/issues/91));
  - alternate data streams;
  - permissions finer than per **Volume**;
  - offline use;
  - macOS.

  Databases and disk images used from one machine at a time work, though not fast.
- **Windows packaging:** WinFsp is installed separately, and the MSI is for amd64 only, so Windows on ARM uses the zip (ADR 0033).

## Estimated running cost

This is a model of what FlareFS costs to run on Cloudflare's Workers Paid plan, for one office with 1 TiB of files. It lists every meter FlareFS uses, including those inside the included amounts. Included amounts are per account and shared with anything else on it, and a change can use one up quickly: an early design of garbage collection's mark would have added about 150M rows written a month, three times the included 50M. A change that moves one of these meters updates this table in the same PR (see `AGENTS.md`).

Chunks are deleted at least 31 days after their last reference, and history keeps earlier **Generations** on its schedule (ADR 0022), so storage follows what's kept rather than everything ever written.

**Assumptions:**

- One **Volume** of 1 TiB (about 1,100 GB) of files, used by 25 people.
- About 2M files, about 550 KB each on average. Most have an extent list of one page, kept in the **Generation**'s own row (ADR 0039), so there are about 2M of those rows.
- About 5M distinct chunks: 1 TiB at a 256 KiB average is 4.2M, plus a partly filled chunk at the end of each file.
- 8M metadata calls a month, which is assumed, not measured: it comes from the design review's example office (§5.3). Each is about 7.5 rows read and 0.8 written, which spike S2 measured for a guessed mix of calls (`docs/spikes/s1s2-do/FINDINGS.md`). [#572](https://github.com/andrewheberle/flarefs/issues/572) will replace these with figures worked out from what people do in a day.
- 100 GB of new chunks uploaded a month after deduplication, which is 0.38M uploads. About as much content is replaced, so 0.38M chunks a month lose their last reference.
- 500 GB read from R2 a month after the client's and the edge's caches, which is 1.9M downloads.
- R2 holds the live 1,100 GB, about 100 GB of replaced content within its 30 days, and about 20% more for history ([#181](https://github.com/andrewheberle/flarefs/issues/181)), which is 1,420 GB.
- The **Volume**'s object is awake around the clock, the worst case. It hibernates when its WebSockets are idle.
- About 55k saves a month, 100 a day for each of 25 people over 22 working days, each replacing a **Generation** that history captures, and as many renames and deletes again of files outside saves. About 40k of those are deletes of files with content, each recorded for the 30 days its history is kept ([#287](https://github.com/andrewheberle/flarefs/issues/287)). A save that renames a file over the document, or renames the document away and deletes it, records none. A delete of an empty file is recorded too ([#315](https://github.com/andrewheberle/flarefs/issues/315)): at most the other 15k, as those include renames. Each was measured at 7 rows written: 2 at the delete, its empty **Generation**'s history row and the record of the delete, and 5 as it expires, removing both, logging the change, and that log row's removal later, so at most 105k a month. An empty file that was never saved, deleted through the open that created it, records nothing ([#714](https://github.com/andrewheberle/flarefs/issues/714)), and costs none of the 7. How many are like that isn't known, so the figure leaves it out.
- About 2,000 folders deleted a month, each recorded for 30 days ([#674](https://github.com/andrewheberle/flarefs/issues/674)). Each was measured at 5 rows written: 1 at the delete, 3 as the record expires and that's logged, and 1 as the log row goes later. So that's at most 10k a month. One deleted again at the same path replaces its record, and costs no more.
- Each **Generation**, delete and name a file leaves records when it was made and who made it ([#366](https://github.com/andrewheberle/flarefs/issues/366)): columns in rows the change already writes, which adds no rows. The names files leave by a rename or a move are kept for 30 days, a row each, which garbage collection's daily run removes. A rename was measured at 12 rows written, one more than before, and a Word save, which renames the document away and the new file in, at 57, two more. Assuming 1.5 renames for each of the 55k saves and 28k renames outside saves, that's about 0.11M names left a month, each written and removed later: about 0.22M rows written. A rename only adds its row, whatever the table holds, and a **Backup**'s export reads the table once, about 0.11M rows a day. Who made a change is an email, a **Device** ID and a machine's name, about 70 bytes, for each of about 2.3M **Generations** and 0.11M names, and when is 8 bytes more: about 0.15 GB stored. Reading a file's current **Generation** reads its row once more for them.
- Besides those saves, 5 of the 25 people each keep a large, busy file, committed about 50 times a working day as it's written in place: a 5 GiB PST, or a database used in place, such as Access, MYOB or QuickBooks. That's about 5,500 **Commits** a month. Each costs what `server/test/commit-cost.test.ts` measures. The client sends only the extents that changed ([#386](https://github.com/andrewheberle/flarefs/issues/386)), so the cost follows what changed, not the file's size:
  - about 30 rows read, among them the extent pages around the change, and the rows of only the chunks it adds;
  - about 7 rows written: the **Generation**'s row and its index entry, the one or two extent pages that changed (ADR 0039), and the file's own;
  - about 65 KB of extent pages, kept for as long as history keeps the **Generation**. The schedule (ADR 0022) keeps about 110 of each file's, so the five files' pages come to about 40 MB. About as many **Generations** expire as are committed, each removing about 4 rows: its history row, its own row and index entry, and the page only it named;
  - a message of about 125 bytes. The first **Commit** after a reconnect that clears the caches (ADR 0048) sends the whole list, 0.8 MB. WebSocket messages are billed by count, not size, so that costs the office's uplink rather than the bill.

  The chunks these **Commits** upload are in the 100 GB above.
- Garbage collection runs daily. Each run reads every extent list once per slice of about 0.75M referenced chunks, which is 7 slices for 5M chunks, then every chunk row twice: once to mark and once to condemn and delete. It then reads every history row, about 0.3M, and removes each expired **Generation**'s history row and extent list, about 55k of each a month, as many as saves capture. Its last phase deletes the extent pages no **Generation** names any more, reading only the lists of more than one page, a few thousand rows.
- Once a week, a run lists the chunk prefix in R2, 1,000 objects a call. It names every chunk row once per slice of 1.5M names, which is 5 slices for 6.4M rows.
- No chunks are lost in normal running, so healing them (ADR 0030) costs nothing then. When some are, each costs a row written as it's found lost, by a download's report to the **Volume**'s object (a DO request) or by the weekly listing, and each healed costs an upload, as a new chunk does, plus two rows written. One put back from a **Backup** with `flarefs repair` ([#311](https://github.com/andrewheberle/flarefs/issues/311)) costs what healing does: a Worker request, a DO request, a Class A operation and the same rows, and a Class B operation if the bucket lock refuses it. Listing them first takes a Worker request and a DO request for each 1,000, and reads two rows for each chunk. So repairing 100,000 chunks is 0.1M of each, within the included amounts. The push asking clients for them goes out on their WebSockets, which isn't billed. Finding lost chunks reads a partial index that holds only them. Building that index, once, reads every chunk row, 5M rows.
- Each **Volume**'s **Used space** (ADR 0037) is one row, changed with each save, delete or overwrite that changes a file's size, about 0.1M rows written a month, and read after every call to tell **Sessions** of any change, and twice more by each save on a **Volume** with a size. The `Usage` pushes go out on WebSockets, which isn't billed. Adding the row, once, reads every inode, about 2M rows.
- About 0.6M rows of the `changes` log a month, each removed 30 days later: about 5 for each of the 55k saves, more for other changes, and up to about 0.1M for changes to history alone, which a **Backup**'s export needs ([#222](https://github.com/andrewheberle/flarefs/issues/222)): one for each file whose history a garbage collection run expires something from, and one for each file deleted while open. Each change to a file also reads its row once more, about 0.5M rows read.
- One daily **Backup** with `flarefs backup run` (ADR 0028, [#223](https://github.com/andrewheberle/flarefs/issues/223)), which downloads each new chunk once: about 0.38M Worker requests and Class B reads a month, a few thousand export pages, each a Worker request and a DO request, about 10M rows read, and no rows written. The table leaves out the first one, which copies every chunk, history's included: about 6M Worker requests and 6M Class B reads, once. That fits in what this office leaves of the included amounts, and costs about $4 if something else has used them. Its storage is outside Cloudflare.
- The table leaves out restoring from a **Backup** into a **Volume** with `flarefs restore --to-volume` ([#310](https://github.com/andrewheberle/flarefs/issues/310)), as nothing does it on a schedule. A file of one chunk was measured at 5 messages, about 60 rows read and 17 written to create, and 7 messages, about 75 rows read and 15 written to replace. One that's unchanged takes 2 messages and writes nothing. Each chunk the **Volume** lacks is also an upload, as a new chunk is: a Worker request, a DO request and a PUT. So bringing back a folder of 10,000 small files writes about 170k rows, 0.3% of the month's included amount, and makes at most 10,000 PUTs, 1% of it. A file that was read-only, or had its archive attribute cleared, takes one more message, which changes its row again. Restoring the whole of this office's **Volume** into a new one ([#225](https://github.com/andrewheberle/flarefs/issues/225)) is estimated at 5M PUTs and as many Worker and DO requests, 10M messages (0.5M DO requests at 20:1), and under 40M rows written. That's about $20, once, nearly all of it for the PUTs.
- A folder's written and changed times move with its names, as on NTFS and in POSIX ([#406](https://github.com/andrewheberle/flarefs/issues/406)). The folder's row was always written; the reply to the call that changed its names and the push to other **Sessions** each carry its entry, so no client asks for it again. For the 0.5M changes a month, that's about 1.5M rows read: the changes read again for the reply, and the folder read once for the reply and once for the push. No rows are written for it.
- Two **Devices** for each person, 50 in all, mounted around the clock, each refreshing its access token once an hour: about 36k refreshes a month, each of which also asks the identity provider whether the user may still sign in (ADR 0034), an outbound request that isn't billed. A **Device** sends its token with each WebSocket upgrade, which the Worker checks against KV, a few thousand reads a month. Its chunk requests carry a **Chunk pass**, which the Worker checks without KV (ADR 0046). Without one, as from a client before passes or on a deployment without `FLAREFS_CHUNK_PASS_KEY`, the Worker checks the token on chunk requests too, at most once a minute in each isolate: about 0.3M reads a month, if each **Device** is busy for two hours a working day across a few isolates. Sign-ins are rare: one per **Device** every 30 days at most. The web app signs in the same way, and refreshes its tokens at most hourly while it's in use: if each of the 25 people uses it on each working day, about 1k refreshes and as many sign-ins a month. Each refresh and sign-in also reads whether its **Grant** was revoked, so that one a refresh brought back is refused ([#344](https://github.com/andrewheberle/flarefs/issues/344)), and each revocation writes that it was, a few times a month.
- **Sessions** renew their sign-in in place (ADR 0041). In each hour a **Device** is busy, once its token has been renewed, its next call goes behind one `Renew` message, which the **Volume**'s object checks with one KV read. For 50 **Devices** busy two hours a working day, that's about 2.2k `Renew`s a month: about 2.2k KV reads, and about 0.1k DO requests at 20:1. Calls that the client's caches answer count too, once the sign-in has expired ([#943](https://github.com/andrewheberle/flarefs/issues/943)). So if something, such as an indexer, touches all 50 every hour around the clock, it's at most 36k a month: 36k KV reads, 1.8k DO requests, and about 36k GB-s of duration, as each can wake the object overnight. An idle **Device** sends nothing. Before, the object closed a **Session** at its first call or push after its token expired, and the client reconnected, which this table left out: a Worker request and a DO request for the upgrade, a `Hello`, a **Session** row written and removed, and a `handles` row deleted and written again for each open file. Pushes reach every **Device** in each hour the office changes something, about 10 hours a working day, so that was about 11k reconnects a month, and 22k rows written or more. The web app renews through a Worker route instead, as it can't see its token: a Worker request, and an RPC to the **Volume**'s object (a DO request) that reads KV once, in each hour a tab is in view, as a timer renews a visible tab so its folder keeps updating. If each of the 25 people has the app in view for two hours a working day, that's about 1.1k of each a month, in place of as many reconnects.
- No mount the server refuses, such as one whose user is off the **Volume**'s `users` list. While it's used, each asks again about once a minute at most (ADR 0044): about 11k tries a month for a mount used 8 hours a day for 22 days, and at most 43k around the clock. For a user off the list, a try is a Worker request and a KV read, and doesn't reach the **Volume**'s object: at most 0.4% of the 10M included of each. A **Service account** off the list takes two KV reads a try, at most 86k, 0.9%. A server that speaks another protocol version than the client refuses only the `Hello`, so until one of them is upgraded, each try is also a DO request for the WebSocket upgrade, and a message at 20:1: at most about 45k DO requests, 4.5% of the 1M included.
- Changes made in the web app ([#211](https://github.com/andrewheberle/flarefs/issues/211)), at a guess of 100 a month for each person, 2,500 in all. A new folder is one message, measured at 18 rows read and 7 written. A rename, a move or a delete goes through a **Handle**, as a Windows client's does, so it's three messages, measured at about 65 rows read and up to 16 written. Deleting a folder does that for everything inside, after listing each folder in it once for the confirmation. That's about 7.5k messages, or 0.4k DO requests at 20:1, 0.16M rows read and 40k written a month, too few to move the table's figures.
- Files uploaded in the web app ([#212](https://github.com/andrewheberle/flarefs/issues/212)), at the same guess of 100 a month for each person, 2,500 in all. A new file of two chunks is three messages (ADR 0050), measured at 57 rows read and 12 written. Replacing one is four more after the user is asked, measured at 54 rows read and 10 written. That's at most about 18k messages, or 0.9k DO requests at 20:1, 0.3M rows read and 55k written a month, if every upload replaced a file. An upload whose connection drops before its answer takes two more messages to check, measured at 17 rows read and none written. Their chunks are in the 100 GB above, as each costs what a **Device**'s does: a Worker request, a DO request, a PUT and a chunk row. The Worker checks the browser's cookie on them against KV at most once a minute in each isolate, a few thousand reads a month. Nothing here moves the table's figures.
- Names files left are also recorded for one to two hours, for a file taking one within 15 seconds to inherit its history, and an alarm clears them, at most once an hour ([#896](https://github.com/andrewheberle/flarefs/issues/896)): at most about 0.7k DO requests a month, and as many rows written to set it. Each reads those records twice, at about 850 names left in a busy hour, so under 1M rows a month. An alarm for something else that's the first since the object started reads them too, as when a grace runs out: at most about 4M rows more. A file renamed before that then takes another's name writes one more row, removed the same way, in place of changing the records that led to it. Before, each rename and delete read every name left in the last hour to clear the old ones.
- A dropped **Session** holding **Handles** keeps them for 90 s (ADR 0040). A drop writes its **Session** row and the grace index, a resume writes them again, and once more at its first call, to forget the secret it used, plus a `handles` row deleted for each file closed meanwhile; a grace that runs out writes the index and removes the **Session** and its `handles` rows. Before, each drop removed the **Session** and its `handles` rows and the reconnect wrote them again, so a drop with several files open now writes fewer rows, and one with a single file about as many. Allowing two drops with files open a **Device** each working day, about 2.2k a month, at about 5 rows each, and 1.1k graces that run out, at about 4 more, that's about 15k rows written a month, about what those reconnects wrote before. An alarm runs only for a grace that runs out, as for a laptop shut or moved with a document open: allowing two a person each working day, about 1.1k DO requests a month. A **Session** holding nothing ends at once, as before, so a closed browser tab costs no alarm.
- A client that reconnects catches up from the `changes` log and keeps its caches (ADR 0048), measured at one row read for each change and four for each file or folder changed: about 1.8 a change at five changes a save, and 9 if every change is to another file in another folder. In working hours the office makes about 40 changes a minute, so a drop of 90 s reads about 110 rows, and the 2.2k drops a month above about 0.2M. A laptop that sleeps overnight and reconnects in the morning, its mount still running, catches up on about a working day's 23,000 changes, for about 41,000 rows: if all 50 **Devices** do on each of 22 working days, that's about 46M a month. A mount started again, as on a machine shut down overnight, catches up the same way from the folder listings it kept at its last unmount ([#556](https://github.com/andrewheberle/flarefs/issues/556)), from where they left off. So each **Device** reads each change about once, mounted or not, and 46M a month stays the most. It saves the `ReadDir`s that filled the caches again after a reconnect or at a mount's start, each a message and a row for every entry in the folder. No other meter moves, as the changes go out on the WebSocket, which isn't billed.
- A client prefetches a file it has open when another **Session** saves it ([#508](https://github.com/andrewheberle/flarefs/issues/508)): it asks for what changed in the file's extent list (ADR 0039), and downloads the new chunks, up to 8 MiB, so opening it again makes no call, and reads locally what was prefetched: a chunk past the 8 MiB, or not yet fetched, is downloaded as it's read. It does so once until a program there opens the file again ([#645](https://github.com/andrewheberle/flarefs/issues/645)): a save during a prefetch has it go on to the newest version, within the same 8 MiB, and later saves cost nothing there. So the usage depends on how often people open the file again. Assuming 10% of the 55k saves are of a file another **Session** has open, 1.5 **Sessions** each, that's about 8k saves seen a month. If the file is opened again after every one, each is prefetched: about 8k more `GetExtents` messages (about 400 DO requests at 20:1, a few rows read each) and, at about 7 new chunks a save, about 58k more chunk downloads: Worker requests, R2 Class B reads where the edge cache doesn't have the chunk, and Worker CPU to open each, about 0.13M ms. If each document is saved 4 times and never opened again, one save in 4 is prefetched: about 2k messages and 15k downloads. The table counts the 58k, the most it can be under those assumptions. In the worst case, each of the 5 large, busy files above open on 5 other **Devices** and opened again there after every save, it's about 110k downloads a month. A download is wasted when nobody reads the file again. These are worked out, not measured.
- A client keeps the extent lists of the files it reads in memory, up to an estimated 64 MiB, about 270,000 of this office's files or 68 files of 5 GiB, and drops the least recently used past that, but never the list of a file open on it ([#703](https://github.com/andrewheberle/flarefs/issues/703)). In ordinary use nothing changes, as the lists aren't kept across restarts anyway, so a machine that restarts each day already asks for each list once a day. A machine that often opens more files than that, as a nightly virus scan or backup of the mount would, asks for their lists again on each pass: one `GetExtents` message a file, reading about 9 rows for a small file and 29 for a 5 GiB one. One **Device** opening all 2M files every night adds about 60M messages a month (3M DO requests at 20:1, $0.43 beyond the included 1M), 0.54B rows read (within the included amount), and about 64 GB of logs and traces ingested and 15 GB-month stored, about $10.30 beyond the included amounts: about $11 a month, for a case the table leaves out. A scan of up to about 270,000 files adds nothing, and nor does one that only lists folders and reads sizes and dates, as it opens no file.
- An open that reads or writes a file brings its extent list with it, or what changed since the one the client holds ([#512](https://github.com/andrewheberle/flarefs/issues/512)), so the first read or write makes no `GetExtents`. That's one message fewer for each file a **Device** opens this way without holding its current list. Opens on Linux that only read, and those on Windows that also share everything, make no `Open`, and still ask. If each of the 25 people opens 20 such files a working day, that's 11,000 fewer messages a month, about 550 DO requests at 20:1. An open that never reads reads the list for nothing: measured at 1 row for a small file and 19 for a 5 GiB one, or 1 or 2 if the client already holds the current list. At 8 such opens for each of the 55k saves, as in a Word session, that's under 1M rows read a month. The table's figures come from the assumed 8M calls a month, so they don't move.
- A Windows client that deletes a file keeps its folder's listing cached ([#509](https://github.com/andrewheberle/flarefs/issues/509)). The `SetDelete` that marks the file says whether the client's **Session** holds every **Handle** on it, from one more indexed read of the `handles` table. When it does, the client drops the file from its cache as it releases its last **Handle**. When it doesn't, it drops only the file's entry. Before, its next lookup in the folder listed the whole folder again: a message, and a row read for each entry. The scenario suite measured 4 fewer `ReadDir`s for a Word save and close, and 1 fewer for a delete. If each of the 55k saves a month above is such a save, that's about 0.2M fewer messages (about 11k DO requests at 20:1), and, at 50 entries a folder, about 11M fewer rows read, against about 0.1M more for the marks. The table's figures come from the assumed 8M calls a month, so they don't move. No rows written change.
- A Windows program that overwrites a file opens it once ([#557](https://github.com/andrewheberle/flarefs/issues/557)). WinFsp asks for the overwrite after the open, and the client used to send it as a second `Open`, and a `Release` for the first **Handle**. Now it empties its **Working copy**, and the next **Commit** carries the overwrite's attributes. The scenario suite measured such a save, in a folder of 200 files, at 1 `Open` and 1 `Release` where it had 2 of each, and at 61 rows read and 11 written where it had 101 and 21, which is what it costs on Linux. If each of the 55k saves a month above overwrote its file from Windows, that's about 110k fewer messages (5.5k DO requests at 20:1), 2.2M fewer rows read and 0.55M fewer rows written. That's the most it can be, as Office saves by renaming a new file over the document, which overwrites nothing. The table's figures come from the assumed 8M calls a month, so they don't move.
- **Service accounts** (ADR 0036) for a daily **Backup** and a handful of CI runs a day: a key is checked against KV like a token, with two reads, the key's and its account's, at most once a minute in each isolate while in use, a few thousand reads a month, and issuing, renewing and revoking keys writes a few times a month. The table's KV figures don't move.
- An agent reading through the MCP server (ADR 0035) at 1,000 tool calls a day, about 22k a month. Each is a Worker request, and opens a short-lived **Session**: a DO request for its WebSocket upgrade, and its few messages at 20:1. Together about 25k DO requests a month. Each **Session** writes its row at its `Hello` and removes it as it closes, up to 44k rows written a month. Its reads of chunks are inside the 500 GB above.
- Where the operator turns it on, the MCP server reads documents' text with Workers AI's `toMarkdown` (ADR 0035). Assuming a quarter of the agent's 22k calls read a document of 2 MB, 5.5k a month, each reads the whole file, about 8 chunks, rather than refusing it after its first: up to 44k more R2 Class B reads where the edge cache doesn't have them, and Worker CPU to open them and to page and tidy the text, about 0.1M ms. Each call converts the file again, as nothing is stored. The calls are already counted, so Worker requests, DO requests and rows don't move. Cloudflare says `toMarkdown` is free for most formats, and names only images as using paid models, which FlareFS doesn't send ([Workers AI](https://developers.cloudflare.com/workers-ai/features/markdown-conversion/), read in December 2026). If it ever charged, the first 10,000 Neurons a day are free, then $0.011 for 1,000.
- Workers CPU at about 2 ms per chunk request, and about 0.3 ms more to open each sealed chunk a download serves (ADR 0023), for 1.9M downloads from R2 and as many again from the edge cache. A download the edge cache serves counts the same as one from R2, as the Worker runs for it too: it checks the request, looks in the cache and opens the chunk. Sealing an uploaded chunk of 256 KiB takes about 0.5 ms, which the **Volume**'s object spent before [#516](https://github.com/andrewheberle/flarefs/issues/516). The first two are guesses, and the last was measured in Node.js rather than on Workers.
- Chunks stored before ADR 0023 are sealed by a migration pass after each garbage collection run, 100,000 chunks a run ([#190](https://github.com/andrewheberle/flarefs/issues/190)). The table leaves this one-off cost out. For an office whose 2,300 GB were all stored in plaintext, about 5M chunks, it takes about 50 days. While it runs, each month adds:
  - about 3M PUTs, so Class A comes to about 3.4M, about $11 beyond the included 1M, or about $20 over the whole migration;
  - about 3M GETs, inside the included Class B;
  - up to 6M rows written, one when a chunk is sealed and one when its plaintext object is deleted 31 days later;
  - about 47k alarms (DO requests), and two reads of every chunk row on each pass, one to find the chunks and one to count what's left, 300M rows read.

  Each plaintext object is kept 31 days after its chunk migrates, for a point-in-time restore to before the migration, so storage holds about 2,400 GB-month more over the whole migration, about $36. Until a chunk migrates, a download of it from R2 first looks for its sealed name, so in the worst case, with every download still of an old chunk, each costs two reads. Once nothing is left to migrate or delete, the **Volume** records it, and later runs read no chunk rows for migration.
- Extent lists stored before ADR 0039 are moved to the new format by a pass after each garbage collection run, 250,000 **Generations** a run ([#384](https://github.com/andrewheberle/flarefs/issues/384)). The table leaves this one-off cost out too. For this office, about 2.3M **Generations** (2M files plus history), it takes about 10 days and writes about 4.6M rows, one to delete each old row and one for each new, which is 9% of a month's included 50M. It adds about 1,200 alarms, and rows read well within the included amount. Once nothing is left to move, each run reads one empty table to find that out.
- Workers Logs record every event, and traces a tenth of them, as the example config has it ([#544](https://github.com/andrewheberle/flarefs/issues/544)). Spans say which call or chunk request they were for, in attributes of about 60 bytes ([#545](https://github.com/andrewheberle/flarefs/issues/545)). Both are billed by volume and kept for seven days, so what's stored is about 7/30 of a month's. The sizes are averages of a deployed Worker's events, as Cloudflare's query API returned them in December 2026, so what's billed may differ:
  - a WebSocket message (8M) is 0.9 KB of logs, and 1.7 KB of spans when it's traced;
  - a download from R2 (1.9M), or of a **Backup**'s chunk (0.38M), is 2.4 KB and 8.4 KB;
  - a download the edge cache serves (1.9M, the same guess as for CPU above) is 2.4 KB and 3.8 KB;
  - a chunk upload (0.38M) is 3.3 KB and 11 KB;
  - token refreshes, alarms, MCP tool calls and the rest are about 0.2 GB of logs in all, and 0.6 GB of spans if all were traced.

  That's about 19 GB of logs, and 4.5 GB of traces. Tracing every request would make it about 63 GB ingested and 15 GB-month stored, about $4 a month beyond the included amounts.

Prices are Cloudflare's published rates in USD, as of December 2026: [Workers](https://developers.cloudflare.com/workers/platform/pricing/), [Durable Objects](https://developers.cloudflare.com/durable-objects/platform/pricing/), [R2](https://developers.cloudflare.com/r2/pricing/) and [Observability](https://developers.cloudflare.com/observability/pricing/).

| Meter | Where FlareFS incurs it | Included a month | Usage and cost a month |
|---|---|---|---|
| Workers Paid plan | The account | — | $5.00 |
| Worker requests | Chunk uploads (0.38M) and downloads from R2 (1.9M), WebSocket upgrades, web API calls, the web app's renewals of its **Sessions** (1.1k), MCP tool calls (22k), token refreshes (37k), a daily **Backup**'s chunks (0.38M), and prefetches of files open elsewhere when they're saved (up to 58k). Downloads the edge cache serves are requests too (1.9M, the same guess as for CPU above). | 10M, then $0.30/M | 4.7M (47%), $0 |
| Worker CPU time | Mostly hashing and sealing uploaded chunks (0.95M ms), and serving and opening every chunk downloaded, from R2 (4.37M ms) and from the edge cache (4.37M ms), and serving a daily **Backup**'s chunks (0.8M ms) and prefetches of files open elsewhere (up to 0.13M ms), and reading documents' text for agents (about 0.1M ms) | 30M ms, then $0.02/M ms | ~10.7M ms (36%), $0 |
| Static assets | The web app's files | Unlimited | $0 |
| DO requests | Incoming WebSocket messages at 20:1 (8M is 0.4M), a chunk upload's call to the object (0.38M), garbage collection's alarms (~70k), the Worker asking for a **Volume**'s key once an isolate (a few thousand), a download's report of a lost chunk and a repair's calls (none in normal running), the web app's renewals of its **Sessions** (1.1k), mounts' `Renew`s (up to 1.8k), graces of dropped **Sessions** that run out (1.1k), alarms that clear the records of names left (up to 0.7k, #896), MCP tool calls' **Sessions** (25k), and clients asking for the extents of files open elsewhere when they're saved (up to 0.4k, #508, #645) | 1M, then $0.15/M | 0.88M (88%), $0 |
| DO duration | The object awake, billed at 128 MB. Mounts in use around the clock, rather than in working hours, add up to 36k GB-s as they renew their sign-ins. | 400k GB-s, then $12.50/M GB-s | 329k GB-s (82%), up to 365k (91%) with mounts in use around the clock, $0 |
| DO rows read | Metadata calls (60M), garbage collection's reads of extent lists (14M a run), of chunks to mark them and again to delete them (6.4M each a run), of history to expire it (0.3M a run), of the records of deleted files for each page of a listing of them (about 40k a page, when someone asks) and folders (about 2,000 a page, and for each daily run and **Backup**), and of chunks to name them for the weekly listing (32M a listing), uploads (0.8M), **Commits** of large, busy files (0.2M), the **Volume**'s **Used space** after each call (8M), and the folders whose names a call changed, for its reply and the push, with the changes it made read again for the reply (1.5M, about 3 for each of the `changes` log's 0.5M rows), and the **Volume**'s **Incarnation**, read at each `Hello` and again when it resumes a **Session** (about 30k, ADR 0027), and the **Device settings** a `Hello` gives, up to two rows (up to 60k, ADR 0029), and clients catching up from the `changes` log as they reconnect or mount again (up to 46M, ADR 0048), and a daily **Backup**'s exports (10M, ADR 0028, with the names files left, 3.3M), and clearing the records of names left (up to 5M, #896) | 25B, then $0.001/M | 1.1B (4%), $0 |
| DO rows written | Metadata calls (6.4M), chunk rows (0.38M), garbage collection's changed chunks and alarms (0.43M), history (about 1M: a row for each captured **Generation**, and a row written and later removed for each name a file leaves, which a file taking it within 15 seconds inherits the history of), the `changes` log's rows for history alone (0.1M), and all its rows removed after 30 days (0.6M), expired **Generations**' history rows and extent lists removed (0.11M), **Commits** of large, busy files (0.04M) and their expired **Generations** removed (0.02M), a row recorded for each deleted file and removed with its history (80k), and each deleted empty file's history and record, written, removed and the removal logged (at most 105k, [#315](https://github.com/andrewheberle/flarefs/issues/315)), each deleted folder's record in the same way (at most 10k, [#674](https://github.com/andrewheberle/flarefs/issues/674)), condemning and deleting chunks (1.1M), the **Session** row each MCP tool call but `list_volumes` writes at its `Hello` and removes as it closes (up to 44k), and dropped **Sessions**' graces and resumes (about 15k, ADR 0040), the alarms that clear the records of names left (up to 0.7k, #896), and the names files leave, each written and removed 30 days later (about 0.22M, #366). A lost chunk costs a row when it's found lost and two when it's healed or repaired (none in normal running). The **Volume**'s key and its **Incarnation** are a row each, written once, and each **Device**'s cache key one row, written at its first `Hello` (ADR 0024). Each set of **Device settings** is a row, written only when the operator puts or deletes it (ADR 0029). The **Volume**'s **Used space** is one row, written with each change to a file's size (about 0.1M, ADR 0037). | 50M, then $1.00/M | 10.7M (21%), $0 |
| DO stored data | The namespace, extent lists and chunk rows, history's rows and the extent lists of the **Generations** it keeps (about 40 MB of them for large, busy files), a row for each file or folder deleted in the last 30 days, and when and who for each **Generation**, delete and name left, with a row for each name left in the last 30 days (about 0.15 GB, #366) | 5 GB-month, then $0.20/GB-month | ~1.25 GB (25%), $0 |
| R2 storage | Chunks, each 29 bytes longer sealed (0.15 GB for 5M) | 10 GB-month, then $0.0185/GB-month [^r2price] | 1,420 GB, $26.08 |
| R2 Class A | Chunk uploads (PutObject), and the weekly listing of the chunk prefix (about 28k) | 1M, then $4.50/M | 0.41M (41%), $0 |
| R2 Class B | Chunk downloads not served from the edge cache (GetObject; an upload that stores a chunk fills the cache of the data centre it goes through, so fewer than the 1.9M counted), and an upload of a chunk R2 already has (HeadObject). Until migration seals it (#190), a download of a plaintext chunk also looks for its sealed name. A `Hello` also looks for the marker a **Rollback** leaves (up to 30k, ADR 0027). A daily **Backup** reads each new chunk (0.38M, ADR 0028). A client prefetches the new chunks of a file it has open when another **Session** saves it, once until it's opened again (up to 58k, #508, #645). The MCP server reads a document whole to convert it (up to 44k). | 10M, then $0.36/M | 2.4M (24%), up to 4.3M while that lasts, $0 |
| R2 egress and deletes | Downloads, and deleting chunks | Free | $0 |
| Workers KV | The OAuth server (ADR 0034): three reads and two writes for each token refresh, native clients' and the web app's, about 111k reads and 74k writes, a read for each WebSocket upgrade's token check, a few thousand, as chunk requests carry a **Chunk pass** instead (ADR 0046; from clients before passes, about 0.3M), one for each **Session**'s `Renew`, about 2.2k, and up to 36k with mounts in use around the clock, and one for each of the web app's renewals, about 1.1k; a few more for each sign-in | 10M reads, 1M writes and 1 GB, then $0.50/M reads and $5.00/M writes | 0.12M reads (1%), up to 0.15M (2%) with mounts in use around the clock, 80k writes (8%), under 1 MB, $0 |
| Workers AI | Converting documents for agents with `toMarkdown`, where the operator turns it on: free for these formats, as Cloudflare documents it | 10,000 Neurons a day, then $0.011/1,000 | None, $0 |
| Logs and traces ingested | Workers Logs of every event (19 GB), and traces of a tenth of them (4.5 GB) | 50 GB, then $0.25/GB | 23 GB (46%), $0 |
| Logs and traces stored | The same, kept for seven days | 10 GB-month, then $0.10/GB-month | 5.4 GB-month (54%), $0 |
| **Total** | | | **≈ $31** |

The meters closest to their included amounts are DO requests and DO duration. A second **Volume** awake around the clock doubles the duration, to about 658k GB-s, and costs about $3.20 a month more. Chunks dominate the cost, and deleting them is what keeps it from growing. The design review's §5.3 has the original example, which this table supersedes.

[^r2price]: This pricing comes into effect on January 1st 2027

## Roadmap

The design review's plan is in phases. Phases 0 and 1 (decisions and spikes) are done, and so are the three milestones of Phase 2, the single-user prototype. Encryption at rest ([#187](https://github.com/andrewheberle/flarefs/issues/187), ADRs 0023 and 0024) shipped in v0.2.0. What comes next is below. The issues marked ready are specified and can be built in order; the rest are still being decided.

- **Garbage collection and version history** ([#178](https://github.com/andrewheberle/flarefs/issues/178), Phase 4, ADR 0022). Fencing uploads and **Commits** against collection ([#179](https://github.com/andrewheberle/flarefs/issues/179)), marking unreferenced chunks ([#180](https://github.com/andrewheberle/flarefs/issues/180)), capturing **Generation** history ([#181](https://github.com/andrewheberle/flarefs/issues/181)), deleting chunks at least 31 days after their last reference ([#182](https://github.com/andrewheberle/flarefs/issues/182)), expiring, listing and restoring earlier **Generations** ([#183](https://github.com/andrewheberle/flarefs/issues/183)), and listing deleted files and restoring them from their history ([#287](https://github.com/andrewheberle/flarefs/issues/287)) are done.
- **Rollback and Backups** ([#177](https://github.com/andrewheberle/flarefs/issues/177), ADRs 0027 and 0028), in order:
  1. a **Volume**'s **Incarnation** in Hello, and clients reacting when it changes ([#220](https://github.com/andrewheberle/flarefs/issues/220)), which is done;
  2. the operator's **Rollback** through point-in-time recovery ([#221](https://github.com/andrewheberle/flarefs/issues/221)), which is done;
  3. an incremental export for **Backups** ([#222](https://github.com/andrewheberle/flarefs/issues/222)), which is done;
  4. `flarefs backup run` to a local folder ([#223](https://github.com/andrewheberle/flarefs/issues/223)), and to S3-compatible buckets ([#224](https://github.com/andrewheberle/flarefs/issues/224)), which are done;
  5. listing a **Backup**'s files with `flarefs backup list` ([#314](https://github.com/andrewheberle/flarefs/issues/314)), and restoring them to a local folder with `flarefs restore` ([#501](https://github.com/andrewheberle/flarefs/issues/501)) or into the same **Volume** ([#310](https://github.com/andrewheberle/flarefs/issues/310)), which are done;
  6. restoring a **Backup** into a new **Volume** ([#225](https://github.com/andrewheberle/flarefs/issues/225)), checking one with `flarefs backup verify` ([#313](https://github.com/andrewheberle/flarefs/issues/313)), and pruning its destination with `flarefs backup prune` ([#226](https://github.com/andrewheberle/flarefs/issues/226)), which are done.
- **Protecting chunks** (ADR 0030): failing at once on a damaged chunk, healing lost chunks from clients that still hold them, and repairing them from a **Backup** ([#311](https://github.com/andrewheberle/flarefs/issues/311)) are done.
- **Telemetry:**
  - pushing the client's metrics over OTLP with `--metrics`, alongside the Prometheus endpoint ([#232](https://github.com/andrewheberle/flarefs/issues/232)), and its logs with `--logs`, alongside stderr ([#233](https://github.com/andrewheberle/flarefs/issues/233)), which are done;
  - **Volumes** giving their **Devices** telemetry settings ([#241](https://github.com/andrewheberle/flarefs/issues/241), ADR 0029): settings in `HelloResult` ([#242](https://github.com/andrewheberle/flarefs/issues/242)), admin routes to set them ([#243](https://github.com/andrewheberle/flarefs/issues/243)), and the client applying them from the first `Hello` ([#244](https://github.com/andrewheberle/flarefs/issues/244)), which are done.
- **Deploying:** a guide to deploying the Worker from a private repo of your own ([#677](https://github.com/andrewheberle/flarefs/issues/677)). This repo's CI won't deploy it ([#204](https://github.com/andrewheberle/flarefs/issues/204)).
- **Web access** ([#209](https://github.com/andrewheberle/flarefs/issues/209), ADRs 0025 and 0026): a file manager in the browser, signed in through the Worker's own OAuth server (ADR 0034), in three slices. Sign in, browse and download ([#210](https://github.com/andrewheberle/flarefs/issues/210)) new folder, rename, move and delete ([#211](https://github.com/andrewheberle/flarefs/issues/211)), and uploads ([#212](https://github.com/andrewheberle/flarefs/issues/212)), which are all done.
- **A tray app** ([#444](https://github.com/andrewheberle/flarefs/issues/444), ADR 0044), in order:
  1. a mount whose sign-in ends staying up, **Signed out**, until its user signs in again ([#445](https://github.com/andrewheberle/flarefs/issues/445)), which is done, as is one the server refuses staying up, with **No access**, until it's let in ([#755](https://github.com/andrewheberle/flarefs/issues/755));
  2. a local channel each mount serves, with its state ([#446](https://github.com/andrewheberle/flarefs/issues/446));
  3. `flarefs tray`, with each **Volume**'s state and Sign in, Open and Show log ([#447](https://github.com/andrewheberle/flarefs/issues/447)), then notifications ([#448](https://github.com/andrewheberle/flarefs/issues/448));
  4. starting it without a console window ([#449](https://github.com/andrewheberle/flarefs/issues/449)), and at sign-in, from the MSI ([#450](https://github.com/andrewheberle/flarefs/issues/450)) and the Linux packages ([#451](https://github.com/andrewheberle/flarefs/issues/451)).
- **Large files written in place** ([#89](https://github.com/andrewheberle/flarefs/issues/89)): cutting only what changed, fetching only what the first write touches (ADR 0038), and sending and storing only the extents that changed ([#372](https://github.com/andrewheberle/flarefs/issues/372), ADR 0039) are done.
- **Multi-user (Phase 3):** per-**Volume** lists of who may use it, keeping a dropped **Session**'s **Handles** for 90 s ([#414](https://github.com/andrewheberle/flarefs/issues/414), ADR 0040), and saving the changes of a file whose **Handle** is lost after that as a **Conflicted copy** ([#85](https://github.com/andrewheberle/flarefs/issues/85)) are done. So are catching up on the changes made while a client was disconnected ([#555](https://github.com/andrewheberle/flarefs/issues/555), ADR 0048) or unmounted ([#556](https://github.com/andrewheberle/flarefs/issues/556)), and `flarefs holders`, which lists who has a file open ([#436](https://github.com/andrewheberle/flarefs/issues/436)). So are read-only **Viewers**, on the server ([#771](https://github.com/andrewheberle/flarefs/issues/771), ADR 0053). Still to come are the rest of per-**Volume** roles ([#666](https://github.com/andrewheberle/flarefs/issues/666)), with the read-only one shown in the mounts ([#772](https://github.com/andrewheberle/flarefs/issues/772)) and in the web app ([#773](https://github.com/andrewheberle/flarefs/issues/773)), and showing when a file's holder is disconnected ([#457](https://github.com/andrewheberle/flarefs/issues/457)).
- **Being considered:**
  - asynchronous commits ([#129](https://github.com/andrewheberle/flarefs/issues/129), [#138](https://github.com/andrewheberle/flarefs/issues/138));
  - a shared chunk cache for an office ([#152](https://github.com/andrewheberle/flarefs/issues/152));
  - performance ideas held until real use shows they matter ([#130](https://github.com/andrewheberle/flarefs/issues/130));
  - change notifications upstream in go-winfsp ([#90](https://github.com/andrewheberle/flarefs/issues/90)).

## Installing

Releases are on [GitHub Releases](https://github.com/andrewheberle/flarefs/releases), with the client for Linux and Windows on amd64 and arm64. Every 0.x release is a pre-release. The client needs a server to mount: [docs/deploying.md](docs/deploying.md) covers deploying the Worker to your own Cloudflare account, and [docs/operating.md](docs/operating.md) running it.

- **Debian and Ubuntu:** from v0.11.0 on, add the apt repository, for amd64 and arm64, and `apt upgrade` then moves to each new release:

  ```sh
  sudo install -d -m 755 /etc/apt/keyrings
  sudo curl -fsSL https://raw.githubusercontent.com/andrewheberle/flarefs/main/client/packaging/linux/flarefs-apt.asc -o /etc/apt/keyrings/flarefs.asc
  sudo chmod 644 /etc/apt/keyrings/flarefs.asc
  echo "deb [signed-by=/etc/apt/keyrings/flarefs.asc] https://packages.hebs.net.au/flarefs stable main" |
    sudo tee /etc/apt/sources.list.d/flarefs.list
  sudo apt update
  sudo apt install flarefs
  ```

  It installs the same `.deb` as a release has, which you can still download and install by hand instead. The repository lists only the newest version.
- **Linux:** install the `.deb` or `.rpm`, which puts `flarefs` in `/usr/bin`, pulls in `fuse3`, and installs systemd units that keep **Volumes** mounted, for a user or with a service key ([docs/using.md](docs/using.md)), and that take a daily **Backup** ([docs/operating.md](docs/operating.md#scheduling-backups)). None is enabled. Or unpack the `.tar.gz`, which has the units in `contrib/systemd`, and install FUSE 3 yourself.
- **Windows:** install [WinFsp](https://winfsp.dev) first, such as with `winget install WinFsp.WinFsp`, then the `.msi` (amd64), which refuses to install without WinFsp. It puts `flarefs.exe` in `C:\Program Files\FlareFS`, adds that to the machine's `PATH`, and registers the client with the WinFsp Launcher, so "Map network drive" mounts **Volumes** and "Reconnect at sign-in" mounts them at each sign-in, as [client/contrib/windows](client/contrib/windows/README.md) describes from its step 3. An upgrade while **Volumes** are mounted replaces `flarefs.exe` at the next restart, so disconnect the drives first or restart afterwards. Uninstalling leaves each user's cache, config and stored token. On arm64, or without an installer, unpack the `.zip` instead and register the Launcher with the script in `client/contrib/windows`. `flarefs.exe` and the MSI are Authenticode-signed (ADR 0033). WinFsp - Windows File System Proxy, Copyright (C) Bill Zissimopoulos, https://github.com/winfsp/winfsp
- **Container:** `ghcr.io/andrewheberle/flarefs`, in releases after v0.7.0, for unattended work such as **Backups** ([docs/operating.md](docs/operating.md#scheduling-backups)). It can't mount a **Volume** (ADR 0045).

`flarefs version` prints the version, and [docs/using.md](docs/using.md) covers signing in and mounting. To check a download, verify the signature on `checksums.txt`, then the file against it, or verify the file's build provenance with the GitHub CLI:

```sh
cosign verify-blob checksums.txt --bundle checksums.txt.sigstore.json \
  --certificate-identity "https://github.com/andrewheberle/flarefs/.github/workflows/release.yml@refs/tags/v<version>" \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com
sha256sum --ignore-missing -c checksums.txt

gh attestation verify <file> --repo andrewheberle/flarefs \
  --signer-workflow andrewheberle/flarefs/.github/workflows/release.yml \
  --source-ref refs/tags/v<version>
```

The cosign and GitHub CLI commands both name the release workflow and the version's tag, so a file that another workflow or another version's release made fails the check. `checksums.txt` itself is signed but not attested, so check it with cosign.

The container image is signed and attested by its digest:

```sh
cosign verify ghcr.io/andrewheberle/flarefs:v<version> \
  --certificate-identity "https://github.com/andrewheberle/flarefs/.github/workflows/release.yml@refs/tags/v<version>" \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com
gh attestation verify oci://ghcr.io/andrewheberle/flarefs:v<version> --repo andrewheberle/flarefs \
  --signer-workflow andrewheberle/flarefs/.github/workflows/release.yml \
  --source-ref refs/tags/v<version>
```

Both print the digest they checked: cosign as `docker-manifest-digest`, and `gh`, in a terminal, on its first line. To run the image you checked, pin that digest, as [docs/operating.md](docs/operating.md#scheduling-backups) shows.

Each archive has an SBOM beside it, as `<archive>.sbom.json`. To report a vulnerability, see [SECURITY.md](SECURITY.md).

## Design and decisions

[docs/design-review.md](docs/design-review.md) has the full design: a review of the original design, the revised architecture, a feasibility and cost assessment, and the plan. The decisions made since are recorded in [docs/adr/](docs/adr/), and where an ADR and the review disagree, the ADR wins.

Five spikes tested the riskiest parts of the design before and during the prototype, all in December 2026:

| Spike | Question | Answer |
|---|---|---|
| **S1** ([#30](https://github.com/andrewheberle/flarefs/issues/30)) | How long does a call from Perth to a **Volume**'s Durable Object take? | 51-58 ms at p50 and 54-80 ms at p99, over a WebSocket to Melbourne. |
| **S2** ([#30](https://github.com/andrewheberle/flarefs/issues/30)) | Can one Durable Object hold a whole **Volume**? | Yes: at least 1,200 operations a second at 5M inodes. At about 300 bytes a file, a **Volume** holds roughly 20-30M files. |
| **S3** ([#10](https://github.com/andrewheberle/flarefs/issues/10)) | Can a Windows client enforce Office's **Share modes** across machines? | Yes: no mismatches against NTFS in 12,288 pairs of opens, and Word, Excel and PowerPoint showed "locked for editing" on a second machine. |
| **S4** ([#75](https://github.com/andrewheberle/flarefs/issues/75)) | Which chunk size makes saving quickest, through the deployed Worker? | A 256 KiB average: a Word save uploads in 0.3-1.1 s from an office uplink of about 1 MiB/s, against 1.7-3.3 s at 1 MiB. |
| **S6** ([#253](https://github.com/andrewheberle/flarefs/issues/253)) | Does the WinFsp Launcher keep a **Volume** mounted from sign-in, as the signed-in user? | Yes: it mounted again after a sign-out and a reboot, stopped cleanly on a disconnect, sign-out and shutdown, restarted after a crash, and used the user's folders. Reading Credential Manager waits for `flarefs login`. |

Their write-ups and raw results are in [docs/spikes/](docs/spikes/).

## Repository layout

```
client/                the Go client
docs/
├── design-review.md   design, feasibility and plan
├── adr/               architecture decision records
├── agents/            configuration for AI coding agents
└── spikes/            what the finished spikes found, with their raw results
proto/                 the API schema (protobuf)
server/                the Worker and the Volume Durable Object (TypeScript)
web/                   the web app: a file manager in the browser (TypeScript, Preact)
GLOSSARY.md            the project's vocabulary
AGENTS.md              notes for AI coding agents
SECURITY.md            supported versions and reporting vulnerabilities
```

## History

FlareFS began in 2025 as a design and a local-only Go prototype. In November 2026 the design was reviewed and revised. In December the prototype was replaced by the spikes and then by the code here. The original code, and the spikes' code, remain in git history.

## License

[MIT](LICENSE)
