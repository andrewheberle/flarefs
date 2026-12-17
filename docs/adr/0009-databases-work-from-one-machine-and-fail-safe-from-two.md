# Databases and disk images work from one machine at a time, and fail safe from two

> "Fails safe" below doesn't hold for a database. Its **Conflicted copy** can't be merged. Until #434, the application was also told its changes were saved, and its later writes could mix both machines' content in the file. Now the save that goes to a **Conflicted copy** fails, and so does the open file, until it's opened again, as does an open for writing whose file another **Session** changed. #435 will refuse the second machine's open for writing instead. That these files work from one machine at a time stands.

FlareFS is built for documents, but a database or disk image used from one machine at a time must still work correctly, even if slowly: MYOB or QuickBooks company files in single-user mode, Outlook PSTs, Access or SQLite used from one machine, and VM disks. Each flush **Commits** the whole **Working copy**, so the **Volume** always holds a state the application flushed. Byte-range locks work between processes on that machine, because WinFsp's kernel driver and Linux's FUSE handle them locally when the file system doesn't. The same file open for writing on two machines at once, by applications that share read and write and coordinate with byte-range locks, isn't supported, but fails safe: applications that open with a deny mode are **Locked** out by the **Share mode** check, and for the rest the generation check turns the second machine's **Commit** into a **Conflicted copy** rather than a corrupt file. Speed for these files isn't a goal, and optimisations for them go in only where they're easy.

## Considered Options

- **Ruling these files out entirely,** as the design review's first list of non-goals did. Simpler to state, but single-user accounting files in a shared folder are common in small businesses, and they need only correctness, which close-to-open with a **Commit** on every flush already gives.
- **Byte-range locks shared across machines,** so multi-user databases work. Every read and write in a locked range would have to reach the server, abandoning close-to-open for those files.

## Consequences

- A **Commit** must stay cheap for very large files (ADR 0012).
- The Linux client must leave go-fuse's lock support off, so that the kernel handles locks itself.
