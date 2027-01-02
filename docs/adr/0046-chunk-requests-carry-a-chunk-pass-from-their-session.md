# Chunk requests carry a Chunk pass from their Session

Status: built. Decided 19 December 2026.

A chunk request is authorized by its bearer token, which the Worker checks in KV unless the isolate checked it in the last 60 seconds (ADR 0034). From Perth that KV read takes about 240 ms at the median and up to about 390 ms, so a lone small upload after a minute's pause took 512-546 ms in the Worker, against 207-211 ms with the token cached (#519). That's the first save, open or read after a pause: the moment people notice. So a native client's **Session** now hands it a **Chunk pass**, which the Worker checks without KV.

- **The Volume's object issues it** in `HelloResult` and in every `RenewResult`, to a **Session** whose sign-in expires. The pass names the **Volume**, the **Principal**, the **Grant** and the **Device**, and expires when the access token does. Each `Renew` (ADR 0041) hands out a new one, so it costs no messages of its own.
- **It's signed with `FLAREFS_CHUNK_PASS_KEY`,** an optional Worker secret. Without it, no passes are issued and every chunk request is checked as before. Rotating the secret invalidates the passes in use, and clients fall back to their bearer tokens until their next `Renew`.
- **The client sends it beside its bearer token,** in a header of its own on each chunk request.
  - *Amended by #546:* the header is `X-FlareFS-Chunk-Pass-Token`. Workers Logs record each request's headers, and keep a header's value unless its name contains `auth`, `jwt`, `key`, `secret` or `token`, so the first name, `X-FlareFS-Chunk-Pass`, put every pass into the logs in full. The Worker still reads the old name after the new one, so older clients skip KV until they upgrade, and #548 removes it.
  - *Amended by #548:* the Worker no longer reads the old name, so a v0.8.0 client, the one release that sends it, has its chunk requests checked by its bearer token.
  - The Worker checks the pass first: its signature, its expiry, that it names this **Volume**, and that the **Volume** still lists its **Principal**.
  - A valid pass is trusted with no KV read and no call to the object.
  - Anything else (no pass, an expired one, one for another **Volume**, one that doesn't verify) falls back to the bearer token, checked as before. So an old client, or one between `Renew`s, gets no new refusal.
- **Uploads still stop at once on revocation.** An upload reaches the object anyway, so the Worker passes on the **Grant** and **Device** it trusted, and the object refuses one in its record of revoked keys, a local read.
- **Downloads may outlast a revocation by up to an hour.** A revoked sign-in's pass keeps working for downloads until it expires: at most the access token's hour, against the cache's 60 seconds before.
  - A download needs a chunk's hash, which only reading extents through a **Session** gives, and revocation closes **Sessions** at once (ADR 0034).
  - So in that hour a revoked user can fetch only content they could already read, and nothing that names a file.
  - **Sessions**, metadata calls and **Commits** are refused at once, as before.

Only native clients' chunk requests carry a pass. **Service-account Sessions** (ADR 0036) get none: their sign-in never expires and they never `Renew`, so a pass would either never expire or expire with nothing to replace it, and they run unattended. The web app's downloads, the MCP server and **Backups** keep the bearer check.

## Considered Options

- **Asking the Volume's object on each chunk request** whether the token belongs to a live **Session**. That's about 70 ms from Perth to Sydney rather than KV's 240 ms, but it adds the round trip to downloads the edge cache answers in about 14 ms.
- **Trusting a checked token in the isolate until it expires, and reading KV with a `cacheTtl`.** It's the smallest change, but the first chunk request in each isolate, and the first after each hourly token, still waits for KV.
- **Signing passes with a key derived from the Volume's key** (ADR 0023), so there's no new secret. The Worker would first ask the object for the key in each new isolate, a round trip that uploads, which don't otherwise need the key, would pay too.

## Consequences

- KV reads for chunk requests stop wherever the secret is set. The README's model counts about 0.3M a month.
- `HelloResult` and `RenewResult` gain an optional field, and chunk requests an optional header. Old clients and old servers each ignore what they don't know.
- The scenario suite's proxy doesn't model KV, so its times don't show this. Workers traces measure it.
