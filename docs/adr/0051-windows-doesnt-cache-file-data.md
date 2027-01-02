# Windows doesn't cache file data

Status: built. Decided 24 December 2026.

Every read on a Windows mount goes to the client, and `FileInfoTimeout` stays finite, so WinFsp caches metadata for 1 s (#128) but never file data. WinFsp turns Windows' Cache Manager on for an open only when `FileInfoTimeout` is infinite. So the mount refuses any timeout longer than a day, and `TestNewRefusesAFileInfoTimeout` checks that.

- **Opens of two versions would read each other's pages.** WinFsp has Windows keep one set of cached pages and one size for each file name, shared by every open of it ([read.c](https://github.com/winfsp/winfsp/blob/ada6de157df4fa99f5a866b6ac7af66918d6d838/src/sys/read.c#L250-L257)). When another **Session** saves a file that's open here, a program that opens the new version could be given pages of the old one, and the program still on the old version could stop early if the new one is shorter. Neither sees an error, which [ADR 0006](0006-share-modes-checked-against-other-sessions.md)'s data integrity rule doesn't allow. Both happened on Linux, whose kernel caches file data, as [#619](https://github.com/andrewheberle/flarefs/issues/619) measured on a real mount. [ADR 0049](0049-on-linux-each-open-version-of-a-file-is-a-node-of-its-own.md) fixed it there with a node for each open version. WinFsp goes by name and has no equivalent.
- **A Commit could go out without its content.** WinFsp has Windows write back what it's holding before a close only at the file's last open on this machine ([file.c](https://github.com/winfsp/winfsp/blob/ada6de157df4fa99f5a866b6ac7af66918d6d838/src/sys/file.c#L875-L887)). With another open here, the client's **Commit** at Cleanup could run before the written pages reach the **Working copy**.

Both reasons rest on WinFsp 2.2's source and on what #619 measured on Linux. Nobody has run a Windows mount with file data cached, or measured what it would gain there.

## Considered Options

- **Caching file data.** The client already keeps the last 8 MiB of chunks it read in memory, and answers a 4 KiB read from them in about 3 µs, by its own benchmark on Linux. What's left to save is the trip from Windows to the client and back, estimated at 0.05 ms from another file system's figures in WinFsp's issue 702: about 0.13 s over 10 MiB read 4 KiB at a time, also an estimate. Office hardly reads: in CI's replay of Word opening, saving and closing a document, 5 of 432 calls were reads. No server call would be saved.
- **Caching only files opened to read.** That avoids the second reason, but not the first: the program still on the older version stops early, so ADR 0006's integrity rule would need an exception. It would also need a change to our go-winfsp fork, change notifications that are never dropped, and a purge of everything cached when a reconnect can't catch up ([ADR 0048](0048-a-client-catches-up-from-the-changes-log-and-keeps-its-caches.md)).
- **Leaving the newer open uncached** (WinFsp's `DisableCache`). WinFsp applies it only from the moment of an open ([create.c](https://github.com/winfsp/winfsp/blob/ada6de157df4fa99f5a866b6ac7af66918d6d838/src/sys/create.c#L1152-L1156)), so it protects the new open but not the one already there. [ADR 0049](0049-on-linux-each-open-version-of-a-file-is-a-node-of-its-own.md) turned down the same idea for Linux.

## Consequences

- **Programs that make many small reads stay a little slower than they could be.**
- **This is looked at again** if WinFsp comes to keep two versions of a file apart, or a real program is found to be slow because of small local reads.
- Mapped views are cached by Windows whatever this setting is, so they can still show an older version (#630, #648). This doesn't change that.
- No change to billable usage: reads Windows would have answered don't reach the server today either.
