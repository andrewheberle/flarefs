# Chunks are keyed per Volume in R2

Status: built, replaced in part by ADR 0023. Decided 5 December 2026.

A chunk is stored in R2 under `vol/<volume ID>/c/<sha256>`, in one bucket for every **Volume**, so the same content in two **Volumes** is stored twice. Each **Volume**'s object records only its own chunks (ADR 0013), and a chunk's URL names its **Volume** (`/v1/volumes/<volume ID>/chunks/<sha256>`). (Note, January 2027: since ADR 0023, a new chunk's name in R2 is a keyed one, in place of its SHA-256.) This was the design review's choice (§3.2, "Tenancy", and the milestone 2 chunk endpoints), kept for a personal deployment because it costs nothing; it's recorded here because it was questioned in the triage of #136.

## Considered Options

- **Keying by hash alone,** shared by every **Volume**. Content held in more than one **Volume** would be stored once, and the client's chunk cache could serve every **Volume** as one. But:
  - No **Volume**'s object could delete a chunk on its own, since another **Volume** might use it. Garbage collection would need reference counts across **Volumes**, or a global index that every upload and sweep goes through, on top of the races ADR 0013 already notes within one **Volume**.
  - Deleting a **Volume** would need a sweep instead of deleting its prefix.
  - A shared object tells whether any **Volume** holds a chunk: through a `PUT`'s 201 or 200, its timing, or a `GET` by hash, unless every path first checks the requesting **Volume**'s chunks. Between tenants that's a data-leak oracle (design review §3.2), and it would be hard to close once relied on.

## Consequences

- Garbage collection works one **Volume** at a time, from the live set its object knows (design review §3.2.8), and deleting a **Volume** would only take deleting its prefix. Nothing deletes one today.
- Deduplication stays within a **Volume**. Content copied between **Volumes** is uploaded and stored again.
- A chunk the client has from one **Volume** says nothing about whether another **Volume** holds it. So the client keeps a chunk cache per **Volume**, and a chunk in it has been seen in that **Volume** (#136). The client's caches don't share files duplicated across **Volumes** either: #150 was to do that, and was closed once each **Volume**'s cache had a key of its own (ADR 0024).
