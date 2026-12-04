# FlareFS client

The Go client that mounts a **Volume**: go-fuse on Linux, and WinFsp's native API through go-winfsp on Windows (design review §4.5). Terms in bold are in the repo's `GLOSSARY.md`.

> **Status:** in progress through Phase 2's milestone 3 ([#64](https://github.com/andrewheberle/flarefs/issues/64)). On Linux, `flarefs mount` mounts a **Volume**: names, attributes, listings and file content, with changes from other machines showing within about a second. Creating, renaming and removing files and folders, writing and truncating them, `touch` and `chmod -w` work. On Windows, it mounts a **Volume** at a drive letter with WinFsp, with **Share modes** enforced across machines; the share checks in CI are [#114](https://github.com/andrewheberle/flarefs/issues/114).

## Build and run

The `toolchain` line in `go.mod` names the Go that CI and releases use (ADR 0008); with `GOTOOLCHAIN=auto`, the default, `go` fetches it. The client is built without cgo.

```sh
CGO_ENABLED=0 go build -o flarefs ./cmd/flarefs
FLAREFS_TOKEN=<token> ./flarefs mount http://127.0.0.1:8787 <volume-id> <mountpoint>
```

On Linux it needs FUSE (`/dev/fuse` and `fusermount3`). It runs until Ctrl-C or `fusermount -u <mountpoint>`; Ctrl-C can't unmount while files on the **Volume** are in use.

On Windows it needs [WinFsp](https://winfsp.dev) installed. The mountpoint is a free drive letter, such as `X:`, and the **Volume** shows there and as `\\flarefs\<volume-id>`. It runs until Ctrl-C, which unmounts it even while files are open. A process mounts one **Volume**; run the client again for another.

The token is the server's `FLAREFS_TOKEN` (see `../server/README.md`). Give it in the `FLAREFS_TOKEN` environment variable or with `--token-file`, never as a flag's value. Other flags: `--cache-dir` (default: `flarefs` under the user cache directory), `--cache-size` (the most file content kept on disk there, default `10Gi`), `--log-level` and `--reconnect-timeout` (default 30 s). `flarefs mount --help` lists them.

File content is cached on disk under `--cache-dir` in `chunks/`, named by each chunk's SHA-256, so it survives restarts and is shared by every **Volume** mounted with that directory. The least recently read chunks go first when the cache is full.

A file being written goes to a **Working copy** in `work/<volume-id>/` under `--cache-dir`, shared by every open of it on this machine. Each close (FUSE flush, or on Windows the cleanup of an open's last handle) and `fsync` (`FlushFileBuffers` on Windows) of a changed file is a **Commit**: the client cuts the **Working copy** into chunks of about 256 KiB with FastCDC (ADR 0016), uploads those the **Volume** lacks, and commits the list. If another machine committed the file first, the changes go to a **Conflicted copy** named `<name> (<host>'s conflicted copy <YYYY-MM-DD HHMMSS>).<ext>` in the same folder, with a warning in the log. After a reconnect, the client registers each file it has open for writing again; if it can't, because the file was renamed or deleted, or another machine opened it in the meantime, the next save goes to a **Conflicted copy** too. Changes left uncommitted when the client stopped, such as after `kill -9`, are saved at the next mount as a **Recovered copy** beside the file, named `<name> (<host>'s unsaved changes <YYYY-MM-DD HHMMSS>).<ext>`; the file itself keeps its last complete save (ADR 0014).

On Linux, `chmod` sets or clears the Windows read-only attribute from the owner's write bit, and ignores other bits and folders. `chown` to another user, links, device nodes, FIFOs and extended attributes are refused, as Volume names follow Windows rules (ADR 0011).

## Files FlareFS isn't suited for

FlareFS is built for documents. Some large files that applications rewrite in place work correctly, but slowly. Each close or `fsync` **Commits** the whole file, and until #89 the client reads and hashes all of it every time, even after a small change. Use them from one machine at a time (ADR 0009):

- **Disk images** (VM disks and the like): here be dragons. Every flush re-reads the whole image, which can be tens of GiB. Keep them off a **Volume**.
- **Databases used in place**, such as SQLite, Access, or MYOB and QuickBooks company files in single-user mode: they work from one machine, and a busy one commits often.
- **Large PST files**: they work, but each change to the PST commits all of it. Outlook's OST cache belongs on the local disk, not on a **Volume**.

## Checks

Run from `client/`, as CI's `client.yml` does:

```sh
gofmt -s -l .
go vet ./... && GOOS=windows go vet ./...
golangci-lint run --build-tags integration && GOOS=windows golangci-lint run --build-tags integration
go test -race ./...
CGO_ENABLED=0 go build ./... && CGO_ENABLED=0 GOOS=windows go build ./...
```

### Integration tests

`internal/integration` tests the client against the real server, behind a proxy that adds 60 ms of round-trip latency and cuts connections on demand. They mount the **Volume** from `wrangler dev`, with a token and state of their own, so they need Linux with FUSE (`fusermount3`) and the server's packages:

```sh
(cd ../server && npm ci)
go test -tags integration -count=1 -v ./internal/integration/
```

They cover two mounts seeing each other's changes, a `kill -9` mid-save, and a connection dropped mid-upload, both within `--reconnect-timeout` and past it. Without the `integration` tag, `go test ./...` stays off the network. CI runs them on Linux; on Windows they're manual for now.

## Generated code

`internal/gen` is generated from `../proto` by `buf.gen.yaml`, with `protoc-gen-go` from the `tool` directive in `go.mod`. Regenerate it with `npm run generate` in `../server`, which generates the server's code too, and commit the result.
