# Spikes S1 and S2: Durable Object latency and throughput

Throwaway spike for [#30](https://github.com/andrewheberle/flarefs/issues/30). Nothing outside this folder imports it. Terms in bold are in the repo's `GLOSSARY.md`.

**Finished on 2026-12-03.** The results are in `results/` and the write-up is in [`FINDINGS.md`](FINDINGS.md). The deployed Worker has been deleted, so the steps below only apply if you redeploy it.

- **S1:** round-trip time from where FlareFS will be used to the Worker, to a Durable Object over HTTP, and over a WebSocket, for several placements.
- **S2:** how much metadata work one Durable Object sustains with design review §4.2's schema, at 100k, 1M and 5M inodes.

## Parts

| Path | What it is |
|---|---|
| `worker/` | The Worker and its SQLite-backed Durable Object (`SpikeObject`), with tests that run on workerd. Deployed as `flarefs-spike`. |
| `tools/cmd/s1-latency` | S1's measuring tool. Go; runs anywhere. |
| `tools/cmd/s2-load` | S2's data generator driver and load generator. Go; runs anywhere. |

Every request to the Worker needs `Authorization: Bearer <SPIKE_TOKEN>`; without it the Worker answers `401` before touching a Durable Object. The tools read the token from the `SPIKE_TOKEN` environment variable.

### Worker routes

| Route | Spike | What it does |
|---|---|---|
| `GET /ping` | S1 | The Worker alone; reports the data centre (`colo`) that answered. |
| `GET /s1/ping?hint=H` | S1 | Worker plus the Durable Object `s1:H`, over RPC. |
| `GET /s1/ws?hint=H` | S1 | WebSocket echo through `s1:H` (the hibernation API). |
| `GET /s1/where?hint=H` | S1 | Where `s1:H` runs (`colo`, `loc`), from Cloudflare's trace endpoint. |
| `POST /s2/seed?vol=V&total=N&from=F&count=C` | S2 | Generates inodes F..F+C−1 of an N-inode Volume in `s2:V`. Repeating a batch is harmless. |
| `POST /s2/op/OP?vol=V` | S2 | One operation on a random target: `noop`, `lookup`, `getattr`, `readdir`, `readdir_big`, `register`, `release`, `create`, `rename`, `delete`, `commit`. |
| `GET /s2/stats?vol=V[&counts=1]` | S2 | Per-operation counts and rows read and written since the object started, `databaseSize`, and (with `counts=1`) rows per table. |
| `POST /s2/reset?vol=V` | S2 | Deletes everything in `s2:V`. |

`hint` is a Durable Object location hint (`none`, `oc`, `apac`, …). A Durable Object stays where it's first created, so the hint only matters on first use: always pass the same one for a given object.

An overloaded Durable Object surfaces as HTTP `503` with `"overloaded": true`.

### How S2 measures

Time spent inside a deployed Durable Object can't be read from its clock: Workers freeze `Date.now()` during synchronous work, and SQLite calls are synchronous. So:

- **Service time** (`s2-load profile`): each operation's latency minus a no-op's, both at concurrency 1 and interleaved, so the network cancels out.
- **Capacity** (`s2-load run`): operations per second with the mix as concurrency doubles from 1 to 256, until more than 1% of calls are overloaded.
- **Cost:** rows read and written per operation, from the SQL cursors (Cloudflare's billing measure).

### Test data

Generated from the inode number alone (`worker/src/generator.ts`), so every Volume of a given size is identical:
- about 5% folders, about 20 entries per folder, at most 8 levels deep;
- names of 10–40 characters, some non-ASCII;
- three folders of about 5,000 entries (`readdir_big`);
- files of mostly 4 KB–900 KB, one in ten up to 21 MB, with an extent row per ~1 MiB chunk.

## Develop and test locally

Needs Node 22 and Go 1.24 or later.

```sh
cd worker
npm ci                       # .npmrc sets legacy-peer-deps, which the test pool needs
npx wrangler types && npx tsc -p .
npx vitest run               # the Worker and Durable Object on workerd, with real SQLite

echo 'SPIKE_TOKEN=local-token' > .dev.vars
npx wrangler dev --port 8787  # the whole thing, locally

cd ../tools
go build -o bin/ ./cmd/...
SPIKE_TOKEN=local-token bin/s1-latency -url http://127.0.0.1:8787 -label local -samples 20
SPIKE_TOKEN=local-token bin/s2-load seed -url http://127.0.0.1:8787 -vol local -total 20000
```

The **S1/S2 spike** workflow runs the tests and a short run of both tools against `wrangler dev` on every change here.

## Running the spikes (from a Claude Code session on your laptop)

These are the steps for tickets #32 to #35. Build the tools first: `cd tools && go build -o bin/ ./cmd/...`.

### 1. Account and deploy (#32)

1. In the Cloudflare dashboard, make sure the account is on **Workers Paid**. S2's 5M-inode Volume needs more than Workers Free's 1 GB per Durable Object.
2. Set a spending limit: *Billing › Spend Management*, a Durable Objects limit of, say, US$20.
3. Deploy and set the token:

   ```sh
   cd worker
   npm ci
   npx wrangler login
   npx wrangler deploy                    # prints https://flarefs-spike.<subdomain>.workers.dev
   openssl rand -hex 32                   # use this as the token
   npx wrangler secret put SPIKE_TOKEN
   ```

4. Check it, using the URL `wrangler deploy` printed:

   ```sh
   export SPIKE_URL=https://flarefs-spike.<subdomain>.workers.dev
   export SPIKE_TOKEN=<the token>
   curl -s -o /dev/null -w '%{http_code}\n' $SPIKE_URL/ping     # 401
   ../tools/bin/s1-latency -url $SPIKE_URL -label smoke -samples 5
   ```

### 2. S1: latency from each location (#33)

Run this at each place you'll use FlareFS (home, the office, and optionally a phone hotspot), with a different `-label` each time:

```sh
tools/bin/s1-latency -url $SPIKE_URL -label home -out results/
```

It takes a minute or two. It prints a table, and writes every sample and a summary to `results/s1-<label>-<time>[-summary].csv`.

- **The first location to run creates the `none` (no hint) Durable Object, near itself.** Later locations reach that same object. So run first from where you'll mostly use FlareFS.
- Compare `do-http` and `do-ws` across `none`, `oc` and `apac`; `DO colo` shows where each one actually lives.
- Choose the placement for S2 and the design, and record it on #33 with the reasoning, alongside S3's 60 ms assumption.

### 3. S2: throughput (#34)

Use S1's chosen hint (`oc` below) for every command on a Volume. Each size is its own Volume:

```sh
H=oc
for v in 100k:100000 1m:1000000 5m:5000000; do
  name=${v%%:*}; total=${v##*:}
  tools/bin/s2-load seed    -url $SPIKE_URL -vol $name -hint $H -total $total
  tools/bin/s2-load stats   -url $SPIKE_URL -vol $name -hint $H -counts
  tools/bin/s2-load profile -url $SPIKE_URL -vol $name -hint $H -out results/
  tools/bin/s2-load run     -url $SPIKE_URL -vol $name -hint $H -out results/
done
```

- **Seeding** prints progress every few seconds. The 5M Volume takes a while. If it's interrupted, rerun with the `-from` value it last printed.
- **`profile`** gives service time and rows per operation, including `readdir_big` (the ~5,000-entry folders).
- **`run`** ramps from 1 to 256 concurrent requests, 20 s per step, and stops once more than 1% are overloaded. Change the mix with `-mix` (the default is #30's).
- Commit `results/` and summarise on #34.

### 4. Findings and teardown (#35)

Write `FINDINGS.md` here from the results, update the design review, then remove the deployment:

```sh
cd worker
npx wrangler delete           # the Worker and its Durable Objects, with their data
```

Then check the spending limit, and remove it if you no longer need it.
