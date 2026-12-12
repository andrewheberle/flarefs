# FlareFS client

The Go client that mounts a **Volume**: go-fuse on Linux, and WinFsp's native API through go-winfsp on Windows (design review §4.5). Terms in bold are in the repo's `GLOSSARY.md`.

> **Status:** an experimental prototype, released as 0.x pre-releases (the repo's `README.md`). On Linux, `flarefs mount` mounts a **Volume**: names, attributes, listings and file content, with changes from other machines showing within about a second. Creating, renaming and removing files and folders, writing and truncating them, `touch` and `chmod -w` work. On Windows, it mounts a **Volume** at a drive letter with WinFsp, with **Share modes** enforced across machines and checked against NTFS in CI. Its chunk cache and **Working copies** are sealed with the **Device**'s cache key.

## Build and run

Releases carry built binaries and Linux packages (the repo's `README.md`, "Installing"); GoReleaser builds them from `.goreleaser.yaml`, and `goreleaser release --snapshot --clean --skip=sign` builds the same locally into `dist/`. The `toolchain` line in `go.mod` names the Go that CI and releases use (ADR 0008); with `GOTOOLCHAIN=auto`, the default, `go` fetches it. The client is built without cgo.

```sh
CGO_ENABLED=0 go build -o flarefs ./cmd/flarefs
./flarefs login http://127.0.0.1:8787   # signs in in a browser
./flarefs mount <volume-id> <mountpoint>
```

On Linux it needs FUSE (`/dev/fuse` and `fusermount3`). It runs until Ctrl-C or `fusermount -u <mountpoint>`; Ctrl-C can't unmount while files on the **Volume** are in use. To keep a **Volume** mounted as a systemd user service, `contrib/systemd/` has an example unit, one instance per **Volume**, mounted on `~/FlareFS/<volume-id>` with the server and sign-in from `flarefs login` and other flags from the config file; it runs `/usr/bin/flarefs`, where the `.deb` and `.rpm` install it.

On Windows it needs [WinFsp](https://winfsp.dev) installed. The mountpoint is a free drive letter, such as `X:`, and the **Volume** shows there and as `\\flarefs\<volume-id>`. It runs until Ctrl-C, which unmounts it even while files are open. A process mounts one **Volume**; run the client again for another. To map **Volumes** with Windows' "Map network drive" instead, and have them mounted at each sign-in, `contrib/windows/` registers the client with the WinFsp Launcher (ADR 0032). The Launcher starts it as `flarefs mount \flarefs\<volume-id> X:`, from the remote name and the drive letter, with the server from the config file; such a mount logs to `logs\<volume-id>.log` under the cache folder unless `--log-file` is given, and writes a failure to start there too. Each mount on a machine needs its own UNC name, so a second mount of the same **Volume** takes `--unc-name <name>` to show as `\\flarefs\<name>` instead. WinFsp caches each file's and folder's metadata, listings and security for up to a second, but not file content; a change from another machine drops what's cached as its change notification arrives, which also refreshes Explorer.

The server's address is its native hostname, not the web hostname browsers use (`../server/README.md`, "Web access"), which takes only Cloudflare Access sign-ins. Sign in to it with `flarefs login`, below. Until the shared token goes (#338), the server's `FLAREFS_TOKEN` (see `../server/README.md`) works too: store it with `flarefs login --token`, or give it in the `FLAREFS_TOKEN` environment variable or with `--token-file`, never as a flag's value. Other flags: `--cache-dir` (default: `flarefs` under the user cache directory), `--cache-size` (the most file content kept on disk for each **Volume**, default `10Gi`), `--log-level`, `--reconnect-timeout` (default 30 s) and, on Windows, `--unc-name`. `flarefs mount --help` lists them. The log goes to standard error, or with `--log-file <path>` is appended to that file instead, in the same format and with the same file-name rules; at 10 MiB the file moves to `<path>.1`, replacing any older one, and a new one starts. A file it can't open fails the mount. `flarefs version` prints the build's version, commit and date, and the `mounted` log line names the version too.

`flarefs history <server-url> <volume-id> <path>` lists the earlier **Generations** the **Volume** keeps of the file at `<path>`, from the **Volume**'s root with `/` or `\` between names, newest first, with each one's size, written and superseded times, and the machine that committed it. History follows the file's name: a file that takes a name within 15 seconds of another leaving it, as an Office save does, inherits that file's history and lists its **Generations**, each as `<id>:<generation>`. A file that takes the name later starts a history of its own, and doesn't list the earlier one. `--restore <id>:<generation>` makes that **Generation** the file's next one, so the content it replaces joins the history and the restore can be undone. An empty file is never kept in history, so a restore over one can't be undone back to empty. A restore is refused while another **Session** has the file open with a **Share mode** that denies write. With `--beside` as well, it goes into a new file in the same folder, `<name> (restored <id>-<generation>)<extension>`, leaving the file as it is. No other **Session** can write, delete or replace the new file until the restore is done, and if the server refuses the restore, it's removed again. It takes the server address and token as `flarefs mount` does. History keeps every **Generation** for a day, then one an hour for 7 days, one a day for 30 and one a week for 180, and always the 10 newest; a deleted file's history goes 30 days after the delete (ADR 0022).

`flarefs history <server-url> <volume-id> --deleted <path-prefix>` lists the deleted files at or under that folder whose history is still kept, `/` for the whole **Volume**, newest first, each with its last ID, when it was deleted, and its newest kept **Generation**'s size and written time. A file counts as deleted once no file with a name has its history: a file renamed over another, as an Office save does, inherits the history, so the file it replaced isn't listed. A folder's files deleted with it are listed under the paths they had. `--restore <id>` as well restores that file's newest kept **Generation** to the path it had, recreating any folders that have gone, and is refused if the name is taken. The restored file gets the deleted file's history back, so `flarefs history` on its path then lists and restores its earlier **Generations**. With `--beside` too, it goes into a new file beside that path, `<name> (restored <id>-<generation>)<extension>`, and the history stays with the deleted file. Deletes made before this was released aren't recorded, so those files aren't listed, and their history goes 30 days after the newest **Generation** it keeps was superseded.

When it starts, the client waits for the server for up to `--reconnect-timeout` if it can't reach it, or gets a 5xx or 429, as at a sign-in or boot before the network is up, logging once that it's waiting; the **Volume** is mounted only once the **Session** opens. A refused token (401) renews a stored sign-in and tries once more; a token still refused, a sign-in the server won't renew, refused access (403) or an unknown **Volume** (404) fails at once, saying which.

The client pings the server every 5 s, and at once when a call has waited 2 s for its reply, and drops a connection whose ping isn't answered within 5 s, so a silent drop is noticed within about 10 s. It then reconnects, and calls wait for it for up to `--reconnect-timeout`, counted from the drop. The **Session**'s calls that only read (`lookup`, `read_dir`, `get_extents`, `missing_chunks` and `list_generations`) whose connection drops before their reply are sent again on the new connection. Chunk downloads and uploads go over HTTP rather than the **Session**: a request that fails to connect, or gets a 429 or 5xx, is tried again for up to `--reconnect-timeout`, but a download cut off partway through its body fails. Calls that change something fail instead, as EIO on Linux or `ERROR_UNEXP_NET_ERR` on Windows, since the server may have applied them; a save keeps its changes in the **Working copy** and retries. Meanwhile, what the metadata cache can answer, such as opens that only read and listings already made, keeps answering from it, possibly stale, until the reconnect clears it.

Tracing is off unless asked for. `--trace` exports OpenTelemetry traces over OTLP/HTTP, configured by the standard `OTEL_EXPORTER_OTLP_*` environment variables, and `--trace-file <path>` appends them to a file instead, as one JSON span a line (`-` writes them to standard output). Each file system call is a trace, with the server calls, chunk transfers and chunking it waits on as its spans; log lines made inside one carry its `trace_id`. Calls that finish within `--trace-min-duration` (default 5 ms) without touching the server are dropped, and the next trace kept counts them. Spans, log lines and the text of errors name a file only by its extension, as `*.docx`, unless `--trace-names` is given, which works with tracing off too (ADR 0024).

Prometheus metrics are served only when asked for: `--metrics-addr <host:port>` serves them at `--metrics-path` (default `/metrics`), without authentication, and the mount fails if it can't listen there. Use `127.0.0.1:<port>` unless the metrics should be reachable from other machines, as a bare `:<port>` listens on every interface. They cover how long file system calls, server calls, chunk transfers and **Commits** take, the chunk and metadata caches, the **Session**'s connection, **Working copies**, and the Go runtime and the process, with `flarefs_build_info` and `flarefs_mount_info` naming the build and the **Volume**. File names and IDs never appear in them. When tracing is on as well, duration histograms carry trace IDs as exemplars, under the label `trace_id`. `--metrics-exemplar-label` names another, to match what the Prometheus data source's exemplar links look for: Grafana Cloud's looks for `traceID`.

The client keeps a random device ID in `device-id` under `--cache-dir`, made at its first mount. It's sent at every `Hello`, and the server answers with this **Device**'s cache key for the **Volume** (ADR 0024), which the client holds only in memory and seals its caches with. A server from before then sends no key, and the client refuses to mount, saying the server needs upgrading. The ID isn't secret, but keep the file: removing it makes a new ID, with a new key that can't open what the old one sealed, and a sign-in from `flarefs login` works only for the **Device** it was made on.

File content is cached on disk under `--cache-dir` in `volumes/<volume-id>/sealed/`, so it survives restarts. Each chunk is sealed with AES-256-GCM under a key derived from the **Device**'s cache key, and named by an HMAC of its SHA-256 rather than by the hash (ADR 0024). The key comes from the **Volume** at each `Hello` and is held only in memory, so the cache can't be read without access to the **Volume**. A file that doesn't open is fetched again. The first mount of a version that seals the cache removes the **Volume**'s plaintext `volumes/<volume-id>/chunks/`, and logs how much it held. The chunks it needs are fetched again. Each **Volume** has its own cache, since a chunk held by one says nothing about another (ADR 0018), and a **Commit** skips uploading a chunk already in it (#136). The first mount of a version with caches per **Volume** removes the old `chunks/` directly under `--cache-dir`, shared by every **Volume**, and logs how much it held. The least recently read chunks go first when the cache is full.

A file being written goes to a **Working copy** in `work/<volume-id>/` under `--cache-dir`, shared by every open of it on this machine. Each close (FUSE flush, or on Windows the cleanup of an open's last handle) and `fsync` (`FlushFileBuffers` on Windows) of a changed file is a **Commit**: the client cuts the **Working copy** into chunks of about 256 KiB with FastCDC (ADR 0016), uploads those the **Volume** lacks, and commits the list. If another machine committed the file first, the changes go to a **Conflicted copy** named `<name> (<host>'s conflicted copy <YYYY-MM-DD HHMMSS>).<ext>` in the same folder, with a warning in the log. After a reconnect, the client registers each file it has open for writing again; if it can't, because the file was renamed or deleted, or another machine opened it in the meantime, the next save goes to a **Conflicted copy** too. Changes left uncommitted when the client stopped, such as after `kill -9`, are saved at the next mount as a **Recovered copy** beside the file, named `<name> (<host>'s unsaved changes <YYYY-MM-DD HHMMSS>).<ext>`; the file itself keeps its last complete save (ADR 0014). A **Working copy**, its snapshot while a **Commit** reads it, and its state file, which holds the file's path, are sealed with keys derived from the **Device**'s cache key (ADR 0024): the content in 4 KiB blocks under AES-256-GCM, each sealed again at every write, with a key of its own per file, and the state whole. Leftovers are opened only once the first `Hello` has given the key. One left by a version from before sealing is sealed in place, then recovered as before. One that can't be read is kept as it is, unread, with a warning in the log: one whose state is damaged or empty, or was sealed with another key than this **Device**'s, which is tried again at each mount in case the key comes back. If its file is written meanwhile, it's set aside first, as `kept-<id>-<time>` and `kept-<id>-<time>.json` in the same folder, which nothing reads again: to try one again, rename the pair back to `<id>` and `<id>.json`, if there are none by those names, while the client is stopped. A block a crash tore no longer opens, so it's recovered as zeros, or, if it was the last and was cut short, the Recovered copy ends before it, with a warning giving how many blocks were lost.

On Linux, `chmod` sets or clears the Windows read-only attribute from the owner's write bit, and ignores other bits and folders. `chown` to another user, links, device nodes, FIFOs and extended attributes are refused, as Volume names follow Windows rules (ADR 0011).

## Signing in and the config file

`flarefs login <server-url>` signs in to a server for this user, so mounts can start unattended, as from systemd or Windows' "Reconnect at sign-in" (ADR 0031). It finds the server's OAuth server through `/v1/login` and `/.well-known/oauth-authorization-server`, and opens the browser at its sign-in, which goes on to the identity provider the server names (ADR 0034). The authorization code comes back, with PKCE, to a loopback address, `127.0.0.1` on a random port, whose page says the sign-in is done. With no browser to open (on Linux, no `DISPLAY` or `WAYLAND_DISPLAY`), or with `--no-browser`, it prints the address to open in a browser elsewhere, and reads back the address that browser ends on, which may say it can't connect. When it does open a browser, it prints the address too, and takes the address pasted back the same way, in case no browser appeared. The sign-in belongs to this **Device**, whose ID it sends, and works only for mounts with the same `--cache-dir`: give `login` the mounts' `--cache-dir`, if they set one.

It stores the sign-in's access and refresh tokens: in Windows Credential Manager as a generic credential named `flarefs:<server-url>`, of this user on this machine, and elsewhere in `credentials.json`, mode 600, in the config folder below, which the client refuses to read if other users can. Anything stored for the server is replaced, and a sign-in must fit Credential Manager's 2,560 bytes. A mount stores each renewal only in place of the credential it renewed, under a lock file in the config folder (`credentials.json.lock`, or `credentials.lock` on Windows) that `login` and `logout` also take, so a renewal never overwrites a newer sign-in or brings back one `logout` removed. `login` also records the server as the default in the config file, unless `--no-default` is given.

A mount, and `flarefs history`, renew the access token, which lasts an hour, 5 minutes before it expires, and whenever the server refuses it with a 401, storing the rotated refresh token before using the new access token. Mounts of one server on a **Device** share its sign-in, and one takes up a renewal another has stored rather than renewing again. If the server can't be reached to renew, the old token is used while it lasts. When the server refuses to renew it, as after a revocation, or once the identity provider refuses the user, the mount unmounts and exits with an error saying to run `flarefs login`. A mount the WinFsp Launcher starts runs as the user, so it renews and stores tokens the same way.

`flarefs logout <server-url>` revokes the stored sign-in at the server (RFC 7009) and removes it. Mounts of this **Device** that use it stop within the hour, when they next renew it. If the server can't be reached, the sign-in is removed anyway, with an error saying it wasn't revoked.

`flarefs login --token <server-url>` stores the server's shared token instead, until it goes (#338). It reads the token from standard input, or prompts for it without echo on a terminal, and checks it with one request to the Worker, at `/v1/`, which the Worker answers 401 to a refused token and 404 to an accepted one, without reaching a **Volume**. `logout` only removes a shared token; mounts already running keep it.

`flarefs mount` and `flarefs history` take the token from `--token-file`, then `FLAREFS_TOKEN`, then the sign-in or token stored for the server. With none, they fail at once, saying to run `flarefs login`. `history` takes `--cache-dir` too, for the **Device** a stored sign-in belongs to.

The config file is `config.json` in the config folder: `%AppData%\flarefs` on Windows, and `~/.config/flarefs` on Linux (`$XDG_CONFIG_HOME/flarefs` if that's set). It holds the default server, and an optional section per **Volume**, by its ID, with its server and any of the mount flags `cache-dir`, `cache-size`, `log-level`, `log-file`, `reconnect-timeout`, `unc-name`, `trace`, `trace-file`, `trace-names`, `trace-min-duration`, `metrics-addr`, `metrics-path` and `metrics-exemplar-label`, each as a string, or `true` or `false`:

```json
{
  "server": "https://flarefs.example.com",
  "volumes": {
    "home": {"cache-size": "20Gi", "metrics-addr": "127.0.0.1:9464"},
    "work": {"server": "https://flarefs.work.example.com", "trace": true}
  }
}
```

`flarefs mount <volume-id> <mountpoint>` mounts from the **Volume**'s server in its section, or else the default; `flarefs mount <server-url> <volume-id> <mountpoint>` names it. Flags on the command line override the section. A key the client doesn't know, or a value it refuses, fails the mount, naming the file.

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
golangci-lint run --build-tags integration,bench && GOOS=windows golangci-lint run --build-tags integration,bench
go test -race ./...
CGO_ENABLED=0 go build ./... && CGO_ENABLED=0 GOOS=windows go build ./...
```

### Integration tests

`internal/integration` tests the client against the real server. They mount the **Volume** from `wrangler dev`, with a token and state of their own, so they need the server's packages, and FUSE (`fusermount3`) on Linux or [WinFsp](https://winfsp.dev) on Windows:

```sh
(cd ../server && npm ci)
go test -tags integration -count=1 -v ./internal/integration/
```

They mount through a proxy that adds 60 ms of round-trip latency and cuts connections on demand, and cover two mounts seeing each other's changes, a crash mid-save, and a connection dropped mid-upload, both within `--reconnect-timeout` and past it, riding out a stall of all traffic with cached answers and a lookup that waits for the reconnect, that `--trace-file` traces a save, and that a save shows in the metrics `--metrics-addr` serves. Past the timeout, Linux reports the failed save at close, as EIO. On Windows a close can't fail, so it shows only at `FlushFileBuffers`, as `ERROR_UNEXP_NET_ERR`; either way the changes stay in the **Working copy** for the next save.

On Windows they also mount the **Volume** twice, on free drive letters and without the proxy, and compare what Windows does across the two **Sessions** with the same calls on a local NTFS folder:

- 12,288 pairs of opens: every access × **Share mode** of the first, and every access × **Share mode** × open, overwrite or supersede of the second;
- with a file held open with every access × **Share mode**: renaming a file onto it, renaming its folder, and marking it **Delete pending**;
- `DeleteFileW` while the file is open elsewhere.

The deviations ADR 0006 and ADR 0007 document are allowed and logged by case: an open that only reads and shares everything, or has no data access, skips the server, so it neither refuses nor is refused by another **Session**'s open, and blocks no rename or delete there; and `DeleteFileW` leaves the file **Delete pending** where NTFS removes the name at once. Any other difference fails.

They also mount the **Volume** twice with WinFsp caching metadata for a minute, through `--file-info-timeout`, a hidden flag for tests. They check that the cache is on, and that a change through one mount is seen through the other as soon as its change notification arrives.

Without the `integration` tag, `go test ./...` stays off the network. CI runs them on Linux and Windows, where the share checks run as a job of their own. A Linux mount and a Windows mount of one **Volume** at once is tested by hand, with [`docs/manual-tests/linux-and-windows.md`](../docs/manual-tests/linux-and-windows.md).

### Scenario suite

`internal/scenario` replays recorded file system calls that stand for user actions, such as creating, renaming and deleting a file, or saving a document another **Session** has open (#162). Its format and scenarios are in [`internal/scenario/scenarios`](internal/scenario/scenarios/README.md). With the `bench` tag as well, the integration harness runs each scenario against mounts through the proxy, one per **Session**, and reports for each action:
- its server calls by kind, and its chunk uploads and downloads, from each mount's metrics;
- its median and p90 time.

```sh
go test -tags integration,bench -count=1 -v -run TestScenarios ./internal/integration/
```

Each scenario's counts are checked against the budget committed beside it. On Linux and Windows a difference either way fails, so a change that adds or removes server calls updates the budget in the same PR, and the diff shows it. Times are reported, never checked.

- `FLAREFS_BENCH_UPDATE=1` writes the budgets for the platform from the run, instead of checking them.
- `FLAREFS_BENCH_REPEAT` changes how many times each scenario runs.
- `FLAREFS_BENCH_RESULTS` names a file to write the results to as JSON. CI keeps it as an artifact.
- `-run TestScenarios/NAME` runs one scenario.

`go test ./internal/scenario/` also runs every scenario against a plain folder, so a scenario that records the wrong status fails there, on ext4 and NTFS.

#### Against a real mount

`flarefs-bench` runs the suite against mounts that are already running, such as a mount of production, for numbers on the real network. It isn't part of the `flarefs` command line. Each mount needs `--metrics-addr`, as the counts come from its metrics:

```sh
go run ./cmd/flarefs-bench -a /mnt/flarefs -a-metrics 127.0.0.1:9464 -results results.json
```

- It works in a new folder in the root of each mount, `flarefs-bench-` and the time unless `-folder` names one. It refuses a folder that already exists, and removes it at the end, even after a failure or Ctrl-C.
- Scenarios with two **Sessions** run only with a second mount of the same **Volume**, given by `-b` and `-b-metrics`.
- Cold-cache scenarios run only with `-restart`, a shell command that restarts every mount with an empty cache, such as a `systemctl --user restart` of the mount's unit. It must return once the old mounts have stopped, and each mount must serve metrics at the same address again.
- Differences from the budgets are reported, but don't fail the run, as a real **Volume** has other users and other latencies.
- `-run` picks scenarios by a regular expression, and `-repeat` sets the number of runs. The results file has the same format as CI's.

`flarefs-bench convert` turns a Process Monitor capture of Office into a scenario, with neutral names. The capture steps are in [`internal/scenario/scenarios`](internal/scenario/scenarios/README.md#capturing-an-office-action).

### The Windows installer

`packaging/windows/` builds the MSI (ADR 0033) with wixl, from msitools 0.106 or later, from the amd64 `flarefs.exe` of a GoReleaser build, whose version resource GoReleaser's `before` hook makes with `go-winres`:

```sh
goreleaser build --snapshot --clean
packaging/windows/build-msi.sh 1.2.3 dist/flarefs_windows_amd64_v1/flarefs.exe flarefs.msi
```

The version must be the one stamped in the exe, the snapshot's version without its suffix, which the script checks. `go test ./packaging/windows/` checks the WiX source's GUIDs, the exe's version, and that it registers the WinFsp Launcher class as `contrib/windows/flarefs-launcher.ps1` does. Releases sign the exes as GoReleaser builds them, and the MSI after it's built, with `packaging/windows/sign.sh`, which signs only when `FLAREFS_SIGN=1` (`release.yml`). CI builds the MSI, unsigned, in the Debian container the release uses, then `packaging/windows/test-msi.ps1` installs it on Windows: refused without WinFsp, then installed, upgraded from the previous release's MSI when that has one, and uninstalled, checking the exe, the machine's `PATH` and the Launcher class each time.

## Generated code

`internal/gen` is generated from `../proto` by `buf.gen.yaml`, with `protoc-gen-go` from the `tool` directive in `go.mod`. Regenerate it with `npm run generate` in `../server`, which generates the server's and the web app's code too, and commit the result.
