# A chunk is known to the Volume only once it is in R2

Status: built, replaced in part by ADR 0020. Decided 3 December 2026.

_The rule stands. Who makes the put changed in ADR 0020: the **Volume**'s object now puts the chunk to R2 and adds its row, in place of the Worker._

A **Volume**'s `chunks` table holds a row for a chunk only once R2 has the chunk's object. The Worker adds the row after its `PUT` of the chunk succeeds, or finds the object already there, taking the length from R2's object rather than the request. `MissingChunks` answers from the table, and a **Commit** is refused if any of its extents names a hash without a row, or with a different length. So every extent of every **Generation** names a chunk that can be read, whatever the client sends.

## Considered Options

- **The Commit adds the rows** for the chunks it names. That saves a call from the Worker to the **Volume**'s object per uploaded chunk, but a buggy client could then commit a hash it never uploaded and leave a file nobody can read.
- **The Commit checks R2** for each chunk it names that has no row. That's safe, but a **Commit** of a large file (ADR 0009) would wait on tens of thousands of R2 requests.
- **Trusting the client**, with neither check.

## Consequences

- Each new chunk costs one call from the Worker to the **Volume**'s object, made in parallel with the other uploads. A chunk the client has seen in the **Volume** isn't uploaded, so it costs nothing. An unseen chunk may be uploaded although the **Volume** knows it: to save a round trip, a **Commit** asks which chunks the **Volume** lacks only when its unseen chunks total over 1 MiB (#136). Its `PUT` then finds the chunk in R2 and stores nothing, but still costs the upload, a `HEAD` and the call recording it.
- Garbage collection (Phase 4) must keep the rule under concurrent uploads. Deleting a row and then its object lets a `PUT` in between record a row for an object about to go; deleting the object first lets a **Commit** in between name it. The sweep needs a way to stop a chunk from being revived or named while it's deleted.
