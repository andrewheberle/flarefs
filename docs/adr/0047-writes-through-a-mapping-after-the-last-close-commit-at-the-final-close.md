# Writes through a mapping after the last close commit at the final Close

A program can map a file into memory, close it, and go on writing through the mapping. The client commits at the close (FUSE's flush, or Windows' Cleanup), so those writes came after the last **Commit**. They stayed in the **Working copy**, with no error, and other **Sessions** never saw them, unless a later save of the file on the same machine or a **Recovered copy** at the next start picked them up (#585). They're now committed when the operating system lets go of the open, once its last mapping has gone. That's the last point at which the client hears of the open.

- **Only if something was written after the last flush.** An open with no such writes makes no extra call, so an ordinary save costs what it did.
- **A Commit that failed at the close is handled as before.** On Linux, `close` returned the error to the application, so it isn't tried again at the release. On Windows, Cleanup can't return an error, so the client logs it, and Close tries the **Commit** once more.
- **Linux commits at FUSE's release,** through the **Handle** the open still holds until then.
- **Windows commits at WinFsp's Close.** Cleanup has released the **Handle** by then, so other **Sessions** can open the file as soon as it's closed (ADR 0006). The client opens the file again, at the path its ID has now, commits, and releases that **Handle**. The open asks only to write and shares everything, whatever the first one asked for, so another **Session** that only reads the file doesn't stand in its way unless it denies writing. If the open is refused, as when another **Session** has opened the file for writing since (ADR 0043), or the file is gone, the changes go to a **Conflicted copy**, and the log says who has the file.
- **A failure is logged, and no application is told.** The changes then stay in the **Working copy**, for the file's next save on this machine or a **Recovered copy** at the next start (ADR 0014). One that goes to a **Conflicted copy** is an exception to the rule that the save that makes one is reported as failed: there's no save left to fail.

## Considered Options

- **Committing after each write that follows the close.** Other **Sessions** would see changes sooner, but the kernel writes mapped pages back in batches of its own choosing, so one change could make many **Commits**, each of a state the program never chose.
- **Committing on a timer** while the mapping is written. It bounds how long a long-lived mapping goes uncommitted, but it also commits states the program never chose. It can be added later if a program needs it.
- **Holding the Handle until the final Close on Windows,** as Linux does. The client can't tell whether a file is mapped, so every close would keep other **Sessions** out for longer, undoing the early release (#125).

## Consequences

- **A mapping held open for a long time commits only when it's unmapped.** On Linux a program can commit sooner with `msync(MS_SYNC)`, which reaches the client as an fsync. On Windows `FlushViewOfFile` only writes the pages, and flushing the file needs a handle the program has closed.
- **On Linux, a mapping keeps its open's Handle,** as before, so other **Sessions** can't open the file for writing until it's unmapped (ADR 0043).
- **On Windows, a first write that comes after another Session changed the file fails.** If this machine had written the file before the close, its **Working copy** holds the content the view shows, so the change goes to a **Conflicted copy**. If it hadn't, the client would have to mix the write into content the program never read, so it refuses it, as it does for any open the file changed under (#434). `FlushViewOfFile` returns the error, but a program that doesn't flush isn't told, so the client logs a warning.
- **On Linux, the kernel can send a mapping's writes through another open** for writing of the same file on the same machine. They're then committed when that open next closes, syncs or is released, which can be after the unmapping.
- **Unmapping doesn't wait for the Commit,** as both kernels send the release or Close without waiting for its reply. On Linux, a program that needs to know its changes are saved calls `msync` first, as it would on a local disk. On Windows it must flush its file handle before closing it.
- One more **Commit**, with its uploads, for each open written this way, for content that wasn't being saved at all. On Windows there's also an Open and a Release.
