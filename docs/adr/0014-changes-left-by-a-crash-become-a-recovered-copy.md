# Changes left by a crash become a Recovered copy beside the file

Status: built. Decided 4 December 2026.

When the client stops before committing a **Working copy**, killed or crashed, it commits those changes at its next start as a **Recovered copy**: a new file beside the original, named `<name> (<machine>'s unsaved changes <YYYY-MM-DD HHMMSS>).<ext>`, or at the root if the folder has gone. The original keeps its last **Generation**. No application saw these changes saved: either it hadn't closed the file yet, or its close was waiting on a **Commit** that never finished. So the **Working copy** may be torn, and the design's rule for a crash is never to lose a save and never to commit a torn file (design review §5.5). Keeping both lets the person choose. There are two exceptions: a leftover the file already holds, which has nothing to recover, and one with too many chunks for a **Volume**, which is kept unsaved (see Consequences).

## Considered Options

- **A Conflicted copy,** as milestone 3 first built it (#84). It is just as safe, but its name says another machine changed the file first, which is untrue when nobody else touched it.
- **Committing to the file itself when its Generation hasn't changed,** with a **Conflicted copy** otherwise. That's what a person might expect, but a torn **Working copy** would replace the last complete save with no way back. It would also need a new **Handle**, which another machine's **Share mode** can refuse.

## Consequences

- Recovering at startup makes a new file whenever the client stopped mid-save, even with nobody else editing, unless the file already holds the leftover's content, whoever saved it: as when the client stopped after a **Commit** landed and before its reply came. The client compares the two first, at the cost of one `GetExtents` per leftover, and drops such a leftover with a log line, but only once the comparison succeeds, and only if the file at the leftover's path still has its ID, as after a **Rollback** it may name another file (ADR 0027). If the comparison fails, the file differs or is gone, it makes a **Recovered copy** as before (#605).
- A **Commit** in doubt while the client runs, its reply lost, is remembered only in memory. A later save the server refuses as stale, or an open for writing that finds the file moved on, checks it again (#605). If that check fails, it stays in doubt for the next. After a restart its changes are recovered as above.
- A leftover with more chunks than a **Volume** allows (400,000, ADR 0016) can never be committed, so the client keeps it where it is, and logs that at each start, rather than delete it or try again. It notes in the leftover's state that it's too large, so that only the first start reads it, if a save hadn't found that out before (#1079). The note has the content's size, only to tell whether it's still about this content: if the two differ, the start reads it again. Nothing is ever cut to that size, which is why ADR 0038 doesn't keep one. A release with a higher limit would recover it.
- Future work: once per-file version history exists (Phase 4), the client can commit recovered changes to the file itself when its **Generation** hasn't changed, since the previous **Generation** can then be restored. Revisit this decision then.
