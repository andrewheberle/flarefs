# Volumes give Devices their telemetry settings

A **Device** sends traces, and soon metrics (#232) and logs (#233), over OTLP only when it's started with `--trace`, `--metrics` or `--logs` and the standard `OTEL_*` variables. Each machine of a fleet has to be set up by hand, and set up again to change where telemetry goes. So a **Volume** now holds **Device settings**: telemetry settings it gives each **Device** at `Hello`, the same for all unless one **Device** has its own. Nothing is sent until an operator sets something, so it's off by default, and a **Device** can refuse them.

- **Where they live.** In the **Volume**'s object, in a `device_settings` table: one row for the **Volume**-wide settings, and one row for each **Device** with settings of its own, keyed by its **Device** ID.
  - An operator can set a **Device**'s settings before its first `Hello`, such as for a new laptop. **Device** IDs aren't secret, so this adds no exposure.
  - A **Device** that mounts three **Volumes** runs three mounts, and each takes its settings from its own **Volume**.
- **Typed, not free-form.** `HelloResult` gains a `DeviceSettings` message, with telemetry fields only:
  - whether to export each of traces, metrics and logs;
  - one OTLP/HTTP endpoint;
  - headers, for the endpoint's credentials;
  - the trace minimum duration (`--trace-min-duration`).

  A new setting is a new field, added on purpose, and a client ignores fields it doesn't know. The Worker validates each field when it's set: an `https` endpoint, valid header names and values, and capped sizes. The metrics and logs switches come with #232 and #233.
- **What's never a setting.** `--trace-names` decides whether file names leave the machine, so only the machine decides it. The log level and the `/metrics` scrape address are local concerns, so they stay local too. Resource attributes are left out for now.
- **Local wins, setting by setting.** For each setting, a flag or `OTEL_*` variable on the machine comes first, then the **Device**'s own setting, then the **Volume**'s. A developer can always point one machine elsewhere. The `mounted` log line says where each setting came from, and gains the **Device** ID, so an operator can find it.
- **Applied once per mount.** The client applies the settings from the first `Hello` of a mount. A change takes effect at the next mount, not at a reconnect, and isn't pushed to connected **Sessions**. Telemetry set up on the machine starts before `Hello`, as now, so a mount that can't connect can still be traced. Whatever the settings add starts after the first `Hello`.
- **A Device can refuse them.** A mount started with `--ignore-device-settings` applies none, and its `mounted` line says so. `Hello` doesn't change: the server still sends the settings, and the client ignores them.
- **The operator sets them** through the admin routes under `FLAREFS_ADMIN_TOKEN` (ADR 0027), on the native hostname only:
  - `PUT` and `DELETE /v1/admin/volumes/{volume}/device-settings` for the **Volume**'s settings, and `.../device-settings/{device}` for one **Device**'s;
  - a `PUT` replaces the whole set it names;
  - a `GET` returns every field but the header values: it gives each header's name, with `"<set>"` for its value. It also lists the **Device** IDs the **Volume** has seen, with when each first said `Hello`.

  The routes move behind an admin role once identity exists, as ADR 0027's do.
- **Credentials are stored on the server.** Header values sit in the **Volume**'s object, and so in its backups, which are pulled as ciphertext (ADR 0028). The admin routes never return them, and the client never logs them.

## Considered options

- **Settings stored for the whole account,** outside any **Volume**. One place for a fleet, but it needs a new store and a lookup at every `Hello`. A **Volume**'s object already knows each **Device** that mounts it, by its cache key (ADR 0024).
- **Settings for each Device only, with no Volume-wide settings.** Every new **Device** would need setting up, which is the step this removes.
- **A free-form map,** of `OTEL_*` variables or flag names. More flexible, but the server could then set anything, including settings never meant to be remote, and the Worker couldn't validate them.
- **The server's settings win over the machine's.** It stops anyone redirecting one machine's telemetry while debugging it.
- **Applying changes at each reconnect, or pushing them live.** Exporters are set up once, before the mount, so this would mean restarting them mid-mount, for settings that rarely change.
- **Credentials kept on each machine,** with only the endpoint sent. That keeps the per-machine step for the part that most needs it.
- **Credentials kept in a Worker secret** that the settings name. It keeps them out of the object and its backups, but a second **Volume** with other credentials needs another `wrangler secret put`, and the settings are set in two places.
- **A field in Hello asking for no settings.** It would spare a refusing **Device** from receiving the credentials. But any holder of the token can get them by sending any **Device** ID, so the field buys nothing yet.

## Consequences

- **The credentials are as safe as the clients' token.** While every native client shares `FLAREFS_TOKEN` (Phase 2), anyone holding it can get the OTLP credentials by saying `Hello` with any **Device** ID, whether or not that **Device** exists. Give the endpoint a token that can only write telemetry. Phase 3 identity narrows this. (Note: #338 retired the shared token, so a `Hello` now needs a sign-in or a **Service account**'s key, whose Device it must name.)
- **The server now directs where a Device's telemetry goes.** With `--trace-names` local only, what it can see is what the **Device** would send anyway: file extensions, timings and counts, not names or content.
- **Costs almost nothing.** Each `Hello` reads at most two more rows: the **Volume**'s settings, and the **Device**'s own. The README's office of 25 people says `Hello` perhaps 100 times a day, which is about 6k more rows read a month against 25B included. Rows are written only when an operator changes something, and a fleet of 50 **Devices** with settings of their own stores 51 small rows.
- **Not in v0.2.0.** It changes `proto/`, and is built first with traces only. #232 and #233 then add their switches.
