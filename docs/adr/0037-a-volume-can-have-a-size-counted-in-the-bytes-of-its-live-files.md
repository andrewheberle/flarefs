# A Volume can have a size, counted in the bytes of its live files

Status: built. Decided 13 December 2026.

A **Volume** has no size today. A Linux client reports no space figures, a Windows client reports 1 PiB with 512 TiB free, and nothing stops a **Volume** growing without limit ([#294](https://github.com/andrewheberle/flarefs/issues/294)). An operator can now give each **Volume** a **Volume size**, which caps its **Used space**, and every client shows how much of it is free.

- **Used space is the logical size of the live files.** It's the sum of every file's size, counted until its inode is removed, so a file that's **Delete pending** still counts until its last **Handle** closes.
  - **Generation history**, deleted files kept for retention (ADR 0022) and deduplicated chunks don't count. Two identical 1 GB files use 2 GB.
  - So **Used space** isn't R2 usage. The **Volume size** limits what users can put on the **Volume**, which is what they can see and free, not the chunks it keeps behind them.
- **Set in the Worker's config.** Each entry in `FLAREFS_VOLUMES` takes an optional `size`, in bytes or with a KiB, MiB, GiB or TiB suffix, which the config parsing checks. Without one, the **Volume** is unlimited, as now. Changing it is a deploy. The Worker passes it to the **Volume**'s object with each **Session**, as it does the label. *To be amended by ADR 0054, not built yet (#1082):* the size will be kept in the **Deployment store** and changed without a deploy.
- **A counter, kept in the same transaction.** The object keeps **Used space** in a single row and changes it in every transaction that changes a file's size: a **Commit**, a file created with its content (ADR 0050), a restored **Generation**, an overwrite or supersede at open, and an inode's removal. A size a program sets reaches the server in a **Commit**. A schema migration fills it once from `SUM(size)` over `inodes`.
- **Only growth is refused.** A transaction that would take **Used space** past the **Volume size** is refused with the new `CODE_NO_SPACE`, which the client maps to ENOSPC on Linux and STATUS_DISK_FULL on Windows. One that leaves **Used space** the same or smaller always succeeds, so a **Volume** over its size can still be cleaned up.
  - A size set below the **Used space** is accepted. The **Volume** is then full until users free enough, and clients report no free space, never a negative amount.
  - Near the limit, a save that writes a temporary file and renames it over the original, as Office does, needs room for both copies until the rename, as on a local disk.
- **Clients are told, not asked.** `HelloResult` carries the **Volume size**, if any, and the **Used space**. After each transaction that changes the **Used space**, the object pushes a new `Usage` message to every **Session**, including the one whose call changed it. There's no call to ask for it.
- **Every client reports real figures.** With a **Volume size**, a client reports it as the total, and the **Volume size** less the **Used space** as free, less too the growth of its own unsaved changes, below, so what it shows free is what it will let a write use. An unlimited **Volume** reports 1 PiB as its total, on Linux and Windows alike, with its real **Used space**.
- **The client refuses growth first.** Windows can't be told that the last close of a file failed, so a **Commit** refused at Cleanup would never reach the application. The client keeps the growth of its dirty **Working copies** past their committed sizes. A write or size change that would take the **Used space** plus that growth past the **Volume size** fails at once with ENOSPC or STATUS_DISK_FULL, so the application sees a full disk while it writes. The server's check still decides.
- **Space set aside for a file lasts until its last close on this machine.** That's an allocation size on Windows ([#411](https://github.com/andrewheberle/flarefs/issues/411)), and `fallocate` with `FALLOC_FL_KEEP_SIZE` on Linux ([#459](https://github.com/andrewheberle/flarefs/issues/459)). The client counts it against the free space it shows, past the file's committed size, and refuses one that doesn't fit with ENOSPC or STATUS_DISK_FULL. It's kept in this client's memory alone: it isn't **Used space**, other **Devices** don't see it, and it's released when the file's last open here closes. On a **Volume** without a size, it's taken and does nothing.
  - A plain `fallocate` on Linux that ends past the end of the file makes it that long, as a size change does, with the same check. One that ends inside the file does nothing, not even setting the change time that POSIX asks for, which would cost a request and a row written each time.
- **A save the server refuses anyway**, because another **Device** filled the **Volume** first, follows the existing path: its changes stay in the **Working copy**, to be committed at the next save or the next start. The client logs that the **Volume** is full, so the line isn't mistaken for a lost connection. There's no **Conflicted copy**, which would need space too.

## Considered options

- **Counting history, retention or unique chunk bytes.** It's closer to what R2 holds, but users can't see or free what it counts, and a deleted file would go on using space for 30 days.
- **Showing the size without enforcing it.** Nothing would stop a **Volume** outgrowing it, which is what [#294](https://github.com/andrewheberle/flarefs/issues/294) asks for.
- **A size set through the admin routes and kept in the object,** like ADR 0029's **Device settings**. It avoids a deploy, but adds routes, a table and a second place where a **Volume** is configured.
- **Summing `inodes` when asked.** About 2M rows read each time for the README's office, and Explorer asks often.
- **A call that asks for the figures,** cached by the client. Every call is a Durable Object request, the meter nearest its included amount, and a 60 s cache on ten Devices with Explorer open all day would add about 10% of the included requests.
- **Adding `used` to the `Changes` push and the Commit reply.** `Changes` isn't sent to the **Session** whose call made them, and other changes, such as an inode's removal, have no reply to carry it.
- **Enforcing only on the server.** A save refused at Cleanup on Windows would go unreported to the application, which would believe it saved.

## Consequences

- **`proto` gains** optional `size` and `used` in `HelloResult`, a `Usage` server message and `CODE_NO_SPACE`. All are additions, so the protocol version stays at 1.
- **Cost:** one more row written for each transaction that changes **Used space**, about 0.1M a month for the README's office (55k saves plus deletes), taking rows written from about 10.0M to 10.1M, 20% to 20.2% of the included amount. The migration reads every inode once, about 2M rows. Pushes are outgoing WebSocket messages, which aren't billed as requests. Requests, R2 and storage don't change.
- **Two Devices filling the Volume at once** can both pass their own check, and one of them has its save refused by the server.
- **Uploads from the web app (ADR 0025)** go through **Commit**, or `CreateFile` for a new file (ADR 0050), so the server's check covers them.
- **Built in two parts** under #294: the server and `proto` first ([#356](https://github.com/andrewheberle/flarefs/issues/356)), then the client ([#357](https://github.com/andrewheberle/flarefs/issues/357)).
