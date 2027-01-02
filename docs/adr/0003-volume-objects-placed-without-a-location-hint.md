# Volume objects are created without a location hint by default, from near their users

Status: built. Decided 3 December 2026.

A Durable Object is placed near its first request, or near a location hint, and never moves. From Perth, an object created with no hint landed in Melbourne, 51-58 ms away at p50 over a WebSocket, while the `oc` hint chose Sydney and `apac` Singapore, both slower (spike S1). So by default each **Volume**'s object is created with no hint, by a request from near the **Volume**'s users. Whoever creates a **Volume** can choose a location hint instead, for when they can't create it from near its users or want it somewhere else.

*To be amended by ADR 0054, not built yet (#1082):* the hint will be kept in the **Deployment store** rather than in the Worker's config. It will still count only when the **Volume** is first made.

## Considered Options

- **The `oc` (Oceania) hint as the default,** the obvious choice for Australian users and what spike S1/S2's plan assumed. It placed the object in Sydney: ~8 ms slower than Melbourne from home in Perth, and ~25 ms slower from the office.
- **The `apac` hint** placed it in Singapore: close to Melbourne at home, ~12 ms slower at the office, and probably not the same place next time.

## Consequences

- Creating a **Volume** from CI, or from a machine in another region, without a hint places it there permanently. Moving a **Volume** means copying it to a new object.
- A chosen hint isn't a guarantee: Cloudflare treats location hints as best effort, so the object's actual location should be checked after creation.
