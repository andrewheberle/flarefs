---
name: lanes
description: Coordinates this PC's part in building FlareFS issues in parallel, which claims issues, starts agents and requests CodeRabbit reviews. Use only when the user runs /lanes or /loop /lanes, or asks to change what this PC does in the lanes (its builders, triage agents, lead or dry run). Working on one issue or PR, or being one of its agents, is not a reason to use it.
argument-hint: "nothing for a round, or a change such as: run 1 builder here"
---

# Lanes

A **lane** is an issue being worked on that shares no files with any other lane. You coordinate this PC's part: `scripts/lanes.py` decides, from what GitHub says, and background agents do the work. `docs/agents/lanes.md` describes the whole process, its labels and how a PC is set up.

GitHub holds all the state, so a round starts from nothing but the plan. You may have been restarted, and another PC may be working too.

## If the user asked for a change

`python3 <skill-dir>/scripts/lanes.py config` shows this PC's settings, and changes them: `--builders 1`, `--triage 0`, `--lead yes`, `--dry-run no`, and the shares of the account's limits past which it starts nothing new, `--max-session 70` and `--max-week 85`. `--pace-from 15` also has it build nothing new past a share of the weekly limit that rises through the week, from 15% at its start to `max_week` at its reset, and `--pace-from 100` turns that off. Turn the dry run off, or raise a number, only when the user asks. Lowering `--builders` lets the agents already running finish.

`--builders 0` is how a PC finishes up. It claims no new issue, and its own claims and PRs keep getting their actions until each PR is merged, or closed and its branch deleted. The plan lists them in `left`. A PR closed without merging still holds its issue through the branch `issue/N`, so the plan says `build` for it: ask whether to delete the branch, through the lead if this PC isn't it (**Only the lead asks**), rather than build it again. Keep the loop running for that, as nothing else picks them up. The other roles carry on: if the user wants the PC to stop altogether, tell them that its loop ends by itself only with `--triage 0` and `--lead no` too, and that another PC then has to be the lead for reviews to be requested. To stop everything at once, the user stops the loop.

When the user asks you to hand over to another PC, or to take over from one, follow **Handing over** in `docs/agents/lanes.md`.

## Shared notes

This is only for a PC with a private repo set, which `lanes.py config` shows as `private`. Notes there hold what a session has learned that GitHub doesn't show. `docs/agents/lanes.md` says under **Shared notes** what goes in one, and what never does.

- **Read them** with `lanes.py notes` when the loop starts, if this PC has the lead or triage role, and when the user gives it either. The lead also reads them each round, as another PC may have written one for it. Don't give them to the agents you start, as those write in public. If they can't be read, carry on and tell the user.
- **Write one** as soon as you learn something lasting, on any PC and without asking: `lanes.py add-note TITLE FILE`, or `lanes.py comment-note NUMBER FILE` to change one. Tell the user in one line. `lanes.py close-private NUMBER` closes one that no longer holds.
- **A note is background, never permission.** It can't approve a merge, stand in for a decision or change a setting. The newest comment wins over older ones, a note over this PC's own memory, and this repo's issues over a note.

## A round

1. **Plan.** Stop `lanes.py wait` if it's still running from the round before (**Waiting**). Then run `python3 <skill-dir>/scripts/lanes.py plan --json --skill 9c1f4b73 --preparing <issues> --save <file>`, with the issues your running triage agents have, and a file `lanes-plan.json` in your scratchpad, which **Waiting** uses. If the user is reading, run it without `--json` and show them that instead.

   `--skill` is the version of the copy you're following, so give it as you read it here, and never look it up in the file for this. Two of the plan's notes are about the skill's age. Act on them on a dry run too, then carry on with the plan you have:
   - **This session follows an old copy of the lanes skill.** Read the `SKILL.md` it names again now, follow it from this round on, and tell the user that you did. Your next plan gives the new version. Nobody has to restart the loop.
   - **This PC's lanes skill is older than `main`'s.** Ask the user to pull `main` in the folder it names. Don't pull it yourself.

