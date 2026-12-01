# Spike S3: Windows share modes across machines

Throwaway spike for [#10](https://github.com/andrewheberle/flarefs/issues/10). Nothing outside this folder imports it. The terms used here (**Volume**, **Session**, **Handle**, **Share mode**) are defined in the repo's `GLOSSARY.md`.

**Status:** ticket [#12](https://github.com/andrewheberle/flarefs/issues/12), a writable Volume with close-to-open content. Share modes come in [#13](https://github.com/andrewheberle/flarefs/issues/13).

## Parts

| Command | Runs on | What it does |
|---|---|---|
| `s3-server` | any OS (run it on the host) | Holds one Volume in memory, preloaded from a folder, and serves it over HTTP + JSON. |
| `s3-client` | Windows, with WinFsp | Mounts the Volume through WinFsp's native API (`github.com/winfsp/go-winfsp`, no cgo) and writes a CSV trace of every callback. |
| `s3-samples` | any OS | Writes seed documents and generates the 50-file folder for Explorer testing. |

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
| `-session` | `<machine>-<letter>` | Session name. Re-using a name replaces the old Session. |
| `-trace` | `trace-<session>-<time>.csv` | Trace file path. |
| `-debug` | off | WinFsp debug logging. |
| `-stop-file` | none | Unmount and exit, dropping the Session, when this file appears. For scripted runs, where Ctrl+C can't be sent. |
| `-recovery-dir` | `recovery\<session>` beside the trace | Where content that couldn't be committed is saved (see below). |

## Trace

One row per WinFsp callback, plus a row each for registering and dropping the Session:

| Column | Meaning |
|---|---|
| `time` | When the callback started (RFC 3339, nanoseconds). |
| `machine`, `session` | Where it ran. |
| `operation` | The WinFsp callback, such as `Open`, `Read` or `ReadDirectory`. |
| `path` | The file or folder; for `Rename`, `source -> target`. |
| `server_calls` | Calls made to the server on behalf of this callback. |
| `duration_us` | Callback duration in microseconds, including the added latency. |
| `result` | The NTSTATUS returned, for example `0x00000000` for success or `0xC0000034` for name not found. |

## Behaviour worth knowing

- **Working copy and Commit** (terms in the repo's `GLOSSARY.md`). While a file is open, the client keeps one Working copy of it per Session, shared by all that Session's Handles and dropped when the last one closes. Another open in the same Session reuses it. Changes reach the server, and other Sessions, only when they're committed: when a Handle that wrote is closed, when an application flushes the file, or when the whole volume is flushed. Creating, renaming and deleting, and attribute and time changes, go to the server straight away.
- **Last Commit wins.** With no Share modes yet, two Sessions can edit the same file and the last Commit wins. The generation check and conflicted copies are deferred to after the spike.
- **Times.** Times the server sets implicitly (after a write, or the archive bit) use the server's clock. Times an application sets explicitly are kept as given, including across a later Commit when the writing handle set them, as on NTFS.
- **A failed Commit at close is invisible to the application.** A failure during a flush is reported, but one at close can't be, so the application thinks its save worked. The client retries at the handle's final close, then saves the content under `-recovery-dir` and logs `COMMIT FAILED ... saved to ...`.
- **Content is fetched once per Working copy, on the first read or partial write.** The design says the whole file is fetched on open. The spike delays that, so opens that only look at attributes (Explorer makes many) transfer no content, and it never fetches content that's about to be discarded: new files, and files opened to be overwritten or truncated to empty. Note in the findings whether this matters.
- **No kernel metadata caching.** go-winfsp leaves WinFsp's cache timeouts at 0, so every lookup reaches the client, and usually the server. Operation counts are therefore an uncached baseline, as intended.
- **"." and ".."** are listed for every folder except the root, as on NTFS.
- **The stable ID is the Windows file ID.** Every file and folder has one, and it will survive renames once #12 adds them.

## Automated checks

`checks/run-checks.ps1` ([#18](https://github.com/andrewheberle/flarefs/issues/18)) runs on one Windows machine with WinFsp installed. It prepares sample content, starts the server and client, checks the mounted Volume, and prints a results table. It exits non-zero if any check fails.

```powershell
GOOS=windows ... go build -o bin/ ./cmd/...   # or build on the machine itself
.\checks\run-checks.ps1 -Bin .\bin -Work .\check-run
```

The **S3 spike** GitHub Actions workflow runs it on every push that touches this folder, uploads the traces and logs, and writes the results table to the run summary. It covers every check below except the visual ones: how Explorer *shows* hidden files and dates, and opening a document in Word. Whether the bare `\\flarefs\spike` path resolves is reported as information.

### winfsp-tests

`checks/run-winfsp-tests.ps1` ([#19](https://github.com/andrewheberle/flarefs/issues/19)) runs WinFsp's own Windows filesystem API test suite against the mounted Volume, one test at a time, each with a timeout. Download `winfsp-tests-*.zip` from the WinFsp release matching your install, and put `winfsp-x64.dll` from WinFsp's `bin` folder next to `winfsp-tests-x64.exe`. Then:

```powershell
.\checks\run-winfsp-tests.ps1 -Bin .\bin -TestsDir .\winfsp-tests -Work .\winfsp-run
```

It gates only on `checks/winfsp-tests-expected.txt`: the run fails if a test listed there fails. The last line says `RESULT: PASS` or `RESULT: FAIL`. Failures of tests that aren't on the expected list, such as the known gaps noted at the end of that file, are listed but don't fail the run. Tests in `checks/winfsp-tests-exclude.txt` aren't run. Every other result is reported, so the expected list can grow as writes (#12) and Share modes (#13, #14) arrive. The CI workflow runs it after the checks above, puts the results in the run summary, and uploads each test's output.

## Checks for #11 on a VM

- [ ] The client starts, and the server logs `session "<machine>-X" registered`.
- [ ] Explorer shows `X:` as a network drive, and `\\flarefs\spike` also opens directly. In CI the bare UNC path resolves without WinFsp's launcher.
- [ ] Browse `Docs` and `Explorer test`. Names show as stored and lookups ignore case: `dir X:\DOCS` works.
- [ ] Hidden files (such as a `~$` file) are hidden unless "Show hidden items" is on.
- [ ] In the Details view or the file properties, all four timestamps are correct; on a Windows host, compare with the source folder.
- [ ] Open a Word document. It opens, read-only or with an error when you try to save, and the trace shows its content fetched in one `Read` with `server_calls` = 1.
- [ ] Creating, renaming or deleting anything fails with "The media is write protected".
- [ ] With the server stopped, browsing fails within a few seconds with a network error rather than hanging.
- [ ] `-latency 60ms` makes browsing visibly slower, and `duration_us` grows by about 60,000 per server call.
- [ ] Ctrl+C unmounts, and the server logs `session "<machine>-X" dropped`.
- [ ] `-local-disk` and `-ntfs` each mount and browse as above.
