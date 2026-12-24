# Spike S7: WinFsp's name join, reproduced with memfs

Spike S7 (#650) set out to reproduce what FlareFS's Windows client met in #580, #630 and #648, with WinFsp's own memfs sample and without FlareFS. A new open of a file that changed behind WinFsp's driver, mapped while an older view of the file is still mapped, shows and writes the older content.

**Both cases reproduce, in every configuration tried.** That's WinFsp 2.2 (2.2.26323) on Windows Server 2025 (build 26100), with memfs as a disk and as a network file system, and with a file info timeout of 0 and of 1,000 ms:

- **Case 1, the file is replaced (#580).** The new open's view shows the replaced file's 5,000 bytes, then NULs up to the new file's size. What's written through it lands in the replaced file, now `rN.old`, and `FlushViewOfFile` succeeds. The new file never changes.
- **Case 2, the content changes in place (#630, #648).** The new open's view shows the older content in the pages the older view had in memory, and the new content after them. Writing through it writes those stale pages back, so the first 4 KiB of the new content are silently replaced with the older content.
- **The join itself shows without any view.** In case 1, the new open reports the replaced file's ID whenever the older open is still there, mapped or not, though `ReadFile` reads the new file.
- **The controls hold.** Without an older view, every memfs row reads and maps the new content, and the write lands in it. With no older open at all, every column matches NTFS, so the back door and the notifications work. NTFS shows the new content and takes the write in every row.

One expectation didn't hold. With a read-only older open, the write through the new view was expected to be lost, as in #580. With memfs it lands in the older file, and the flush succeeds. See **The read-only older open** below.

The program and how to run it are in [README.md](README.md). [REPORT.md](REPORT.md) is the draft report to WinFsp.

## Results

From CI, on GitHub's `windows-latest` runner:

- WinFsp: 2.2.26323 (winfsp-x64.dll), the v2.2 release, built from commit [`ada6de1`](https://github.com/winfsp/winfsp/blob/ada6de157df4fa99f5a866b6ac7af66918d6d838)
- Windows: Windows Server 2025 Datacenter 24H2, build 26100.34034

What NTFS does, and so what each row is expected to show:

| Case | New open's ID | ReadFile shows | New view shows | FlushViewOfFile | `rN` after | `rN.old` after |
|---|---|---|---|---|---|---|
| 1 replaced | new | n*20000 | n*20000 | ok | NEW! + n*19996 | o*5000 |
| 2 in place | same | n*20000 | n*20000 | ok | NEW! + n*19996 | - |

How to read the table:

- Contents are runs of bytes: `NEW! + o*4996 + NUL*15000` is `NEW!`, then 4,996 bytes of `o`, then 15,000 NULs. The older file held 5,000 bytes of `o`, and the new content is 20,000 bytes of `n`.
- **Older open** is what the first program keeps while the file changes: its handle and a view of it, or only the view (with the handle closed). There are two controls: only the handle, never mapped, and none, with the handle closed at once. **Its access** is that open's.
- `rN after` and `rN.old after` are what the file system holds after the flush, and again once everything is closed. None changed in between.
- memfs's file context is `UserContext2`, one for each open, as FlareFS's is, except in the rows **as shipped** (see below).

CI compares every row with this table, and fails if one differs.

<!-- s7:results -->
| # | Case | File system | File info timeout | Older open | Its access | New open's ID | ReadFile shows | New view shows | FlushViewOfFile | `rN` after | `rN.old` after | As expected |
|---|---|---|---|---|---|---|---|---|---|---|---|---|
| 1 | 1 replaced | NTFS | - | handle and view | read-write | new | n*20000 | n*20000 | ok | NEW! + n*19996 | o*5000 | yes |
| 2 | 1 replaced | NTFS | - | handle and view | read | new | n*20000 | n*20000 | ok | NEW! + n*19996 | o*5000 | yes |
| 3 | 1 replaced | NTFS | - | view only | read-write | new | n*20000 | n*20000 | ok | NEW! + n*19996 | o*5000 | yes |
| 4 | 1 replaced | NTFS | - | view only | read | new | n*20000 | n*20000 | ok | NEW! + n*19996 | o*5000 | yes |
| 5 | 1 replaced | NTFS | - | handle only (control) | read-write | new | n*20000 | n*20000 | ok | NEW! + n*19996 | o*5000 | yes |
| 6 | 1 replaced | NTFS | - | handle only (control) | read | new | n*20000 | n*20000 | ok | NEW! + n*19996 | o*5000 | yes |
| 7 | 1 replaced | NTFS | - | none (control) | - | new | n*20000 | n*20000 | ok | NEW! + n*19996 | o*5000 | yes |
| 8 | 2 in place | NTFS | - | handle and view | read-write | same | n*20000 | n*20000 | ok | NEW! + n*19996 | - | yes |
| 9 | 2 in place | NTFS | - | handle and view | read | same | n*20000 | n*20000 | ok | NEW! + n*19996 | - | yes |
| 10 | 2 in place | NTFS | - | view only | read-write | same | n*20000 | n*20000 | ok | NEW! + n*19996 | - | yes |
| 11 | 2 in place | NTFS | - | view only | read | same | n*20000 | n*20000 | ok | NEW! + n*19996 | - | yes |
| 12 | 2 in place | NTFS | - | handle only (control) | read-write | same | n*20000 | n*20000 | ok | NEW! + n*19996 | - | yes |
| 13 | 2 in place | NTFS | - | handle only (control) | read | same | n*20000 | n*20000 | ok | NEW! + n*19996 | - | yes |
| 14 | 2 in place | NTFS | - | none (control) | - | same | n*20000 | n*20000 | ok | NEW! + n*19996 | - | yes |
| 15 | 1 replaced | memfs disk | 0 ms | handle and view | read-write | old | n*20000 | o*5000 + NUL*15000 | ok | n*20000 | NEW! + o*4996 + NUL*15000 | **no** |
| 16 | 1 replaced | memfs disk | 0 ms | handle and view | read | old | n*20000 | o*5000 + NUL*15000 | ok | n*20000 | NEW! + o*4996 + NUL*15000 | **no** |
| 17 | 1 replaced | memfs disk | 0 ms | view only | read-write | old | n*20000 | o*5000 + NUL*15000 | ok | n*20000 | NEW! + o*4996 + NUL*15000 | **no** |
| 18 | 1 replaced | memfs disk | 0 ms | view only | read | old | n*20000 | o*5000 + NUL*15000 | ok | n*20000 | NEW! + o*4996 + NUL*15000 | **no** |
| 19 | 1 replaced | memfs disk | 0 ms | handle only (control) | read-write | old | n*20000 | n*20000 | ok | NEW! + n*19996 | o*5000 | **no** |
| 20 | 1 replaced | memfs disk | 0 ms | handle only (control) | read | old | n*20000 | n*20000 | ok | NEW! + n*19996 | o*5000 | **no** |
| 21 | 1 replaced | memfs disk | 0 ms | none (control) | - | new | n*20000 | n*20000 | ok | NEW! + n*19996 | o*5000 | yes |
| 22 | 2 in place | memfs disk | 0 ms | handle and view | read-write | same | n*20000 | o*5000 + NUL*3192 + n*11808 | ok | NEW! + o*4092 + n*15904 | - | **no** |
| 23 | 2 in place | memfs disk | 0 ms | handle and view | read | same | n*20000 | o*5000 + NUL*3192 + n*11808 | ok | NEW! + o*4092 + n*15904 | - | **no** |
| 24 | 2 in place | memfs disk | 0 ms | view only | read-write | same | n*20000 | o*5000 + NUL*3192 + n*11808 | ok | NEW! + o*4092 + n*15904 | - | **no** |
| 25 | 2 in place | memfs disk | 0 ms | view only | read | same | n*20000 | o*5000 + NUL*3192 + n*11808 | ok | NEW! + o*4092 + n*15904 | - | **no** |
| 26 | 2 in place | memfs disk | 0 ms | handle only (control) | read-write | same | n*20000 | n*20000 | ok | NEW! + n*19996 | - | yes |
| 27 | 2 in place | memfs disk | 0 ms | handle only (control) | read | same | n*20000 | n*20000 | ok | NEW! + n*19996 | - | yes |
| 28 | 2 in place | memfs disk | 0 ms | none (control) | - | same | n*20000 | n*20000 | ok | NEW! + n*19996 | - | yes |
| 29 | 1 replaced | memfs disk | 1000 ms | handle and view | read-write | old | n*20000 | o*5000 + NUL*15000 | ok | n*20000 | NEW! + o*4996 | **no** |
| 30 | 1 replaced | memfs disk | 1000 ms | handle and view | read | old | n*20000 | o*5000 + NUL*15000 | ok | n*20000 | NEW! + o*4996 | **no** |
| 31 | 1 replaced | memfs disk | 1000 ms | view only | read-write | old | n*20000 | o*5000 + NUL*15000 | ok | n*20000 | NEW! + o*4996 | **no** |
| 32 | 1 replaced | memfs disk | 1000 ms | view only | read | old | n*20000 | o*5000 + NUL*15000 | ok | n*20000 | NEW! + o*4996 | **no** |
| 33 | 1 replaced | memfs disk | 1000 ms | handle only (control) | read-write | old | n*20000 | n*20000 | ok | NEW! + n*19996 | o*5000 | **no** |
| 34 | 1 replaced | memfs disk | 1000 ms | handle only (control) | read | old | n*20000 | n*20000 | ok | NEW! + n*19996 | o*5000 | **no** |
| 35 | 1 replaced | memfs disk | 1000 ms | none (control) | - | new | n*20000 | n*20000 | ok | NEW! + n*19996 | o*5000 | yes |
| 36 | 2 in place | memfs disk | 1000 ms | handle and view | read-write | same | n*20000 | o*5000 + NUL*3192 + n*11808 | ok | NEW! + o*4092 + n*15904 | - | **no** |
| 37 | 2 in place | memfs disk | 1000 ms | handle and view | read | same | n*20000 | o*5000 + NUL*3192 + n*11808 | ok | NEW! + o*4092 + n*15904 | - | **no** |
| 38 | 2 in place | memfs disk | 1000 ms | view only | read-write | same | n*20000 | o*5000 + NUL*3192 + n*11808 | ok | NEW! + o*4092 + n*15904 | - | **no** |
| 39 | 2 in place | memfs disk | 1000 ms | view only | read | same | n*20000 | o*5000 + NUL*3192 + n*11808 | ok | NEW! + o*4092 + n*15904 | - | **no** |
| 40 | 2 in place | memfs disk | 1000 ms | handle only (control) | read-write | same | n*20000 | n*20000 | ok | NEW! + n*19996 | - | yes |
| 41 | 2 in place | memfs disk | 1000 ms | handle only (control) | read | same | n*20000 | n*20000 | ok | NEW! + n*19996 | - | yes |
| 42 | 2 in place | memfs disk | 1000 ms | none (control) | - | same | n*20000 | n*20000 | ok | NEW! + n*19996 | - | yes |
| 43 | 1 replaced | memfs network | 0 ms | handle and view | read-write | old | n*20000 | o*5000 + NUL*15000 | ok | n*20000 | NEW! + o*4996 + NUL*15000 | **no** |
| 44 | 1 replaced | memfs network | 0 ms | handle and view | read | old | n*20000 | o*5000 + NUL*15000 | ok | n*20000 | NEW! + o*4996 + NUL*15000 | **no** |
| 45 | 1 replaced | memfs network | 0 ms | view only | read-write | old | n*20000 | o*5000 + NUL*15000 | ok | n*20000 | NEW! + o*4996 + NUL*15000 | **no** |
| 46 | 1 replaced | memfs network | 0 ms | view only | read | old | n*20000 | o*5000 + NUL*15000 | ok | n*20000 | NEW! + o*4996 + NUL*15000 | **no** |
| 47 | 1 replaced | memfs network | 0 ms | handle only (control) | read-write | old | n*20000 | n*20000 | ok | NEW! + n*19996 | o*5000 | **no** |
| 48 | 1 replaced | memfs network | 0 ms | handle only (control) | read | old | n*20000 | n*20000 | ok | NEW! + n*19996 | o*5000 | **no** |
| 49 | 1 replaced | memfs network | 0 ms | none (control) | - | new | n*20000 | n*20000 | ok | NEW! + n*19996 | o*5000 | yes |
| 50 | 2 in place | memfs network | 0 ms | handle and view | read-write | same | n*20000 | o*5000 + NUL*3192 + n*11808 | ok | NEW! + o*4092 + n*15904 | - | **no** |
| 51 | 2 in place | memfs network | 0 ms | handle and view | read | same | n*20000 | o*5000 + NUL*3192 + n*11808 | ok | NEW! + o*4092 + n*15904 | - | **no** |
| 52 | 2 in place | memfs network | 0 ms | view only | read-write | same | n*20000 | o*5000 + NUL*3192 + n*11808 | ok | NEW! + o*4092 + n*15904 | - | **no** |
| 53 | 2 in place | memfs network | 0 ms | view only | read | same | n*20000 | o*5000 + NUL*3192 + n*11808 | ok | NEW! + o*4092 + n*15904 | - | **no** |
| 54 | 2 in place | memfs network | 0 ms | handle only (control) | read-write | same | n*20000 | n*20000 | ok | NEW! + n*19996 | - | yes |
| 55 | 2 in place | memfs network | 0 ms | handle only (control) | read | same | n*20000 | n*20000 | ok | NEW! + n*19996 | - | yes |
| 56 | 2 in place | memfs network | 0 ms | none (control) | - | same | n*20000 | n*20000 | ok | NEW! + n*19996 | - | yes |
| 57 | 1 replaced | memfs network | 1000 ms | handle and view | read-write | old | n*20000 | o*5000 + NUL*15000 | ok | n*20000 | NEW! + o*4996 | **no** |
| 58 | 1 replaced | memfs network | 1000 ms | handle and view | read | old | n*20000 | o*5000 + NUL*15000 | ok | n*20000 | NEW! + o*4996 | **no** |
| 59 | 1 replaced | memfs network | 1000 ms | view only | read-write | old | n*20000 | o*5000 + NUL*15000 | ok | n*20000 | NEW! + o*4996 | **no** |
| 60 | 1 replaced | memfs network | 1000 ms | view only | read | old | n*20000 | o*5000 + NUL*15000 | ok | n*20000 | NEW! + o*4996 | **no** |
| 61 | 1 replaced | memfs network | 1000 ms | handle only (control) | read-write | old | n*20000 | n*20000 | ok | NEW! + n*19996 | o*5000 | **no** |
| 62 | 1 replaced | memfs network | 1000 ms | handle only (control) | read | old | n*20000 | n*20000 | ok | NEW! + n*19996 | o*5000 | **no** |
| 63 | 1 replaced | memfs network | 1000 ms | none (control) | - | new | n*20000 | n*20000 | ok | NEW! + n*19996 | o*5000 | yes |
| 64 | 2 in place | memfs network | 1000 ms | handle and view | read-write | same | n*20000 | o*5000 + NUL*3192 + n*11808 | ok | NEW! + o*4092 + n*15904 | - | **no** |
| 65 | 2 in place | memfs network | 1000 ms | handle and view | read | same | n*20000 | o*5000 + NUL*3192 + n*11808 | ok | NEW! + o*4092 + n*15904 | - | **no** |
| 66 | 2 in place | memfs network | 1000 ms | view only | read-write | same | n*20000 | o*5000 + NUL*3192 + n*11808 | ok | NEW! + o*4092 + n*15904 | - | **no** |
| 67 | 2 in place | memfs network | 1000 ms | view only | read | same | n*20000 | o*5000 + NUL*3192 + n*11808 | ok | NEW! + o*4092 + n*15904 | - | **no** |
| 68 | 2 in place | memfs network | 1000 ms | handle only (control) | read-write | same | n*20000 | n*20000 | ok | NEW! + n*19996 | - | yes |
| 69 | 2 in place | memfs network | 1000 ms | handle only (control) | read | same | n*20000 | n*20000 | ok | NEW! + n*19996 | - | yes |
| 70 | 2 in place | memfs network | 1000 ms | none (control) | - | same | n*20000 | n*20000 | ok | NEW! + n*19996 | - | yes |
| 71 | 1 replaced | memfs disk, as shipped | 1000 ms | handle and view | read-write | old | o*5000 | o*5000 | ok | n*20000 | NEW! + o*4996 | **no** |
| 72 | 1 replaced | memfs disk, as shipped | 1000 ms | handle and view | read | old | o*5000 | o*5000 | ok | n*20000 | NEW! + o*4996 | **no** |
| 73 | 1 replaced | memfs disk, as shipped | 1000 ms | view only | read-write | old | o*5000 | o*5000 | ok | n*20000 | NEW! + o*4996 | **no** |
| 74 | 1 replaced | memfs disk, as shipped | 1000 ms | view only | read | old | o*5000 | o*5000 | ok | n*20000 | NEW! + o*4996 | **no** |
| 75 | 1 replaced | memfs disk, as shipped | 1000 ms | handle only (control) | read-write | old | o*5000 | o*5000 | ok | n*20000 | NEW! + o*4996 | **no** |
| 76 | 1 replaced | memfs disk, as shipped | 1000 ms | handle only (control) | read | old | o*5000 | o*5000 | ok | n*20000 | NEW! + o*4996 | **no** |
| 77 | 1 replaced | memfs disk, as shipped | 1000 ms | none (control) | - | new | n*20000 | n*20000 | ok | NEW! + n*19996 | o*5000 | yes |
| 78 | 2 in place | memfs disk, as shipped | 1000 ms | handle and view | read-write | same | n*20000 | o*5000 + NUL*3192 + n*11808 | ok | NEW! + o*4092 + n*15904 | - | **no** |
| 79 | 2 in place | memfs disk, as shipped | 1000 ms | handle and view | read | same | n*20000 | o*5000 + NUL*3192 + n*11808 | ok | NEW! + o*4092 + n*15904 | - | **no** |
| 80 | 2 in place | memfs disk, as shipped | 1000 ms | view only | read-write | same | n*20000 | o*5000 + NUL*3192 + n*11808 | ok | NEW! + o*4092 + n*15904 | - | **no** |
| 81 | 2 in place | memfs disk, as shipped | 1000 ms | view only | read | same | n*20000 | o*5000 + NUL*3192 + n*11808 | ok | NEW! + o*4092 + n*15904 | - | **no** |
| 82 | 2 in place | memfs disk, as shipped | 1000 ms | handle only (control) | read-write | same | n*20000 | n*20000 | ok | NEW! + n*19996 | - | yes |
| 83 | 2 in place | memfs disk, as shipped | 1000 ms | handle only (control) | read | same | n*20000 | n*20000 | ok | NEW! + n*19996 | - | yes |
| 84 | 2 in place | memfs disk, as shipped | 1000 ms | none (control) | - | same | n*20000 | n*20000 | ok | NEW! + n*19996 | - | yes |
<!-- /s7:results -->

The CI runs: [the first](https://github.com/andrewheberle/flarefs/actions/runs/51505878609), with the first 60 rows of the matrix, [the second](https://github.com/andrewheberle/flarefs/actions/runs/51506371171), with 72, and [the third](https://github.com/andrewheberle/flarefs/actions/runs/51508234338), with all 84 here. Every row that ran more than once had the same result each time.

## What the rows show

### Case 1: a replaced file

With an older view, kept with or without its handle (rows 15 to 18, and the same rows of each configuration after them), the new open joins the replaced file:

- **The ID is the replaced file's.** WinFsp's driver answers the file ID from its FileNode, the one it found by name, and not from the file memfs opened.
- **`ReadFile` is right.** It reaches memfs with the new open's own context, which is the new file.
- **The view is wrong.** It's a view of the older file's data section: its 5,000 bytes, then NULs to the 20,000 bytes the new open reports.
- **The write goes to the older file.** `rN.old` gets `NEW!`, and `rN` keeps `n*20000`. With a file info timeout of 0, `rN.old` also grows to 20,000 bytes.

The first control (rows 19 and 20) shows the join is there even without a view, as the ID is still the replaced file's. There's no data section to share, so the new open's view is of the new file, and every other column is right. With no older open (row 21), the new open gets a FileNode of its own, and every column is right.

### Case 2: content changed in place

The ID is the same file's, as it should be. With an older view (rows 22 to 25, and the same rows after them), the new open's view shows `o*5000 + NUL*3192` in its first 8 KiB, the two pages the older view had read, and `n` after them. The driver's notification does try to purge the cached pages, but a section that's mapped can't be purged, and nothing reports that. winfsp/winfsp#702 is about the same dropped result.

Writing `NEW!` through the new view makes page 0 dirty, and the flush writes all of it: `rN` becomes `NEW! + o*4092 + n*15904`. So 4,092 bytes of the new content are replaced with the older content, and the program is told the write succeeded. FlareFS keeps each open's version apart (#617), so there the write went to a copy of the older version (#630). memfs has one version of a file, so the stale page overwrites the current one, which is worse.

The controls (rows 26 to 28) are right in every column.

### The read-only older open

In #580, a write through the new view was lost when the older open could only read, and `FlushViewOfFile` failed with access denied. With memfs the write lands in the older file and the flush succeeds, in every such row.

That's the same cause, seen from a file system that doesn't check. The write reached memfs with the older open's context. The program doesn't record which context each write came with, but it can only have been that one, as it's the only context that names the older file: the new open's names the new file. So WinFsp sends the paging write through the open that created the data section, even when that open was granted only read access. memfs writes what it's given. FlareFS's client checks the open's access and refuses the write, so the write is lost. Either way, the program that wrote through the new view can't save to the new file, though it opened it for writing.

### Disk or network, 0 or 1,000 ms

They make no difference, except that with a timeout of 0, a replaced file written through the new view grows to the new file's size.

### memfs as shipped

memfs keeps its file context for each of the driver's FileNodes, rather than for each open. Then a joined open is handed the older file's context as well as its FileNode, so in case 1 even `ReadFile` reads the replaced file, whenever the older open is there, with or without a view (rows 71 to 76). Case 2 is the same as with a context for each open.

memfs's own reference counts then go wrong, as the joined open's Close releases the older file, which it never opened. The program keeps a reference of its own to the older file, or memfs would free it while it's still in memfs's table. That may be the wild pointer in memfs that winfsp/winfsp#513 reports after renames and new files of the same names.

## Why

WinFsp's driver keeps one FileNode for each open name, in a table by name. On an open, the user-mode file system opens the file and replies with its context and `FileInfo`, which includes its `IndexNumber`. Then `FspFsvolCreateComplete` calls `FspFileNodeOpen`, which looks the name up. If it finds a FileNode, the open uses that one ([`create.c`, at the join](https://github.com/winfsp/winfsp/blob/ada6de157df4fa99f5a866b6ac7af66918d6d838/src/sys/create.c#L1084-L1130), and [`file.c`, `FspFileNodeOpen`](https://github.com/winfsp/winfsp/blob/ada6de157df4fa99f5a866b6ac7af66918d6d838/src/sys/file.c#L611-L793)):

```c
if (FileNode != OpenedFileNode)
{
    FspFileNodeDereference(FileNode);
    FileDesc->FileNode = FileNode = OpenedFileNode;
}
```

The new FileNode, with the new file's `IndexNumber`, is dropped without a comparison. Every open of a FileNode shares its `SectionObjectPointers`, so the new open's view uses the data section the older view created. Windows does that section's paging I/O through the file object that created it, which is the older open's.

A rename or a change made behind the driver never reaches the FileNode table. `FspFileSystemNotify` only invalidates caches. Its work item flushes and purges the FileNode's cache ([`FspFileNodeInvalidateCachesAndNotifyChangeByName`](https://github.com/winfsp/winfsp/blob/ada6de157df4fa99f5a866b6ac7af66918d6d838/src/sys/file.c#L2374-L2410)), but `CcPurgeCacheSection` fails on a section that's mapped, and the result is dropped. The FileNode stays under its name for as long as the older view lasts.

## For FlareFS

- The client's refusals for #580 and #630 stay. Nothing in WinFsp 2.2 lets a file system avoid the join, and its `master` has nothing newer.
- #648, with the older open still there and mapped, reproduces as the issue expected. The client can't tell whether an open is mapped for reading, so the issue stays open until WinFsp offers a way.
- When a WinFsp release changes any of this, this spike's CI fails on the rows that changed.
