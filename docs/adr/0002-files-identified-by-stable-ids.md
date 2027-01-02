# Files are identified by stable IDs, not paths

Status: built. Decided 3 December 2026.

Every file and folder has an ID that never changes and is never reused. Folder entries map a name within a parent folder to that ID, and **Handles**, client caches and **Commits** refer to files by ID. A rename is then one row update whatever the size of the subtree, and a **Handle** stays on a document through Office's save, which writes a temp file and renames it over the original: in spike S3, documents stayed **Locked** through every Word, Excel and PowerPoint save.

## Considered Options

- **Keying everything by full path** (the original README design). Renaming a folder rewrote a row for every file below it, and locks and caches on those paths silently stopped matching.
