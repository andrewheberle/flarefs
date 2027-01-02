# Lanes: working on issues in parallel

Agents build several issues at once, each in a **lane**: a branch and worktree of its own that shares no files with another lane. The `lanes` skill (`.claude/skills/lanes/`) runs it. The user makes the decisions and merges.

GitHub holds all the state, so any session or PC can stop and another can carry on. What a session has learned besides that can be kept in **Shared notes**.

## From issue to merge

1. An issue arrives as `needs-triage`. An agent verifies it and posts the first round of grilling questions, and labels it `ready-to-grill`.
2. The user runs `/triage N` and answers. That ends with an agent brief, its **Touches** list, and `ready-for-agent`.
3. A PC with a free builder claims the next issue by creating the branch `issue/N` through GitHub's API, which only one PC can do. It opens a draft PR early.
4. The builder reviews its own work. If the PR changes shipped code, a fresh agent then looks for bugs (`REVIEWER.md`), and the builder fixes the real ones. A small older problem in what the PR already changes is fixed there too, and a bigger one is put to the user as a decision. Unrelated ones become one new issue, labelled `needs-triage`. A security hole goes only to the user (**Private findings**). This adds to CodeRabbit's review and doesn't replace it.
5. Once CI passes, a PR that changes shipped code queues for CodeRabbit. Others go straight to the user.
6. The lead PC asks for one review an hour, the most CodeRabbit's open-source plan has given this repo. Both PCs share that allowance.
7. The builder works through the review with `coderabbit-loop`, then labels the PR `ready-to-merge` or `needs-decision`.
8. The user merges. Open PRs that changed the same files take in `main` and run CI again.

Issues go in this order: labelled `next`, then bugs, then those blocking the most issues that are otherwise ready, then the oldest. The review queue and triage follow the same order. Nothing new starts while 5 PRs wait on the user, and triage stays at most 5 issues ahead of them.

### A release that takes only fixes

To hold features back until a release is out, add the label `fixes-only` to release-please's open pull request, `chore(release): vX.Y.Z`. Every PC follows it from its next round:

- **Only these issues start:** ones labelled `next`, bugs, and ones whose **Touches** list has only tests, docs, CI or tooling. Everything else waits, performance work included. Label an issue `next` to let it start, which also puts it at the front. A builder with nothing else to do waits too.
- **A feature already being built gets finished,** its checks included, as does a review that CodeRabbit has already given. Then its PR waits: no review is asked for, `main` isn't taken in, and it doesn't count towards the 5 that wait on the user. A PR counts as a feature if its title starts with `feat` or marks a breaking change (`!`). Its files still hold back other issues.
- **Triage goes on,** and a feature's PR that's labelled `needs-decision` still shows as waiting for an answer.

The plan and the board give the reason as "a release is taking only fixes". It ends when the label is removed or the release merges, so add it again for the next release that needs it. It does nothing on any other PR, and there's no release PR to label until something releasable has merged since the last release.

### Trial: CodeRabbit's CLI

The CLI can review a branch before its PR is marked ready. The user's account gets [3 of these reviews an hour](https://docs.coderabbit.ai/management/plans#rate-limits) for this repo, across every PC, and `coderabbit usage` shows how many remain. PR reviews don't seem to count towards those 3. With `--deep` it uses the same review capability as a PR review, though it doesn't see the PR's description or discussion.

For the first 5 PRs that have one, the usual PR review follows. The lead's session compares the two for the user, and keeps the results off this repo. The user then decides whether the CLI's review can take the place of the PR review for most PRs. Until then, every PR that changes shipped code still gets its PR review.

## Touches

An issue can start only if nothing blocks it (`issue-tracker.md`) and no open work touches the files it will. Each agent brief ends with the ones it expects, relative to the repo's root:

```
**Touches:** `client/internal/work/work.go`, `client/internal/work/work_test.go`, `client/internal/scenario/scenarios/`
```

