# A file's extent list is stored in packed pages, not a row per chunk

Status: replaced by ADR 0039. Decided 3 December 2026.

> Superseded by ADR 0039: lists are still packed, but cut into pages by content, which **Generations** share.

Each **Generation**'s list of chunks is stored packed into BLOB rows of up to 1,024 extents, about 45 KB a row against a Durable Object's 2 MB row limit. With a row per chunk (design review §4.2), a **Commit** of a 20 GB VM disk at 1 MiB chunks writes about 40,000 rows, the new list in and the old list out: about 4 cents a **Commit** at $1 per million rows written, and ADR 0009 says such files must work. Packed, it's about 40 rows, and a typical Office document is one. The `chunks` table, which answers "which chunks are missing?" and drives garbage collection, keeps one row per distinct chunk, so a **Commit** adds rows only for chunks that are new.

## Considered Options

- **A row per chunk** (§4.2 and spike S2): plain SQL over extents, but the cost of a **Commit** grows with the size of the file, and extent rows were most of S2's ~300 bytes per file.
- **Commits that send only the extents that changed:** smaller messages, but a more complicated protocol. A full list fits in one message for any realistic file, since a Durable Object accepts WebSocket messages up to 32 MiB.

## Consequences

- Garbage collection's mark phase decodes pages rather than querying extent rows.
