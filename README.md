# FlareFS

[![Client](https://github.com/andrewheberle/flarefs/actions/workflows/client.yml/badge.svg)](https://github.com/andrewheberle/flarefs/actions/workflows/client.yml)
[![Server](https://github.com/andrewheberle/flarefs/actions/workflows/server.yml/badge.svg)](https://github.com/andrewheberle/flarefs/actions/workflows/server.yml)
[![codecov](https://codecov.io/gh/andrewheberle/flarefs/graph/badge.svg?token=GH2YQ34EFV)](https://codecov.io/gh/andrewheberle/flarefs)

A multi-user, distributed file system built on Cloudflare's developer platform, aimed at knowledge workers who live in Microsoft Office. Several machines mount the same **Volume**, and a document open for editing on one machine shows as *locked for editing* on the others, as it would on a Windows file server.

> **Status: an experimental prototype.** The server and the clients for Linux and Windows work, and 0.x releases are published as pre-releases. Clients share one bearer token, and a dropped connection releases its locks at once, so treat it as a single-user or trusted-group drive for now, and keep copies of anything that matters. This is a personal project.

## How it works

```
  Client (Go)                     Cloudflare
 ┌──────────────────┐   HTTPS   ┌──────────────────┐        ┌──────────────────────────┐
 │ WinFsp / FUSE    │──────────►│ Worker           │  RPC / │ Durable Object per Volume│
 │ Working copies   │◄── WS ───►│ auth, routing,   │◄──WS──►│ SQLite: files, folders,  │
 │ chunking (CDC)   │──chunks──►│ chunk proxy      │        │ Handles and Sessions     │
 └──────────────────┘           └──────────────────┘──────► R2: content-addressed chunks
```

- **One Durable Object per Volume** holds the whole namespace in SQLite, so creating, renaming and deleting are single transactions, with no distributed locking between objects.
- **File content lives in R2** as immutable, content-addressed chunks of about 256 KiB, cut with FastCDC so a small edit to a large file uploads only the chunks it changed.
- **Close-to-open consistency.** A client works on a local **Working copy** of an open file, and other machines see the changes once they're **committed**, when the file is closed or flushed. Each change is pushed to the other machines' **Sessions**, so their caches stay current.
- **Cross-machine Share modes for Office.** Opens that could conflict are checked against other machines' open **Handles**, so a second editor gets Office's "locked for editing" dialog rather than a silent overwrite.
- **Go client.** On Windows it uses WinFsp's native API, through a fork of [go-winfsp](https://github.com/winfsp/go-winfsp) with no cgo; on Linux it uses [go-fuse](https://github.com/hanwen/go-fuse).

The terms in bold are defined in [GLOSSARY.md](GLOSSARY.md).

## What works

- **The server:** the Worker and the **Volume**'s Durable Object, with **Sessions**, the namespace, **Handles** and the **Share mode** check across **Sessions**, Windows and POSIX deletes and renames, and changes pushed to the other **Sessions**, each with the file's entry. Chunks are uploaded through the Worker, which checks them, and downloads are served from Cloudflare's edge cache.
- **The Linux client:** `flarefs mount` over FUSE, with names, attributes, listings and file content, creating, renaming and removing files and folders, writing and truncating them, `touch` and `chmod -w`.
- **The Windows client:** a **Volume** at a drive letter and a UNC name through WinFsp, with **Share modes** enforced across machines, change notifications that refresh Explorer, and a one-second metadata cache in WinFsp.
- **Caching:** a metadata cache that answers repeated lookups, including "not found", without a call, and a chunk cache on disk, with readahead for sequential reads.
- **Saving safely:**
  - A **Commit** can go alongside its chunk uploads rather than after them.
  - When two machines save the same file, the second save becomes a **Conflicted copy**.
  - Changes left by a crash are saved at the next mount as a **Recovered copy**.
  - A save interrupted by a network drop retries within `--reconnect-timeout`.
- **Riding out a blip:** the client notices a silent drop within about 10 s, reconnects, sends read-only calls again, and keeps answering from its cache meanwhile.
- **Web access, read-only:** a file manager in the browser on a hostname of its own, signed in through Cloudflare Access, with each **Volume** on the web only for the emails it lists. It browses folders, which update as other machines change them, sorts them, and downloads files.
- **Observability:** OpenTelemetry traces (`--trace`, `--trace-file`) and Prometheus metrics (`--metrics-addr`), which name files only by their extension unless `--trace-names` is given.
- **Testing:**
  - Integration tests run on Linux and Windows against a local server, behind a proxy that adds latency and drops connections.
  - Share modes are checked against NTFS.
  - A scenario suite replays Office saves and other actions, and fails when the number of server calls an action makes changes.

`client/README.md`, `server/README.md` and `web/README.md` cover the details and the flags.

## Known limitations

- **Authentication** is one shared bearer token for every client, and every client can reach every **Volume** the Worker lists. Cloudflare Access and per-**Volume** permissions are Phase 3.
- **A dropped connection releases its Session's Handles** at once, so another machine can open a document mid-edit. The client registers them again when it reconnects, and a save that can't becomes a **Conflicted copy**. A grace period that keeps them through a blip is Phase 3.
- **Nothing is deleted from R2 yet,** and earlier versions of files can't be listed or restored ([#178](https://github.com/andrewheberle/flarefs/issues/178)).
- **Content isn't encrypted at rest** beyond what R2 provides, and a **Device**'s caches are plain files ([#187](https://github.com/andrewheberle/flarefs/issues/187)).
- **Not supported, by design** (ADR 0009 and design review §5.5):
  - the same file open for writing on two machines at once with byte-range locks, which fails safe as a **Conflicted copy**;
  - hard links, symlinks and reparse points;
  - alternate data streams;
  - permissions finer than per **Volume**;
  - offline use;
  - macOS.

  Databases and disk images used from one machine at a time work, though not fast.
- **Windows packaging:** the client is a zip, WinFsp is installed separately ([#202](https://github.com/andrewheberle/flarefs/issues/202)), and `flarefs.exe` isn't Authenticode-signed yet ([#203](https://github.com/andrewheberle/flarefs/issues/203)).

## Roadmap

The design review's plan is in phases. Phases 0 and 1 (decisions and spikes) are done, and so are the three milestones of Phase 2, the single-user prototype. What comes next is below. The issues marked ready are specified and can be built in order; the rest are still being decided.

- **Garbage collection and version history** ([#178](https://github.com/andrewheberle/flarefs/issues/178), Phase 4, ADR 0022), in order:
  1. fence uploads and Commits against collection ([#179](https://github.com/andrewheberle/flarefs/issues/179));
  2. mark unreferenced chunks ([#180](https://github.com/andrewheberle/flarefs/issues/180));
  3. capture **Generation** history ([#181](https://github.com/andrewheberle/flarefs/issues/181));
  4. delete chunks 30 days after their last reference ([#182](https://github.com/andrewheberle/flarefs/issues/182));
  5. expire, list and restore earlier **Generations** ([#183](https://github.com/andrewheberle/flarefs/issues/183)).
- **Encryption at rest** ([#187](https://github.com/andrewheberle/flarefs/issues/187), ADRs 0023 and 0024):
  - chunks encrypted in the Worker with a key per **Volume** ([#188](https://github.com/andrewheberle/flarefs/issues/188)), with master-key rotation ([#189](https://github.com/andrewheberle/flarefs/issues/189)) and migration of existing chunks ([#190](https://github.com/andrewheberle/flarefs/issues/190));
  - a **Device**'s caches sealed with a key the **Volume** releases at each Hello ([#191](https://github.com/andrewheberle/flarefs/issues/191), [#192](https://github.com/andrewheberle/flarefs/issues/192), [#193](https://github.com/andrewheberle/flarefs/issues/193));
  - logs without file names ([#194](https://github.com/andrewheberle/flarefs/issues/194)).
- **Releases:** an MSI that handles WinFsp ([#202](https://github.com/andrewheberle/flarefs/issues/202)), Authenticode signing ([#203](https://github.com/andrewheberle/flarefs/issues/203)), and deploying the Worker from CI on a release tag ([#204](https://github.com/andrewheberle/flarefs/issues/204)).
- **Web access** ([#209](https://github.com/andrewheberle/flarefs/issues/209), ADRs 0025 and 0026): a file manager in the browser, signed in through Cloudflare Access, in three slices. Sign in, browse and download ([#210](https://github.com/andrewheberle/flarefs/issues/210)) is done; next come new folder, rename, move and delete ([#211](https://github.com/andrewheberle/flarefs/issues/211)), and uploads, after encryption and the GC fences ([#212](https://github.com/andrewheberle/flarefs/issues/212)).
- **Multi-user (Phase 3):** Cloudflare Access sign-in, per-**Volume** permissions, a **Session** grace period with catch-up through `ChangesSince`, and handling lost **Handles**. Not yet broken into issues.
- **Being considered:**
  - backups of a **Volume** ([#177](https://github.com/andrewheberle/flarefs/issues/177));
  - asynchronous commits ([#129](https://github.com/andrewheberle/flarefs/issues/129), [#138](https://github.com/andrewheberle/flarefs/issues/138));
  - a shared chunk cache for an office ([#152](https://github.com/andrewheberle/flarefs/issues/152));
  - letting Windows cache file data ([#172](https://github.com/andrewheberle/flarefs/issues/172));
  - trace context from the client to the Worker ([#158](https://github.com/andrewheberle/flarefs/issues/158));
  - committing large files without chunking them whole ([#89](https://github.com/andrewheberle/flarefs/issues/89));
  - performance ideas held until real use shows they matter ([#130](https://github.com/andrewheberle/flarefs/issues/130));
  - change notifications upstream in go-winfsp ([#90](https://github.com/andrewheberle/flarefs/issues/90)).

## Installing

Releases are on [GitHub Releases](https://github.com/andrewheberle/flarefs/releases), with the client for Linux and Windows on amd64 and arm64. Every 0.x release is a pre-release. The client needs a server to mount: [server/README.md](server/README.md) covers deploying the Worker to your own Cloudflare account.

- **Linux:** install the `.deb` or `.rpm`, which puts `flarefs` in `/usr/bin` and pulls in `fuse3`, or unpack the `.tar.gz` and install FUSE 3 yourself.
- **Windows:** install [WinFsp](https://winfsp.dev) first, such as with `winget install WinFsp.WinFsp`, then unpack the `.zip`. SmartScreen may warn about the unsigned `flarefs.exe`.

`flarefs version` prints the version, and [client/README.md](client/README.md) covers mounting. To check a download, verify the signature on `checksums.txt`, then the file against it, or verify the file's build provenance with the GitHub CLI:

```sh
cosign verify-blob checksums.txt --bundle checksums.txt.sigstore.json \
  --certificate-identity "https://github.com/andrewheberle/flarefs/.github/workflows/release.yml@refs/tags/v<version>" \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com
sha256sum --ignore-missing -c checksums.txt

gh attestation verify <file> --repo andrewheberle/flarefs
```

Each archive has an SBOM beside it, as `<archive>.sbom.json`. To report a vulnerability, see [SECURITY.md](SECURITY.md).

## Design and decisions

[docs/design-review.md](docs/design-review.md) has the full design: a review of the original design, the revised architecture, a feasibility and cost assessment, and the plan. The decisions made since are recorded in [docs/adr/](docs/adr/), and where an ADR and the review disagree, the ADR wins.

Four spikes tested the riskiest parts of the design before and during the prototype, all in December 2026:

| Spike | Question | Answer |
|---|---|---|
| **S1** ([#30](https://github.com/andrewheberle/flarefs/issues/30)) | How long does a call from Perth to a **Volume**'s Durable Object take? | 51–58 ms at p50 and 54–80 ms at p99, over a WebSocket to Melbourne. |
| **S2** ([#30](https://github.com/andrewheberle/flarefs/issues/30)) | Can one Durable Object hold a whole **Volume**? | Yes: at least 1,200 operations a second at 5M inodes. At about 300 bytes a file, a **Volume** holds roughly 20–30M files. |
| **S3** ([#10](https://github.com/andrewheberle/flarefs/issues/10)) | Can a Windows client enforce Office's **Share modes** across machines? | Yes: no mismatches against NTFS in 12,288 pairs of opens, and Word, Excel and PowerPoint showed "locked for editing" on a second machine. |
| **S4** ([#75](https://github.com/andrewheberle/flarefs/issues/75)) | Which chunk size makes saving quickest, through the deployed Worker? | A 256 KiB average: a Word save uploads in 0.3–1.1 s from an office uplink of about 1 MiB/s, against 1.7–3.3 s at 1 MiB. |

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
