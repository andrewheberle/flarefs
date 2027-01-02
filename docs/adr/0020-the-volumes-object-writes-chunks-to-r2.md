# The Volume's object writes chunks to R2

Status: built. Decided 5 December 2026.

A chunk upload still reaches the Worker, which checks it at the edge:
- the Content-Length;
- the upload limit;
- that the body's SHA-256 matches the chunk's name.

The Worker then seals the chunk with the **Volume**'s key (ADR 0023) and passes the ciphertext to the **Volume**'s object over RPC. The object puts the chunk to R2 and adds its `chunks` row, which keeps ADR 0013's rule: a row only once R2 has the object, with R2's length. Once the object has answered, the Worker also puts the ciphertext into the edge cache, after its response to the client. *Revised in December 2026 (#516): the Worker used to pass the plaintext, which the object sealed, so the Worker had nothing to cache.*

The Worker used to make the put itself and then call the object to record the chunk. From Perth, with the bucket and the object both in Sydney, that crossed Australia twice: once for R2 and once for the object. With the object making the put, a chunk `PUT` took about 208 ms instead of 334-407 ms (spike S5, #156).

**Uploads are limited to 1 MiB.** Each body now passes through the object's memory, which is shared by everything the object does. 1 MiB is the largest chunk the client cuts (ADR 0016). A **Commit**'s extents may still name chunks of up to 4 MiB, stored before ADR 0016.

## Considered Options

- **The Worker makes the put, then calls the object** (ADR 0013 as first built). Every new chunk crosses from the edge to the bucket's region twice.
- **Placing the Worker near the bucket with `placement.region`.** It's as fast for uploads, but the edge cache moves with the Worker, so cache hits went from 13-15 ms to 71-73 ms in S5.
- **An edge Worker passing uploads to a placed Worker over a service binding.** It's as fast for uploads and keeps the edge cache, but it needs a second Worker and a region chosen per deployment to match the bucket. It also made large cache misses slower when they went through it.
- **Recording the chunk alongside the put.** It's faster still, but it records chunks R2 may not have, against ADR 0013.
- **The Commit carrying small chunks, for the object to put.** It's faster again for small saves, but it's undecided. It needs the object to keep a **Session**'s calls in order while it awaits R2, and more measurement (#156). *Decided against in ADR 0021, in favour of a Commit sent alongside its chunks.*

## Consequences

- **Each upload holds the object for the length of an R2 put,** about 85-120 ms from Sydney. The object takes other calls while it awaits R2, so uploads don't queue behind each other. In S5:
  - 8 uploads at once from one client didn't queue;
  - one object took 160 stores of 1 MiB at once (20 clients sending 8 each, made in the Worker so no uplink slowed them). All 800 succeeded, with an R2 put p50 of 85 ms (p90 124 ms) and no memory errors.
- **The gain depends on the object being near the bucket.** An object created far from its bucket, by a first client elsewhere, gains less. A **Volume**'s `locationHint` in `FLAREFS_VOLUMES` can place a new object near it.
- **Failures:**
  - A put that fails adds no row.
  - A put that succeeds without its row leaves an unrecorded object in R2, which a retry's `HEAD` finds and records.
  - A failed call to the object is answered with 503, which the client retries.
- **Garbage collection (Phase 4) can fence a chunk inside the object,** since the put and the row now happen in one place.
- **Downloads still don't touch the object.** The Worker reads R2 from the edge and keeps the edge cache. Since #516 an upload that stores a chunk fills that cache too, so the first download of a chunk just saved, such as by a colleague in the same office, is a cache hit if it goes through the same data centre: about 14 ms rather than 172 ms from Perth. In any other data centre it still reads R2.
- **The first upload in an isolate asks the object for the Volume's key,** as the first download does (ADR 0023). The Worker asks while the body arrives, so a large chunk hides some of that round trip, and a small one waits for most of it. An isolate that has served the **Volume** before already has the key.
