# A deployment's Volumes, people and Roles live in one store, not in its config

Status: not built yet (#1082 to #1085). Decided 2 January 2027.

A deployment's **Volumes**, and who may use each, are in `FLAREFS_VOLUMES`, a setting in the Worker's config. Adding someone takes a deploy. A person is only an email in a list, so a changed address loses their access and splits their history. Nothing keeps a lasting record of who changed someone's access. The setting also has a hard limit: Cloudflare allows 5 KB for one, and 25 emails in each of 5 **Volumes** come to an estimated 4 KB. The admin role and pages (#813, #814) would be built on that setting, and then built again.

So a deployment gets one small store, the **Deployment store**, for its **Volumes**, people, **Roles** and **Service accounts** (#1070). This ADR decides the design, and the issues under **Built in parts** build it. Until they do, and until an operator moves a deployment over, the config decides, as the ADRs this one changes say.

## The store and its copies

- **One Durable Object for the deployment holds it.** FlareFS already relies on Durable Objects for this kind of data, and two changes made at once are safe there.
- **Each Volume still decides for itself, for each call** (ADR 0053). It does so from a copy of its own part, kept in its database, so it goes on working if the store can't be reached.
- **The Worker reads a copy in KV,** so no request waits for the store.
- **A change is saved together with the list of Volumes still to be told,** in one transaction. The store sends each **Volume** concerned its own part, and an alarm retries until every one has answered. So a removal can't be saved and then never delivered.
- **A Rollback never brings back an old list.** A **Volume** takes its part from the store again after one.
- **`"*"`, Editors and Viewers mean what they do now.**

| Change | How it takes effect, without a deploy |
|---|---|
| Add, remove or change an **Editor** or **Viewer** | At once in each **Volume** that can be reached, ending a removed person's **Sessions** |
| **Volume size** | At once. The `Usage` message to connected clients already carries it (ADR 0037) |
| Label | For a mount, when it next connects |
| A new **Volume** | Within about a minute. Its object is made the first time it's used, as now |
| Location hint | Only when a **Volume** is first made, as now (ADR 0003) |
| **Service accounts** | At once, as now: revoking one ends its **Sessions**, though the Worker can accept a key it checked in the last minute (ADR 0036) |

The Worker's copy can be about a minute behind. Until it catches up, a new person may have to wait, and a removed one could still make a request that doesn't reach a **Volume**, such as a download of a chunk.

## What stays where it is

- **The config says what the deployment is:** its hostnames, sign-in provider, encryption keys, buckets and limits. Changing those still takes a deploy.
- **Administrators stay in the config too,** as #813 has it. Nobody can then make themselves an administrator through a route, or lock everyone out through a page, and there's always someone who can move the deployment over. The catch is that adding one takes a deploy, but administrators change rarely.
- **Tokens, Grants and Service accounts' keys stay in KV,** where the OAuth library needs its own, so checking one costs what it does today. Only the record of each **Service account** moves to the store.
- **Device settings stay in each Volume** (ADR 0029).

## People

- **Each Person has an ID that FlareFS makes,** tied to the sign-in provider's own ID for them at their first sign-in. Someone known already gets one at their next sign-in or hourly renewal, without doing anything.
- **People are still added by email,** before they've ever signed in.
- **An email is only a Person's current address.** When it changes it's updated, and they carry on with the same access and history. This replaces the part of #917 that ends the sign-in when the email changes. A changed provider ID still ends the sign-in.
- **New history entries store the Person's ID** beside the email as it was at the time. Old entries aren't rewritten, and go on showing only an email.
- **After a move to another provider,** one command lets people be matched again by email, until a date the operator chooses.

ADR 0034 turned down the provider's ID as a person's name because it means nothing to someone editing a **Volume**'s list. That no longer stands in the way, as the pages and commands will show people by email.

## Changing it

- **The admin page's first version** can add, change and remove **Editors** and **Viewers**, change a label or a size, and create a **Volume**. Moving over, importing and removing a **Volume** aren't on the page, and stay as commands.
- **Removing a Volume stops all access to it and keeps its data.** Its ID can't be used for a new **Volume**. Deleting the data would be a separate feature, later.
- **The store keeps a record of changes for good.** It has each change to a **Volume**, a person's access, a **Service account** or its keys, and each **Grant** revoked: who made it, when, and what it was before and after.
  - "Who gave them access, and when?" is often asked long afterwards, and Cloudflare keeps the logs for seven days unless they're exported. So this replaces #813's answer that the logs are enough.
  - At 100 changes a month it's under 1 MB a year.
  - Emails of people who have left stay in it. A change made with the shared admin token says only that. Changes to the list of administrators aren't in it, as they're in the config.

## Moving over

- **A deployment moves only when its operator runs a command,** which copies `FLAREFS_VOLUMES` into the store and shows first what it will do. The upgrade by itself changes nothing.
- **From then on the store decides.** The Worker ignores the lists in the config, and logs a warning while they're still there.
- **The server supports both for some releases,** until one that requires the move.
- **A release from before the store uses the config's lists again,** if a deployment goes back to one. Changes made in the store since the move don't count there. Whether a given release can be gone back to at all still depends on each **Volume**'s database, as it does today.

## Export and import

- **Export writes all Volumes, people, Roles and Service accounts to one readable file,** and never a key. Access can then still be reviewed and kept under version control, as the config can.
- **Import makes the store match a file,** removals included, and shows the changes first. It's refused if the store has changed since that file was exported, unless told to go on.
- **It's also how the store comes back after losing the account,** as a **Backup** covers only a **Volume**.
- **The catches:** someone working from the file and someone using the admin page can get in each other's way, and then one of them has to export again. The file holds people's emails, so it belongs only in a private place.

## Considered options

- **D1, Cloudflare's shared database, with the same copies.** It would work, cost the same $0, and be easier to query and restore by hand. But removing someone has to reach every **Volume** they could use. A Worker that stopped between saving the change in D1 and telling the **Volumes** would leave that person with access, unless a scheduled job finished the work. The Durable Object saves both in one transaction and retries by itself. D1 would also be a second kind of database to run and back up.
- **KV alone.** It can't make two changes at once safely, so one can be lost. The **Service account** code already has to check after each change whether another overtook it. A change would also take a minute or more.
- **Asking the store on every request.** Changes would take effect at once everywhere, but each request would wait for a trip to wherever the store is. It would also cost about $4 a month and keep the store awake around the clock.
- **Staying with the config.** ADR 0037 kept the **Volume size** there so that a **Volume** wasn't configured in two places. With the store, its list, label and size still live in one place. The config costs nothing and is easy to review, but each change is a deploy and takes some minutes, and it has the 5 KB limit.
- **Administrators in the store too.** It would be one place for everything, without the safeguards above.
- **Moving over by itself at the first start.** A mistake in the config would become permanent without anyone looking.

## Cost

Estimated, not measured, for the README's office, with 5 **Volumes** and a generous 100 changes of access a month:

| Option | Added usage a month | Added cost |
|---|---|---|
| **A Durable Object, with copies** | 1,000 DO requests (0.1% of the 1M included), 1,100 GB-s of DO duration (0.3% of 400k), 100 KV writes (0.01% of 1M), and up to 130,000 KV reads (1.3% of 10M) | $0 |
| Asking it on every request | 4.7M DO requests, and the object awake around the clock | About $4 |
| D1, with copies | As the first, with a few thousand rows read | $0 |
| KV alone | 100 KV writes, and up to 130,000 KV reads | $0 |
| The config | None | $0 |

The KV reads assume ten of Cloudflare's servers in use at once, each reading the copy again every minute of a 10-hour working day. This office already uses 88% of its included DO requests and 82% of the duration, so the store brings each a little closer. Rows written weren't estimated: they grow with the number of changes, not with requests or the size of a **Volume**. The cost of IDs for people and of moving **Service accounts** isn't estimated yet, and is part of their issues. The README's cost table changes with the parts that move a meter, not with this ADR.

## Consequences

- **Every deployment adds one block to its config, once,** for the new Durable Object.
- **ADRs 0003, 0034, 0036, 0037 and 0053 change** where they say that a list, a size, a location hint or a person's identity comes from the config or the email. Each has a note that points here, and what it says stays true for a deployment until that part is built and the deployment has moved over.
- **The admin issues come after the store.** The role (#813) keeps its list in the config, and its changes go into the record as well as the logs. The pages can change **Volumes** and who uses them, where they would only have shown them.

## Built in parts

All of these wait for the restructuring (#1024 and #1025). Details such as tables, routes, commands and file formats are settled in each.

- **[#1082](https://github.com/andrewheberle/flarefs/issues/1082):** the store, its copies, the admin routes and the record of changes.
- **[#1083](https://github.com/andrewheberle/flarefs/issues/1083):** moving over, export and import.
- **[#1084](https://github.com/andrewheberle/flarefs/issues/1084):** IDs for people.
- **[#1085](https://github.com/andrewheberle/flarefs/issues/1085):** **Service accounts** in the store.