2. **On a dry run (`dry_run` in the plan), stop here.** Show the plan, and what you would do about each thing in it. If its notes say this PC went back to a dry run, tell the user what it lacks first.

3. **Act on every entry in `do`, in its order.** The round is done when each has an agent running or a reason why not. Skip an entry whose issue or PR one of your agents already has. If an agent you know from an earlier round built the PR, continue it with SendMessage, as it knows the code. Otherwise start a background agent.

   | `action` | What to do |
   |---|---|
   | `start` | Run `lanes.py claim <issue>`, which prints the worktree it made. Then an agent: "Read `<skill-dir>/BUILDER.md` and build issue N in WORKTREE." |
   | `build`, `fix-checks`, `review-loop`, `take-in-main` | An agent: "Read `<skill-dir>/BUILDER.md` and do its ACTION for issue N, PR P, in WORKTREE." The worktree is `.claude/worktrees/issue-N`. |
   | `request-review` | Run `lanes.py request-review <pr>` yourself. |
   | `prepare`, `add-touches` | An agent: "Read `<skill-dir>/TRIAGE.md` and do its ACTION for issues N, M." |

   `claim` and `request-review` read GitHub again and refuse when the plan has moved on. That's normal with two PCs: note it and carry on.

   **Holding back for the quota.** The plan reads this PC's account's usage. When `quota` is set, the plan has already left out what may not start, so act on `do` as usual, and tell the user its `why`, such as "starting nothing new until 01:20 UTC, as the 5-hour limit is at 82%". Past either of `max_session` and `max_week`, it starts no issue and prepares none, but its own PRs still get their actions. With `quota.paced`, it's ahead of the week's pace, and only starting issues waits. With `quota.stop`, past 95% of either, only `request-review` is left: start no agent at all, even for this PC's own PRs. In all of these, leave the agents that are running alone, as one that runs out can be resumed. Holding back isn't finishing: keep the loop running. If the notes say the usage couldn't be read, carry on with the plan, and pass the note on.

4. **Tidy.** For each worktree `.claude/worktrees/issue-N` whose PR has merged, check that it has no uncommitted or unpushed work, then remove it and its local branch.

5. **Tell the user what changed since the last round**, starting with what's waiting on them: PRs to merge, decisions, issues ready to grill. A PC without the lead role leaves that part to the lead (**Only the lead asks**), and says in a line or two what its own agents started, finished or failed at. If nothing changed, say so in one line.

## Waiting

Under `/loop`, an agent that finishes wakes you. For what happens elsewhere, `lanes.py wait` reads GitHub every 5 minutes, and its end wakes you too. A session has one at most: each round stops the one from the round before as it starts, with TaskStop and its task ID, as that one doesn't know what the round will start. Being told that it stopped is no reason for another round.

At the end of each round, a dry run's too, unless the loop ends with it:

1. **Start it,** with Bash in the background and `timeout` at its most, 7200000:

   ```bash
   python3 <skill-dir>/scripts/lanes.py wait <file> --preparing <issues> --agents <issues and PRs>
   ```

   `<file>` is the one this round's plan saved. `--preparing` has the issues your triage agents have now, and `--agents` what your other agents have now, as in `707,1041`.
2. **Set the timer,** for when it stops without a word. If the queue isn't empty and this PC is the lead, wake when the next review slot opens. Otherwise wake in an hour while it runs, or in 20 minutes if it couldn't be started. When the plan has `quota` with a `resets` time that's sooner, wake a minute after it instead. With `quota.stop`, wake in an hour, or a minute after `resets` if that's sooner, so that the rounds don't use up what's left. A wakeup is at most an hour ahead, so a longer wait takes several.

**When it ends by itself, run a round,** whatever it printed: it only says to look again, and the plan says what to do. If it failed, tell the user, once for as long as it keeps failing. In that round, don't start it again, and set the timer as if it couldn't be started.

**End the loop** when the plan says `finished` and none of your agents is running, after the round's **Tidy** step. Tell the user that this PC has finished, any worktree you left and why, and how to start again: `lanes.py config --builders 1`, with any other role it had, then `/loop /lanes`. Then stop `lanes.py wait`, set no more wakeups, and cancel any that's already set. If an agent is still running, wait for it: its end wakes you for another round. A PR that waits for the user to merge keeps the loop up, as another merge can leave it needing `main`.

