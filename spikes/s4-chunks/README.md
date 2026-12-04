# Spike S4: chunk transport and deduplication

Throwaway spike for [#75](https://github.com/andrewheberle/flarefs/issues/75), to pick FastCDC's target chunk size. Nothing outside this folder imports it. Terms in bold are in the repo's `GLOSSARY.md`, and the write-up is in [`FINDINGS.md`](FINDINGS.md).

| Path | What it is |
|---|---|
| `cmd/s4` | The measuring tool, in Go: `s4 transport` and `s4 dedup`. |
| `sqlite-versions.py` | Writes saved versions of a generated SQLite database, the stand-in for single-user databases. Python's standard library only. |
| `commit-probe.ts` | Commits, reads back and asks `MissingChunks` about N extents, to find the largest a deployed **Volume** takes. From #75. |
| `dns-override.mjs` | A Node preload that resolves names through `S4_DNS`, for a machine whose resolver doesn't yet know the Worker's name. |
| `results/` | The raw results, and `stream-switch.patch`, the temporary streamed upload the Worker ran for the comparison. |

## Build

Needs Go 1.26 or later. `s4` runs on Linux, macOS and Windows.

```sh
go build -o s4 ./cmd/s4              # or GOOS=windows go build -o s4.exe ./cmd/s4
```

## Transport

`s4 transport` uploads random chunks to a FlareFS Worker and reads them back, at each chunk size and number of requests in flight. For each, it reports the latency of each request (p50, p90, p99) and the throughput of the whole batch, for four operations:

- `put-new`: chunks the **Volume** doesn't have (`201`);
- `put-existing`: the same chunks again (`200`);
- `get-first`: the first download, from R2 (`X-FlareFS-Cache: miss`);
- `get-again`: the second, from the edge cache (`hit`).

```sh
./s4 transport -url https://flarefs.example.com -volume s4 -token-file ~/.config/flarefs/token \
  -label home -out results.jsonl
```

The defaults are 256K, 1M and 4M chunks, 1, 4, 8 and 16 in flight, and 32 chunks for each, which uploads about 670 MiB. It uses Go's default HTTP client, with HTTP/2 over one connection, as the FlareFS client does. `-dns 1.1.1.1` resolves the name through that server, for a machine whose resolver still caches a miss from before the deploy. `-mode stream` asks the Worker for spike S4's temporary streamed upload, which only a build with that switch serves.

## Deduplication

`s4 dedup` chunks saved versions of one file, oldest first, with FastCDC (`fastcdc-v1.0.0`) at each average. It reports what each save would upload: its chunks that no earlier version has, as `MissingChunks` would answer. The minimum is a quarter of the average and the maximum four times it, capped at the server's 4 MiB, so averages are powers of two below 4M. It prints only the `-label` and version numbers, never file names or content.

```sh
./s4 dedup -label word-a -out results.jsonl report-v0.docx report-v1.docx report-v2.docx
```

To get the versions of a Word or Excel file, copy it after each save. For a PST, copy it with Outlook closed, before and after receiving mail.

The database stand-in writes 300 MiB versions by default:

```sh
python3 sqlite-versions.py /tmp/sqlite-recent --pattern recent       # edits to recent records
python3 sqlite-versions.py /tmp/sqlite-scattered --pattern scattered # edits anywhere
./s4 dedup -label sqlite-recent /tmp/sqlite-recent/v*.db
```

## Commit size

```sh
npm ci
(cd ../../server && npm ci)
npm run build-probe
BASE=https://flarefs.example.com VOLUME=s4 TOKEN=... node dist/commit-probe.mjs 400000
BASE=... VOLUME=... TOKEN=... node dist/commit-probe.mjs 400000 missing
```

The generated protobuf code uses TypeScript enums, which Node's type stripping can't run, so `build-probe` bundles the probe with the esbuild the server installs.

It uploads one 1 MiB chunk, commits N extents of it to a new file, reads them back and deletes the file. A server refuses more than `MAX_EXTENTS`, so testing above it needs a build with that raised. Add `--import ./dns-override.mjs` before the script, with `S4_DNS=1.1.1.1` to resolve through that server.

## Checks

`.github/workflows/s4-spike.yml` runs `gofmt`, `go vet` and `go test`, deduplicates a small generated database, and runs a short transport and the Commit probe against the server under `wrangler dev`.