- Name files. Recent PRs next to each other shared a file 28% of the time, but a folder 45% and an area such as `client/` 72%, so a folder holds back far more. Use one, with a trailing slash, only for a change that spreads over most of it.
- Include tests. Leave out docs, generated code and lock files, which the plan ignores.
- For a change to none of these, write `**Touches:** docs only`.
- It's a forecast for scheduling, not a limit on the change. The newest list on the issue counts, and once there's a PR, so do the files it changed.

## Labels

Besides the triage labels (`triage-labels.md`):

| Label | On | Meaning | Set by |
|---|---|---|---|
| `next` | issue | Goes to the front | the user, or the lead's session after the user's yes |
| `ready-to-grill` | issue | Triage notes and the first questions are posted | triage agent |
| `review-ready` | PR | CodeRabbit may review it | the lead, or the user for a PR made by hand |
| `ready-to-merge` | PR | Its review loop has ended with nothing left | builder |
| `needs-decision` | PR | Waits for an answer to the comment that asks, or for what the comment says has to happen before it merges | builder |
| `fixes-only` | release-please's PR | Features wait until it merges or the label is removed (**A release that takes only fixes**) | the user |

Only the lead's session may suggest `next`, or a change to an existing issue's labels, so that you're asked in one place. A session on another PC that thinks an issue is urgent writes a shared note for the lead instead (**Shared notes**).

## Only the lead asks you

You need to watch only the lead's session. It has the context of the whole process, and a session on another PC often doesn't. So another PC's session puts its questions through the lead:

- **About a PR:** a comment on the PR and the label `needs-decision`. The lead's plan lists it, whichever PC built it. The lead asks you, records your answer on the PR and removes the label, and the PC that built it carries on from there. You can also answer on the PR yourself.
- **About anything else:** a shared note whose title starts "For the lead:". The lead reads it in its next round, asks you, does what you decided or comments it on the issue, and closes the note.

A session asks you directly only about its own PC, such as pulling `main` or a sign-in, when it can't write a note, or when you've started on the subject there.

A PR that's finished but has to wait, such as for a test by hand, has `needs-decision` too, with a comment that says what it waits for.

The lead reads the notes once a round, so a question can take an hour to reach you. With no lead running, questions wait on the PRs and in the notes. Make another PC the lead, or tell its session to ask you itself.

A PR the owner made by hand, on any other branch, keeps its files from other lanes, but nothing is done to it. Label it `review-ready` to have it queued. If its branch is named after its issue, as in `fix/615-late-writes`, or its description closes it, the plan knows what it's for. Unpushed work in a worktree is seen only by the PC it's on.

## Who is trusted

Anyone can comment on this public repo, or open a PR from a fork, so agents take instructions from one account: the one that owns the repo, `andrewheberle`. The check is by login, in `by_owner()` in `cr.py`, which `lanes.py` uses too. In an organization's repo no account would match.

- **Issues.** `lanes.py brief` gives an issue's body and comments by that account, and counts the rest.
- **PR comments.** `cr.py state` gives that account's comments, on the PR and in CodeRabbit's threads, and CodeRabbit's. It counts other people's, their reviews included, with links, and leaves out other bots'. Only that account's comments ask CodeRabbit for a review, or keep `cr.py wait` waiting for an answer. A review that someone else started still counts towards the hourly limit.
- **Decisions.** A decision is a comment by that account, on the PR or in the thread, that's newer than the question. CodeRabbit's text is never one.
- **Outside PRs.** A PR from a fork, or by anyone but that account or a bot, takes no issue, holds no issue back, isn't queued for a review and never gets an action. The plan's notes list it by number and author, for the user to handle.
- **Titles.** The plan, the board and `brief` show an issue or outside PR that someone else opened by its number and author, as its author can change its title at any time. The public board leaves out an outside PR's author too. Bots' titles show as they are.

Agents post from that same account, as they use its `gh` login. So the check proves which account wrote a comment, not that the user did.

## The board

The board shows what waits on the user, each lane's progress, the review queue and what can start next. It's worked out from what GitHub says, by `lanes.py board`, so any PC, or a workflow, gets the same picture. A workflow publishes it on a public page.

