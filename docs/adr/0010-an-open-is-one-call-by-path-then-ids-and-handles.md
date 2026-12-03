# An open is one call by path; later calls use the file's ID and its Handle

Windows gives the client a name only when it opens a file, and spike S3's client turned each open into two to four calls: a lookup for `GetSecurityByName`, the open, and a separate call to apply an overwrite. At ~60 ms a call that's too slow. So `Open` takes the path from the **Volume**'s root, the disposition, the access, the **Share mode**, and whether the request is classic or POSIX, and in one transaction resolves the path, creates the file or applies the overwrite, checks the **Share mode** against other **Sessions** and registers the **Handle**. Every later call names the file by its ID (ADR 0002). A **Commit**, a truncation, and a delete or rename made through an open file also name the **Handle** they're made through, and the server checks that the **Handle** belongs to the calling **Session** and carries write or delete access. Attribute and time changes go by ID alone, because Windows lets an open with only write-attributes access make them, and such opens don't register (ADR 0006). POSIX deletes and renames, which Linux makes by name without an open, name the parent folder and the name.

## Considered Options

- **Spike S3's API:** a path or an ID per call, and no **Handle** on changes. The server had to trust the client's access check, and couldn't refuse changes from a **Session** whose **Handles** were gone.
- **Opening by parent folder ID and name:** saves resolving the path, but a cold cache needs a lookup per folder first, and the client's idea of the parent can be stale after a rename on another machine.

## Consequences

- **Handles** are the fencing in design review §4.4: once a **Session**'s **Handles** are released, its **Commits**, deletes and renames through them are refused.
- The client answers `GetSecurityByName` from its metadata cache, which `Lookup` and `ReadDir` fill.
