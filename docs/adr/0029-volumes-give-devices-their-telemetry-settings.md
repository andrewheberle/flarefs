# Volumes give Devices their telemetry settings

Status: built, except an admin role for its routes (#813). Decided 7 December 2026.

A **Device** sends traces, and soon metrics (#232) and logs (#233), over OTLP only when it's started with `--trace`, `--metrics` or `--logs` and the standard `OTEL_*` variables. Each machine of a fleet has to be set up by hand, and set up again to change where telemetry goes. So a **Volume** now holds **Device settings**: telemetry settings it gives each **Device** at `Hello`, the same for all unless one **Device** has its own. Nothing is sent until an operator sets something, so it's off by default, and a **Device** can refuse them.

- **Where they live.** In the **Volume**'s object, in a `device_settings` table: one row for the **Volume**-wide settings, and one row for each **Device** with settings of its own, keyed by its **Device** ID.
  - An operator can set a **Device**'s settings before its first `Hello`, such as for a new laptop. The ID is only a label, so whoever claims it can read them (see Consequences).
  - A **Device** that mounts three **Volumes** runs three mounts, and each takes its settings from its own **Volume**.
- **Typed, not free-form.** `HelloResult` gains a `DeviceSettings` message, with telemetry fields only:
  - whether to export each of traces, metrics and logs;
  - one OTLP/HTTP endpoint;
  - headers, for the endpoint's credentials;
  - the trace minimum duration (`--trace-min-duration`).

  A new setting is a new field, added on purpose, and a client ignores fields it doesn't know. The Worker validates each field when it's set: an `https` endpoint without credentials in it, valid header names and values, headers only with an endpoint, and capped sizes. All three switches come in the first step (#242); the client honours traces from #244, metrics from #232 and logs from #233.
- **What's never a setting.** `--trace-names` decides whether file names leave the machine, so only the machine decides it. The log level and the `/metrics` scrape address are local concerns, so they stay local too. Resource attributes are left out for now.
- **Local wins, setting by setting.** For each setting, a flag or `OTEL_*` variable on the machine comes first, then the **Device**'s own setting, then the **Volume**'s. A developer can always point one machine elsewhere. The `mounted` log line says where each setting came from, and gains the **Device** ID, so an operator can find it.
- **The endpoint and its headers are one setting.** Headers are usually the endpoint's credentials, so they go only to the endpoint they were set with. Both come from whichever source gives the endpoint: the **Device**'s own set before the **Volume**'s, so a **Device**'s endpoint never gets the **Volume**'s headers. On the machine, the rule is applied per signal: a machine that sets either half for a signal (`OTEL_EXPORTER_OTLP_ENDPOINT` or `OTEL_EXPORTER_OTLP_HEADERS`, or their `_TRACES_`, `_METRICS_` or `_LOGS_` forms) uses neither half of the settings for it. So a **Volume**'s credentials never go to a URL the machine chose, nor the machine's to one the server chose.
- **Applied once per mount.** The client applies the settings from the first `Hello` of a mount. A change takes effect at the next mount, not at a reconnect, and isn't pushed to connected **Sessions**. Telemetry set up on the machine starts before `Hello`, as now, so a mount that can't connect can still be traced. Whatever the settings add starts after the first `Hello`.
- **A Device can refuse them.** A mount started with `--ignore-device-settings` applies none, and its `mounted` line says so. `Hello` doesn't change: the server still sends the settings, and the client ignores them.
- **The operator sets them** through the admin routes under `FLAREFS_ADMIN_TOKEN` (ADR 0027), on the native hostname only:
  - `PUT` and `DELETE /v1/admin/volumes/{volume}/device-settings` for the **Volume**'s settings, and `.../device-settings/{device}` for one **Device**'s;
  - a `PUT` replaces the whole set it names;
  - a `GET` returns every field but the header values: it gives each header's name, with `"<set>"` for its value. It also lists the **Device** IDs the **Volume** has seen, with when each first said `Hello`.

  The routes are to move behind an admin role, as ADR 0027's are, which isn't built yet (#813).
- **Credentials are stored on the server.** Header values sit in the **Volume**'s object, and nowhere else. The admin routes never return them, and the client never logs them.
- **Settings go back with a Rollback, and aren't in Backups.** A Rollback (ADR 0027) carries the **Volume**'s key, the cache keys and revoked sign-ins across the restore, through a marker in R2, but not the settings: carrying them would put header values, unsealed, in that marker. So a Rollback takes them back to what they were at its target. A **Backup**'s export (ADR 0028) holds files, not the object's tables, so a **Volume** made from a **Backup** starts with no settings, and its operator sets them again.

## Considered options

- **Settings stored for the whole account,** outside any **Volume**. One place for a fleet, but it needs a new store and a lookup at every `Hello`. A **Volume**'s object already knows each **Device** that mounts it, by its cache key (ADR 0024).
- **Settings for each Device only, with no Volume-wide settings.** Every new **Device** would need setting up, which is the step this removes.
- **A free-form map,** of `OTEL_*` variables or flag names. More flexible, but the server could then set anything, including settings never meant to be remote, and the Worker couldn't validate them.
- **The server's settings win over the machine's.** It stops anyone redirecting one machine's telemetry while debugging it.
- **Applying changes at each reconnect, or pushing them live.** Exporters are set up once, before the mount, so this would mean restarting them mid-mount, for settings that rarely change.
- **Credentials kept on each machine,** with only the endpoint sent. That keeps the per-machine step for the part that most needs it.
- **Credentials kept in a Worker secret** that the settings name. It keeps them out of the object and its backups, but a second **Volume** with other credentials needs another `wrangler secret put`, and the settings are set in two places.
- **A field in Hello asking for no settings.** It would spare a refusing **Device** from receiving the credentials. But anyone who can mount the **Volume** can still read the **Volume**'s set by saying `Hello` without the field, so it buys nothing yet.

## Consequences

- **Whoever can mount the Volume can read the credentials.** `HelloResult` carries the header values, so any **Principal** or **Service account** that can say `Hello` to the **Volume** can read the **Volume**'s, and its own **Device**'s. A sign-in made on a **Device**, and a **Service account**'s key, work only as that **Device**, and a sign-in tied to no **Device**, such as the web app's, can't name one at `Hello`. But `flarefs login` takes the **Device** ID the client gives, unproven, so someone who can use the **Volume** could sign in as another **Device** and read its own set. That's accepted (#532): ADR 0024 says why, and what would reopen it. The endpoint-and-headers rule stops credentials going to the wrong endpoint by mistake, not someone taking them on purpose. Give the endpoint a token that can only write telemetry. (Before #338 retired the clients' shared `FLAREFS_TOKEN`, anyone holding it could do the same.)
- **The server now directs where a Device's telemetry goes.** With `--trace-names` local only, and a mount with it taking no tracing and no logs push from the settings, what it can see is what the **Device** would send anyway: file extensions, timings and counts, not names or content. A logs push the settings start also replaces each value the client marks as for the machine only, such as a local path or a chunk's hash, with `<redacted>`, though error text can still name a local path. The client follows a redirect from the settings' endpoint only to the same `https` host and port, so their headers go nowhere else, and never out in plain text.
- **Costs almost nothing.** Each `Hello` that names a **Device** reads at most two more rows: the **Volume**'s settings, and the **Device**'s own. The README's office says `Hello` about 30k times a month, so that's up to about 60k more rows read, against 25B included. A row is written only when an operator puts or deletes a set, and a fleet of 50 **Devices** with settings of their own stores 51 small rows.
- **Not in v0.2.0.** It changes `proto/`. The protocol and storage come first, with every switch (#242), then the admin routes (#243) and the client applying traces (#244), then metrics (#232) and logs (#233).