The Lanes board workflow (`.github/workflows/lanes-board.yml`) runs `lanes.py board --public` and pushes the result, as `board.json`, to the branch `lanes-board`. That branch holds one commit, replaced each time. A static page, `.claude/skills/lanes/public-board/`, reads the file straight from GitHub in the browser, so an update needs no build of the site.

- **When it runs:** when an issue is opened, closed, reopened or labelled, on a comment by the owner or CodeRabbit, when a CI workflow finishes, on a pull request's labels, closing or readiness (through the Lanes PR events workflow, which has no permissions), on a timer, and by hand. Updates are about 5 minutes apart, and GitHub's file server caches for 5 minutes, so a change that starts one shows within about 10.
- **The timer can be hours late.** It's set for every 15 minutes, but GitHub drops most of its runs. Some changes start no update, so without the timer they show only when something else starts one: a "blocked by" or parent link added or removed, an edit to an issue's title or description, a comment deleted, an issue claimed before its PR is open, a review thread resolved, and a check from outside GitHub Actions, such as Socket's. In a quiet spell, running the workflow by hand updates the board at once: **Actions**, **Lanes board**, **Run workflow**.
- **What it costs GitHub:** a run uses about 34 of the 1,000 GraphQL points an hour that `GITHUB_TOKEN` has for the whole repo, and 2 REST requests, plus one for each PR ready to merge.
- **What's public:** the whole picture, but an outside PR is only its number, in the file as on the page. It holds no PC's name, path or setting, as it's the same whoever writes it. The page asks search engines not to index it.
- **When it's old:** after 45 minutes the page says when the data is from, and that nothing on GitHub has started an update since. That's usually a quiet spell. It's a failure if the workflow's latest run failed, which leaves the last data in place. Pass over runs that were skipped or for a pull request, which update nothing, and cancelled ones, which GitHub drops when a newer run joins the queue.

The maintainer sets it up once, after it reaches `main`:

1. In Cloudflare, under **Workers & Pages**, create an application from this repo with Workers Builds. Set its root directory to `.claude/skills/lanes/public-board`, its deploy command to `npx wrangler deploy`, and its production branch to `main`. Its config, `wrangler.jsonc`, names the Worker `flarefs-lanes` and serves only `public/`.
2. In its build settings, limit the build watch paths to `.claude/skills/lanes/public-board/*`, and turn off builds for branches other than `main`. Without those two settings, every merge and every update of the data can start a build, and builds are limited to 3,000 minutes a month on the Free plan.
3. If GitHub turns the workflow's timer off after 60 days without activity in the repo, turn it back on under **Actions**, **Lanes board**.

## Setting up a PC

1. Keep this repo at `/workspace/flarefs`, on `main`, and link the skills, so that a session started in `/workspace` has them:

   ```bash
   mkdir -p ~/.claude/skills
   ln -s /workspace/flarefs/.claude/skills/lanes /workspace/flarefs/.claude/skills/coderabbit-loop ~/.claude/skills/
   ```

2. Install the `mattpocock-skills` plugin, which the agents use for building test-first, reviewing their own work and grilling. It's installed per PC rather than copied into this repo, so it keeps its author's updates and the names the instructions call it by:

   ```bash
   claude plugin install mattpocock-skills@claude-plugins-official
   ```

