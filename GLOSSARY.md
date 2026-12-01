# FlareFS

A distributed file system for knowledge workers: many machines mount the same **Volume** at once, and a document opened for editing on one machine is protected from edits on another.

## Language

**Volume**:
A self-contained tree of files and folders that clients mount.
_Avoid_: Share, drive, bucket

**Session**:
One running client's connection to a **Volume**; it owns that client's **Handles**.
_Avoid_: Client, mount, connection

**Handle**:
One open of a file that the **Volume** knows about, held by a **Session**, carrying the access it was granted and its **Share mode**.
_Avoid_: Lease, lock

**Working copy**:
A **Session**'s local copy of an open file's content, shared by all of that **Session**'s **Handles** on the file.
_Avoid_: Cache, buffer

**Commit**:
Making a file's changed content part of the **Volume**, so other **Sessions** see it the next time they open it.
_Avoid_: Upload, sync, save (a user's save may or may not lead to a **Commit**)

**Share mode**:
What a **Handle** allows other **Handles** on the same file to do: read, write and/or delete.
_Avoid_: Share access, deny mode

**Sharing violation**:
The refusal of an open, rename or delete because it conflicts with another **Handle**'s access or **Share mode**.

**Locked**:
What a user sees when their open meets a **Sharing violation**, such as Office's "locked for editing". A user-facing outcome, not part of the model.
_Avoid_: Calling a **Handle** or a **Share mode** a lock
