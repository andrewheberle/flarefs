# A file can be created with its content in one call

Status: built. Decided 23 December 2026.

The web app uploaded a new file's chunks, created the file with an `Open`, and then made its content a **Commit**. A connection that dropped between the two left an empty file behind, and one that dropped before the **Commit**'s reply left the user not knowing whether the file was there (#623). `CreateFile` does both in one call: it takes a path, a size, the whole content as extents and, if the caller has them, the file's times. An upload is then there whole or not at all, however it ends, and no other **Session** sees it empty.

- **It leaves what the two calls leave.** The file is at **Generation** 1, with nothing in its **Generation history** but what it takes over with a name another file just left, and the `changes` log has the same two changes. It gets the same checks, by the same code, and a refusal leaves nothing behind.
- **It registers no Handle.** Nothing else can have the new file open, and there's nothing to hold it for. So a drop leaves no **Session** in its grace (ADR 0040), and nothing to release.
- **Its chunks must be in the Volume already.** It isn't held for them as a **Commit** can be (ADR 0021), as a caller uploads them first anyway.
- **There's no flag for it in `HelloResult`.** The app is deployed with its server, and a server without the call refuses it, having changed nothing.

## Settling a lost reply

A call whose reply is lost may have taken effect. The app finds out on its next **Session**, by itself, for a new file and for a replacement's **Commit** alike. It looks up the path it sent, and compares the size and then the extents of what's there with what it sent:

| What's there | The upload |
|---|---|
| The same content: for a replacement, in the same file at a newer **Generation** | Was uploaded |
| Nothing, or the file to replace still at the **Generation** it had | Wasn't, and can be tried again |
| Anything else | Can't be told, and the app says so |

- **The old connection is cut off first.** A call can still be on its way on a connection the browser has given up on, and take effect after the app has looked. So the app's `Hello` resumes the dropped **Session** while such a reply is outstanding, even if it held no **Handle**. The object then detaches the old WebSocket, and refuses anything that arrives on it.
- **The same content counts, whoever put it there.** The user has the file they wanted.
- **It's one check, and never an upload.** The user chooses to try again, as after any other failure.

## Considered options

- **The app remembers the file it created,** by its ID and **Generation**, and fills or deletes it on the next **Session**. It needs no new call, but a page closed in the gap leaves the empty file, as does an `Open` whose reply is lost, as the app never learns the file's ID.
- **An `Open` that removes the file again unless it's committed.** It covers the same drops as `CreateFile`, but needs a column on `handles`, still shows others an empty file, and keeps it for the dropped **Session**'s grace.
- **Content as a field of `Open`.** A server that doesn't know the field would ignore it and create an empty file, so it needs a flag. Most of `Open`'s other fields, such as its access and **Share mode**, would have no meaning with it.
- **An ID stored with each file, by which a caller knows its own upload.** It would tell the third row of the table apart, but costs a write for every upload to settle a rare case.

## Consequences

- A new file takes 3 messages rather than 5, and 12 rows written rather than 17. Settling a lost reply takes 2 messages, and writes nothing.
- An upload that was saved, and then changed, moved or deleted before the app looked, can't be recognised. If it's gone from its path, the app says it wasn't uploaded.
- The Go client saves its **Conflicted copies** and **Recovered copies** with it too, with the times they keep (#629). A copy takes 1 message rather than 3, and 12 rows written rather than 17. The client writes the copy's path to the **Working copy**'s state file before each call, so a later try, even after a restart, uses the same name. When a reply is lost it sends the same call again: once reconnected if the connection dropped, and at once if no reply came on a live connection. If a name a try used is taken, it compares what's there, at the Generation it had at the path, with what it's saving: the same content, whoever put it there, counts as saved, and anything else, its own earlier version included, leaves the copy to take the next free name. It doesn't fall back to the two calls on a server without `CreateFile`, as client and server are released together (ADR 0040; ADR 0055 has since promised that each works with the other's last two releases, and the servers that covers have `CreateFile`): the save fails, and the changes stay on the machine for the next try.
