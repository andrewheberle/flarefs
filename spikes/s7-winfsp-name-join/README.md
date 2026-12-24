# Spike S7: WinFsp's name join, with memfs and without FlareFS

A small program that shows WinFsp joining a new open to an older open of the same name, and the new open's mapped view sharing the older open's data section, when a file changes behind the driver (#650). It needs only WinFsp's source and SDK: it mounts WinFsp's own memfs sample, and nothing of FlareFS.

What it found is in [FINDINGS.md](FINDINGS.md), and [REPORT.md](REPORT.md) is a draft of the report to WinFsp (#584).

## Files

- `s7.cpp`: the program. It includes WinFsp's `tst/memfs/memfs.cpp`, whose file table is private to that file, so that a back door in the same process can rename files and change their content without going through the mount.
- `setup.ps1`: installs WinFsp 2.2 with its SDK, and fetches WinFsp's source at that release's commit.
- `build.ps1`: builds `s7.exe` with Visual Studio's compiler.
- `.github/workflows/s7-spike.yml`, at the repo's root: builds and runs it on a Windows runner, and fails if a row differs from FINDINGS.md.

WinFsp's source is GPLv3 and this repo is MIT, so the source is fetched to build, and neither it nor the built program is committed or uploaded.

## Build and run on a Windows PC

You need Windows 10 or 11 (x64), Visual Studio 2022 or later with the **Desktop development with C++** workload, git, and an elevated PowerShell 7 prompt, for the install and the drive letters. From this folder:

```powershell
# WinFsp 2.2 with its SDK, and its source at the v2.2 commit.
# Skip this on a PC that has WinFsp 2.2 with its Developer feature,
# and a checkout of WinFsp's v2.2 tag.
.\setup.ps1 -Source C:\src\winfsp

.\build.ps1 -WinFspSource C:\src\winfsp
.\s7.exe

# As CI runs it: exits with 1 if any row differs from FINDINGS.md.
.\s7.exe --expect FINDINGS.md
```

The WinFsp SDK is the MSI's **Developer** feature, which isn't installed by default. `setup.ps1` installs it with `INSTALLLEVEL=1000`. The program takes a few minutes, as it waits a little after each change and each close, and prints a Markdown table as it goes. It mounts memfs on free drive letters, and makes a folder under `%TEMP%` for the NTFS rows.

## What each row does

1. Creates `rN` through the mount, with 5,000 bytes of `o`.
2. Opens it, the **older open**, with read-write or only read access, and maps it and reads the view. The handle is kept, or closed with only the view kept. In the two controls the file isn't mapped at all: the handle is kept, or closed at once.
3. Changes the file behind the driver, through the back door, while nothing is calling the file system:
   - **Case 1, replaced:** renames `rN` to `rN.old`, and puts a new file with its own `IndexNumber` at `rN`. Then calls `FspFileSystemNotify` as FlareFS's client does for those changes: `\rN` removed (`FILE_NOTIFY_CHANGE_FILE_NAME | FILE_NOTIFY_CHANGE_DIR_NAME`), and `\rN.old` and `\rN` added (`FILE_NOTIFY_CHANGE_FILE_NAME`), in one call between `FspFileSystemNotifyBegin` and `End`. The client would also notify the folder modified, but not the root, where these files are.
   - **Case 2, in place:** gives the same file new content. Then notifies `\rN` modified (`FILE_NOTIFY_CHANGE_ATTRIBUTES | FILE_NOTIFY_CHANGE_SIZE | FILE_NOTIFY_CHANGE_LAST_WRITE`).

   The new content is 20,000 bytes of `n`. The program then waits 250 ms, as the driver handles notifications on a work item of its own.
4. Opens `rN` again, the **new open**, for reading and writing. Reads its file ID and reads it with `ReadFile`, then maps it, reads the view, writes `NEW!` at its start and calls `FlushViewOfFile`.
5. Reports what `rN` and `rN.old` hold after the flush, through the back door, and again once every view and handle is closed and a second has passed. A value that changed in that time is shown as `X, then Y`.

Each row runs on:

- **NTFS**, as the control, in a folder under `%TEMP%`. There case 1 renames with `MoveFileExW` and creates the new file, and case 2 writes through another handle.
- **memfs as a disk and as a network file system**, each with a file info timeout of 0 and of 1,000 ms, which is what FlareFS uses. memfs is created case-insensitive and with `FlushAndPurgeOnCleanup`, and its file context is set to `UserContext2`, one for each open, as go-winfsp sets it for FlareFS.
- **memfs as shipped**, with its file context kept for each of the driver's FileNodes, as a disk with a timeout of 1,000 ms.

Contents are summarized as runs, so `NEW! + o*4092 + n*15904` is `NEW!`, then 4,092 bytes of `o`, then 15,904 bytes of `n`. A row is **as expected** when every column matches what NTFS does, which the program prints above the table.
