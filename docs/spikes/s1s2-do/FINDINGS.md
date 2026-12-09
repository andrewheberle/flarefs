# Spikes S1 and S2: findings

Results of [#30](https://github.com/andrewheberle/flarefs/issues/30), measured on 2026-12-03 from Perth: S1 at home (laptop on Wi-Fi) and at the office, S2 from home. The raw data is in `results/`, and the method was in the spike's `README.md`. Terms in bold are in the repo's `GLOSSARY.md`.

The spike's code was removed once it had served its purpose; it's in git history up to commit 817fe6e, under `spikes/s1s2-do/`.

## Answer

**Go.** One Durable Object per **Volume** holds up, and the latency from Perth fits S3's 60 ms assumption at the median.

| Question | Answer |
|---|---|
| Where should a **Volume**'s Durable Object live? | **Create it with no location hint, from Perth.** That put it in Melbourne, the fastest placement at both locations. `oc` put it in Sydney and `apac` in Singapore, both slower. |
| How long is a round trip? | **51-58 ms at p50 and 54-80 ms at p99**, over a WebSocket to Melbourne. Plan on 60 ms for typical latency and 80 ms for the tail. |
| What does the Durable Object add? | **Under 1 ms for a read and about 13 ms for a write.** Neither changes between 100k and 5M inodes. |
| How much can one Durable Object take? | **At least ~1,200 operations a second** with #30's mix, at 5M inodes. It never reported overload, so the real ceiling is higher. |
| How big does a **Volume** get? | **About 300 bytes per file** in the spike's schema (1.52 GB at 5M inodes), so 10 GB holds roughly 20-30M files once the tables the spike left out are counted. |

## S1: latency

200 warm samples per path at each location; no failures. Perth (`PER`) ran the Worker for every sample. All times are in ms.

| Path | Hint | Durable Object in | Home p50 / p90 / p99 | Office p50 / p90 / p99 | Cold (home / office) |
|---|---|---|---|---|---|
| Worker alone | - | - | 9.3 / 11.4 / 34.3 | 8.7 / 15.8 / 33.4 | 47 / 91 |
| HTTP | none | Melbourne | 53.9 / 61.4 / 84.9 | 59.6 / 69.8 / 90.9 | 142 / 102 |
| WebSocket | none | Melbourne | **51.2 / 52.0 / 53.8** | **58.1 / 71.7 / 79.7** | 141 / 139 |
| HTTP | `oc` | Sydney | 64.0 / 68.4 / 76.6 | 88.0 / 110.3 / 163.5 | 123 / 139 |
| WebSocket | `oc` | Sydney | 59.5 / 60.8 / 63.3 | 82.5 / 88.4 / 93.6 | 155 / 301 |
| HTTP | `apac` | Singapore | 60.7 / 62.7 / 66.4 | 78.9 / 105.9 / 138.5 | 103 / 166 |
| WebSocket | `apac` | Singapore | 53.1 / 54.1 / 56.1 | 69.6 / 80.5 / 85.1 | 145 / 227 |

- **The trip from Perth to the Durable Object is most of every call.** The Worker alone costs about 9 ms. Perth doesn't host Durable Objects, so every call to one goes interstate.
- **No hint wins.** A Durable Object is created near its first request. From Perth that's Melbourne, which none of the hints reached: `oc` chose Sydney and `apac` Singapore.
- **WebSocket beats HTTP,** most of all in the tail: at home, p99 was 53.8 ms against 84.9 ms.
- **The office run was noisier, but not because of the office network.** The Worker-only times match home, so the extra spread is between the Worker and the Durable Object. The office's fastest call to Melbourne (41.7 ms) beat any from home. One run per location can't separate location from time of day.
- **A cold first call takes 100-300 ms.** That's a connection set-up cost to pay once per **Session**, not per operation.

## S2: throughput, cost and size

Three **Volumes** of 100k, 1M and 5M inodes, in design review §4.2's schema, each in its own Durable Object created with no hint from Perth. The spike left out §4.2's `chunks` and `sessions` tables.

### Size

| Volume | Inodes | Folders | Extent rows | `databaseSize` | Bytes per inode |
|---|---|---|---|---|---|
| 100k | 100,124 | 5,000 | 190,519 | 30.5 MB | ~305 |
| 1M | 1,000,080 | 50,000 | 1,899,613 | 302.8 MB | ~303 |
| 5M | 5,000,088 | 250,000 | 9,492,712 | 1.52 GB | ~304 |

Size grows linearly at about 300 bytes per inode, with ~1.9 extent rows per file. The `chunks` table would add one row per distinct chunk. At an estimated 70 bytes a row, that's ~430 bytes per file and **about 23M files in 10 GB**. The 5M **Volume** alone is over Workers Free's 1 GB limit per Durable Object, so FlareFS needs Workers Paid.

### Service time and cost per operation

Service time is latency at concurrency 1 minus a no-op's latency, measured interleaved, so the network cancels out. p50 times barely change between 100k and 5M inodes. The rows and service times below are for 5M.

| Operation | Service p50 (ms) | Service p90 (ms, approx.) | Rows read | Rows written |
|---|---|---|---|---|
| lookup | 0.4 | ~5 | 2 | 0 |
| getattr | 0.0 | ~4 | 1 | 0 |
| readdir (~20 entries) | 0.0 | ~4 | 41 | 0 |
| readdir_big (~5,000 entries) | 10.0 | ~15 | 10,051 | 0 |
| register (a **Handle**, with the **Share mode** check) | 11.8 | ~16 | 0 | 2 |
| release | 12.9 | ~17 | 1 | 1 |
| create | 13.4 | ~17 | 2 | 5 |
| rename | 13.9 | ~17 | 2 | 4 |
| delete | 14.0 | ~18 | 3 | 4 |
| **Commit** (~2 extents) | 13.5 | ~19 | 6 | 7 |

The p90 column is p90 latency minus the no-op's p50, so it overstates a little. p99 service time wasn't measured.

- **Reads are free.** Indexed lookups don't measurably slow down between 100k and 5M inodes.
- **Every write costs ~13 ms, whether it writes 1 row or 7.** The time is spent waiting for the write to be confirmed as stored before the reply is sent, not doing work. The capacity ramp shows it: if each write kept the Durable Object busy for 13 ms, a mix with ~23% writes would top out near 330 operations a second, but it ran past 1,100. **Count writes as ~13 ms of extra latency, not as capacity used.**
- **A listing costs ~2 µs and ~2 rows read per entry:** ~10 ms for 5,000 entries.
- **Rows per operation are small.** #30's mix averages ~7.5 rows read and ~0.8 rows written per operation.

### Capacity

Concurrency doubled from 1 to 256, 20 s per step, with #30's mix (lookups 45%, getattr 15%, readdir 15%, register and release 15%, create, rename and delete 5%, **Commits** 5%).

| Concurrency | 1 | 8 | 32 | 64 | 128 | 256 |
|---|---|---|---|---|---|---|
| ops/s, 100k | 15 | 116 | 438 | 702 | 948 | 1,179 |
| ops/s, 1M | 15 | 115 | 436 | 704 | 946 | 1,310 |
| ops/s, 5M | 15 | 119 | 446 | 697 | 965 | 1,187 |
| p50 ms | ~65 | ~66 | ~73 | ~88 | ~126-131 | ~184-206 |
| p99 ms | ~82-84 | ~81-110 | ~106-132 | ~129-196 | ~235-309 | ~324-1,092 |

- **No overloaded calls and no errors, at any step or size.** One Durable Object sustains at least ~1,200 operations a second, above the ~1,000 requests a second Cloudflare documents as a soft limit.
- **Requests start queuing from about 64 in flight.** p50 rises equally for reads and writes, so requests wait before they run. These results can't show whether the queue is in the Durable Object or on the client side (one laptop on Wi-Fi).
- **At #30's "a few hundred a second" bar (concurrency 32, ~440 ops/s),** p50 is only ~10 ms above the unloaded latency.

## Against #30's go/no-go

| Criterion | Result | |
|---|---|---|
| S1: the best placement's p50 isn't well above S3's 60 ms | 51 ms (home), 58 ms (office), WebSocket to Melbourne | ✅ |
| S2: at 5M inodes, the mix sustains comfortably more than a busy office needs (first bar: a few hundred operations a second) | ≥1,187 ops/s with no overload; ~440 ops/s at concurrency 32 with p50 +10 ms | ✅ |
| S2: p99 service time under ~20 ms | p99 wasn't measured; p50 ≤14 ms and p90 ≤~19 ms for every operation except listing 5,000 entries | ✅ (on p90) |
| S2: large listings stay usable | ~10 ms of service time for 5,000 entries | ✅ |

## Surprises

1. **The `oc` hint is worse than no hint for Perth.** #30 expected S2 to use `oc`. From Perth, no hint lands in Melbourne, ~8 ms closer than `oc`'s Sydney at home and ~25 ms at the office. The catch is that a **Volume**'s Durable Object is placed by its first request, so a **Volume** has to be created from near its users, not from a CI runner or a laptop overseas.
2. **Writes cost latency, not capacity.** Every write adds ~13 ms whatever its size, but writes don't keep the Durable Object busy. That makes opening a file for editing (registering a **Handle**) cost ~65-75 ms from Perth, not the ~50 ms design review §4.4 assumed.
3. **No overload up to concurrency 256.** The documented soft limit suggested an overload point near 1,000 requests a second; none was found.
4. **The Durable Object's reported `loc` is meaningless.** `/cdn-cgi/trace` reported `AU` for the Singapore object. That field is the country of the requesting IP address. `colo` is the reliable field.
5. **Storage is cheaper than estimated.** Design review §5.2 estimated 300-400 bytes per file plus ~120 per chunk reference. Measured: ~300 bytes per file including its extent rows.

## Candidate ADRs

- **One Durable Object per Volume.** S2 supports it at least to 5M inodes and 1,200 ops/s. Splitting a **Volume** stays in Phase 5 as "only if needed", and the 10 GB storage limit (~20-30M files) will bind before throughput does.
- **Placement: no location hint; a Volume is created from near its users.** Hints are best effort and, from Perth, worse.
- **Metadata RPCs over the Session's WebSocket from the start.** Design review §4.1 suggested HTTP (Connect RPC) first, with the WebSocket for pushes only. S1 favours WebSocket for every metadata call, mainly for its tail latency.
- **Latency budget: 60 ms per round trip at p50, 80 ms at p99, plus ~13 ms for any write.** For the client's caching, timeouts and the Session grace period.

## Not measured

- The true throughput ceiling. Finding it needs a load generator near the Durable Object, or several clients at once.
- p99 service time, and latency from a phone hotspot (optional in #33).
- §4.2's `chunks` and `sessions` tables, and the packed-BLOB alternative to one extent row per chunk.
- More than one run per location, so time of day isn't separated from place.

## Teardown

Done on 2026-12-03: `flarefs-spike` was deleted with `npx wrangler delete`, which removed its Durable Objects and their data. The Durable Objects spending limit is still set.
