# Spike S3: Windows share modes across machines

Throwaway spike for [#10](https://github.com/andrewheberle/flarefs/issues/10). Nothing outside this folder imports it. The terms used here (**Volume**, **Session**, **Handle**, **Share mode**, **Sharing violation**) are defined in the repo's `GLOSSARY.md`.

**Status:** tickets [#13](https://github.com/andrewheberle/flarefs/issues/13) and [#14](https://github.com/andrewheberle/flarefs/issues/14): Share modes, and Windows' rename and delete rules, enforced across Sessions. Trace marks and a per-action summary for the measurements: [#15](https://github.com/andrewheberle/flarefs/issues/15). Office scenarios on two machines, [#16](https://github.com/andrewheberle/flarefs/issues/16), follow the runbook in [OFFICE-SCENARIOS.md](OFFICE-SCENARIOS.md).

**Finished, December 2026:** all three questions pass. The write-up is in [FINDINGS.md](FINDINGS.md), and the traces, their summaries and the Office scenarios' server log are in `results/`.

## Parts

| Command | Runs on | What it does |
|---|---|---|
| `s3-server` | any OS (run it on the host) | Holds one Volume in memory, preloaded from a folder, and serves it over HTTP + JSON. |
| `s3-client` | Windows, with WinFsp | Mounts the Volume through WinFsp's native API (`github.com/winfsp/go-winfsp`, no cgo) and writes a CSV trace of every callback. |
| `s3-samples` | any OS | Writes seed documents and generates the 50-file folder for Explorer testing. |
| `s3-mark` | Windows, next to a running client | Marks the start of a named user action in that mount's trace. |
| `s3-summary` | any OS | Reports what each marked action cost, from a trace CSV. |

Packages: `api` (the HTTP contract and client), `volume` (the in-memory Volume), `trace` (the CSV trace).

## Build

Needs Go 1.25 or later. With an older Go installed, Go downloads 1.25 automatically.

```sh
# Windows binaries, built from any OS
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -o bin/ ./cmd/...

# Server and sample tool for the host, if the host isn't Windows
go build -o bin/ ./cmd/s3-server ./cmd/s3-samples
```

## Prepare content

```sh
# Minimal seed documents (Word and Excel). Add a .pptx saved from PowerPoint, and
# ideally a few real documents too: they give Explorer real thumbnails.
s3-samples -make-seeds seeds

# The 50-file folder for Explorer testing, plus a folder for the Office scenarios
s3-samples -seeds seeds -out "volume/Explorer test" -count 50
mkdir -p volume/Docs && cp seeds/* volume/Docs/
```

When the server runs on Windows, the Volume keeps each file's real attributes and timestamps. On other hosts every timestamp is the file's modification time, and names starting with `.` or `~$` are marked hidden.

## Run

On the host:

```sh
s3-server -preload volume -listen :8080      # add -v to log every request
```

Allow inbound TCP 8080 through the host firewall.

On each Windows 11 VM, install the current WinFsp 2.x release from <https://winfsp.dev>, then:

```powershell
.\s3-client.exe -server http://<host>:8080 -mount X:
```

Press Ctrl+C to unmount, which also drops the Session. The flags:

| Flag | Default | Meaning |
|---|---|---|
| `-server` | `http://localhost:8080` | Spike server URL. |
| `-mount` | `X:` | Drive letter to mount on. |
| `-prefix` | `\flarefs\spike` | Network volume prefix (`\server\share` form). |
| `-local-disk` | off | Mount as a local disk instead of a network drive. Diagnostic switch. |
| `-ntfs` | off | Report the filesystem name as "NTFS" instead of "FlareFS". Diagnostic switch. |
| `-latency` | `0` | Fixed delay added to every server call, for example `60ms`. |
| `-session` | `<machine>-<letter>` | Session name. Re-using a name replaces the old Session and drops its Handles. |
| `-trace` | `trace-<session>-<time>.csv` | Trace file path. |
| `-debug` | off | WinFsp debug logging. |
| `-stop-file` | none | Unmount and exit, dropping the Session, when this file appears. For scripted runs, where Ctrl+C can't be sent. |
| `-recovery-dir` | `recovery\<session>` beside the trace | Where content that couldn't be committed is saved (see below). |

## Trace

One row per WinFsp callback, plus a row each for registering and dropping the Session, and a `MARK` row for each marked user action (see below):

| Column | Meaning |
|---|---|
| `time` | When the callback started (RFC 3339, nanoseconds). |
| `machine`, `session` | Where it ran. |
| `operation` | The WinFsp callback, such as `Open`, `Read` or `ReadDirectory`, or `MARK`. |
| `path` | The file or folder; for `Rename`, `source -> target`; for `MARK`, the action's name. |
| `server_calls` | Calls made to the server on behalf of this callback. |
| `duration_us` | Callback duration in microseconds, including the added latency. |
| `result` | The NTSTATUS returned, for example `0x00000000` for success or `0xC0000034` for name not found. |

Rows are written when a callback ends, so they aren't strictly in `time` order; sort by `time` when that matters (`s3-summary` does).

### Marking actions and summarising them

For the measurement runs ([#15](https://github.com/andrewheberle/flarefs/issues/15), [#17](https://github.com/andrewheberle/flarefs/issues/17)), mark the start of each user action just before doing it, then summarise the trace:

```powershell
.\s3-mark.exe X: "open report.docx"      # then open it
.\s3-mark.exe X: "save report.docx"      # then save it
.\s3-summary.exe trace-VM1-X-20261201-090000.csv
```

`s3-mark` looks up a reserved name on the drive (`X:\.flarefs-mark\<nonce>_<action>`). The client recognises it, writes a `MARK` row to that mount's trace, and reports the name as not found, so the mark is synchronous and lands in the right Session's trace. The lookup itself isn't traced.

`s3-summary` reports, for each action, the callbacks by operation, the server calls and two times:
- **callback time:** the sum of the callbacks' durations. Callbacks can overlap, so this can exceed the elapsed time;
- **elapsed:** from the mark to the end of the action's last callback.

A row belongs to the action whose mark most recently precedes it by start time; rows before the first mark are listed as `(before first mark)`. Background activity, such as Explorer refreshing, counts towards whichever action is current, so leave the next mark close behind. `-csv` writes one row per action and operation, plus a `TOTAL` row with the elapsed time. Each trace is summarised on its own: run it once per machine's trace.

To check the summary against the trace on a VM (#15's VM check), run `.\checks\wizard-15-vm-check.ps1` with the client mounted. It walks you through marking an action, opening a document in Word and marking the end, then counts the trace rows between the marks itself, compares them with `s3-summary`, and ends with PASS or FAIL and a line to paste into #15.

## Behaviour worth knowing

- **Working copy and Commit** (terms in the repo's `GLOSSARY.md`). While a file is open, the client keeps one Working copy of it per Session, shared by all that Session's Handles and dropped when the last one closes. Another open in the same Session reuses it. Changes reach the server, and other Sessions, only when they're committed: when a Handle that wrote is closed, when an application flushes the file, or when the whole volume is flushed. Creating, renaming and deleting, and attribute and time changes, go to the server straight away.
- **Share modes across Sessions.** Every open reads its Share mode from WinFsp's raw create request and, unless it can't conflict with anything, registers a Handle with the server in the same call that looks the file up. The server applies Windows' rule for read, write and delete against *other* Sessions' Handles; WinFsp's kernel checks the Session's own opens afterwards. A refusal reaches the application as a Sharing violation (`STATUS_SHARING_VIOLATION`), and the server logs `REFUSED` with both sides' access and Share mode. Overwriting counts as also asking for write, and superseding for delete.
- **Opens that skip the server.** Opens with no read, write or delete access (attributes, security), and opens that only read and share everything (Explorer previews, thumbnailers), never register a Handle. The documented deviation: such an open isn't refused by another Session's deny-read open, doesn't refuse one, and doesn't block a rename or delete in another Session.
- **Handles are released after the Commit.** An open's Handle is released at Cleanup, after any Commit, so the next opener sees the changes; if that Commit fails, at Close, after the retry. A Close with no Cleanup means the kernel refused the open locally, and releases the Handle registered for it.
- **Rename and delete, classic semantics.** Renaming a folder fails with access denied while another Session has anything inside it open; renaming onto a file fails while another Session has it open. Marking a file for deletion makes other Sessions' opens fail with `STATUS_DELETE_PENDING`; it's removed when the last Handle in any Session is released. WinFsp doesn't report an undelete, so the mark is cleared when the marking Session's last open closes without deleting; until then other Sessions are wrongly refused. The spike doesn't claim POSIX delete or rename support, so `DeleteFileW` falls back to a classic delete, as on a Windows file server.
- **Last Commit wins otherwise.** Applications that don't deny write while editing can still overwrite each other, and the last Commit wins. The generation check and conflicted copies are deferred to after the spike. There's no fencing either: Handles never expire in the spike.
- **Times.** Times the server sets implicitly (after a write, or the archive bit) use the server's clock. Times an application sets explicitly are kept as given, including across a later Commit when the writing handle set them, as on NTFS.
- **A failed Commit at close is invisible to the application.** A failure during a flush is reported, but one at close can't be, so the application thinks its save worked. The client retries at the handle's final close, then saves the content under `-recovery-dir` and logs `COMMIT FAILED ... saved to ...`.
- **Content is fetched once per Working copy, on the first read or partial write.** The design says the whole file is fetched on open. The spike delays that, so opens that only look at attributes (Explorer makes many) transfer no content, and it never fetches content that's about to be discarded: new files, and files opened to be overwritten or truncated to empty. Note in the findings whether this matters.
- **No kernel metadata caching.** go-winfsp leaves WinFsp's cache timeouts at 0, so every lookup reaches the client, and usually the server. Operation counts are therefore an uncached baseline, as intended.
- **"." and ".."** are listed for every folder except the root, as on NTFS.
- **The stable ID is the Windows file ID.** Every file and folder has one, and it survives renames. Handles refer to files by it, so they follow a file through Office's renames.

## Automated checks

`checks/run-checks.ps1` ([#18](https://github.com/andrewheberle/flarefs/issues/18)) runs on one Windows machine with WinFsp installed. It prepares sample content, starts the server and client, checks the mounted Volume, and prints a results table. It exits non-zero if any check fails.

```powershell
GOOS=windows ... go build -o bin/ ./cmd/...   # or build on the machine itself
.\checks\run-checks.ps1 -Bin .\bin -Work .\check-run
```

The **S3 spike** GitHub Actions workflow runs it on every push that touches this folder, uploads the traces and logs, and writes the results table to the run summary. It covers every check below except the visual ones: how Explorer *shows* hidden files and dates, and opening a document in Word. Whether the bare `\\flarefs\spike` path resolves is reported as information.

### Stage-1 Share mode checks

`checks/run-share-checks.ps1` (#13, #14) mounts the Volume twice on one machine (two Sessions) and compares Windows' behaviour across them with a local NTFS folder:

| Case | What it does | Cases |
|---|---|---|
| `open` | A first handle (read/write/delete access × Share mode) on one mount, then a second (access × Share mode × open, overwrite or supersede) on the other. | 12,288 |
| `rename-over` | With a first handle open on a file, rename another file onto it from the other mount. | 64 |
| `rename-folder` | With a first handle open on a file inside a folder, rename the folder from the other mount. | 64 |
| `delete-pending` | With a first handle open, mark the file for deletion from the other mount, then probe it from both mounts, after the marking handle closes, and at the end. | 64 |
| `plain-delete` | `DeleteFileW` while another handle is open. Reported, not gated: local NTFS uses a POSIX delete, and the spike a classic one. | 1 |

```powershell
.\checks\run-share-checks.ps1 -Bin .\bin -Work .\share-run   # add -Step 7 for a quicker sample of open pairs
```

The cases are in `checks/Stage1.cs`, compiled with `Add-Type`; they call `NtCreateFile` and the classic rename and delete calls directly. Differences that come only from opens that skip the server are counted as expected deviations; any other difference is a mismatch, fails the run, and is listed. Every result is in `share-checks.csv`. CI runs the full set.

### winfsp-tests

`checks/run-winfsp-tests.ps1` ([#19](https://github.com/andrewheberle/flarefs/issues/19)) runs WinFsp's own Windows filesystem API test suite against the mounted Volume, one test at a time, each with a timeout. Download `winfsp-tests-*.zip` from the WinFsp release matching your install, and put `winfsp-x64.dll` from WinFsp's `bin` folder next to `winfsp-tests-x64.exe`. Then:

```powershell
.\checks\run-winfsp-tests.ps1 -Bin .\bin -TestsDir .\winfsp-tests -Work .\winfsp-run
```

It gates only on `checks/winfsp-tests-expected.txt`: the run fails if a test listed there fails. The last line says `RESULT: PASS` or `RESULT: FAIL`. Failures of tests that aren't on the expected list, such as the known gaps noted at the end of that file, are listed but don't fail the run. Tests in `checks/winfsp-tests-exclude.txt` aren't run. Every other result is reported, so the expected list can grow as writes (#12) and Share modes (#13, #14) arrive. The CI workflow runs it after the checks above, puts the results in the run summary, and uploads each test's output.

## Checks for #13 and #14 on a VM

- [ ] `run-share-checks.ps1` reports zero mismatches.
- [ ] With a document open for editing in Word through one mount, a PowerShell open-for-write through the other mount gets a Sharing violation:

  ```powershell
  [IO.File]::Open('Z:\Docs\Report.docx', 'Open', 'ReadWrite', 'ReadWrite')   # "being used by another process"
  ```

The checks for earlier tickets are in their issues ([#11](https://github.com/andrewheberle/flarefs/issues/11), [#12](https://github.com/andrewheberle/flarefs/issues/12)).
