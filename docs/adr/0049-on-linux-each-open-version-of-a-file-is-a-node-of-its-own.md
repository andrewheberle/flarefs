# On Linux, each open version of a file is a node of its own

Status: built. Decided 23 December 2026.

An open reads one version of its file throughout, even once another **Session** has saved the file (ADR 0043). On Linux the client's answers did, but what programs read didn't. The kernel keeps one set of cached pages and one size for each FUSE node, shared by every open of it, and a file's node was its ID, whichever version an open was on. So a program that opened the new version could read pages of the old one in the middle of it, with no error, and one still reading the old version stopped early if the new one was shorter (#619). Now a node is one version's while it's open: when another **Session** saves a file that's open here, the file gets a new node, as if it had been replaced.

- **A file's node is its ID until then.** The new node has an ID the client makes up, counting down from the second largest there is, far from the server's: go-fuse answers requests for the largest itself. The older node is left to the opens it has. A file that isn't open keeps its node, as no open is on an older version.
- **Opens are on one version if they share a Working copy.** That's what decides which content they read, so it also decides which node they get. This machine's own **Commits** take their opens to the next version together, so they stay on one node.
- **The kernel finds the new node by looking the name up.** A push of changed content has the kernel forget the name, so the next use of it looks it up. A program can get there first, as the kernel keeps a name for a second. An open, or a size change by name, that reaches the older node is then answered with `ESTALE`, which has the kernel look the name up again and try once more. The program doesn't see that.
- **The older node goes on showing its version's size and times,** so its opens read to its end. The file's other attributes are the same for both.
- **Programs see one file.** `st_ino` is the file's ID on every node.
- **A file that has had a second node never goes back to its ID,** even once every open has closed, as the kernel may still have the older node cached. The client forgets a node it made up once the kernel has, if the file has moved on from it.

Windows is unchanged. Opens of two versions there read the right ones, by the same test on a real mount. That test doesn't map the file: a newer version's mapped views on Windows were looked at with #615 and #630, and ADR 0047 says what they do.

## Considered Options

- **Turning off the kernel's cache for the newer open** (`FOPEN_DIRECT_IO`) while an older one is open. The new open then reads correctly, but the older one still stops early if the file got shorter, nothing the new one reads is cached, and kernels before 6.6 refuse a shared mapping of such a file.
- **Accepting the mix.** It goes against ADR 0006's data integrity rule: no program sees an error, so a copy made of the file is corrupt and nothing says so. One long-lived reader is enough to cause it.
- **A node for every Generation,** open or not. The kernel would drop its cache of a file at each save elsewhere, which it does anyway, but every file saved would leave a node behind to forget, for nothing.

## Consequences

- **A FUSE node ID is no longer always a file ID.** Only the Linux adapter knows the difference (`internal/gofuse/nodes.go`): everything behind it still uses file IDs.
- **Tools such as `lsof` show an older open as deleted,** as they do for a file that was replaced.
- **File locks aren't shared between programs on different versions.** Those on the older one can only read, as the client refuses their writes (#434).
- **An older version can't be opened again through `/proc/self/fd`,** which has no name to look up: the program gets `ESTALE`. Opening the file by its name gives the newest version.
- **`fchmod` and `futimens` through an older open change the file,** as those attributes aren't a version's. FUSE doesn't say that they came through an open.
- The client keeps a few words for each file that was saved elsewhere while it was open here, until the unmount.
- No more calls to the server, and nothing more is stored: the lookups are answered from the metadata cache.
