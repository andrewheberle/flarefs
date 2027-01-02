# Spike S9: what reads a FlareFS mount by itself

A small program that mounts files it keeps in memory as FlareFS's client mounts a **Volume**, and logs which program opens each file and how much of it is read (#704). An option sets a file attribute that tells Windows the files are remote. It needs no FlareFS server or sign-in, and bills nothing.

What it found is in [FINDINGS.md](FINDINGS.md).

## Files

- `main.go`, `mount_windows.go`, `mount_linux.go`: the program. On Windows it mounts with WinFsp at a drive letter and at `\\flarefs\s9`, with the client's options. On Linux it mounts read-only with go-fuse, with the type `fuse.flarefs`.
- `tree.go`, `corpus.go`: the files in memory. About 210 MB: pictures, Word, Excel, PDF and text documents, programs, and two large files.
- `record.go`: the log and its summary. The log names programs and the harness's own files. Any other file is `(other file)` and its extension, and no folder outside the mount is named, so a log can be posted in public. It does name each program that opens something on the mount, by its file name, so look through it first if you have programs you would rather not name.
- `probe_windows.go`: does one thing to a file and nothing else, such as opening it without reading, so that the log shows what something else read because of it.
- `setup.ps1`: installs WinFsp 2.2, checked against a pinned hash.
- `ci-windows.ps1`, `ci-linux.sh`: what CI runs. They change Defender's settings, and install packages and add users. Don't run them on a PC.
- `.github/workflows/s9-spike.yml`, at the repo's root.

## Run it

From an artifact called `s9-program` of the **S9 spike** workflow, or built here with `go build -o s9.exe .`:

```powershell
.\setup.ps1                                 # once, in an elevated prompt
.\s9.exe mount --at X: --attr none --log s9.log   # Ctrl+C stops it
.\s9.exe report s9.log
```

`--attr` is `none`, `recall` (`FILE_ATTRIBUTE_RECALL_ON_DATA_ACCESS`) or `offline` (`FILE_ATTRIBUTE_OFFLINE`). Changes made on the mount are lost when it stops.

Looking for a file called `s9-mark-NAME` in the mount's root starts a section called `NAME` in the log, as with `Test-Path X:\s9-mark-explorer`. `s9-mark-stop` stops the program.

## Checks

```sh
gofmt -s -l .
go vet ./... && GOOS=windows go vet ./...
go test -race ./...
```

## Reading the log

An open belongs to the program that WinFsp or FUSE says made it, and to the section it was made in. WinFsp names the program for an open and not for a read, so a read through somebody else's open, as an antivirus's filter driver can do, counts as that program's. That's why the probes open files without reading them.
