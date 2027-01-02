# A Commit can be sent alongside its chunks

Status: built. Decided 5 December 2026.

A client saving new chunks sends its **Commit** over the **Session** at the same time as the chunk `PUT`s, and marks it `await_chunks`. The **Volume**'s object holds it until every chunk it names has a `chunks` row, then runs the **Commit** exactly as before, in one transaction: the **Handle**, the **Generation**, the extents, and ADR 0013's rule that every chunk is already in R2. The object checks nothing before the wait, so nothing it checked can go stale while the **Commit** is held. The **Session**'s other calls are answered meanwhile. (Note, January 2027: the object now looks at the **Commit**'s form, **Handle** and base first, to find what to wait for, and checks them again as it lands. A client now lists the chunks it's uploading, and a **Commit** naming any other chunk the **Volume** lacks is refused at once, as ADR 0022 says.)

Before, a save from Perth crossed to the object in Sydney once for the `PUT`s and then again for the **Commit**. Now the **Commit**'s crossing overlaps the `PUT`s'. In spike S5's run 6 (#156), a save of 20 KB to 1 MiB of new content took 166-394 ms, against 248-474 ms with the **Commit** after the `PUT`s.

- **Asked for explicitly.** A server that can hold a **Commit** says so in its Hello reply, and only then does the client set `await_chunks`. The protocol version stays at 1. An older server ignores the field and refuses the **Commit** with MISSING_CHUNK. The client's existing retry then asks about every chunk and commits again, so it recovers at the cost of the wasted upload. A **Commit** without the field is refused at once if a chunk is missing, as before, so a client bug can't leave one waiting.
- **Every save that uploads chunks is pipelined.** When a save's unseen chunks add up to more than 1 MiB, the client still asks MissingChunks first, then sends the **Commit** alongside the uploads of the missing ones.
- **A chunk that never arrives.** The object holds a **Commit** for at most 60 s, longer than the client's default 30 s of `PUT` retries, then refuses it with MISSING_CHUNK.
- **The client always waits for a held Commit's own reply,** even after one of its `PUT`s has failed. A `PUT` that reported failure may still have stored and recorded its chunk, for instance when its response was lost. If the client gave up, the held **Commit** could still land and create a **Generation** the client doesn't know about, and its retry would become a **Conflicted copy**.
- **A Session's WebSocket closing drops its held Commits,** which never land. The reconnecting client commits again against the same base **Generation**. While a **Commit** is held, the object has a message still in progress, so it can't hibernate and lose it.

## Considered Options

- **The Commit carrying its chunks (inline).** The object puts them to R2, records them, then commits. In S5 it was no faster than a pipelined **Commit**: within 24 ms either way at every size, and never ahead by the 40 ms the review asked for (run 6). On an 8 Mbit/s uplink it was 36-232 ms slower from 300 KB up. One WebSocket message held up the **Session**'s other calls for as long as its bytes took to upload: a lookup's p99 was 546 ms at 300 KB and 1.6 s at 1 MiB, against at most 124 ms behind a pipelined **Commit** (run 7). It would also need a second upload path and a size limit.
- **Queueing every later call from the Session behind a held Commit.** It's the simplest order to reason about, but it stalls lookups for as long as the upload takes, which is what made inline costly on a slow uplink.
- **Holding any Commit that names a missing chunk, without a field.** A client that never uploaded the chunk would wait out the timeout instead of being refused at once.
- **A call to cancel a held Commit.** It would let the client stop waiting after a failed `PUT`, but it adds a call to settle a race that waiting already settles.
- **Streaming each `PUT`'s body to the object** instead of buffering it in the Worker. It gained nothing in S5, and was slower for chunks of 300 KB and up.

## Consequences

- **A held Commit's reply can follow replies to calls the Session sent after it.** The client already sends the calls that depend on a **Commit**, such as its **Release**, only after the reply. Async commits (ADR 0017), when built, must keep to that.
- **The object keeps each held Commit in memory** until it lands, is refused or its **Session** closes. That's its hashes and its place in the queue, not chunk bytes. Recording a chunk wakes the **Commits** waiting for it.
- **The gain is one crossing between the client's edge and the object per save,** about 80 ms from Perth. A save over 1 MiB of unseen chunks still pays for its MissingChunks call first.
- **It's built in two parts:** the protocol and the server first, then the client, whose part was to be measured with the scenario suite (#162) before it shipped. Both are built.
