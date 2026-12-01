# FlareFS

[![S3 spike](https://github.com/andrewheberle/flarefs/actions/workflows/s3-spike.yml/badge.svg)](https://github.com/andrewheberle/flarefs/actions/workflows/s3-spike.yml)

A multi-user, distributed file system built on Cloudflare's developer platform, aimed at knowledge workers who live in Microsoft Office. Several machines mount the same **Volume**, and a document open for editing on one machine shows as *locked for editing* on the others, as it would on a Windows file server.

> **Status: early design and spike work.** There is nothing to install or run in production, and there are no releases. This is a personal project.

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

The terms in bold are defined in [GLOSSARY.md](GLOSSARY.md). [docs/design-review.md](docs/design-review.md) has the full design: a review of the original design, the revised architecture, a feasibility and cost assessment, and the plan.

## Where things stand

The riskiest part of the design is whether a Windows client can enforce Office's Share modes across machines. Spike S3 ([#10](https://github.com/andrewheberle/flarefs/issues/10)) answers that with a throwaway Windows client and an in-memory server:

- [x] A Volume you can mount and read ([#11](https://github.com/andrewheberle/flarefs/issues/11))
- [x] Automated checks on a Windows runner, including WinFsp's own test suite ([#18](https://github.com/andrewheberle/flarefs/issues/18), [#19](https://github.com/andrewheberle/flarefs/issues/19))
- [x] A writable Volume with close-to-open content ([#12](https://github.com/andrewheberle/flarefs/issues/12))
- [ ] Share modes enforced across Sessions ([#13](https://github.com/andrewheberle/flarefs/issues/13)), and the rename and delete rules that go with them ([#14](https://github.com/andrewheberle/flarefs/issues/14))
- [ ] Office scenarios on two machines, measurements and findings ([#16](https://github.com/andrewheberle/flarefs/issues/16), [#17](https://github.com/andrewheberle/flarefs/issues/17))

The Cloudflare backend comes after the spike.

## Repository layout

```
docs/
├── design-review.md   design, feasibility and plan
└── agents/            configuration for AI coding agents
spikes/
└── s3-windows/        spike S3: Windows client and in-memory server (its own Go module)
GLOSSARY.md            the project's vocabulary
AGENTS.md              notes for AI coding agents
```

## Trying the spike

The spike needs Go 1.25 or later to build, and Windows with [WinFsp](https://winfsp.dev) installed to run the client. The server runs anywhere. [spikes/s3-windows/README.md](spikes/s3-windows/README.md) covers building, running a server and client, and the automated checks.

## History

FlareFS began in 2025 as a design and a local-only Go prototype. In December 2026 the design was reviewed and revised, and the prototype was replaced by the spike above; the original code remains in git history.

## License

[MIT](LICENSE)
