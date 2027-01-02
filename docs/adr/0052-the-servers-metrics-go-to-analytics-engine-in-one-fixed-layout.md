# The server's metrics go to Analytics Engine, in one fixed layout

Status: not built yet (#684). Decided 24 December 2026.

The only signals the server sends of its own are logs and traces, which Cloudflare keeps for seven days, and the example config traces a tenth of requests. So nobody can see whether refusals have been rising for a month, or how a **Volume**'s storage has grown. The client's metrics cover native clients whose metrics are collected, but not the web app or agents. So the server will record metrics of its own, as data points in Workers Analytics Engine, which keeps them for three months. This describes the result. None of it is built yet, including the module, the binding, and what `docs/operating.md` is to have: #684 is to build it.

- **It records what nothing else keeps.** Cloudflare's own metrics already cover requests, errors, CPU time, R2 and KV, for about a month, so those aren't recorded again. These are:
  - calls, by kind and outcome, those from the web app and agents included;
  - held **Commits** (ADR 0021), with how long each waited and for how many chunks;
  - chunk uploads, by result;
  - chunk downloads, by edge cache hit or miss;
  - each **Volume**'s storage, once a day.
- **A tenth of calls and downloads, and everything else in full.** Every **Commit**, held **Commit** and upload is recorded, and one storage point for each garbage collection run. Of the other calls, and of downloads, a tenth are, chosen at random for each one. Each point says how many events it stands for, 10 or 1, so totals come out right on average. A held **Commit** gives two points: a `call`, as every **Commit** does, and a `held_commit` with its wait and its outcome, such as the refusal's code if its chunks never came.
- **The Volume's ID is the only identifier.** Every other text value comes from a small fixed set, as for spans. No **Principal**, **Device**, file name, chunk hash or error text is recorded.
- **One dataset, where each position means the same in every data point.** Analytics Engine has numbered columns, not named ones. A field that doesn't apply is left empty. An empty double reads as 0, the same as a real 0, so a query first picks the kind of point by `blob1`.

  | Field | Holds |
  |---|---|
  | `index1` | What was recorded and the **Volume**'s ID, such as `storage/main` |
  | `blob1` | What was recorded: `call`, `held_commit`, `upload`, `download` or `storage` |
  | `blob2` | The **Volume**'s ID |
  | `blob3` | The call's name in the proto, such as `commit` |
  | `blob4` | The outcome: `ok`, the refusal's code, the upload's result, or `hit` or `miss` |
  | `double1` | How many events the point stands for: 10 where a tenth are recorded, otherwise 1 |
  | `double2` | Bytes, of an upload or download |
  | `double3` | How long a held **Commit** waited, in milliseconds |
  | `double4` | How many chunks a held **Commit** waited for |
  | `double5`, `double6` | Storage: chunks that files use, and their bytes |
  | `double7`, `double8` | Storage: live chunks nothing uses any more, and their bytes |

- **The index is the kind and the Volume together.** Analytics Engine thins out points by index when they arrive too fast. Indexed by the **Volume** alone, a burst of calls could crowd out that day's one storage point. The longest index is 75 bytes, `held_commit/` and a **Volume** ID of 63 characters, within the 96 allowed.
- **One server module holds the layout,** and the rest of the code records by name. `docs/operating.md` has the table for operators. A test fails if a position moves, and a position is never reused, even after its field is dropped, as old points still hold the old meaning for three months and saved queries for longer.
- **Names are stable, as the client's metrics are.** Renaming a metric or one of its values, or changing what it means, is a breaking change (`feat(server)!`), made only when a task asks for it. Adding one isn't.
- **It's optional, and on in the example.** The example production config has the binding. A deployment without it records nothing and logs no warning. `wrangler.jsonc`, which tests and `wrangler dev` use, doesn't have it. An existing deployment starts recording only when its config gains the binding.
- **Storage comes from the daily garbage collection run** (ADR 0022), which already counts it. The `garbage collection` log line stays as it is.
- **Example queries, and no dashboard.** `docs/operating.md` has about five. The Worker's **Metrics** tab, Cloudflare's alerts and Grafana can all query the dataset.

## What Cloudflare offers

Checked in Cloudflare's docs on 2026-12-24, and not on a deployment:

- Analytics Engine keeps data for [three months](https://developers.cloudflare.com/analytics/analytics-engine/limits/#data-retention). A point holds [up to 20 blobs, 20 doubles and one index of at most 96 bytes](https://developers.cloudflare.com/analytics/analytics-engine/limits/), and one Worker invocation writes at most 250 points.
- On Workers Paid, [10M data points a month are included, then $0.25/M, and 1M queries, then $1.00/M](https://developers.cloudflare.com/analytics/analytics-engine/pricing/). Cloudflare isn't billing for either yet, and says it will "in the coming months".
- It has [no fixed rule for when it starts thinning out points](https://developers.cloudflare.com/analytics/faq/wae-faqs/#how-much-traffic-will-trigger-sampling), but has noticed it from about 100 a second for each index value on workloads spread around its network. It says others may start higher or lower, and one **Volume**'s calls all come from one object. The README's office makes about 10 calls a second in working hours, of which about one is recorded. It can also [thin them out as a query reads them](https://developers.cloudflare.com/analytics/analytics-engine/sampling/#adaptive-bit-rate-sampling-at-read-time).
- The dataset [is created at the first write](https://developers.cloudflare.com/analytics/analytics-engine/get-started/#1-name-your-dataset-and-add-it-to-your-worker), so the binding is the only setup.
- The **Metrics** tab can [chart a dataset](https://developers.cloudflare.com/workers/observability/metrics-and-analytics/#customize-the-metrics-tab), [alerts can watch one](https://blog.cloudflare.com/one-observability-platform/) (in beta), and Grafana can [query it](https://developers.cloudflare.com/analytics/analytics-engine/grafana/).
- Cloudflare's own metrics go back [32 days for Workers](https://developers.cloudflare.com/workers/observability/metrics-and-analytics/#metrics-retention), and 31 for [R2](https://developers.cloudflare.com/r2/platform/metrics-analytics/) and [KV](https://developers.cloudflare.com/kv/observability/metrics-analytics/).
- Logs and traces are [kept for seven days](https://developers.cloudflare.com/observability/pricing/#storage). Retention of up to a year is planned, with no date.

## Cost

For the README's office, which makes about 12.7M events a month: 8M calls, 4.2M downloads (edge cache hits, prefetches and the daily **Backup** included), 0.38M uploads and 0.13M others, by triage's count. Recording a tenth of the first two gives 0.8M and 0.42M points, and the **Commits** among the calls, recorded in full, about 0.05M more.

| What's recorded | Data points a month, of 10M included | Extra cost a month, once billed |
|---|---|---|
| **A tenth of calls and downloads, the rest in full** (chosen) | 1.8M (18%) | $0 |
| Every event | 12.7M (127%) | about $0.70 |
| Storage only | about 30 for each **Volume** | $0 |

Queries count too: ten charts refreshed every minute, all month, are 0.43M of the included 1M. No other meter moves, as a point is written without another request, row or alarm.

## Considered options

- **Waiting for longer retention of logs and traces.** It needs no code, but the date isn't known. Keeping history that way also means keeping the logs for as long, and they hold users' email addresses.
- **Pushing to an outside metrics store over OTLP.** Workers [can't export metrics of their own](https://developers.cloudflare.com/workers/observability/opentelemetry-export/#known-limitations), so it would take our own code, and every operator would need such a store and its credentials in the Worker. Worker instances share no memory, so each would push totals of its own, or hand its counts to the **Volume**'s object. That adds DO requests, the meter closest to its limit (88%).
- **A log line for each event instead.** At 0.9 KB a line it costs $0 too, but would take the office's logs and traces from 23 GB a month to as much as 35 GB, of the included 50 GB, and lasts seven days.
- **Recording every event.** Exact totals, but one office would use up an amount the whole account shares.
- **Recording requests, errors and CPU time too,** to have everything in one place for three months. Cloudflare already keeps them for about a month, for nothing.
- **Recording storage only,** and leaving the rest to traces. Refusals, waits and the cache's hit rate would still be gone after seven days.
- **Recording the Device's ID,** to find which one is behind a spike. It points to a person, and would be kept for three months. The client's metrics already tell **Devices** apart.
- **Leaving the binding commented out in the example.** The numbers stay in the operator's own account at no cost, and history that wasn't recorded can't be had later.
- **No promise about names until they settle.** Dashboards break the same way whichever side renames a metric, and one rule for both is easier to keep.
- **Waking each Volume daily for its storage.** It would close the gaps for unused **Volumes**, but add billable requests and duration to report a number that hasn't changed.
- **Shipping a dashboard.** It would be one more thing to keep in step with the layout, and the examples are enough to build one from.

## Consequences

- **A query that counts or adds up events has to multiply by two weights:** `double1`, for what the server left out, and Cloudflare's own `_sample_interval`, for what Analytics Engine did. The number of calls is `SUM(_sample_interval * double1)`, and the bytes downloaded are `SUM(_sample_interval * double1 * double2)`. Leaving out `double1` makes calls and downloads look about ten times rarer. A storage figure is a level rather than a count, so it's read as it is.
- **A rare kind of call on a small Volume may not show up for days,** as nine in ten aren't recorded. A small count is only a rough estimate.
- **Most calls can be counted but not timed.** A Worker's clock [stands still between I/O](https://developers.cloudflare.com/workers/observability/traces/known-limitations/#non-io-operations-may-report-time-of-0-ms), and SQLite does none. Only a wait, such as a held **Commit**'s, can be timed. The client's metrics time every call.
- **History can't be filled in later.** It starts when a deployment gets the binding, and goes back three months at most.
- **A Volume nobody uses shows a gap,** as garbage collection runs only while its object is awake. Its storage hasn't changed meanwhile, except for what the next run deletes.
- **The storage figures don't add up to what R2 holds.** "Chunks that files use" includes those only **Generation history** uses. "Live chunks nothing uses any more" are those the run has just found, as the same run then condemns them (ADR 0022). Chunks already condemned, which R2 keeps for at least 30 days more, are in neither: about 100 GB for the README's office. Cloudflare's R2 metrics have the bucket's total.
- **A held Commit that's dropped has no outcome yet.** When its connection closes before its chunks arrive, the object drops it with no refusal (ADR 0021), and `blob4` has no value for that. #684 adds one, which isn't a breaking change, or leaves those points out.
