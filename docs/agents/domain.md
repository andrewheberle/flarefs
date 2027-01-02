# Domain Docs

How the engineering skills should consume this repo's domain documentation when exploring the codebase. This repo is **single-context**: one glossary and one ADR directory, at the root.

## Before exploring, read these

- **`GLOSSARY.md`** at the repo root.
- **`docs/adr/`**: read ADRs that touch the area you're about to work in.
- **`docs/design-review.md`**: the current design baseline and plan. Read it until its decisions have been recorded as ADRs; where an ADR and the design review disagree, the ADR wins.

If any of these files don't exist, **proceed silently**. Don't flag their absence; don't suggest creating them upfront. The `/domain-modeling` skill (reached via `/grill-with-docs` and `/improve-codebase-architecture`) creates them lazily when terms or decisions actually get resolved.

## File structure

```
/
├── GLOSSARY.md
├── docs/
│   ├── adr/
│   │   ├── 0001-….md
│   │   └── 0002-….md
│   └── design-review.md
├── proto/
├── server/
└── client/
```

## Keep each ADR's status true

Each ADR has a line under its title that says whether it's built, and when it was decided, such as `Status: not built yet (#684). Decided 24 December 2026.` Use the same form for a new one. When a decision changes:

- **Reversed or replaced:** write a new ADR, and point the old one's status to it, such as `Status: replaced by ADR 0039.` or `Status: built, replaced in part by ADR 0043.`
- **A smaller change:** add a dated amendment to the same ADR, with its issue.
- **Built:** the pull request that builds an ADR, or part of one, updates its status.

## Use the glossary's vocabulary

When your output names a domain concept (in an issue title, a refactor proposal, a hypothesis, a test name), use the term as defined in `GLOSSARY.md`. Don't drift to synonyms the glossary explicitly avoids.

If the concept you need isn't in the glossary yet, that's a signal: either you're inventing language the project doesn't use (reconsider) or there's a real gap (note it for `/domain-modeling`).

## Flag ADR conflicts

If your output contradicts an existing ADR, surface it explicitly rather than silently overriding:

> _Contradicts ADR-0007 (event-sourced orders), but worth reopening because…_
