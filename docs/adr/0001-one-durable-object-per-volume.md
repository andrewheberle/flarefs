# One Durable Object per Volume

Status: built. Decided 3 December 2026.

Each **Volume**'s whole namespace, its **Handles** and its change feed live in one SQLite-backed Durable Object, so every metadata operation, including a rename across folders and the **Share mode** check that goes with it, is one local transaction. Spike S2 showed one object sustains at least ~1,200 operations a second at 5M inodes, and that its 10 GB storage limit (~20-30M files) is reached long before its throughput limit.

## Considered Options

- **A Durable Object per folder, plus a central path registry and a central locking object** (the original README design). Durable Objects have no cross-object transactions, so creates and renames needed a journal that nobody could own safely. The central objects capped throughput at one object's anyway, and every operation cost three serial round trips.

## Consequences

- A **Volume** that outgrows one object is split into separate **Volumes** (a subtree mounted as its own **Volume**, with renames across the boundary refused, as across mount points), not sharded across objects.
