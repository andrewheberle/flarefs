# Async commits are opt-in, and name changes wait for them

Status: not built, and on hold (#129). Decided 4 December 2026.

> Not built, and on hold in [#129](https://github.com/andrewheberle/flarefs/issues/129) until someone has a real file on a mount whose saves are too slow. There is no `--async-commit` option today: every close and flush waits for its **Commit**. The design below predates ADRs 0040 and 0043, and leaves gaps that have to be settled before it's built: see [To settle before building this](#to-settle-before-building-this).

By default a close or flush returns only once its **Commit** has landed (ADR 0009). A mount with `--async-commit` returns as soon as the saved state is on local disk, and leaves it as a **Pending commit**, committed in the background. It's for databases, PSTs and applications that save in place, whose every flush otherwise waits for a whole **Commit**. It doesn't speed up Office's saves, because Office writes a temp file and renames it over the document, and a rename or delete of a file waits for that file's **Pending commit** to land.

- **The Handle stays registered until the Commit lands,** even after the application has closed the file. Other **Sessions** are **Locked** out until then, rather than opening the **Generation** it replaces.
- **One Commit per file at a time, started at once.** A save made while one is in flight replaces the waiting state, so only the latest saved state is committed next. There's no timer: saves that arrive during a **Commit** merge on their own. Revisit this if overlapping flushes turn out to be a problem.
- **Failures:** network failures are retried while the **Session** holds the **Handle**. A stale **Generation** or a lost **Handle** makes a **Conflicted copy**, as today. Any other refusal is logged at error level, and the **Pending commit** is kept for the next start. The application is never told; a notification from the client may come later.
- **A crash with a Pending commit.** An application saw this state saved, so unlike the changes ADR 0014 covers it isn't torn. The next start commits it to the file itself if the file's **Generation** hasn't moved and its **Handle** can be registered again, and makes a **Conflicted copy** otherwise. Unsaved changes made after it still become a **Recovered copy** (ADR 0014).
- **Unmount** waits for **Pending commits** to land, logging progress. A second interrupt stops waiting and leaves them for the next start.

Anyone turning this option on accepts these risks, which its help text lists, the first one first:

1. A **Pending commit** exists only on this machine. If the machine is lost, or its disk dies, before it lands, that save is lost.
2. Other machines see a save only once its **Commit** lands, not when the application closes the file.
3. The file stays **Locked** to other machines until then, for longer than the application kept it open.
4. A failed **Commit** isn't reported to the application. It is logged, or becomes a **Conflicted copy**.
5. Saves made while a **Commit** is in flight are merged, so some saved states never become **Generations**.
6. Office's temp-file-and-rename saves gain little, because name changes wait for the **Pending commit**.

## Considered Options

- **Letting name changes go ahead.** Office saves would then be fast too. But another machine's preview, antivirus scan or Linux read, none of which registers a **Handle** (ADR 0006), would find the document's name on the temp file's empty content until the **Commit** landed. Worse, if this machine died first, Word would already have deleted the old document, so the **Volume** would hold an empty file under the document's name. If the machine never came back, both versions would be lost.
- **Letting name changes go ahead, with a server-side fence** that refuses other **Sessions**' reads of a file while its **Pending commit** stands. That fixes the empty preview, but not the loss.
- **Releasing the Handle at close.** Other machines could then open the **Generation** being replaced, and their own **Commit** would later become a **Conflicted copy**, trading this machine's speed for conflicts rather than for others' wait.
- **Waiting a fixed time before committing,** to gather a burst of flushes into one **Commit**. Committing at once with latest-wins merging gathers them anyway, without delaying a lone save.

## Consequences

- A **Commit** snapshots the **Working copy**, so writes can go on while it uploads. That's a prerequisite for this mode, and an improvement in the default mode too.
- The client must keep a **Pending commit**'s content and state on disk, separately from any later dirty changes, so a restart can tell the two apart.
- Phase 4's version history won't hold every saved state of a file committed this way.

## To settle before building this

Triage of #129 found these gaps in the decisions above. The first is a worse risk than any in the list above. [The notes on #129](https://github.com/andrewheberle/flarefs/issues/129#issuecomment-8017680971) give the options for each, and none has been chosen.

- **Order between files.** Each file's **Commits** go on their own, so two files' saves can land in a different order from the one the application made them in. A database with a journal depends on that order. If the machine is lost in between, the **Volume** can be left with a corrupt database, not just one missing its last saves. A prototype killed while it was uploading a large SQLite transaction left one in 5 of 5 runs. Without async commits a flush returns only once its **Commit** has landed, so the application's own order holds.
- **A restart within 90 s of a crash.** The crashed **Session** keeps its **Handles** for its grace (ADR 0040), and while it has one for writing, no other **Session** can open the file for writing (ADR 0043). The restarted client gets a new **Session**, as the secret that resumes the old one was only in memory. So it can't register its **Handle** again, and as written above its **Pending commit** would become a **Conflicted copy**, although nobody else touched the file.
- **No limit on falling behind.** Nothing above bounds how far behind the **Volume** can get. With the connection down, an application could go on saving to this machine alone for hours, and a lost machine would take all of that work with it.
