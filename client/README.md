# FlareFS client

The Go client that mounts a **Volume**: go-fuse on Linux, and WinFsp's native API through go-winfsp on Windows (design review §4.5). Terms in bold are in the repo's `GLOSSARY.md`.

To install it, sign in and mount a **Volume**, follow [docs/using.md](../docs/using.md). This README is for working on the client.

> **Status:** beta, released as 0.x pre-releases (the repo's `README.md`). On Linux, `flarefs mount` mounts a **Volume**: names, attributes, listings and file content, with changes from other machines showing within about a second. Creating, renaming and removing files and folders, writing and truncating them, `touch` and `chmod -w` work. On Windows, it mounts a **Volume** at a drive letter with WinFsp, with **Share modes** enforced across machines and checked against NTFS in CI. Its chunk cache and **Working copies** are sealed with the **Device**'s cache key.

## Build and run

Releases carry built binaries and Linux packages (the repo's `README.md`, "Installing"); GoReleaser builds them from `.goreleaser.yaml`, and `goreleaser release --snapshot --clean --skip=sign` builds the same locally into `dist/`. That also builds the container image (`Dockerfile`, ADR 0045), which needs Docker with buildx, and `packaging/linux/check-image.sh ghcr.io/andrewheberle/flarefs <version>` checks that it runs. `packaging/linux/check-packages.sh dist` checks that its `.deb` and `.rpm` carry the systemd units from `contrib/systemd`, installing and removing the `.deb`, so run it in a container. CI runs it on the snapshot, where it also runs the backup units, which needs systemd running. Don't start systemd in a `--privileged` container for that: it takes over the host's consoles and ends its desktop session. The `toolchain` line in `go.mod` names the Go that CI and releases use (ADR 0008); with `GOTOOLCHAIN=auto`, the default, `go` fetches it. The client is built without cgo.

```sh
CGO_ENABLED=0 go build -o flarefs ./cmd/flarefs
FLAREFS_SERVICE_KEY=<key> ./flarefs mount http://127.0.0.1:8787 dev <mountpoint>   # against a local wrangler dev
# against a server with signing in on: sign in once, which makes it the default
./flarefs login <server-url>
./flarefs mount <volume-id> <mountpoint>
```

Locally, signing in is off unless the server sets `FLAREFS_OIDC`, so the client mounts with the key of the dev **Service account**, which `../server/README.md` issues. [docs/using.md](../docs/using.md) covers the commands and options.

## How the client works

- **Sessions.** A mount opens a **Session** over a WebSocket and sends `Hello` with this **Device**'s ID, a random ID kept in `device-id` in `~/.local/state/flarefs` (or `$XDG_STATE_HOME/flarefs`, if that's an absolute path), or `%LocalAppData%\flarefs\state` on Windows. It's made the first time a command needs it, and is the same whatever `--cache-dir` a mount has, so one `flarefs login` serves every mount of a server. Earlier versions kept it in the cache folder: one in the default cache folder is copied from there the first time, and one in any other is ignored (#597). The server answers with this **Device**'s cache key for the **Volume** (ADR 0024), which the client holds only in memory. A server from before then sends no key, and the client refuses to mount, saying the server needs upgrading.
- **Signing in.** `flarefs login` finds the server's OAuth server through `/v1/login` and `/.well-known/oauth-authorization-server`, signs in with the authorization code flow and PKCE, and takes the code back on a loopback address, `127.0.0.1` on a random port (ADRs 0031 and 0034). The **Grant** is bound to the **Device** ID it sends. The tokens are stored in Windows Credential Manager, which limits a credential to 2,560 bytes, or in `credentials.json`, mode 600, which the client refuses to read if other users can. A mount renews the access token 5 minutes before it expires and on a 401, and stores the rotated refresh token before using the new access token. It stores each renewal only in place of the credential it renewed, under a lock file in the config folder (`credentials.json.lock`, or `credentials.lock` on Windows) that `login` and `logout` also take, so a renewal never overwrites a newer sign-in or brings back one `logout` removed. Mounts of one server on a **Device** share its sign-in, and one takes up a renewal another has stored. If the server can't be reached to renew, the old token is used while it lasts. `logout` revokes the sign-in (RFC 7009). The shared token the server once took is no longer read: a mount that finds one an earlier version stored says to run `flarefs login` (#338).
- **Service keys.** `mount` and `history` take a **Service account**'s key from `--service-key-file` or `FLAREFS_SERVICE_KEY` before any other credential (ADR 0036, [docs/using.md](../docs/using.md#scripts-ci-and-servers-a-service-key)). The client checks the key's form, `flarefs_sa_<device ID>_<secret>`, before calling the server, and its errors never quote it. The key names its account's **Device**, which the `Hello` sends in place of the one in `device-id`, which a command with a key neither reads nor makes. The default `--cache-dir` is then `service/<device ID>` under the usual one, as the **Device**'s caches are sealed with its own key, and a `cache-dir` from the config file, which is a person's, is ignored. A key can't be renewed, so a 401 ends `mount` or `history` with status 77 (`EX_NOPERM`), which a service manager can be told not to restart.
- **Starting.** A mount waits for the server for up to `--reconnect-timeout` if it can't reach it, or gets a 5xx or 429, logging once that it's waiting. A refused token (401) renews a stored sign-in and tries once more. A token still refused, a sign-in the server won't renew, a refused service key, refused access (403) or an unknown **Volume** (404) fails at once, saying which.
- **Renewing the sign-in.** A **Session** renews its sign-in in place (ADR 0041), rather than reconnecting when its token expires. Before each call, the client asks its token source for the token, which renews it 5 minutes before it expires. If that isn't the token the **Session** last sent, it sends `Renew` with it just ahead of the call, without waiting for the reply, so no **Handle** is registered again. An idle mount sends nothing. A call the server refuses with `CODE_SIGN_IN_EXPIRED` wasn't applied, so the client renews, with a refreshed token if it already sent the one it has, and sends the call once more. A service key can't be refreshed, so a mount with one has nothing to renew with once the server says its key has expired: the **Session** ends, and the mount exits with status 77, as for a refused key. Issue a new key before the old one expires ([docs/operating.md](../docs/operating.md#service-accounts)). A `RenewResult` with `caches_stale` clears the caches, as a reconnect does. A renewal that fails for a reason that may pass, such as the network, fails only that call, as a lost connection does, and the next call tries again. A `Release` still goes out while the client can't renew, as the server answers it on an expired **Session**, so a closed file isn't left locked. A message sent without waiting for its reply, a `Release` or a change of only a file's times, isn't sent again after a `CODE_SIGN_IN_EXPIRED` refusal, as a later change of the same times may have landed meanwhile: the client renews, and a change of times caught then is lost. One the OAuth server refuses ends the **Session**, closing its WebSocket with code 1000 so the server releases its **Handles** at once. `flarefs_session_renewals_total{result}` counts renewals: `ok`, `refused`, or `expired` for a call refused and sent again.
- **Reconnecting.** The client pings the server every 5 s, and at once when a call has waited 2 s for its reply, and drops a connection whose ping isn't answered within 5 s. Calls wait for the reconnect for up to `--reconnect-timeout`, counted from the drop. The calls that only read (`lookup`, `read_dir`, `get_extents`, `missing_chunks` and `list_generations`) whose connection drops before their reply are sent again on the new connection. Calls that change something fail instead, since the server may have applied them, and a save keeps its changes in the **Working copy** and retries. Chunk transfers go over HTTP: a request that fails to connect, or gets a 429 or 5xx, or is cut off partway through a download, is tried again for up to `--reconnect-timeout`. One that sends and receives nothing for 30 s is cancelled as stalled, with a warning in the log, and tried again on a new connection, even if `--reconnect-timeout` has passed by then. If a transfer stalls a second time it fails, after about 60 s, and a save keeps its changes in the **Working copy**. Meanwhile, the metadata cache keeps answering what it can, possibly stale, until the reconnect clears it. The server keeps a dropped **Session**'s **Handles** for 90 s (ADR 0040), so the reconnect's `Hello` resumes it, with the secret the last `HelloResult` gave, held only in memory, and the server **Handles** the client still holds: those registered, and not closed, released at Cleanup or lost. A resumed **Session** keeps its ID and those **Handles**, so nothing is registered again but a **Handle** the resume didn't list, as one an earlier reconnect hadn't registered yet, or one whose `Open` was under way across the reconnect. A Release at Cleanup that couldn't be sent while the connection was down is tried again every 2 s until it reaches the server or the **Session** ends, as a resume can still keep the **Handle** after `--reconnect-timeout`. A client holding more than 100,000 **Handles** doesn't resume, as the server would refuse it, and registers them again. At unmount, the client closes a connected **Session**'s WebSocket with code 1000, so the server releases its **Handles** at once. Unmounting while the connection is down sends nothing, so the server keeps them for the rest of the 90 s.
- **Rollbacks.** Each `HelloResult` gives the **Volume**'s **Incarnation** (ADR 0027). The client keeps the last one it saw in `volumes/<volume-id>/incarnation` under `--cache-dir`, and the first it sees is only remembered. When another arrives, the **Volume** was rolled back, so everything known by ID is dropped, as the server gives the IDs out again: the metadata and extent caches, the **Handles**, and the belief that the **Volume** has each cached chunk, though the chunks' content stays cached. A call still waiting for the reconnect is never sent. Opens from before fail with `ESTALE` on Linux and `STATUS_FILE_INVALID` on Windows until the file is opened again, except a file open only for reading the server's content on Linux. So does anything else the kernel asks by an ID from before: the IDs the adapters are given carry the number of **Rollbacks** the mount has seen in their top bits, which also changes the inode numbers programs see. New **Working copies** go in a folder of their own, `work/<volume-id>/incarnation-<random>/`, as a new file can have the ID of one whose changes are still to be recovered. The old ones with unsaved changes are saved as **Recovered copies** by path, in the background, trying again every 2 s while the connection is down. One that can't be saved is kept for the next mount, which looks in those folders too and removes each once it's empty. A client from before Incarnations doesn't look in them, so recover what they hold before going back to one.
- **Windows caching.** WinFsp caches each file's and folder's metadata, listings and security for up to a second, but not file content. A change from another machine drops what's cached as its change notification arrives, which also refreshes Explorer.
- **The chunk cache.** File content is cached in `volumes/<volume-id>/sealed/` under `--cache-dir`, one cache per **Volume**, since a chunk held by one says nothing about another (ADR 0018). Each chunk is sealed with AES-256-GCM under a key derived from the **Device**'s cache key, and named by an HMAC of its SHA-256. A chunk whose file is missing or doesn't open is fetched again, logged as a warning and counted in `flarefs_chunk_cache_dropped_total`, and a **Commit** skips uploading a chunk already in the cache (#136). The first mount of a version that seals the cache removes the plaintext `volumes/<volume-id>/chunks/`, and the first with caches per **Volume** removes the old shared `chunks/` directly under `--cache-dir`, each logging how much it held.
- **One mount per Volume and cache folder.** A mount locks `volumes/<volume-id>/lock` under `--cache-dir` for as long as it runs, before it opens the chunk cache or the **Working copies**, and fails to start if another mount holds it (#570). Otherwise it would take the other's open **Working copies** for a crash's leftovers. The system releases the lock when the process ends, however it ends, so a crash leaves nothing to clean up. The lock is per **Volume**, so mounts of different **Volumes** share a cache folder. Versions from before the lock don't take it.
- **Working copies and Commits.** A file being written goes to a **Working copy** in `work/<volume-id>/` under `--cache-dir`, shared by every open of it on this machine. Each close (FUSE flush, or on Windows the cleanup of an open's last handle) and `fsync` of a changed file is a **Commit**. So is the last unmapping of a file written through a mapping after its close, at FUSE release or WinFsp's Close (ADR 0047). On Windows the client opens the file again for that one, as it released its **Handle** at the close, and if the server refuses, the writes go to a **Conflicted copy**. Windows can put that Close off for as long as it keeps the file cached, so the client prompts it, 0.5 s after the close and then up to 30 s apart, by naming the file to WinFsp's driver in a notification that reports no change. For a **Commit**, the client cuts the **Working copy** into chunks of about 256 KiB with FastCDC (ADR 0016), uploads those the **Volume** lacks, and commits the list. After a reconnect that doesn't resume its **Session**, as past the 90 s, the client registers each file it has open again, and a file it can't register saves to a **Conflicted copy**: another **Session** may have opened it for writing meanwhile, which refuses the registration (ADR 0043). An open for writing refused with a **Sharing violation** logs who holds the file, with the **Principal** and machine from `ListHolders`, at most once a minute per file. The open is refused without waiting for that lookup (#472). A save that goes to a **Conflicted copy** fails, with `EIO` on Linux and `STATUS_UNEXPECTED_NETWORK_ERROR` on Windows, and so do later reads and writes through the open file until it's opened again. On Windows that reaches a program only at a flush or its next read or write: WinFsp's Cleanup, where a close commits, can't return an error, so the client only logs it. So does an open for writing whose file another **Session** has changed since it was opened, learned from that **Session**'s push, a newer **Generation** at the first write, or the reconnect (#434). On Linux, the **Working copy** of a file this machine deletes or replaces while it's open still reads and writes, but is never committed or recovered. A **Working copy** of a file that had content is sparse (ADR 0038): the first write copies none of it, and blocks never written read from the file's chunks, through the chunk cache, by the extents saved beside the copy as `<id>.base`. Leftovers from a client that stopped are saved at the next mount as a **Recovered copy** (ADR 0014). A **Working copy**, its snapshot while a **Commit** reads it, its state file, which holds the file's path, and its base, which holds the extents of the file's content, are sealed with keys derived from the **Device**'s cache key: the content in 4 KiB blocks under AES-256-GCM, each sealed again at every write, with a key of its own per file, and the state and base whole. Leftovers are opened only once the first `Hello` has given the key. One left by a version from before sealing is sealed in place, then recovered as before. One that can't be read is kept unread, with a warning, and tried again at each mount, or set aside as `kept-<id>-<time>` if its file is written meanwhile.

## Checks

Run from `client/`, as CI's `client.yml` does:

```sh
gofmt -s -l .
go vet ./... && GOOS=windows go vet ./...
golangci-lint run --build-tags integration,bench,posix && GOOS=windows golangci-lint run --build-tags integration,bench,posix
go test -race ./...
CGO_ENABLED=0 go build ./... && CGO_ENABLED=0 GOOS=windows go build ./...
```

### Integration tests

`internal/integration` tests the client against the real server. They mount the **Volume** from `wrangler dev`, with a token and state of their own, so they need the server's packages, and FUSE (`fusermount3`) on Linux or [WinFsp](https://winfsp.dev) on Windows:

```sh
(cd ../server && npm ci)
go test -tags integration -count=1 -v ./internal/integration/
```

They mount through a proxy that shapes traffic as S1 and S4 measured it from Perth, and cuts connections on demand. Each chunk request pays its own fixed cost, and reaches the server only once that cost, less the one way its response takes back, has passed, so a **Commit** held for its chunks lands when it would over the network. Every connection shares one bandwidth limit each way, the Session's messages get S1's latency, and a download of a chunk already created by an upload or downloaded within a test, or a run of a scenario, costs what the edge cache does. `FLAREFS_PROXY_PROFILE` picks the figures: `common` (from home, the default and what CI runs), `limited` (from the office, with a 1 MiB/s uplink) or `fixed` (60 ms round trips for everything and no bandwidth limit, as before #395). Any of the profile's figures can be replaced: `FLAREFS_PROXY_RTT` for the Session's round trip, `FLAREFS_PROXY_PUT_COST`, `FLAREFS_PROXY_GET_COST` and `FLAREFS_PROXY_CACHED_COST` for the fixed cost of an upload, a download from R2 and one the edge cache answers (Go durations such as `60ms`), and `FLAREFS_PROXY_UPLINK` and `FLAREFS_PROXY_DOWNLINK` in MiB/s (`0` is unlimited). Overriding a figure keeps its p99's ratio to its median. The harness logs the figures it uses, and the scenario suite's results name the profile "with overrides".

The integration tests run with jitter: each delay is drawn from a log-normal distribution fitted to the profile's measured median and p99, so connections overtake each other as they would on a real network. The seed is random unless `FLAREFS_PROXY_SEED` sets it, and the harness logs it. When a test fails, the harness prints the profile, the seed and the command that replays them. A failure under jitter is a finding, to be fixed with a test that fails without the fix, not a flake to re-run. Goroutine scheduling still varies, so a replay reproduces the delays but not always the exact ordering. The scenario suite runs without jitter, so its times stay comparable.

The tests cover two mounts seeing each other's changes, a crash mid-save, and a connection dropped mid-upload, both within `--reconnect-timeout` and past it, riding out a stall of all traffic with cached answers and a lookup that waits for the reconnect, that `--trace-file` traces a save, that a save shows in the metrics `--metrics-addr` serves, and, on Linux, that a drop shorter than the **Session**'s grace keeps a file locked and resumes the **Session**, that one longer releases it and registers it again, and that a **Session** renews its sign-in in place across two expiries, against a `wrangler dev` of its own whose access tokens last 60 s (`FLAREFS_ACCESS_TOKEN_TTL`), so the other tests keep tokens that last an hour. The harness's server keeps a dropped **Session**'s **Handles** for 15 s (`FLAREFS_SESSION_GRACE`) rather than 90 s, so tests of a drop past the grace don't wait that long. Past the timeout, Linux reports the failed save at close, as EIO. On Windows a close can't fail, so it shows only at `FlushFileBuffers`, as `ERROR_UNEXP_NET_ERR`; either way the changes stay in the **Working copy** for the next save.

On Windows they also mount the **Volume** twice, on free drive letters and without the proxy, and compare what Windows does across the two **Sessions** with the same calls on a local NTFS folder:

- 12,288 pairs of opens: every access × **Share mode** of the first, and every access × **Share mode** × open, overwrite or supersede of the second;
- with a file held open with every access × **Share mode**: renaming a file onto it, renaming its folder, and marking it **Delete pending**;
- `DeleteFileW` while the file is open elsewhere.

The deviations ADR 0006 and ADR 0007 document are allowed and logged by case: an open that only reads and shares everything, or has no data access, skips the server, so it neither refuses nor is refused by another **Session**'s open, and blocks no rename or delete there; and `DeleteFileW` leaves the file **Delete pending** where NTFS removes the name at once. Any other difference fails.

They also mount the **Volume** twice with WinFsp caching metadata for a minute, through `--file-info-timeout`, a hidden flag for tests. They check that the cache is on, and that a change through one mount is seen through the other as soon as its change notification arrives. Two more mounts check that dotfiles show as hidden, can still be overwritten, and stop being hidden when they're renamed.

Without the `integration` tag, `go test ./...` stays off the network. CI runs them on Linux and Windows, where the share checks run as a job of their own. A Linux mount and a Windows mount of one **Volume** at once is tested by hand, with [`docs/manual-tests/linux-and-windows.md`](../docs/manual-tests/linux-and-windows.md).

### Scenario suite

`internal/scenario` replays recorded file system calls that stand for user actions, such as creating, renaming and deleting a file, or saving a document another **Session** has open (#162). Its format and scenarios are in [`internal/scenario/scenarios`](internal/scenario/scenarios/README.md). With the `bench` tag as well, the integration harness runs each scenario against mounts through the proxy, one per **Session**, and reports for each action:
- its server calls by kind, and its chunk uploads and downloads, from each mount's metrics;
- its median and p90 time.

```sh
go test -tags integration,bench -count=1 -v -run TestScenarios ./internal/integration/
```

Each scenario's counts are checked against the budget committed beside it. On Linux and Windows a difference either way fails, so a change that adds or removes server calls updates the budget in the same PR, and the diff shows it. Times are reported, never checked. A scenario also fails if any of its mounts tried a chunk request again, as the counts cover only transfers that finished, so a stall would pass as a slow run.

- `FLAREFS_BENCH_UPDATE=1` writes the budgets for the platform from the run, instead of checking them.
- `FLAREFS_BENCH_REPEAT` changes how many times each scenario runs.
- `FLAREFS_BENCH_RESULTS` names a file to write the results to as JSON. CI keeps it as an artifact.
- `-run TestScenarios/NAME` runs one scenario.

#### Times over time

CI judges each action's time against its last 10 runs on `main` (#576). It's slower when more than 5% above the slowest of them, and faster when more than 5% below the fastest, so one slow run on `main` doesn't hide a change and one fast run doesn't invent one. An action with fewer runs on `main` is judged against the last of them: changed when 1.2 times slower or faster. An action with none is listed as new. The report never fails a check; the budgets do that for the counts.

An action whose time moved more than 10% from one of those runs on `main` to the next 3 times or more is too noisy to judge. It's marked noisy in the full table and never flagged, however far its time moves. The noise is measured per platform from `main`'s runs, so an action that settles is judged again, and the run's own move from `main`'s last time doesn't count, as a change makes one. A step to a new level is one jump, and a single slow run two, so neither makes an action noisy alone. On Windows, `write-large-file-warm/fill` and `write-large-file/flush-middle` are noisy for now (#581).

- The job summary of `scenarios (compare)` starts with the actions that changed, slower then faster, biggest change first, beside `main`'s last time and its range. Every action follows, a collapsed table per platform.
- When an action changed, `scenarios (comment)` posts the same list as one comment on the pull request, and updates it on each run, to say so when a later run finds no change. It posts nothing on a pull request from a fork, whose token can't.
- Each run on `main` gets the same report in the summary of `scenarios (record)`, judged against the runs before it, and records its times on the `bench-data` branch, which the dashboard charts: <https://flarefs-bench.hebswebdesign.workers.dev/>.
- An action is judged by its median, named `SCENARIO/ACTION`. Renaming either starts a new line on the chart, and a new action in the report.
- A median under 5 ms counts as 5 ms: the cache answered the action, and the difference between 0.3 ms and 0.6 ms is noise.
- `bench-data` records each platform's times as one series, `scenarios-linux` or `scenarios-windows`. Until #582 they were `scenarios-PLATFORM-steady`, beside a set of actions marked noisy by hand.
- A run on `main` whose commit is older than the last one recorded, as when an older run finishes later, is judged but not recorded. A run with scenarios missing from its results, as when some failed, says which at the top of the report.
- A change to the proxy's delays moves every line, so the report on that pull request flags nearly every action, and the chart steps there.
- `go run ./cmd/flarefs-bench compare data.js DIR` writes the report for the `scenarios-linux.json` and `scenarios-windows.json` in `DIR`, against `bench-data`'s `public/data.js`. Its flags change the rule.

`go test ./internal/scenario/` also runs every scenario against a plain folder, so a scenario that records the wrong status fails there, on ext4 and NTFS.

#### Against a real mount

`flarefs-bench` runs the suite against mounts that are already running, such as a mount of production, for numbers on the real network. It isn't part of the `flarefs` command line. Each mount needs `--metrics-addr`, as the counts come from its metrics:

```sh
go run ./cmd/flarefs-bench -a /mnt/flarefs -a-metrics 127.0.0.1:9464 -results results.json
```

- It works in a new folder in the root of each mount, `flarefs-bench-` and the time unless `-folder` names one. It refuses a folder that already exists, and removes it at the end, even after a failure or Ctrl-C.
- Scenarios with two **Sessions** run only with a second mount of the same **Volume**, given by `-b` and `-b-metrics`. That mount needs its own `--cache-dir`.
- Cold-cache scenarios run only with `-restart`, a shell command that restarts every mount with an empty cache, such as a `systemctl --user restart` of the mount's unit. It must return once the old mounts have stopped, and each mount must serve metrics at the same address again.
- Differences from the budgets are reported, but don't fail the run, as a real **Volume** has other users and other latencies.
- `-run` picks scenarios by a regular expression, and `-repeat` sets the number of runs. The results file has the same format as CI's.

`flarefs-bench series` turns a results file into the JSON the comparison reads, so a run against a real mount can be compared or charted the same way. `flarefs-bench chart` draws a few actions from the dashboard's `data.js` as an SVG, one panel each on its own scale; each run on `main` redraws the two the README shows.

`flarefs-bench convert` turns a Process Monitor capture of Office into a scenario, with neutral names. The capture steps are in [`internal/scenario/scenarios`](internal/scenario/scenarios/README.md#capturing-an-office-action).

### POSIX checks

With the `posix` tag as well, the integration harness runs two tools against a mount on Linux, each in a folder of its own. Both skip when their tool isn't installed, and `FLAREFS_POSIX_RESULTS` names a folder to write their output to. CI runs them as the `posix` job, which reports but doesn't gate a merge.

`TestStressNG` runs [stress-ng](https://github.com/ColinIanKing/stress-ng) with the job in [`internal/integration/testdata/stress-ng.job`](internal/integration/testdata/stress-ng.job). Its stressors run many namespace, metadata and lock calls at once, with `--verify` on, which finds races and wrong errors that the integration tests' single calls miss. The test fails if stress-ng exits non-zero or logs a failure or an error. The job file lists the stressors left out and why: some wait on bugs it found, and some make calls FlareFS refuses by design. A second job, [`stress-ng-timed.job`](internal/integration/testdata/stress-ng-timed.job), runs `fstat` and `fpunch` for 10 s each, as they run to their timeout on any file system. It leaves `--verify` off, as `fpunch`'s check fails falsely without `fallocate`. Both jobs also run by hand against any mount, with `--temp-path` naming a folder in it, as their comments show. When stress-ng itself crashes in CI, the `posix` artifact holds its core dump and backtrace (`core.*`), which [`internal/integration/testdata/stress-ng-coredump.c`](internal/integration/testdata/stress-ng-coredump.c) makes possible.

`TestPjdfstest` runs [pjdfstest](https://github.com/saidsay-so/pjdfstest), the Rust rewrite, unprivileged, so the tests that need root are skipped. It runs only the groups that fit FlareFS, with [`internal/integration/testdata/pjdfstest.toml`](internal/integration/testdata/pjdfstest.toml), which lists every expected failure under its reason: a FlareFS design choice, or the issue of a bug. The test fails on a failure that isn't listed, and on a listed test that passes, so a fix takes its tests off the list. pjdfstest has no releases, so CI builds the commit `PJDFSTEST_COMMIT` pins in `client.yml`, and the test runs the binary `FLAREFS_PJDFSTEST` names, or `pjdfstest` on the `PATH`:

```sh
sudo apt-get install stress-ng libacl1-dev
git clone https://github.com/saidsay-so/pjdfstest /tmp/pjdfstest
git -C /tmp/pjdfstest checkout <PJDFSTEST_COMMIT>
cargo build --release --locked --manifest-path /tmp/pjdfstest/rust/Cargo.toml
FLAREFS_PJDFSTEST=/tmp/pjdfstest/rust/target/release/pjdfstest \
  go test -tags integration,posix -count=1 -v -run 'TestStressNG|TestPjdfstest' ./internal/integration/
```

On Windows, `TestWinfspTests` runs WinFsp's own winfsp-tests in `--external` mode, from a folder on a mount, with the mount's UNC prefix as `--share-prefix`. [`internal/integration/testdata/winfsp-tests.txt`](internal/integration/testdata/winfsp-tests.txt) lists the tests left out, each with its reason. The first failing test stops a run, so the test passes only when the run reaches `--- COMPLETE ---`. `FLAREFS_WINFSP_TESTS_EACH=1` runs every test, excluded or not, one at a time, which shows each one's result. WinFsp's installer doesn't include winfsp-tests, so take `winfsp-tests-VERSION.zip` from the WinFsp release you have installed, put `winfsp-x64.dll` beside the exe, and name it in `FLAREFS_WINFSP_TESTS`:

```sh
FLAREFS_WINFSP_TESTS='C:\winfsp-tests\winfsp-tests-x64.exe' go test -tags integration,posix -count=1 -v -run TestWinfspTests ./internal/integration/
```

CI runs it as the `posix (windows)` job, which also doesn't gate a merge.

### The Windows installer

`packaging/windows/` builds the MSI (ADR 0033) with wixl, from msitools 0.106 or later, from the amd64 `flarefs.exe` of a GoReleaser build, whose version resource GoReleaser's `before` hook makes with `go-winres`:

```sh
goreleaser build --snapshot --clean
packaging/windows/build-msi.sh 1.2.3 dist/flarefs_windows_amd64_v1/flarefs.exe flarefs.msi
```

The version must be the one stamped in the exe, the snapshot's version without its suffix, which the script checks. `go test ./packaging/windows/` checks the WiX source's GUIDs, the exe's version, and that it registers the WinFsp Launcher class as `contrib/windows/flarefs-launcher.ps1` does. Releases sign the exes as GoReleaser builds them, and the MSI after it's built, with `packaging/windows/sign.sh`, which signs only when `FLAREFS_SIGN=1` (`release.yml`). CI builds the MSI, unsigned, in the Debian container the release uses, then `packaging/windows/test-msi.ps1` installs it on Windows: refused without WinFsp, then installed, upgraded from the previous release's MSI when that has one, and uninstalled, checking the exe, the machine's `PATH` and the Launcher class each time.

## Generated code

`internal/gen` is generated from `../proto` by `buf.gen.yaml`, with `protoc-gen-go` from the `tool` directive in `go.mod`. Regenerate it with `npm run generate` in `../server`, which generates the server's and the web app's code too, and commit the result.
