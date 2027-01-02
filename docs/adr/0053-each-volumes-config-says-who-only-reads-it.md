# Each Volume's config says who only reads it

Status: built, except showing the **Role** in mounts and the web app (#772, #773). Decided 26 December 2026.

Everyone on a **Volume**'s `users` list (ADR 0034) can read and change everything in it. An office also has people, and unattended machines, that should only read: an auditor, a display, a script that copies files out. ADRs 0034 and 0036 left roles for Phase 3. This is the first of them, for a whole **Volume**, and the server holds every client to it, older ones included (#666, #771).

- **Two roles.** An **Editor** can do everything a listed user could before. A **Viewer** can read the current content of everything on the **Volume**, and changes nothing. Everyone on `users` is an Editor, so an existing config means what it did.
- **A `viewers` list beside `users`,** with entries of the same form: emails, `svc:<name>`, or `"*"`, which leaves out **Service accounts** in both lists.
  - A name beats `"*"`: with `"users": ["*"], "viewers": ["bob@example.com"]`, Bob is a Viewer.
  - The same entry in both lists is a config error, which names it.
  - A **Volume** can have `viewers` and no `users`.
- **Viewers see the present, not the past.** Earlier **Generations** and deleted files hold what someone chose to replace or remove, so they're for Editors only, by every route: the lists, a **Generation**'s extents by its number, and the MCP tools. Later history features are for Editors too.
- **Viewers aren't told who saved or deleted a file,** its current **Generation** included. `GetExtents` leaves out who saved it, when and on which machine, though the file's own times still show. Who has a file open now is a different matter, and anyone can see that.
- **Everything that changes the Volume needs an Editor:** creating, writing, renaming, deleting, setting attributes and times, committing, restoring and uploading a chunk. So does asking which chunks are missing, which only an upload needs, and only Editors are asked to upload lost chunks (ADR 0030). An `Open` is judged by what it asks for: a Viewer's is refused if it asks to write or delete, always replaces the content, or would create the file.
- **A Viewer can still block an Editor.** Opening a file with a **Share mode** that refuses others' writes registers a **Handle**, as for anyone, so an Editor can find a file **Locked** by a Viewer. Office depends on **Share modes** meaning the same to everyone, and `flarefs holders` says who it is.
- **Every call is in one group or the other.** One table in the server gives the role each call needs, and a call missing from it doesn't compile. Every MCP tool that opens a **Session** states its need too. Of the HTTP routes, only uploading a chunk needs an Editor.
- **The object decides, from its own config, for each call.** It works the role out before the call is held, restores anything or changes a row, and again when a held **Commit** (ADR 0021) lands. The role isn't stored, so a change reaches open and resumed **Sessions** as soon as the object runs the new config, without closing them.
  - If the object can't read its config, it refuses whatever needs an Editor, rather than guess.
  - If its config lists the **Principal** nowhere, but the Worker let them in, the two are on different configs just after a deploy. The object then takes the role the Worker gave when the **Session** connected, so someone just added as a Viewer isn't an Editor for those minutes.
  - *To be amended by ADR 0054, not built yet (#1082):* the lists will move to the **Deployment store**, and the object will decide from its own copy of its part, still for each call.
- **The refusal is `CODE_ACCESS_DENIED`,** which existing clients already show as access denied. An upload answers 403.
- **An Editor made a Viewer keeps the Handles they have** until they close them. A file open for writing can still take writes into its **Working copy**, as the server doesn't see those, but a held or later **Commit** is refused, so the changes stay on the **Device** and never reach the **Volume**.
- **A delete they had already marked still happens.** An Editor who marked a file **Delete pending** and is then made a Viewer can't take it back, so it's deleted as its last **Handle** closes. Their **Handle** only finishes what they did as an Editor.
- **The client is told its role** when a **Session** opens and each time it renews. It's for showing, not for enforcing. A client told none, by an older server, takes itself for an Editor.
- **A Viewer's Service account can take a Backup.** The `backup` scope reads the history too, with who saved and deleted what, but encrypted, and nothing in it can be read without the master key (ADR 0028). So a **Backup**'s account needn't be able to change the **Volume**.

## What a Viewer can still see of the past

- A file they have open stays at the **Generation** they opened, until they close it.
- Content they've read, before or after becoming a Viewer, may still be in their **Device**'s cache.
- A chunk is downloaded by its hash, and the server doesn't check that a current file uses it. So whoever knows an old chunk's exact hash can download it while the history keeps it. Hashes come only with a file's extents, so a Viewer knows those of content they could once read.
- A deleted file that's still open somewhere can be read by its ID. An open that reads and lets others do anything registers no **Handle**, so the server can't tell whether a Viewer asking for its content has it open.
- A modified client can learn that something changed before the Viewer had access, as the server takes a client's word for what it already holds. `Hello`'s `since_seq` replays up to 30 days of changes, by the IDs of files and folders and the kind of change, and `GetExtents`'s `since_generation`, or an `Open`'s `extents_since`, shows which parts of a file changed. Neither gives old content, old names or who made those changes. Refusing both to Viewers would have their mounts read their caches again at every reconnect.

## Considered options

- **An object of names and roles in place of `users`.** One list can't contradict itself, but every config would have to change, or the server would read two forms for good.
- **Storing the role on the Session.** It would be right only until the next deploy, and a demoted user would go on writing until they reconnected.
- **Closing the Sessions of whoever's role changed.** It works, but drops **Handles** and restarts mounts to tell the object what its config already says.
- **Letting Viewers read the history.** A file deleted because Viewers shouldn't see it would still be there for them.
- **Never letting a Viewer's open refuse an Editor's.** Two people could then have a document open where Office promises one of them that nobody else writes.
- **Checking that each chunk downloaded is in a current file.** It would cost a call to the object and rows for every download, which now cost neither.
- **Roles for each folder, or for the identity provider's groups.** Neither is needed yet, and neither is ruled out.

## Consequences

- **This replaces the lines of ADRs 0034 and 0036 that leave roles for Phase 3,** and ADR 0022's that everyone who can read a file can see who changed it. An admin role, which ADRs 0028 and 0041 among others mention, is still to come.
- **An older server ignores `viewers`.** Rolled back to one, the Worker lets in only those on `users`, so Viewers lose access rather than gain any, unless `users` has `"*"`, which takes everyone who signs in for an Editor. A Worker from before v0.11.0, the first release with roles, also can't open a **Volume** used since the upgrade, as its database is newer.
- **Deploy the release before adding the first `viewers`.** An object can run the old code for some minutes after a deploy, and that code knows no roles, so it would take someone the new Worker lets in as a Viewer for an Editor.
- **Mounts and the web app don't show the role yet** (#772, #773). Until they do, a Viewer finds out from the refusal.
- **Cost:** no meter moves. The role comes from the config, in memory, so there are no new requests, KV reads, rows or R2 operations.
