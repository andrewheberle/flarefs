# FlareFS client

The Go client that mounts a **Volume**: go-fuse on Linux, and WinFsp's native API through go-winfsp on Windows (design review §4.5). Terms in bold are in the repo's `GLOSSARY.md`.

> **Status:** a scaffold. `flarefs mount` checks its arguments, opens a **Session** with the server and stops; mounting arrives through Phase 2's milestone 3 ([#64](https://github.com/andrewheberle/flarefs/issues/64)).

## Build and run

The `toolchain` line in `go.mod` names the Go that CI and releases use (ADR 0008); with `GOTOOLCHAIN=auto`, the default, `go` fetches it. The client is built without cgo.

```sh
CGO_ENABLED=0 go build -o flarefs ./cmd/flarefs
FLAREFS_TOKEN=<token> ./flarefs mount http://127.0.0.1:8787 <volume-id> <mountpoint>
```

The token is the server's `FLAREFS_TOKEN` (see `../server/README.md`). Give it in the `FLAREFS_TOKEN` environment variable or with `--token-file`, never as a flag's value. Other flags: `--cache-dir` (default: `flarefs` under the user cache directory), `--log-level` and `--reconnect-timeout` (default 30 s). `flarefs mount --help` lists them.

## Checks

Run from `client/`, as CI's `client.yml` does:

```sh
gofmt -s -l .
go vet ./... && GOOS=windows go vet ./...
golangci-lint run && GOOS=windows golangci-lint run
go test -race ./...
CGO_ENABLED=0 go build ./... && CGO_ENABLED=0 GOOS=windows go build ./...
```

## Generated code

`internal/gen` is generated from `../proto` by `buf.gen.yaml`, with `protoc-gen-go` from the `tool` directive in `go.mod`. Regenerate it with `npm run generate` in `../server`, which generates the server's code too, and commit the result.
