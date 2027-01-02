# A file has one name

Status: built. Decided 16 December 2026.

A file or folder has one name, in one folder, for as long as it exists. FlareFS refuses hard links, on Linux and Windows, and Windows junctions. Linux clients answer `link()` with `EPERM`, and the Windows client offers neither hard links nor reparse points.

The tables would allow a second name, as folder entries map a name to an ID (ADR 0002). The rules built on them wouldn't:

- **Deletes and renames** (ADR 0007) ask whether a **Handle** is open on the file, or on anything inside the folder. With several names, a **Delete pending** mark would have to belong to a name rather than the file, and renaming one folder could be refused because of a document opened through another.
- **Share modes** apply to the file, so a document could be **Locked** for someone through a name they've never seen, in a folder they don't know about.
- **Every entry the server sends carries one parent and one name.** The clients' caches, the changes pushed to them and Windows' change notifications all find a file's path from those.

Plenty of workloads do need hard links, such as snapshot backups made with `rsync --link-dest`, and package stores such as pnpm's. FlareFS isn't built for those right now. It's built for documents, which don't need hard links, and these rules are what protect them. Hard links aren't impossible, but supporting them would be a very heavy lift: each rule above would have to be redesigned around files with several names. If FlareFS ever takes on those workloads, this decision can be revisited.

Junctions are ruled out for a different reason: their targets are absolute paths on one machine, which mean nothing to the **Volume**'s other clients.

Symbolic links are a separate question, as a link would be an entry of its own with one name. They're refused today, and #91 decides them if a real use appears.

## Considered Options

- **Hard links on Linux only:** the second name would still be on the **Volume**, so Windows clients would meet every problem above without being able to make or recognise such a file.
- **A link made as a copy:** the program would believe that the two names are one file, and a change through one would silently not reach the other.

## Consequences

- A program that tries to make a hard link gets an error, and has to copy instead. One that can't won't work on a **Volume**.
- A file's link count is 1, or 0 once its name has gone while it's still open.