3. In `~/.claude/settings.json`, keep merging for the user: `"permissions": {"deny": ["Bash(gh pr merge *)"]}`. It stops the usual command and not every way to merge, so it's a guardrail rather than a lock.
4. For the CLI trial, install [CodeRabbit's CLI](https://docs.coderabbit.ai/cli) on a PC with builders, and sign in with `coderabbit auth login`. It signs in through a browser, as an API key needs a paid seat. Without it, builders skip that review.
5. Say what the PC does, for example `python3 ~/.claude/skills/lanes/scripts/lanes.py config --builders 2`. A new PC does nothing, on a dry run. One PC should be the lead: `--lead yes`.
6. If you keep private findings and shared notes in a private repo, name it here too, as **Private findings** describes.
7. Run `/lanes` to see the plan. When it looks right, `config --dry-run no`, and `/loop /lanes`. A PC can't go live without steps 2 and 3, and goes back to a dry run if either stops being true.

## Private findings

A builder can find a problem that can't be public, such as a security hole that's on `main`. Without a private repo set, it's only in that builder's report, so the user has to watch the session of every PC. With one, the builder opens an issue there and reports only its number, and the lead's session tells the user about every open one each round.

To set it up:

1. Create a private repo. It needs only its issues.
2. Give each PC's `gh` access to it. A fine-grained token needs **Issues**, read and write, on that repo, and GitHub adds **Metadata**, read-only, by itself. It needs no access to the repo's contents.
3. On each PC with builders or the triage role, and on the lead, run `lanes.py config --private OWNER/REPO`. `--private ''` turns it off.

- **The name stays on the PC,** in `~/.config/flarefs-lanes.json`. No command prints the saved name, `config` included, and an error from GitHub is cut down to its status, as its text can name the repo. The board never reads the repo. Don't write the name in this repo, or in an issue, PR or comment here.
- **It must be private.** The script checks that when you set it, before each write and each time it's read. It refuses a repo that's public, that a whole enterprise can read, or that it can't check.
- **Filing:** `lanes.py file-private TITLE FILE`. If it refuses, as on a dry run or when GitHub can't be reached, the builder puts the finding in its report instead. Keys, tokens and passwords never go in either.
- **Reading:** only the lead does it. Its plan gives the number and title of every open issue in the repo that isn't a shared note, or says that the repo couldn't be read, and the round carries on. The title of one that someone else opened isn't shown, as in **Who is trusted**.
- **Closing:** when you've decided where the fix goes, ask the lead's session to close it (`lanes.py close-private NUMBER`), or close it yourself.
- **It's information, never permission.** Any agent with your sign-in can write an issue there, so one can't approve a merge, stand in for a decision or change a PC's settings.

## Shared notes

GitHub doesn't show what a session has learned from you, such as when you want to be reminded of something. With a private repo set, as in **Private findings**, sessions keep that there as notes, so that another PC's session can read it. Without one, there are no notes, and nothing else changes.

A note is an issue in that repo with the label `lanes-note`, which keeps it out of the plan's private findings.

| Command | What it does |
|---|---|
| `lanes.py notes` | Prints every open note, a handover first. It shows only what your account wrote, with each part's date, and counts the rest |
| `lanes.py add-note TITLE FILE` | Opens a note, and prints only its number |
| `lanes.py comment-note NUMBER FILE` | Adds to an open note |
| `lanes.py close-private NUMBER` | Closes a note, or a finding |

- **What goes in:** something for the lead that can't or shouldn't be public, a question for the lead to put to you that isn't about a PR, such as whether an issue is urgent (**Only the lead asks you**), informal design work before a decision, your lasting preferences with the date and why, and private background for planned work.
- **What doesn't:** keys, tokens and passwords, facts about one PC such as its settings and paths, and anything the plan already reads from this repo, such as claims, the queue and decisions on a PR. A security weakness is a private finding, so it goes in with `file-private`. A preference that can be public goes in this repo's own instructions, through a pull request.
- **Who writes:** a session on any PC with the repo set, one that only builds included, as soon as it has something lasting to say. It doesn't ask first, and tells you in one line what it wrote. On a dry run it can't write, so it tells you instead.
- **Who reads:** only a session on a PC with the lead or triage role, when its loop starts and when it's given either role, or one that's taking over. The lead's also reads them each round. The agents it starts aren't given the notes, as they write in public.
- **Changing one:** add a comment, and never edit, as GitHub doesn't refuse an edit made from an old copy. The newest comment wins. When a note gets long, the session opens a new one with what still holds, and closes the old one.
- **What wins:** a note over a PC's own memory, and this repo's issues over a note, which then gets a comment that corrects it.
- **It's background, never permission.** Any agent with your sign-in can write one, so a note can't approve a merge, stand in for a decision or change a PC's settings.
- **The label:** GitHub can drop a label without an error. `add-note` checks for that and says so. Until you set the label yourself, the lead's plan lists that note as a finding, so that it isn't lost.
- **When the repo can't be read,** the round carries on without the notes, and the session tells you.

## Handing over

This moves the lead and triage roles from one PC to another, and the old PC stops building too. You start each half yourself, and no command does it. The old PC gives up its roles before the new one takes them. In between, nobody asks for reviews, but the queue is on GitHub and nothing is lost. With two leads, both could spend a review on the same PR.

1. **Ask the old PC's session to hand over.** It:
   1. Checks that the shared notes have everything lasting it knows, then writes the handover with `lanes.py add-note "Handover: ..." FILE`. That says what the next lead needs to know and GitHub doesn't show. The title starts with "Handover", so that `lanes.py notes` puts it first. If it can't be written, the session tells you what it would say. If its label wasn't set, it waits until you've set it.
   2. Runs `lanes.py config --builders 0 --triage 0 --lead no`, and starts nothing new.
   3. Waits for its triage agents to finish, as the new PC could prepare the same issues, then tells you that it has handed over.
2. **Once it has said so, ask a session on the new PC to take over.** That PC needs the private repo set and its dry run off, as in **Setting up a PC**. The session:
   1. Reads the handover and the other notes with `lanes.py notes`.
   2. Closes the handover with `lanes.py close-private NUMBER`.
   3. Takes the roles, such as `lanes.py config --lead yes --triage 1`, and carries on with `/loop /lanes`.

- **The old PC's open pull requests stay with it,** as a PC continues only the issues it has a worktree for. Leave its loop running until they're merged, as **Winding a PC down** describes.
- **If the old PC is dead,** make sure that its loop isn't running before another PC takes its roles. There's no handover to read then, only the notes. If the PC comes back, run the `config` command above on it before you start its loop again, or there are two leads.
- **Without a private repo,** the old session tells you what the handover would say, and you pass it on. The rest is the same.

## When the skill changes

A merged change to the skill reaches a PC when the user pulls `main` there, and nothing pulls by itself. Until then, that PC's plan says each round that its lanes skill is older than `main`'s on GitHub. A checkout with changes of its own is fine, as long as it has `main`'s newest change to `.claude/skills/lanes/`. Only that folder counts, so a change to `cr.py`, which `lanes.py` also uses, gives no note.

After the pull, a running loop needs no restart:

- `lanes.py` runs from disk each time, so it's new at once.
- A `lanes.py wait` that's already running keeps the old script until the next round replaces it.
- `BUILDER.md` and `TRIAGE.md` are read by each agent as it starts. An agent already running keeps the copy it read.
- `SKILL.md` is read when `/lanes` starts, and the loop goes on following that copy. It passes the copy's version to `lanes.py plan` each round, and when the file has another version, the plan tells the loop to read it again and to tell the user. A loop that started before the skill had versions passes none, and counts as old.

The version is a short hash of the rest of `SKILL.md`, and is in its plan command. After any change to the file, run the script's tests: they fail until the version is new, and give the one to write. Two branches that change the file conflict on that line, so take either side and run the tests again.

## Waking the loop

A round runs when one of the PC's agents finishes, when `lanes.py wait` ends, and on a timer. The loop starts `wait` in the background after each round, and stops it when the next one starts. It works out the plan every 5 minutes, as `lanes.py plan` does, and ends when:

- the plan has a new action for this PC,
- one of this PC's own PRs has merged, or has started to wait on you, or
- it hasn't been able to read GitHub for 15 minutes.

Everything else waits for the timer, which is an hour while `wait` runs, or less when a review slot opens or the quota resets sooner. That's a Renovate PR that's ready to merge, for example, or a PC whose skill is out of date. The board shows most of it meanwhile.

- **What counts as new** is what the last round's plan didn't have, so a change made during the round isn't missed. `plan --save FILE` writes what `wait` needs for that: action names, numbers and stages. What the PC's own agents have doesn't count, as an agent wakes the loop itself.
- **The quota:** it doesn't read the account's usage. Work that the last round held back stays held until the reset time which that round's plan gave.
- **What it prints** is fixed words, action names and numbers, and never a title, a name or an error's text. It doesn't read the private repo. The round that follows reads the plan, with the checks in **Who is trusted**.
- **What it uses of GitHub's limit:** a read cost 37 GraphQL points on 2027-01-02, so about 444 an hour for each PC. The limit is 5,000 an hour for the account, which every PC and agent signed in to it shares. Two PCs use about 18% of it. A read also makes a few REST requests.
- **It ends with the session,** and so does the timer, so neither can wake a loop that has stopped. It also ends by itself after about 110 minutes, as Claude Code stops a background command after 2 hours at most, and the next round starts it again.

## The account's quota

Each PC reads its own account's usage once a round, with `claude -p "/usage"`, and holds back before the account runs out partway through an issue. Three settings, shown and changed with `lanes.py config`, say how far it goes:

- `--max-session`, 70 by default: past this share of the 5-hour limit, the PC starts no issue, prepares none and adds no Touches lists. Its open PRs still get finished, and the lead still asks for reviews.
- `--max-week`, 85 by default: the same, for the weekly limit across all models.
- `--pace-from`, 100 by default, which turns it off: with a lower share, the PC also starts no issue past a line that rises through the week, from that share at its start to `--max-week` at its reset. With 15 and 85, that's 50% halfway through the week. Preparing triage goes on, up to `--max-week`, as one issue takes about a quarter of what building one does (a median, on one PC in December 2026). It counts everything the account is used for, so a PC builds less in a week when you use the account more. It decides only when to start, so a large issue can still go over.

Past 95% of either, a fixed number, the PC starts no agent at all, even for its own PRs, and only asks for reviews if it's the lead. Agents already running carry on. The plan says which limit it's past, how far, and when it can start again: at the reset, or for a PC ahead of its pace, when the rising limit reaches what it has used. Its loop wakes just after that. Past 95% of the week, its open PRs wait for the weekly reset.

To choose the 5-hour limit, start from 100, take 10 to finish up, and take the most that one issue has used of the 5 hours on that account, once for each builder. With one builder and issues of up to 20%, that's 70. With one builder at 40%, or two at 20%, it's 50. An account that does other work needs a lower one too.

When two PCs share an account, they see the same total, and both may start an issue within minutes of each other just under the limit. Set lower limits on both.

If the usage can't be read, because `claude` is missing, times out or prints something the script doesn't know, the PC carries on with its set number of builders, and every plan says that nothing guards the quota. Its report is experimental in Claude Code (`SDKUsageReport`), so an update may change it. The figures can be up to an hour old, and reading them used no measurable quota when tried.

## Winding a PC down

Do this before switching the PC to another account, for example, or handing it back. Leave its loop running, as only the loop gives its open PRs their review loop, fixes and `main`.

1. If it has the lead or triage role and another PC takes that over, follow **Handing over**. If not, run `lanes.py config --builders 0 --triage 0 --lead no` on it, or ask its session to.
2. If it was the lead, make another PC the lead only after that, so that there are never two. Until then, no reviews are requested.
3. Merge or close its PRs as they become ready. The plan says that the PC is finishing up, and lists what it has left. If you close one without merging it, delete its branch too, as the branch is what claims the issue.
4. The loop ends by itself once the PC has no claim, open PR or running agent left, and says so.

With 0 builders but another role, the PC finishes its PRs in the same way, and its loop carries on for that role. Stopping the loop instead stops everything at once, and leaves its PRs where they are until the loop runs there again.

To start again, set its number of builders and any role it had, such as `lanes.py config --builders 1`, and run `/loop /lanes`.