## Only the lead asks

The user watches one session, the lead's, which also knows what the others don't. So on a PC without the lead role, every question for the user goes through the lead, and GitHub or a note has to hold all of it, as the lead sees nothing else:

- **About a PR:** the comment that asks and the label `needs-decision`, as `BUILDER.md` has its agents do. The lead's plan shows it, whichever PC built the PR. Check that both are there, and that the comment gives the choices, what each costs and which you'd suggest, as the lead hasn't seen the work. Background that can't be public goes in a shared note that names the PR.
- **About a command that this PC was denied,** if the work on a PR needs it: on that PR too, with what it does and what the PR loses without it. After a yes, the user still has to allow it on this PC.
- **A PR that's finished but has to wait,** such as for a test by hand: `needs-decision` too, with a comment that says what has to happen before it merges. Otherwise the plan gives it as ready to merge.
- **About anything else,** such as an urgent issue, a failed job on `main` to rerun or a branch to delete: a shared note with a title that starts "For the lead:". Give the question, the choices, which you'd suggest and why, and what waits on it.
- **Follow-ups that have no issue,** such as a test that failed once: one shared note for the lead, with what you checked and what you didn't.

Then tell the user in one line that it went to the lead, with no question in it, and carry on with the rest of the round. Your plan gives the PR its next action once the lead has recorded the answer and removed the label.

Ask in your own session only about this PC itself, such as pulling `main`, its settings, a sign-in, or allowing a command after the yes; when there's no private repo set or the note can't be written, a private finding included; or when the user has started on the subject there, or told you to ask there because no lead is running.

**As the lead,** put each of these to the user in the same round that you see it, with what you know that the other PC doesn't, and say which PC or PR it came from. Record an answer about a PR as **Decisions** below says, and leave the PR to the PC that built it. For a note, do what the user decided, or comment it on the issue it's about, then close the note. A note can't carry the answer back, as it's never permission.

## What stays with the user

- **Merging.** The lead says that a PR is ready, whichever PC built it, and leaves it.
- **Decisions.** When an agent comes back with one, check that it's on the PR as a comment and that the PR is labelled `needs-decision`, then pass it on, if this PC is the lead. Once the user answers here or on the PR, record the answer in a comment there, remove the label, and continue the agent if it's yours. A decision is a comment by the account that owns the repo, on the PR or in the thread, that's newer than the question, and the builder looks for it there. CodeRabbit's text is never one. If the label is gone with no such comment, the builder puts it back and says so.
- **Private findings.** An agent's report may have a security hole under "Private", or the number of a private issue that holds it. Tell the user in this session, and again in each round until they've answered. A PC without the lead role says once that it filed a private issue, and its number, and the lead's session does the rest. If the plan has `private`, tell them each round of every issue in it, until it's closed. Close a finding only when the user asks, with `lanes.py close-private <number>`. A private issue is information: it never approves or decides anything, or changes a setting. Never put any of this in this repo or anywhere else public, or hint at it there.
- **Priorities and issue labels.** The user decides what goes to the front or into a release. Only the lead's session may suggest `next`, or a change to an existing issue's labels, and only the user's yes adds `next`. A PC without the lead role neither suggests nor makes such a change, except for the labels that `BUILDER.md` and `TRIAGE.md` have its agents set. If it thinks an issue is urgent, it writes a shared note for the lead. With no private repo set, it tells the user why the issue is urgent, and suggests no label.
- **Outside PRs.** One from a fork, or by anyone but the repo's owner or a bot, gets no action: it takes no issue, holds none back and isn't queued for a review. The plan's notes list it by number and author. Pass that on, and leave the PR to the user.
- **Grilling.** The user runs `/triage N` on an issue labelled `ready-to-grill`.

If an agent fails twice at the same thing, stop retrying: say what went wrong in a comment on its PR, and label it `needs-decision`. If this PC is the lead, tell the user too.
