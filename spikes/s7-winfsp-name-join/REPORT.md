# A new open joins the FileNode of an older open by name, so a file changed behind the driver is mapped with the older data section

*A draft for WinFsp's issue tracker, for the maintainer of FlareFS to post (#584). Nothing here has been sent. Post only what's below the line, and check that the commit link is the one to share.*

---

## Bug Report

When a file changes other than through the driver, a new open of its name can still be given the FileNode of an older open. If the older open has the file mapped, the new open's mapped view shares the older data section. It shows the older content, and what's written through it goes to the older file, with no error.

This affects any file system whose files can change behind the driver: network file systems, and anything that syncs files from elsewhere. Programs that only use `ReadFile` and `WriteFile` aren't affected. It needs one program to keep a view of the file while the file changes, and another to open the file and map it. We found it in a network file system's tests, and reproduced it with memfs alone.

### How to Reproduce

The reproduction is one program, which builds against the WinFsp SDK and includes `tst/memfs/memfs.cpp`. It mounts memfs and, in the same process, changes memfs's file table directly. That's the back door, which never goes through the mount. Then it calls `FspFileSystemNotify` for the change. It runs every case on NTFS too, changing the file there through ordinary calls.

**Case 1, the file is replaced:**

1. Create `doc` with 5,000 bytes of `o`. Open it, map it and read the view, and keep the view.
2. Through the back door, rename `doc` to `doc.old`, and put a new file at `doc`, with its own `IndexNumber` and 20,000 bytes of `n`.
3. `FspFileSystemNotify`: `\doc` removed, `\doc.old` and `\doc` added.
4. Open `doc` again. Read it with `ReadFile`. Then map it, read the view, write `NEW!` at its start, and call `FlushViewOfFile`.

**Case 2, the content changes in place:** the same, except that in step 2 the back door gives the same file 20,000 bytes of `n`, and step 3 notifies `\doc` modified.

| | NTFS | memfs |
|---|---|---|
| Case 1: the new open's file ID | the new file's | the **old** file's, while the old file is open, even if it was never mapped |
| Case 1: `ReadFile` | the new file | the new file |
| Case 1: the new view | the new file | the **old** file's 5,000 bytes, then 15,000 NULs |
| Case 1: after the write and flush | the new file has `NEW!` | the flush succeeds, the **old** file has `NEW!`, and the new file is unchanged |
| Case 2: the new view | the new content | the **old** content in the two pages the old view had read, then the new content |
| Case 2: after the write and flush | `NEW!`, then the new content | `NEW!`, then **4,092 bytes of the old content**, then the new content |

It's the same with memfs as a disk or a network file system, with a `FileInfoTimeout` of 0 or 1,000 ms, and whether the first open's handle is kept or closed with only its view left. With the first open only able to read, the write still reaches the file system, with that read-only open's file context, and memfs writes it to the old file. Without the old view, and with a file context for each open, every result matches NTFS's, except case 1's file ID while the old file is still open.

These results are with memfs's file context set to `UserContext2`, one for each open. With memfs as shipped, a context for each FileNode, the joined open is also handed the old file's context, so in case 1 even `ReadFile` reads the old file.

### Where it happens

`FspFsvolCreateComplete` calls `FspFileNodeOpen`, which finds the open name's FileNode in the context table. If there is one, the new open uses it, and the FileNode for the file the file system just opened is dropped, with its `IndexNumber` never compared ([`src/sys/create.c`](https://github.com/winfsp/winfsp/blob/ada6de157df4fa99f5a866b6ac7af66918d6d838/src/sys/create.c#L1084-L1130)):

```c
if (FileNode != OpenedFileNode)
{
    FspFileNodeDereference(FileNode);
    FileDesc->FileNode = FileNode = OpenedFileNode;
}
```

The opens then share the FileNode's `SectionObjectPointers`, so the new view uses the old data section, whose paging I/O goes through the old open's file object. `FspFileSystemNotify` can't undo this: its work item flushes and purges the cache ([`FspFileNodeInvalidateCachesAndNotifyChangeByName`](https://github.com/winfsp/winfsp/blob/ada6de157df4fa99f5a866b6ac7af66918d6d838/src/sys/file.c#L2374-L2410)), but a mapped section can't be purged, and the result is dropped. The FileNode keeps its name until the old view goes.

### What would fix it

- **Case 1:** compare the `IndexNumber` the file system returned with the FileNode's on a join. When they differ, don't join: give the new open a FileNode of its own and take the old one out of the name table, or else fail the open.
- **Case 2:** the file is the same, so comparing IDs can't help. Either of these would:
  - a way for a file system to refuse mapping through one open, so that it can refuse to map a version other than the open's;
  - or a way for it to be told when a file is mapped for reading. A file system finds out about writable mappings when their pages are written, but nothing tells it about mappings that only read.

Or, for both cases at once: when a notification's purge fails because the section is mapped, take the FileNode out of the name table, so that the next open gets a new FileNode and a new section.

### Related

- winfsp/winfsp#702 asks for the notification's flush to be synchronous and to return its status. This is a case where the status matters: the purge fails, and the next open is given the stale section.
- winfsp/winfsp#513 reports files losing their content in memfs after renames and new files of the same names, and suspects this same join. With memfs's own file context, a joined open's Close releases the old file's memfs node, which it never opened. That may be the wild pointer winfsp/winfsp#513 mentions.

### Getting the reproduction

The program, with the commands to build and run it, is at [`62116a8`](https://github.com/andrewheberle/flarefs/tree/62116a866d25458a5d9faaaa8d281ed93199e19b/spikes/s7-winfsp-name-join). It needs Visual Studio with C++, WinFsp 2.2 with its Developer feature, and a checkout of WinFsp's v2.2 tag. Its `FINDINGS.md` has the result of each of its 84 rows, from a CI run.

### Behaviors

Expected: the new open, and its view, are of the file the file system opened, as on NTFS.

Actual: the new open's view is of the older file, and writes through it go there.

### Environment

- OS version and build: Windows Server 2025 Datacenter 24H2, build 26100.34034
- WinFsp version and build: 2.2.26323 (v2.2, commit ada6de1)
