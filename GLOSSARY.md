# FlareFS

A multi-user file system for knowledge workers: many machines mount the same **Volume** at once, and a document opened for editing on one machine is protected from edits on another.

## Language

**Volume**:
A self-contained tree of files and folders that clients mount.
_Avoid_: Share, drive, bucket

**Volume size**:
The most **Used space** a **Volume** may hold, set by the operator. A **Volume** without one is unlimited.
_Avoid_: Quota, capacity, disk size

**Used space**:
The sum of the sizes of a **Volume**'s live files, including any that are **Delete pending**, but not their **Generation history**, deleted files still kept, or what deduplication saves.
_Avoid_: Storage used, R2 usage, disk usage

**Session**:
One running client's connection to a **Volume**; it owns that client's **Handles**.
_Avoid_: Client, mount, connection

**Device**:
One user's account on a machine that mounts **Volumes**, or a **Service account** wherever its key is used, known to each **Volume** across its **Sessions**. It keeps that **Volume**'s cached content and **Working copies** on its disk, in as many cache folders as its mounts use.
_Avoid_: Machine, client, host

**Device settings**:
Settings a **Volume** gives each **Device** that mounts it: the same for every **Device**, unless one has its own. A **Device** applies them wherever it hasn't set its own.
_Avoid_: Remote config, policy

**Deployment store**:
The one place that will hold a deployment's **Volumes**, people, **Roles** and **Service accounts**, and the record of who changed them. Not built yet (ADR 0054): today the first three are in the Worker's config, accounts are in KV, and no such record is kept.
_Avoid_: Directory, registry, user database

**Principal**:
The person a request acts for, named by the email their identity provider signed in.
_Avoid_: User account, identity, login

**Person**:
Someone a deployment knows by an ID of FlareFS's own, whatever their email is now. Not built yet (ADR 0054): today a person is known only by their email.
_Avoid_: User, member, account

**Service account**:
A **Principal** for a caller with no person to sign in, such as a scheduled **Backup**, a CI job or an agent, issued by the operator with a key and named `svc:<name>`.
_Avoid_: Bot, robot user, API user

**Role**:
What a **Principal** may do on one **Volume**, by that **Volume**'s config: **Editor** or **Viewer**.
_Avoid_: Permission, access level, scope (what a **Service account**'s key reaches)

**Editor**:
A **Principal** who can read and change everything on a **Volume**, its history included.
_Avoid_: User, writer, member

**Viewer**:
A **Principal** who can read the current content of everything on a **Volume**, and can't change it, or see its earlier **Generations**, its deleted files or who saved what.
_Avoid_: Reader, read-only user, guest

**Grant**:
A **Principal**'s permission for one client (a **Device**, the web app or an MCP client) to act for them, which outlives that client's **Sessions** until it expires or is revoked.
_Avoid_: Login, token, Session

**Chunk pass**:
A **Session**'s proof, handed to its client, that the client may upload and download its **Volume**'s chunks until the **Session**'s sign-in next expires.
_Avoid_: Chunk token, capability, ticket

**Signed out**:
The state of a mount whose sign-in has ended: it stays mounted, refuses every call, and keeps its saves on the **Device** until its user signs in again (ADR 0044).
_Avoid_: Logged out, expired, disconnected (Offline is a dropped connection that's reconnecting)

**No access**:
The state of a mount that the server refuses while its sign-in or key is still good, as when its **Principal** isn't on the **Volume**'s `users` or `viewers` list. It behaves as a **Signed out** one does, but signing in again as the same **Principal** doesn't help. It asks the server again while it's used, and goes on by itself once the server lets it in, or once its user signs in as a **Principal** the server does let in (ADR 0044).
_Avoid_: Signed out (its user can end that, by signing in again), forbidden, locked out, revoked

**Handle**:
One open of a file that the **Volume** knows about, held by a **Session**, carrying the access it was granted and its **Share mode**.
_Avoid_: Lease, lock

**Hold**:
The time a **Volume** keeps a **Handle** after its **Session**'s connection drops, so that the same client can come back to it. Every **Handle**'s is 90 seconds today (ADR 0040), and ADR 0054 says what a longer one would need.
_Avoid_: Lease, lock, checkout, grace (ADR 0040's word for the 90 seconds only)

**Working copy**:
A **Session**'s local copy of an open file's content, shared by all of that **Session**'s **Handles** on the file. It holds what's been written, and reads the rest from the **Generation** it was filled from or last committed (ADR 0038).
_Avoid_: Cache, buffer

**Commit**:
Making a file's changed content part of the **Volume**, so other **Sessions** see it the next time they open it.
_Avoid_: Upload, sync, save (a user's save may or may not lead to a **Commit**)

**Pending commit**:
A saved state of a file's **Working copy**, waiting on its **Session**'s machine to be committed: an application has closed or flushed the file, but other **Sessions** don't see the change yet.
_Avoid_: Queued upload, unsynced, dirty (a dirty **Working copy** holds changes no application has saved)

**Generation**:
One committed state of a file's content. Each **Commit** creates the file's next **Generation**.
_Avoid_: Revision, version number

**Generation history**:
A file's earlier **Generations** that the **Volume** keeps for a while, so that one can be restored.
_Avoid_: Version history, versions, revisions

**Conflicted copy**:
A new file holding a **Session**'s changes when its **Commit** would replace a **Generation** that **Session** never saw, or when a reconnect couldn't register its **Handle** on the file again, so that neither person's work is lost. The save that makes one is reported as failed.
_Avoid_: Conflict file, duplicate

**Recovered copy**:
A new file holding changes a **Session** never committed because its client stopped, saved beside the file at the client's next start, so that the file keeps its last complete save.
_Avoid_: Backup, autosave, Conflicted copy (nothing conflicted)

**Rollback**:
A whole **Volume** returned to an earlier moment in the last 30 days, through its object's point-in-time recovery, undoing everyone's work since.
_Avoid_: Restore (a **Generation** or a **Backup** is restored), revert

**Incarnation**:
A value a **Volume** changes when it's rolled back, so that a client knows the IDs it has cached may now name other files.
_Avoid_: Epoch, version

**Backup**:
A copy of a **Volume** kept outside the Cloudflare account. All of its files, but not their **Generation history**, can be restored into a new **Volume**, single files into any **Volume**, and lost chunks into the one it was taken from.
_Avoid_: Recovered copy

**Snapshot**:
A **Volume**'s files and history at one time, as a **Backup** holds them. Each run of a **Backup** adds one.
_Avoid_: Backup (the whole copy, with every **Snapshot** it keeps), restore point

**Share mode**:
What a **Handle** allows other **Handles** on the same file to do: read, write and/or delete.
_Avoid_: Share access, deny mode

**Sharing violation**:
The refusal of an open, rename or delete because it conflicts with another **Handle**'s access or **Share mode**, or because another **Session** has the file open for writing (ADR 0043).

**Delete pending**:
The state of a file deleted while **Handles** on it are still open: its name stays, new opens of it fail, and it is removed when the last of those **Handles** closes.
_Avoid_: Soft delete

**Locked**:
What a user sees when their open meets a **Sharing violation**, such as Office's "locked for editing". A user-facing outcome, not part of the model.
_Avoid_: Calling a **Handle** or a **Share mode** a lock
