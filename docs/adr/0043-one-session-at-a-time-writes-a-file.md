# One Session at a time writes a file

A file open for writing in one **Session** can't be opened for writing in another, whatever either **Share mode** says. An `Open` that asks for write access, or whose disposition overwrites or supersedes the file, is refused with a **Sharing violation** (`CODE_SHARING_VIOLATION`) while another **Session** has a **Handle** on it with write access. The same goes for a POSIX delete or a POSIX rename onto the file, which Linux reports as `EBUSY`, and for marking it **Delete pending**, so nothing is left to go when its writer closes it. A classic rename onto it was already refused, as is one onto any file another **Session** has open (ADR 0007). Other **Sessions** can still open it to read, and see its last **Commit**. It applies to every file, with no opt-out, and a **Session** never blocks itself. Two users on one terminal server are two **Sessions**, and do block each other, as their locks don't reach each other either.

This replaces ADR 0009's rule for two machines. Applications such as Access and SQLite share read and write and coordinate with byte-range locks, which stay on the machine that takes them, so both machines were let in. One machine's work then ended up in a **Conflicted copy** that can't be merged into a database, which users count as lost work, even once its save was reported as failed (#434). Refusing the second writer is what a file server's users expect of a file in use: Access says the file is in use, and SQLite opens the database read-only, so its first write fails with `SQLITE_READONLY`. Multi-machine databases stay unsupported, as they were.

The check is one indexed read of the file's **Handles**, beside the **Share mode** check an open already makes, so it adds no requests and no rows written. When the client is refused an open for writing, it logs who holds the file, with the **Principal** and machine, from the server's list of the file's **Handles**, at most once a minute per file.

## Considered Options

- **Conflicted copies for databases, with the failed save reported** (#434): kept for documents, where the copy is the other version of a file a person can compare. A database's copy can't be merged back, and the second machine's work is still out of it.
- **An opt-out for files that need two writers,** such as a log shared by several machines: none is known that can't use one file per machine, and an opt-out brings back the lost work for anyone who sets it wrongly.
- **Byte-range locks shared across machines,** so multi-user databases work:
  - **Windows can't do it through WinFsp.** Its driver completes every lock in the kernel (`src/sys/lockctl.c` calls `FsRtlProcessFileLock`), and never tells the file system. It needs a change to a signed kernel driver, or a local SMB server in WinFsp's place. Linux could, through go-fuse's `EnableLocks`.
  - **Granting a lock is the easy part.** For the lock to protect anything, taking one must refresh what the machine has cached, and releasing one must first **Commit** what it wrote.
  - **A lock's range doesn't say what it protects.** SQLite locks bytes at 1 GiB, whatever page it writes, and Access places its locks in the `.laccdb`, a different file from the data. So a release must commit, and a grant must refresh, every file the application has open.
  - **Commits replace the whole file's content.** Two machines writing different ranges under different locks still conflict, unless a stale **Commit** is rebased onto the new **Generation**.

## Consequences

- A program that opens a file for writing and never writes, or a log held open by several machines, blocks the others. `flarefs history --restore` in place is refused while another **Session** has the file open for writing.
- Until a reconnect resumes its **Session** (#414), a dropped connection releases its **Handles** at once, and a client reconnecting after a drop the server hasn't noticed meets its own old **Session**'s write **Handle**, which refuses its re-registration. The open then fails, and its unsaved changes go to a **Conflicted copy** (#434). So no release carries this without #414 and #416.
- A Windows program that opens a file with `FILE_DELETE_ON_CLOSE` deletes it at the open's Cleanup, which WinFsp can't fail. Refused there, the file stays, the client logs it, and the program believes it deleted the file.
- The Windows share checks against NTFS list the refused second writer and the refused **Delete pending** mark as deliberate differences.
