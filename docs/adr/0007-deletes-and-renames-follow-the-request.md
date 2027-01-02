# Deletes and renames follow the semantics of the request

Status: built, replaced in part by ADR 0043. Decided 3 December 2026.

> Amended by ADR 0043: while another **Session** has a file open for writing, a POSIX delete of it, or a POSIX rename onto it, is refused with a **Sharing violation**, and so is marking it **Delete pending**, even when the writer's **Handle** shares delete.

Each delete or rename is judged by how it was asked for, so Windows clients get file-server behaviour and Linux programs can still remove files they have open.

- **Classic requests** (Windows clients): renaming onto a file, or renaming a folder, is refused with access denied while another **Session** has a **Handle** on the file or on anything inside the folder. A delete marks the file delete pending: other **Sessions**' opens of it fail, and it's removed when the last **Handle** closes. An open that marked the file, or is to delete it on close, keeps its **Handle** after it closes while the same machine has the file open elsewhere, and the **Handle** is released at the last close there (#613). The other opens may have no **Handle** (ADR 0006), so without it the file would go while they still read it, and it's the one sure to have the access a delete needs. What was written to the file is dropped only once the server has accepted the delete, and is saved if the delete is refused, or if another open or **Session** has called it off by then.
- **POSIX requests** (Linux and macOS clients, or Windows clients that opt in later): the name goes at once, and renaming onto a file replaces it, unless a **Handle** on the file denies delete.

A file whose name is gone stays, by its ID, while any **Handle** refers to it. The **Handles** that Linux opens register share read, write and delete, so a Linux user can't delete a document someone has open in Office, and Linux users' **Share modes** never block each other. Since ADR 0043, a file one of them is writing is still refused to another writer. Spike S3's classic rules matched NTFS in all 192 rename and delete cases.

## Considered Options

- **POSIX rules for everyone:** a Windows user could rename a folder out from under a document open inside it, so the editor's next save fails or lands somewhere unexpected.
- **Windows rules for everyone:** breaks Linux programs that delete a file they still have open.
- **Asking the server who else has the file open before dropping what was written to it, and committing first if anyone does:** it closes the gap described below, as a **Delete pending** file refuses new opens. But it adds a call, and a round trip (~65-75 ms from Perth), to every classic delete of a file with unsaved changes, which temporary files often are.
- **Committing those changes whenever a file is deleted:** it closes the gap too, but uploads content that's nearly always about to go.

## Consequences

- **Unsaved changes are lost if another Session calls the delete off after this machine's last close:** the client drops what was written to a file as its last open here closes, once the server has accepted the delete. Another **Session** that had the file open with delete access before it was marked keeps it there, and can still clear the mark. The file then stays as it was last committed, without those changes, and nothing reports it. On NTFS they would be in the file. A mark cleared before that close reaches this machine in time to save them, but for the moment its push takes to arrive. This is accepted: it takes a program on another machine that undoes a delete it didn't ask for, and none is known to.
