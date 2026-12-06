# FlareFS

[![S1/S2 spike](https://github.com/andrewheberle/flarefs/actions/workflows/s1s2-spike.yml/badge.svg)](https://github.com/andrewheberle/flarefs/actions/workflows/s1s2-spike.yml)
[![S3 spike](https://github.com/andrewheberle/flarefs/actions/workflows/s3-spike.yml/badge.svg)](https://github.com/andrewheberle/flarefs/actions/workflows/s3-spike.yml)
[![codecov](https://codecov.io/gh/andrewheberle/flarefs/graph/badge.svg?token=GH2YQ34EFV)](https://codecov.io/gh/andrewheberle/flarefs)

A multi-user, distributed file system built on Cloudflare's developer platform, aimed at knowledge workers who live in Microsoft Office. Several machines mount the same **Volume**, and a document open for editing on one machine shows as *locked for editing* on the others, as it would on a Windows file server.

> **Status: building the prototype.** The server runs locally, and the client has just started. There is nothing to install or run in production, and there are no releases. This is a personal project.

## How it's meant to work

```
  Client (Go)                     Cloudflare
 ┌──────────────────┐   HTTPS   ┌──────────────────┐        ┌──────────────────────────┐
 │ WinFsp / FUSE    │──────────►│ Worker           │  RPC / │ Durable Object per Volume│
 │ Working copies   │◄── WS ───►│ auth, routing,   │◄──WS──►│ SQLite: files, folders,  │
 │ chunking (CDC)   │──chunks──►│ chunk proxy      │        │ Handles and Sessions     │
 └──────────────────┘           └──────────────────┘──────► R2: content-addressed chunks
```

- **One Durable Object per Volume** holds the whole namespace in SQLite, so creating, renaming and deleting are single transactions, with no distributed locking between objects.
- **File content lives in R2** as immutable, content-addressed chunks.
- **Close-to-open consistency.** A client works on a local **Working copy** of an open file, and other machines see the changes once they're **committed**, when the file is closed or flushed.
- **Cross-machine Share modes for Office.** Opens that could conflict are checked against other machines' open **Handles**, so a second editor gets Office's "locked for editing" dialog rather than a silent overwrite.
- **Go client.** On Windows it uses WinFsp's native API (through [go-winfsp](https://github.com/winfsp/go-winfsp), no cgo); on Linux it uses [go-fuse](https://github.com/hanwen/go-fuse).

The terms in bold are defined in [GLOSSARY.md](GLOSSARY.md). [docs/design-review.md](docs/design-review.md) has the full design: a review of the original design, the revised architecture, a feasibility and cost assessment, and the plan. The decisions it led to are recorded in [docs/adr/](docs/adr/).

## Where things stand

Three spikes tested the parts of the design most likely to fail, and all three passed in December 2026:

| Spike | Question | Answer |
|---|---|---|
| **S1** ([#30](https://github.com/andrewheberle/flarefs/issues/30)) | How long does a call from Perth to a **Volume**'s Durable Object take? | 51–58 ms at p50 and 54–80 ms at p99, over a WebSocket to Melbourne, with the Durable Object created without a location hint. |
| **S2** ([#30](https://github.com/andrewheberle/flarefs/issues/30)) | Can one Durable Object hold a whole **Volume**? | Yes. It handled at least 1,200 operations a second at 5M inodes, with reads under 1 ms and writes about 13 ms. At about 300 bytes a file, a **Volume** holds roughly 20–30M files. |
| **S3** ([#10](https://github.com/andrewheberle/flarefs/issues/10)) | Can a Windows client enforce Office's **Share modes** across machines? | Yes. There were no mismatches against NTFS in 12,288 pairs of opens, and on two machines Word, Excel and PowerPoint showed "locked for editing" and saved correctly. |

S3 also showed that the client needs a metadata cache from the start. Without one, opening a Word document at 60 ms of latency took about 27 s, and about three-quarters of the server calls were repeated lookups that a cache can answer locally.

The write-ups are [spikes/s1s2-do/FINDINGS.md](spikes/s1s2-do/FINDINGS.md) and [spikes/s3-windows/FINDINGS.md](spikes/s3-windows/FINDINGS.md), and ADRs 0001–0007 record the decisions they settled.

Phase 2 of the design review's plan builds a single-user prototype in three milestones, server first:

1. **The metadata server** ([#56](https://github.com/andrewheberle/flarefs/issues/56)): done. The Worker and the **Volume** Durable Object, with **Sessions**, the namespace, **Handles** and the **Share mode** check across **Sessions**, classic and POSIX deletes and renames, and changes pushed to the other **Sessions**.
2. **File content** ([#63](https://github.com/andrewheberle/flarefs/issues/63)): the chunk endpoints with the edge cache, and `MissingChunks`, `Commit` and `GetExtents` with extent lists in packed pages, are done. Still to come are the first deploy and spike S4, which measures the chunk path and picks the chunk size ([#75](https://github.com/andrewheberle/flarefs/issues/75)).
3. **The client** ([#64](https://github.com/andrewheberle/flarefs/issues/64)): started. On Linux, `flarefs mount` mounts a **Volume**, with names, attributes, listings and file content, cached on disk, creating, renaming and removing files and folders, and writing them, with **Conflicted copies** when two machines save the same file. On Windows it mounts a **Volume** at a drive letter with WinFsp, enforcing **Share modes** across machines, checked against NTFS in CI.

The server runs locally under `wrangler dev`, and is deployed by hand for now ([server/README.md](server/README.md)). ADRs 0008–0016 record the decisions made since the spikes.

## Repository layout

```
client/                the Go client
docs/
├── design-review.md   design, feasibility and plan
├── adr/               architecture decision records
└── agents/            configuration for AI coding agents
proto/                 the API schema (protobuf)
server/                the Worker and the Volume Durable Object (TypeScript)
spikes/                finished spikes, each self-contained
├── s1s2-do/           S1 and S2: a Worker, a Durable Object and Go measuring tools
└── s3-windows/        S3: a Windows client and an in-memory server
GLOSSARY.md            the project's vocabulary
AGENTS.md              notes for AI coding agents
```

## Trying the spikes

Each spike's README covers building, running and its automated checks.

- **S3** ([spikes/s3-windows/README.md](spikes/s3-windows/README.md)) needs Go 1.25 or later to build, and Windows with [WinFsp](https://winfsp.dev) installed to run the client. The server runs anywhere.
- **S1 and S2** ([spikes/s1s2-do/README.md](spikes/s1s2-do/README.md)) need Node 22 and Go 1.24 or later, and run locally against `wrangler dev`. The deployed Worker has been deleted, so measuring again means redeploying it to a Cloudflare account.

## History

FlareFS began in 2025 as a design and a local-only Go prototype. In November 2026 the design was reviewed and revised, and in December the prototype was replaced by the spikes above; the original code remains in git history.

## License

[MIT](LICENSE)
