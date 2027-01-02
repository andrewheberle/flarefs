#!/usr/bin/env python3
"""Plan parallel work on this repo from what GitHub says.

  lanes.py plan               what to start, review and merge next
  lanes.py wait FILE          end when there's something new since the plan that plan --save FILE wrote
  lanes.py brief ISSUE        an issue as an agent may read it: trusted authors only
  lanes.py config [...]       show or change what this PC does
  lanes.py board              write the board's data to a file, and print its path
  lanes.py board --public F   write the data of the public board, which no PC's setup changes, to F
  lanes.py claim ISSUE        take an issue: its branch on GitHub, and a worktree here
  lanes.py request-review PR  spend a CodeRabbit review on a PR
  lanes.py file-private TITLE FILE  open an issue in the private repo, and print only its number
  lanes.py close-private ISSUE      close an issue there, a finding or a note
  lanes.py notes                    the open notes in the private repo, a handover first
  lanes.py add-note TITLE FILE      open a note there, and print only its number
  lanes.py comment-note NUMBER FILE add to a note there

plan, wait, brief, config, board and notes only read GitHub. The others write to it, only when this PC
isn't on a dry run, and claim and request-review only if the plan agrees. plan and claim also read
this PC's account's usage, with claude -p "/usage", and start nothing new past the limits in config.

config --private names the private repo, for findings and notes that can't be public. No command
prints the name it saved, and the board has nothing from it.
"""
import argparse, contextlib, datetime as dt, json, os, pathlib, re, signal, subprocess, sys, time

HERE = pathlib.Path(__file__).resolve().parent
sys.path.insert(0, str(HERE.parents[1] / "coderabbit-loop" / "scripts"))
import cr  # noqa: E402  the review skill's reader of CodeRabbit

DEFAULTS = {"dry_run": True, "lead": False, "builders": 0, "triage": 0, "max_waiting": 5, "max_prepared": 5,
            "max_session": 70, "max_week": 85, "pace_from": 100, "private": ""}
RETIRED = {"board"}  # settings a PC may still have saved, which config drops at its next change
REVIEW_EVERY = dt.timedelta(minutes=60)
CLAIM = "issue/"  # one branch name per issue, so only one PC can create it
PLUGIN = "mattpocock-skills"  # BUILDER.md and TRIAGE.md use its skills
SKILL = HERE.parent / "SKILL.md"  # what a loop follows, from the copy its session read when it started

# Labels that carry state GitHub doesn't have. docs/agents/triage-labels.md describes them.
NEXT, GRILL, MERGE, DECIDE, REVIEW = "next", "ready-to-grill", "ready-to-merge", "needs-decision", "review-ready"
NOTE = "lanes-note"  # in the private repo, on an issue that's a note between sessions and not a finding
FIXES = "fixes-only"  # on the release pull request, while features wait for the release
RELEASE = "release-please--branches--main"  # the branch of the pull request that release-please keeps open
WHY_HELD = "a release is taking only fixes"

# Stages of a PR that keep a builder busy. In the others it waits for CI, CodeRabbit or the user.
ACTIVE = {"building", "fix", "loop", "update"}

# What a PC does about its own PR at each stage that needs something.
VERBS = {"loop": "review-loop", "fix": "fix-checks", "update": "take-in-main", "building": "build"}

# Stages of a PR whose build and checks are finished. A feature waits there for a release that takes only fixes.
FINISHED = {"queue", "unqueued", "stacked", "update", "merge"}

# The account's limits a PC watches, by the kind of row /usage gives: a name, and the setting past which it starts
# nothing new. Rows for one model are left out, as they could hold a PC back for a model it doesn't use.
LIMITS = {"session": ("5-hour", "max_session"), "weekly_all": ("weekly", "max_week")}
WEEK = dt.timedelta(days=7)  # how long the weekly limit runs from one reset to the next
STOP = 95  # past this share of either, a PC starts no agent at all, so the loop itself has room to carry on

# How wait watches. A read costs about 37 of the 5,000 GraphQL points an hour that every PC on the account shares.
LOOK_EVERY = dt.timedelta(minutes=5)
GIVE_UP = dt.timedelta(minutes=15)  # without a read that worked
WATCH_FOR = dt.timedelta(minutes=110)  # Claude Code stops a background command after 2 hours at most
READ_LIMIT = 120  # seconds for one read, which takes about 10


# --- What a path means

def shared(path):
    """Files that many changes touch, and that merge or regenerate without trouble."""
    return (path.endswith((".md", "go.sum", "package-lock.json", ".release-please-manifest.json"))
            or path.startswith("docs/") or "/gen/" in path)


def shipped(path):
    """Code that users run, so a change to it is worth a CodeRabbit review."""
    if not path.startswith(("client/", "server/", "web/", "proto/")) or shared(path):
        return False
    return not re.search(
        r"_test\.go$|\.(test|spec)\.ts$|/testdata/|^server/test/|^web/(test|e2e)/"
        r"|^client/internal/(integration|scenario|otlptest)/|^client/cmd/flarefs-bench/"
        r"|/(eslint|vitest|playwright)\.config\.ts$", path)


def overlap(a, b):
    """The paths of a that b also touches. A folder covers everything in it."""
    def meets(x, y):
        x, y = x.rstrip("/"), y.rstrip("/")
        return x == y or x.startswith(y + "/") or y.startswith(x + "/")
    return sorted(x for x in a if not shared(x) and any(meets(x, y) for y in b if not shared(y)))


def touches(texts):
    """The paths in the last '**Touches:**' paragraph or list, or None if there isn't one."""
    for text in reversed(texts):
        m = None
        for m in re.finditer(r"\*\*Touches:?\*\*:?(.*?)(?=\n\s*\n(?!\s*[-*] )|\n\*\*|\n#|\Z)", text, re.S):
            pass
        if m:
            return {p for p in re.findall(r"`([\w./@+-]+)`", m[1]) if "/" in p or "." in p}
    return None


def blocked_by(texts):
    """Issues named in a 'Blocked by' line. Only GitHub's own links block, so this is for spotting a missing one."""
    lines = re.findall(r"^\W*blocked by\b:?\W*(#\d+(?:(?:,| and|, and)\s*#\d+)*)", "\n".join(texts), re.M | re.I)
    return {int(n) for line in lines for n in re.findall(r"\d+", line)}


# --- Reading GitHub

ISSUES = """
query($owner:String!,$repo:String!,$endCursor:String){repository(owner:$owner,name:$repo){
 issues(first:50,after:$endCursor,states:OPEN){pageInfo{hasNextPage endCursor} nodes{
  number title body author{login __typename} labels(first:20){nodes{name}} parent{number state}
  subIssues(first:50){nodes{number state}} blockedBy(first:20){nodes{number state}}
  comments(last:50){nodes{author{login} body}}}}}}"""

PULLS = """
query($owner:String!,$repo:String!){repository(owner:$owner,name:$repo){
 open:pullRequests(first:50,states:OPEN){nodes{
  number title body isDraft mergeable baseRefName headRefName headRefOid isCrossRepository author{login __typename} labels(first:20){nodes{name}}
  files(first:100){totalCount nodes{path}} closingIssuesReferences(first:10){nodes{number}}
  reviewThreads(first:100){nodes{isResolved}}
  head:commits(last:1){nodes{commit{statusCheckRollup{contexts(first:100){nodes{__typename
   ... on CheckRun{name status conclusion} ... on StatusContext{context state}}}}}}}
  ...rabbit}}
 main:ref(qualifiedName:"refs/heads/main"){target{... on Commit{file(path:".claude/skills/lanes"){oid} history(first:1,path:".claude/skills/lanes"){nodes{oid}}}}}
 recent:pullRequests(first:15,states:[MERGED,CLOSED],orderBy:{field:UPDATED_AT,direction:DESC}){nodes{number title mergedAt isCrossRepository author{login __typename} ...rabbit}}}}
# Few check suites and runs on each commit: they cost GraphQL points, and the workflow that writes the
# public board has 1,000 an hour for the whole repo. A finished review can be several commits back.
fragment rabbit on PullRequest{
 comments(last:50){nodes{author{login} createdAt updatedAt body}}
 reviews(last:50){nodes{author{login} submittedAt body}}
 commits(last:20){nodes{commit{checkSuites(first:1,filterBy:{checkName:"CodeRabbit"}){nodes{
  checkRuns(first:5,filterBy:{checkName:"CodeRabbit",checkType:ALL}){nodes{status conclusion startedAt title}}}}}}}}"""


def when(text):
    return dt.datetime.fromisoformat(text.replace("Z", "+00:00")) if text else None


def login(node):
    return cr.login(node) or "ghost"  # GitHub's name for a deleted account


def outside(pr, owner):
    """A PR from a fork, or by anyone but the owner or a bot. The user handles these, and lanes leave them be."""
    return pr["isCrossRepository"] or not (cr.by_owner(pr, owner) or cr.by_bot(pr))


def title(node, owner):
    """An issue's or PR's title, if agents may read it. Its author can change it at any time."""
    return node["title"] if cr.by_owner(node, owner) or cr.by_bot(node) else f"(opened by {login(node)})"


def named(branch):
    """The issue a branch is named after: issue/623, or fix/615-late-writes."""
    m = re.match(rf"{CLAIM}(\d+)$|[a-z]+/(\d+)-", branch)
    return {int(m[1] or m[2])} if m else set()


def closes(body):
    """Issues a description closes. GitHub links none for a PR into another PR's branch."""
    return {int(n) for n in re.findall(r"\b(?:close[sd]?|fix(?:e[sd])?|resolve[sd]?):? #(\d+)", body, re.I)}


def names(node):
    return {l["name"] for l in node["labels"]["nodes"]}


def rabbit(pr, now, owner):
    """CodeRabbit on one PR: its status, when it last used a review, and when it said the next is due."""
    runs = [r for c in pr["commits"]["nodes"] for s in c["commit"]["checkSuites"]["nodes"] for r in s["checkRuns"]["nodes"]]
    reviews = [r for r in pr["reviews"]["nodes"] if cr.is_review(r)]
    # A run that reviewed nothing, such as a skipped or rate limited one, spends nothing.
    real = [r for r in runs if r["status"] != "COMPLETED" or cr.reviewed(r["conclusion"], r["title"], r["startedAt"], reviews)]
    used = max((when(r["startedAt"]) for r in real if r["startedAt"]), default=None)
    asked = max((when(c["createdAt"]) for c in pr["comments"]["nodes"] if cr.asks_for_review(c, owner)), default=None)
    due = None
    for c in pr["comments"]["nodes"]:
        m = cr.is_bot(c) and re.search(r"review available in\s+(?:(\d+)\s*hours?)?(?:\s*(?:and)?\s*(\d+)\s*min)?", c["body"])
        if m and (m[1] or m[2]):
            due = when(c["updatedAt"]) + dt.timedelta(hours=int(m[1] or 0), minutes=int(m[2] or 0))
    finished = [r["startedAt"] or "" for r in real if r["status"] == "COMPLETED"]
    if any(cr.under_way(r["startedAt"], r["status"] == "COMPLETED", finished) for r in runs):
        status = "running"
    elif asked and asked > now - dt.timedelta(minutes=10) and (not used or used < asked):
        status = "requested"  # its check run appears some seconds later, or never if it was refused
    else:
        status = "done" if real else "none"
    return {"status": status, "used": used, "due": due}


def checks(pr, required):
    """passing, pending or failing, by the checks main requires."""
    rollup = pr["head"]["nodes"][0]["commit"]["statusCheckRollup"] if pr["head"]["nodes"] else None
    seen = {}
    for c in (rollup or {"contexts": {"nodes": []}})["contexts"]["nodes"]:
        if c["__typename"] == "CheckRun":
            seen[c["name"]] = "pending" if c["status"] != "COMPLETED" else "passing" if c["conclusion"] in ("SUCCESS", "NEUTRAL", "SKIPPED") else "failing"
        else:
            seen[c["context"]] = {"SUCCESS": "passing", "PENDING": "pending", "EXPECTED": "pending"}.get(c["state"], "failing")
    results = [seen.get(name, "pending") for name in required]
    return "failing" if "failing" in results else "pending" if "pending" in results else "passing"


def read_github(owner, repo, now):
    who = ["-f", "owner=" + owner, "-f", "repo=" + repo]
    issues, cursor = [], None
    while True:
        page = cr.gh("graphql", "-f", "query=" + ISSUES, *who, *(["-f", "endCursor=" + cursor] if cursor else []))["data"]["repository"]["issues"]
        issues += page["nodes"]
        if not page["pageInfo"]["hasNextPage"]:
            break
        cursor = page["pageInfo"]["endCursor"]
    pulls = cr.gh("graphql", "-f", "query=" + PULLS, *who)["data"]["repository"]
    base = f"repos/{owner}/{repo}"
    required = [c["context"] for r in cr.gh(f"{base}/rules/branches/main") if r["type"] == "required_status_checks"
                for c in r["parameters"]["required_status_checks"]]
    claims = {int(m[1]) for r in cr.gh(f"{base}/git/matching-refs/heads/{CLAIM}") if (m := re.fullmatch(rf"refs/heads/{CLAIM}(\d+)", r["ref"]))}

    prs, others, seen = [], [], [rabbit(p, now, owner) for p in pulls["recent"]["nodes"]]
    for p in pulls["open"]["nodes"]:
        seen.append(rabbit(p, now, owner))  # a review that ran counts towards the limit, whoever's PR it was
        if outside(p, owner):
            others.append({"pr": p["number"], "author": login(p)})
            continue
        files = {f["path"] for f in p["files"]["nodes"]}
        if p["files"]["totalCount"] > len(files):
            files = {f["filename"] for n in range(1, 31) for f in cr.gh(f"{base}/pulls/{p['number']}/files?per_page=100&page={n}")}
        prs.append({
            "number": p["number"], "title": p["title"], "draft": p["isDraft"], "branch": p["headRefName"],
            "bot": cr.by_bot(p), "labels": names(p), "files": files,
            "issues": {i["number"] for i in p["closingIssuesReferences"]["nodes"]} | named(p["headRefName"]) | closes(p["body"] or ""),
            "threads": sum(not t["isResolved"] for t in p["reviewThreads"]["nodes"]),
            "checks": checks(p, required), "conflicts": p["mergeable"] == "CONFLICTING", "head": p["headRefOid"], "stacked": p["baseRefName"] != "main",
            "rabbit": seen[-1], "behind": set(),
        })
    main = pulls["main"]["target"]
    snapshot = {
        "issues": {i["number"]: {
            "number": i["number"], "title": title(i, owner), "labels": names(i), "bot": login(i) in ("renovate", "dependabot"),
            "parent": i["parent"]["number"] if i["parent"] and i["parent"]["state"] == "OPEN" else None,
            "subs": {s["number"] for s in i["subIssues"]["nodes"] if s["state"] == "OPEN"}, "had_subs": bool(i["subIssues"]["nodes"]),
            "blockers": {b["number"] for b in i["blockedBy"]["nodes"] if b["state"] == "OPEN"},
            "claims_blocker": blocked_by(trusted(i, owner)) & {o["number"] for o in issues} - {b["number"] for b in i["blockedBy"]["nodes"]},
            "touches": touches(trusted(i, owner)),
        } for i in issues},
        "prs": prs, "outside": others, "claims": claims,
        "main_skill": main["file"] and {"commit": main["history"]["nodes"][0]["oid"], "tree": main["file"]["oid"]},
        "used": max((r["used"] for r in seen if r["used"]), default=None),
        "due": max((r["due"] for r in seen if r["due"]), default=None),
        "merged": [{"pr": p["number"], "title": title(p, owner), "at": p["mergedAt"], "outside": outside(p, owner)} for p in pulls["recent"]["nodes"]
                   if p["mergedAt"] and not cr.by_bot(p)],
    }
    # What main changed since each PR branched matters only once the PR could merge.
    for p in prs:
        if not p["bot"] and stage(p) == "merge":
            p["behind"] = {f["filename"] for f in cr.gh(f"{base}/compare/{p['head']}...main").get("files", [])}
    return snapshot


def trusted(issue, owner):
    """The text of an issue that agents may act on: anyone can write on a public repo."""
    body = [issue["body"] or ""] if cr.by_owner(issue, owner) else []
    return body + [c["body"] for c in issue["comments"]["nodes"] if cr.by_owner(c, owner)]


# --- The private repo, for findings and notes that can't be public. Only this PC's config has its name, so nothing here prints it.

class Unavailable(Exception):
    """Why the private repo can't be used, in words that don't name it."""


@contextlib.contextmanager
def unnamed():
    """Turn any error into an Unavailable, as the words of gh and GitHub can name the repo."""
    try:
        yield
    except Unavailable:
        raise
    except Exception as err:
        status = re.search(r"\bHTTP (\d{3})\b", str(err))
        raise Unavailable("GitHub gave " + (f"HTTP {status[1]}" if status else "no answer that this script knows")) from None


def check_private(repo):
    """Refuse a repo that isn't private, or that GitHub won't tell this PC about. Its owner can make it public at any time."""
    seen = cr.gh(f"repos/{repo}")
    # GitHub also calls an internal repo private, which everyone in an enterprise can read.
    if seen["private"] is not True or seen["visibility"] != "private":
        raise Unavailable("it isn't private")


def pages(path):
    """Every item of a list that GitHub gives in pages. path: with its query, if it has one."""
    found, page = [], 1
    while True:
        items = cr.gh(f"{path}{'&' if '?' in path else '?'}per_page=100&page={page}")
        found += items
        if len(items) < 100:
            return found
        page += 1


def open_private(repo):
    """The open issues in the private repo, findings and notes, by number."""
    check_private(repo)
    return sorted((i for i in pages(f"repos/{repo}/issues?state=open") if "pull_request" not in i), key=lambda i: i["number"])


def is_note(issue):
    return any(label["name"].lower() == NOTE for label in issue.get("labels", []))


def authored(node):
    """An issue or comment as GitHub's REST API gives it, with its author where by_owner and title look."""
    return node | {"author": node["user"] and {"login": node["user"]["login"], "__typename": node["user"]["type"]}}


def read_private(repo, owner):
    """The number and title of each open finding in the private repo. owner: the account whose titles agents may read."""
    with unnamed():
        return [{"number": i["number"], "title": title(authored(i), owner)} for i in open_private(repo) if not is_note(i)]


def read_notes(repo, owner):
    """The open notes in the private repo, a handover first. parts: when and what the owner's account wrote, oldest first."""
    notes = []
    with unnamed():
        for issue in map(authored, filter(is_note, open_private(repo))):
            comments = map(authored, pages(f"repos/{repo}/issues/{issue['number']}/comments") if issue["comments"] else [])
            texts = [issue, *comments]
            notes.append({"number": issue["number"], "title": issue["title"] if cr.by_owner(issue, owner) else f"(opened by {login(issue)})",
                          "others": sum(not cr.by_owner(t, owner) for t in texts),
                          "parts": [(when(t["created_at"]), t["body"] or "") for t in texts if cr.by_owner(t, owner)]})
    return sorted(notes, key=lambda n: not n["title"].lower().startswith("handover"))


# --- Deciding

def managed(pr):
    return bool(re.fullmatch(CLAIM + r"\d+", pr["branch"]))


def stage(pr):
    """Where a PR is on its way to being merged."""
    status, wants = pr["rabbit"]["status"], any(shipped(f) for f in pr["files"]) and not pr["bot"]
    if DECIDE in pr["labels"]:
        return "decision"
    if status in ("running", "requested"):
        return "reviewing"
    if pr["draft"]:
        return "building"
    # The label says the loop has ended, as findings without a thread can't be counted.
    if status == "done" and MERGE not in pr["labels"] and (pr["threads"] or managed(pr)):
        return "loop"
    if pr["checks"] != "passing":
        return "fix" if pr["checks"] == "failing" else "checks"
    if wants and status == "none":
        return "queue" if managed(pr) or REVIEW in pr["labels"] else "unqueued"
    if pr["stacked"]:
        return "stacked"
    return "update" if pr["conflicts"] or overlap(pr["files"], pr["behind"]) else "merge"


def fixes_only(prs):
    """Whether the next release takes only fixes, by the label on release-please's open pull request."""
    return any(p["bot"] and p["branch"] == RELEASE and FIXES in p["labels"] for p in prs)


def feature(pr):
    """Whether merging a PR would make the release more than a fix: a feature, or a breaking change of any type."""
    return bool(re.match(r"feat(\([^()]*\))?:|\w+(\([^()]*\))?!:", pr["title"]))


def may_start(issue):
    """Whether an issue with a Touches list may start while a release takes only fixes."""
    return bool(issue["labels"] & {NEXT, "bug"}) or not any(shipped(path) for path in issue["touches"])


def rank(issue, issues, family=()):
    """Sort key: 'next' first, then bugs, then what unblocks most issues that are ready to build, then the oldest."""
    unblocks = sum(issue["number"] in other["blockers"] and "ready-for-agent" in other["labels"] for n, other in issues.items() if n not in family)
    return (NEXT not in issue["labels"], "bug" not in issue["labels"], -unblocks, issue["number"])


def clock(time, now):
    """A time for people, with its day if it isn't soon."""
    return time.astimezone().strftime("%a %H:%M %Z" if time - now > dt.timedelta(hours=20) else "%H:%M %Z")


def hold(kind, row, cfg, now):
    """What this PC holds back past on one limit, as {"max", "resets", "paced"}: resets is when it carries on, if known.

    The weekly one can rise through the week, in a straight line from pace_from at its start to max_week at its reset.
    A pace_from of max_week or more leaves it at max_week.
    """
    most, first = cfg[LIMITS[kind][1]], cfg["pace_from"]
    whole = {"max": most, "resets": row["resets"], "paced": False}
    if kind != "weekly_all" or first >= most or not row["resets"] or row["percent"] > most:
        return whole
    began = row["resets"] - WEEK
    passed = min(max((now - began) / WEEK, 0), 1)
    line = int(first + (most - first) * passed)
    return {"max": line, "resets": began + WEEK * ((row["percent"] - first) / (most - first)), "paced": True}


def over(usage, cfg, now):
    """The limit this PC is holding back for, or None. Past STOP it's the one that stops it altogether."""
    rows = [(kind, r["percent"], r["resets"], hold(kind, r, cfg, now)) for kind, r in (usage or {}).items() if r]
    stop = [(kind, percent, {"max": STOP, "resets": resets, "paced": False}) for kind, percent, resets, _ in rows if percent > STOP]
    passed = [(kind, percent, h) for kind, percent, _, h in rows if percent > h["max"]]
    # The pace holds back only building, so a limit that holds back more is the one to say, if there is one.
    passed = stop or [p for p in passed if not p[2]["paced"]] or passed
    if not passed:
        return None
    # It carries on once it's within every limit again, so the one that takes longest is the one to wait for.
    kind, percent, h = max(passed, key=lambda p: p[2]["resets"] or dt.datetime.max.replace(tzinfo=dt.timezone.utc))
    name, until = LIMITS[kind][0], f" until {clock(h['resets'], now)}" if h["resets"] else ""
    return {"limit": name, "percent": percent, "max": h["max"], "resets": h["resets"], "stop": bool(stop), "paced": h["paced"],
            "why": f"{'starting no agent' if stop else 'building nothing new' if h['paced'] else 'starting nothing new'}{until}, as the {name} limit is at {percent}%{', ahead of its pace' if h['paced'] else ''}"}


def allowed(actions, quota):
    """The actions that a PC may take while it holds back. quota: as over gives it, or None.

    Past a limit, only the work this PC has gets finished, and past STOP only reviews are asked for.
    Ahead of the week's pace, it still prepares triage, which uses much less than building.
    """
    if not quota:
        return actions
    keep = {"request-review"} if quota["stop"] else {"request-review", *VERBS.values(), *(("prepare", "add-touches") if quota["paced"] else ())}
    return [a for a in actions if a["action"] in keep]


def standing(result):
    """What wait compares, from a plan: action names, numbers and stages, and no text from GitHub."""
    own, quota = result["own"], result["quota"]
    return {
        "do": [[a["action"], n] for a in result["do"] for n in a.get("issues") or [a.get("issue", a.get("pr"))]],
        "own": [[w["issue"], w["pr"]] for w in own],
        "waiting": [[y["pr"], y["stage"]] for y in result["yours"] if y["pr"] in {w["pr"] for w in own}],
        "quota": quota and {"resets": quota["resets"] and quota["resets"].isoformat(), "stop": quota["stop"], "paced": quota["paced"]},
    }


def news(before, after, merged, agents):
    """What the loop should look at again, in words of this script's own. before, after: as standing gives them.

    merged: PRs that merged. agents: the issues and PRs that this PC's agents have. Each of those wakes the loop itself when it ends.
    """
    pairs = before["own"] + after["own"]
    agents = agents | {pr for issue, pr in pairs if issue in agents} | {issue for issue, pr in pairs if pr in agents}
    return ([f"{action} #{n}" for action, n in after["do"] if [action, n] not in before["do"] and n not in agents]
            + [f"PR #{pr} has merged" for pr in sorted({pr for _, pr in before["own"]}) if pr in merged and pr not in agents]
            + [f"PR #{pr} waits on the user" for pr, stage in after["waiting"] if [pr, stage] not in before["waiting"] and pr not in agents])


def plan(snap, cfg, now, here=(), preparing=(), unpushed=None, usage=None):
    """What to do next.

    here: issues with a worktree on this PC. preparing: issues its triage agents have.
    unpushed: files changed in worktrees that have no PR, by branch.
    usage: the account's limits, as read_usage gives them, or None to leave them out, as the board does.

    In the result, own is this PC's issues that have a PR, and left is what a PC with 0 builders still
    has to finish. finished says that nothing more will come up for this PC as it's set. Only the
    session knows whether an agent is running.
    quota says which limit of the account it's holding back for, if any. Holding back doesn't finish a PC.
    """
    issues, prs = snap["issues"], snap["prs"]
    people = [p for p in prs if not p["bot"]]
    for p in prs:
        p["stage"] = stage(p)
    only_fixes = fixes_only(prs)
    later = [p for p in people if only_fixes and feature(p)]
    for p in later:
        if p["stage"] in FINISHED:
            p["stage"] = "release"
    by_issue = {n: p for p in people for n in p["issues"]}
    mine = {n: by_issue.get(n) for n in here if n in snap["claims"]}
    out = {"do": [], "held": [], "queue": [], "yours": [], "underway": [], "notes": []}

    def ref(pr):
        return {"pr": pr["number"], "title": pr["title"]}

    # Finish before starting: PRs with work left come first, even with no builders for new issues.
    work = {n: {"issue": n, **(ref(p) if p else {"title": issues.get(n, {}).get("title", "")})} for n, p in sorted(mine.items())}
    for n in work:
        at = mine[n]["stage"] if mine[n] else "building"
        if at in VERBS:
            out["do"].append({"action": VERBS[at], **work[n]})
    out["own"] = [{"issue": n, "pr": p["number"]} for n, p in sorted(mine.items()) if p]
    # A PR that waits on others is still left, as another merge can leave it needing main.
    out["left"] = [] if cfg["builders"] else list(work.values())
    out["finished"] = not (work or cfg["builders"] or cfg["triage"] or cfg["lead"] or cfg["dry_run"])
    busy = sum(p is None or p["stage"] in ACTIVE for p in mine.values())

    waiting = [p for p in people if p["stage"] in ("merge", "decision")]
    out["yours"] = [{**ref(p), "stage": p["stage"]} for p in waiting] + [{**ref(p), "stage": "bot"} for p in prs if p["bot"] and p["stage"] == "merge" and p["branch"].startswith("renovate/")]
    out["underway"] = [{**ref(p), "stage": p["stage"], "issues": sorted(p["issues"]), "by_hand": not managed(p)} for p in people if p not in waiting]

    # New issues
    counted = sum(p not in later for p in waiting)  # a feature that has to wait holds back no fix
    taken = {f"#{p['number']}": p["files"] | set().union(*((issues[n]["touches"] or set()) for n in p["issues"] if n in issues and p["draft"])) for p in people}
    taken.update({f"#{n}": issues[n]["touches"] or set() for n in snap["claims"] if n not in by_issue and n in issues})
    taken.update({f"unpushed {branch}": files for branch, files in (unpushed or {}).items()})
    free = cfg["builders"] - busy
    ready = sorted((i for i in issues.values() if "ready-for-agent" in i["labels"]), key=lambda i: rank(i, issues))
    for i in ready:
        n, why = i["number"], None
        if n in by_issue or n in snap["claims"]:
            continue
        if i["had_subs"]:
            if i["subs"]:
                why = "its sub-issues are the work: " + ", ".join(f"#{s}" for s in sorted(i["subs"]))
            else:
                out["notes"].append(f"#{n} is ready-for-agent, but all its sub-issues are closed. Is it finished?")
                continue
        elif i["blockers"]:
            why = "blocked by " + ", ".join(f"#{b}" for b in sorted(i["blockers"]))
        elif i["touches"] is None:
            why = "its brief has no Touches list"
        elif only_fixes and not may_start(i):
            why = WHY_HELD
        else:
            hits = {k: h for k, files in taken.items() if (h := overlap(i["touches"], files))}
            if hits:
                why = "overlaps " + "; ".join(f"{k} on {', '.join(h[:2])}{' and more' if len(h) > 2 else ''}" for k, h in hits.items())
            elif counted >= cfg["max_waiting"]:
                why = f"{counted} PRs are waiting on you"
            elif free <= 0:
                why = "no builder is free" if cfg["builders"] else "this PC is set to start nothing new"
        if why:
            out["held"].append({"issue": n, "title": i["title"], "why": why})
        else:
            free -= 1
            taken[f"#{n}"] = i["touches"]
            out["do"].append({"action": "start", "issue": n, "title": i["title"]})

    for branch, files in (unpushed or {}).items():
        out["notes"].append(f"A worktree here has {branch}, with {len(files)} changed files and no PR. Issues that overlap it are held back, but the one it's for isn't known.")

    # Reviews
    def best(p):
        return min((rank(issues[n], issues) for n in p["issues"] if n in issues), default=(True, True, 0, p["number"]))
    queue = sorted((p for p in people if p["stage"] == "queue"), key=best)
    slot = max((t for t in (snap["used"] and snap["used"] + REVIEW_EVERY, snap["due"]) if t), default=now)
    out["queue"], out["slot"] = [ref(p) for p in queue], max(slot, now)
    if queue and cfg["lead"] and slot <= now and not any(p["stage"] == "reviewing" for p in people):
        out["do"].append({"action": "request-review", **ref(queue[0])})
    for p in people:
        if p["stage"] == "unqueued":
            out["notes"].append(f"PR #{p['number']} changes shipped code, but isn't queued. Label it {REVIEW} when it's ready for CodeRabbit.")

    # Triage: a parent and its sub-issues are prepared, and grilled, together.
    groups = {}
    for i in issues.values():
        if "needs-triage" in i["labels"] and "needs-info" not in i["labels"] and not i["bot"]:
            groups.setdefault(i["parent"] if i["parent"] in issues else i["number"], []).append(i)
    prepared = {k for k, g in groups.items() if any(GRILL in i["labels"] for i in g) or GRILL in issues[k]["labels"]}
    out["prepared"] = sorted(prepared)
    room = min(cfg["triage"] - len(preparing), cfg["max_prepared"] - len(prepared) - len(preparing))
    if cfg["triage"] > len(preparing):
        missing = [i["number"] for i in ready if i["touches"] is None and not i["had_subs"] and i["number"] not in by_issue and i["number"] not in snap["claims"]]
        if missing:
            out["do"].append({"action": "add-touches", "issues": missing})

    def order(key):
        inside = {i["number"] for i in groups[key]} | {key}
        return (all(i["blockers"] - inside for i in groups[key]), min(rank(i, issues, inside) for i in groups[key]))
    todo = [k for k in sorted(groups, key=order) if k not in prepared and k not in preparing]
    out["to_prepare"] = len(todo)
    for k in todo[:max(room, 0)]:
        out["do"].append({"action": "prepare", "issue": k, "title": issues[k]["title"], "with": sorted(i["number"] for i in groups[k] if i["number"] != k)})

    for o in snap["outside"]:
        by = f" by {o['author']}" if o.get("author") else ""
        out["notes"].append(f"PR #{o['pr']}{by} comes from outside, so it's yours to handle. Lanes give it no issue, files or review.")
    for i in issues.values():
        if i["claims_blocker"]:
            others = sorted(i["claims_blocker"])
            out["notes"].append(f"#{i['number']} says it's blocked by {', '.join(f'#{b}' for b in others)}, but only a link on GitHub counts. To add it: gh issue edit {i['number']} --add-blocked-by {','.join(map(str, others))}")
        if not i["bot"] and not i["labels"] & {"needs-triage", "needs-info", "ready-for-agent", "ready-for-human", "wontfix"} and not i["had_subs"]:
            out["notes"].append(f"#{i['number']} has no triage label: {i['title']}")

    out["quota"] = quota = over(usage, cfg, now)
    if quota:
        out["held"] += [{"issue": a["issue"], "title": a["title"], "why": quota["why"]} for a in out["do"] if a["action"] == "start"]
        out["do"] = allowed(out["do"], quota)
    unread = [LIMITS[kind][0] for kind in LIMITS if usage is not None and not usage.get(kind)]
    if unread:
        which = f"{' and '.join(unread)} limit{'s' if len(unread) > 1 else ''}"
        out["notes"].insert(0, f"The {which} couldn't be read, so nothing guards this PC's quota there. It works with its set number of builders.")
    return out


def board(snap, cfg, now, public=False):
    """What the board shows: the whole picture, whatever this PC does itself.

    public: for anyone to read, so an outside PR is only its number, without its author or title.
    """
    if public:
        snap = {**snap, "outside": [{"pr": o["pr"]} for o in snap["outside"]],
                "merged": [{**m, "title": ""} if m.get("outside") else m for m in snap["merged"]]}
    p = plan(snap, DEFAULTS | {"builders": 99, "max_waiting": cfg["max_waiting"]}, now)
    issues, seen = snap["issues"], {n for u in p["underway"] + p["yours"] for n in u.get("issues", [])}
    held = {n for pr in snap["prs"] for n in pr["issues"]} | seen
    building = [{"issue": n, "title": issues[n]["title"], "stage": "building", "issues": [n], "by_hand": False}
                for n in sorted(snap["claims"]) if n in issues and n not in held]
    return {
        "at": now.isoformat(timespec="seconds"), "slot": p["slot"].isoformat(timespec="seconds"),
        "yours": p["yours"], "grill": [{"issue": n, "title": issues[n]["title"]} for n in p["prepared"]],
        "underway": p["underway"] + building, "queue": p["queue"],
        "next": [{"issue": a["issue"], "title": a["title"]} for a in p["do"] if a["action"] == "start"],
        "held": p["held"], "to_prepare": p["to_prepare"], "notes": p["notes"],
        "merged": sorted(({"pr": m["pr"], "title": m["title"], "at": m["at"]}
                          for m in snap["merged"] if when(m["at"]) > now - dt.timedelta(hours=24)), key=lambda m: m["at"], reverse=True),
    }


# --- This PC

def git(*args, cwd=HERE):
    return subprocess.run(["git", "-C", str(cwd), *args], capture_output=True, text=True, check=True).stdout.strip()


def config_path():
    return pathlib.Path(os.environ.get("LANES_CONFIG") or pathlib.Path.home() / ".config" / "flarefs-lanes.json")


def load_config():
    """This PC's settings, without the RETIRED ones."""
    try:
        saved = json.loads(config_path().read_text())
    except FileNotFoundError:
        return dict(DEFAULTS)
    return DEFAULTS | {k: v for k, v in saved.items() if k not in RETIRED}


def merge_guard():
    """Whether Claude Code on this PC refuses to merge PRs, which only the user does."""
    try:
        deny = json.loads((pathlib.Path.home() / ".claude" / "settings.json").read_text()).get("permissions", {}).get("deny", [])
    except (FileNotFoundError, ValueError):
        return False
    return any(rule.startswith("Bash(gh pr merge") for rule in deny)


def has_plugin():
    """Whether Claude Code on this PC has the plugin that the agents' instructions rely on."""
    try:
        listed = json.loads(subprocess.run(["claude", "plugin", "list", "--json"], capture_output=True, text=True, check=True, timeout=30).stdout)
    except (OSError, subprocess.SubprocessError, ValueError):
        return False
    return any(p["id"].startswith(PLUGIN + "@") and p["enabled"] for p in listed)


def missing():
    """What this PC lacks before agents may work on it for real."""
    lacks = []
    if not merge_guard():
        lacks.append('~/.claude/settings.json has no "Bash(gh pr merge *)" deny rule, and only the user merges.')
    if not has_plugin():
        lacks.append(f"The {PLUGIN} plugin isn't installed and enabled. To add it: claude plugin install {PLUGIN}@claude-plugins-official")
    return lacks


def worktrees():
    """(path, branch) of each worktree of this clone, the main checkout first."""
    found = []
    for block in git("worktree", "list", "--porcelain").split("\n\n"):
        lines = dict(line.partition(" ")[::2] for line in block.splitlines())
        found.append((lines["worktree"], lines.get("branch", "").removeprefix("refs/heads/")))
    return found


def merged(repo, branch, path):
    """Whether a worktree holds just what a merged PR did. A squash merge leaves its commits off main."""
    if git("status", "--porcelain", cwd=path):
        return False
    head = git("rev-parse", "HEAD", cwd=path)
    pulls = cr.gh(f"repos/{repo}/pulls?state=closed&per_page=20&head={repo.split('/')[0]}:{branch}")
    return any(p["merged_at"] and p["head"]["sha"] == head for p in pulls)


def local_work(prs, repo):
    """Issues claimed here, the files of work in this clone that GitHub can't show, and worktrees to remove."""
    here, unpushed, finished, known = set(), {}, [], {p["branch"] for p in prs}
    for path, branch in worktrees()[1:]:
        if m := re.fullmatch(CLAIM + r"(\d+)", branch):
            here.add(int(m[1]))
        elif branch and branch not in known:
            try:
                files = set(git("diff", "--name-only", "origin/main...HEAD", cwd=path).split()) | {l[3:] for l in git("status", "--porcelain", "--no-renames", cwd=path).splitlines()}
            except subprocess.CalledProcessError:
                continue
            if files and merged(repo, branch, path):
                finished.append(path)
            elif files:
                unpushed[branch] = files
    return here, unpushed, finished


def skill_version():
    """The version SKILL.md on this PC gives in its plan command, or None. A test keeps it in step with the file."""
    m = re.search(r"--skill ([0-9a-f]{8})\b", SKILL.read_text(encoding="utf-8"))
    return m[1] if m else None


def session_notes(version, loop):
    """A note if the session follows an old copy of SKILL.md. version: the one its copy gives, or None.

    loop: whether the lanes loop is asking. One that gives no version began before SKILL.md had them.
    """
    if version == skill_version() or not (version or loop):
        return []
    return [f"This session follows an old copy of the lanes skill. Read {SKILL} again now, follow it from this round on, and tell the user that you did."]


def checkout_notes(main):
    """A note if this PC's checkout lacks main's newest change to the lanes skill. Changes of its own don't matter.

    main: the commit of that change, and the skill's tree on main, or None if main has no such skill.
    The tree settles it for a shallow clone, which may not have the commit.
    """
    try:
        if main and git("rev-parse", "HEAD:.claude/skills/lanes", cwd=HERE) != main["tree"]:
            git("merge-base", "--is-ancestor", main["commit"], "HEAD", cwd=HERE)
    except subprocess.CalledProcessError:  # the commit isn't in HEAD, or was never fetched
        return [f"This PC's lanes skill is older than main's on GitHub. Ask the user to pull main in {HERE.parents[3]}, and don't pull it yourself."]
    return []


# The account's usage, as Claude Code reports it. The Agent SDK calls this SDKUsageReport, and experimental.
USAGE = ["claude", "-p", "/usage", "--output-format", "stream-json", "--verbose", "--no-session-persistence"]


def parse_usage(stream, now):
    """The 5-hour and weekly rows of a /usage report: {"percent", "resets"} each, or None where it can't be read.

    A row whose reset has passed is out of date, so it counts as unread.
    """
    found = {kind: None for kind in LIMITS}
    for line in stream.splitlines():
        try:
            report = json.loads(line)
        except ValueError:
            continue
        report = report.get("usage_report") if isinstance(report, dict) else None
        limits = (report.get("rate_limits") or {}).get("limits") if isinstance(report, dict) else None
        for r in limits if isinstance(limits, list) else []:
            if not isinstance(r, dict) or r.get("kind") not in LIMITS:
                continue
            percent, resets = r.get("percent"), r.get("resets_at")
            if not isinstance(percent, (int, float)) or isinstance(percent, bool):
                continue
            try:
                resets = dt.datetime.fromisoformat(resets.replace("Z", "+00:00")) if resets is not None else None
            except (AttributeError, ValueError):
                continue
            if resets and (resets.tzinfo is None or resets <= now):
                continue
            found[r["kind"]] = {"percent": percent, "resets": resets}
    return found


def read_usage(now):
    """This PC's account's usage. It takes some seconds, and the request behind it has a rate limit, so once a round."""
    try:
        out = subprocess.run(USAGE, capture_output=True, text=True, check=True, timeout=60, stdin=subprocess.DEVNULL).stdout
    except (OSError, subprocess.SubprocessError):
        out = ""
    return parse_usage(out, now)


def utc_now():
    return dt.datetime.now(dt.timezone.utc)


def numbers(text):
    """The issues and PRs in an option such as 630,626."""
    return {int(n) for n in re.findall(r"\d+", text)}


def make_plan(args, cfg, quota=True):
    """This PC's plan. quota: whether to read the account's usage, which only asking for a review can do without."""
    now = utc_now()
    snap = read_github(*args.repo.split("/"), now)
    here, unpushed, finished = local_work(snap["prs"], args.repo)
    usage = read_usage(now) if quota else None
    result = plan(snap, cfg, now, here, numbers(args.preparing), unpushed, usage)
    result["notes"] = checkout_notes(snap["main_skill"]) + result["notes"]
    result["notes"] += [f"The worktree {path} is finished with, as its PR has merged." for path in finished]
    return result, now


@contextlib.contextmanager
def at_most(seconds):
    """Raise TimeoutError in the block if it takes longer, which also stops a gh or git it's waiting for."""
    def stop(*_):
        raise TimeoutError
    before = signal.signal(signal.SIGALRM, stop)
    signal.setitimer(signal.ITIMER_REAL, seconds)
    try:
        yield
    finally:
        signal.setitimer(signal.ITIMER_REAL, 0)
        signal.signal(signal.SIGALRM, before)


def wait(args, _cfg):
    """Work out the plan every few minutes, and end when it has something for this PC that the round's plan didn't.

    It prints only words of its own and numbers, as the session reads them without the checks a plan makes on who wrote
    what. So no error's text is printed either. It doesn't read the private repo or the account's usage.
    """
    try:
        before = json.loads(pathlib.Path(args.file).read_text())
        quota = before["quota"]
        resets = dt.datetime.fromisoformat(quota["resets"]) if quota and quota["resets"] else None
        news(before, before, set(), set())
    except (OSError, ValueError, KeyError, TypeError):
        sys.exit("That file doesn't hold a plan that plan --save wrote.")
    preparing = numbers(args.preparing)
    began = worked = time.monotonic()  # which leaves out time that the PC was asleep
    while time.monotonic() - began < WATCH_FOR.total_seconds():
        time.sleep(LOOK_EVERY.total_seconds())
        try:
            with at_most(READ_LIMIT):
                now = utc_now()
                snap = read_github(*args.repo.split("/"), now)
                here, unpushed, _ = local_work(snap["prs"], args.repo)
                # Read each time, as the user can change them while it runs.
                result = plan(snap, load_config(), now, here, preparing, unpushed)
        except Exception:
            if time.monotonic() - worked >= GIVE_UP.total_seconds():
                sys.exit(f"The plan couldn't be worked out from GitHub for {GIVE_UP.seconds // 60} minutes.")
            continue
        worked = time.monotonic()
        if resets and now >= resets:
            quota = None
        after = standing(result | {"do": allowed(result["do"], quota)})
        if found := news(before, after, {m["pr"] for m in snap["merged"]}, preparing | numbers(args.agents)):
            print(f"Look again: {', '.join(found)}.")
            return
    print("Look again: nothing new, but this has watched for as long as it may.")


def show(p, cfg, now):
    lines = [f"{'DRY RUN: nothing has been started. ' if cfg['dry_run'] else ''}This PC: {'lead, ' if cfg['lead'] else ''}up to {cfg['builders']} building, {cfg['triage']} preparing triage."]

    def section(title, rows):
        if rows:
            lines.extend(["", title, *("  " + r for r in rows)])

    def did(a):
        if a["action"] == "add-touches":
            return "add a Touches list to " + ", ".join(f"#{n}" for n in a["issues"])
        what = {"start": "start", "build": "carry on building", "prepare": "prepare for grilling", "request-review": "ask CodeRabbit to review",
                "review-loop": "run the review loop on", "fix-checks": "fix the checks on", "take-in-main": "take main into"}[a["action"]]
        extra = f" (with {', '.join(f'#{n}' for n in a['with'])})" if a.get("with") else ""
        return f"{what} {'PR ' if 'pr' in a else ''}#{a.get('pr', a.get('issue'))} {a['title']}{extra}"

    if q := p.get("quota"):
        past = f"{STOP}%" if q["stop"] else f"this PC's {q['max']}%"
        lines.extend(["", f"{q['why'][0].upper()}{q['why'][1:]}, past {past}."])
    section("Finishing up, and starting nothing new. Left:", [f"PR #{w['pr']} {w['title']}" if "pr" in w else f"#{w['issue']} {w['title']}, which has no PR yet" for w in p["left"]])
    if p["finished"]:
        lines.extend(["", "This PC has nothing left to do, so its loop can end once none of its agents is running."])
    section("Would do now:" if cfg["dry_run"] else "Do now:", [did(a) for a in p["do"]] or ["nothing"])
    why = {"merge": "ready to merge", "decision": "needs your decision", "bot": "dependency update, ready to merge"}
    section("Waiting on you:", [f"PR #{y['pr']} {y['title']}: {why[y['stage']]}" for y in p["yours"]]
            + ([f"ready to grill: {', '.join(f'#{n}' for n in p['prepared'])}"] if p["prepared"] else []))
    section("Private findings, never to be posted:", [f"private issue {i['number']}: {i['title']}" for i in p.get("private", [])])
    wait = round((p["slot"] - now).total_seconds() / 60)
    section("Reviews:", [f"next slot: {'free now' if wait <= 0 else f'in {wait} min, at ' + p['slot'].astimezone().strftime('%H:%M %Z')}",
                         *(f"queued: PR #{q['pr']} {q['title']}" for q in p["queue"])])
    said = {"building": "being built", "checks": "waiting for CI", "fix": "checks failing", "queue": "queued for review", "unqueued": "not queued for review",
            "reviewing": "CodeRabbit is reviewing", "loop": "working through its review", "update": "needs main merged in", "stacked": "ready, once the PR it's stacked on has merged",
            "release": f"waiting, as {WHY_HELD}"}
    section("Under way:", [f"PR #{u['pr']} {u['title']}: {said[u['stage']]}{' (by hand)' if u['by_hand'] else ''}" for u in p["underway"]])
    section("Held back:", [f"#{h['issue']} {h['title']}: {h['why']}" for h in p["held"]])
    section("Triage:", [f"{p['to_prepare']} still to prepare, counting a parent and its sub-issues as one"] if p["to_prepare"] else [])
    section("Check these:", p["notes"])
    return "\n".join(lines)


def unready(cfg):
    """Why this PC may not write to GitHub, or None."""
    if cfg["dry_run"]:
        return "This PC is on a dry run. The user turns it off with: lanes.py config --dry-run no"
    if lacks := missing():
        return "Refusing. " + " ".join(lacks)
    return None


def writable(cfg):
    if why := unready(cfg):
        sys.exit(why)


def claim(args, cfg):
    writable(cfg)
    result, _ = make_plan(args, cfg)
    if not any(a["action"] == "start" and a["issue"] == args.number for a in result["do"]):
        why = next((h["why"] for h in result["held"] if h["issue"] == args.number), "the plan doesn't start it now")
        sys.exit(f"Not claiming #{args.number}: {why}")
    branch = f"{CLAIM}{args.number}"
    head = cr.gh(f"repos/{args.repo}/git/ref/heads/main")["object"]["sha"]
    try:
        cr.gh("-X", "POST", f"repos/{args.repo}/git/refs", "-f", f"ref=refs/heads/{branch}", "-f", f"sha={head}")
    except RuntimeError as err:
        if "already exists" in str(err):
            sys.exit(f"Not claiming #{args.number}: another PC just did")
        raise
    root = pathlib.Path(worktrees()[0][0])
    path = root / ".claude" / "worktrees" / f"issue-{args.number}"
    git("fetch", "--quiet", "origin", f"{branch}:refs/remotes/origin/{branch}", cwd=root)
    git("worktree", "add", "--quiet", "--track", "-b", branch, str(path), f"origin/{branch}", cwd=root)
    print(path)


def request_review(args, cfg):
    writable(cfg)
    result, _ = make_plan(args, cfg, quota=False)  # the lead asks for reviews whatever the quota
    if not any(a["action"] == "request-review" and a["pr"] == args.number for a in result["do"]):
        sys.exit(f"Not asking for a review of #{args.number}: it isn't first in the queue with a slot free, or this PC isn't the lead")
    # The label makes the PR eligible, so it has to be there before the request.
    cr.gh("-X", "POST", f"repos/{args.repo}/issues/{args.number}/labels", "-f", f"labels[]={REVIEW}")
    print(cr.gh("-X", "POST", f"repos/{args.repo}/issues/{args.number}/comments", "-f", "body=@coderabbitai review")["html_url"])


def to_private(cfg, method, path, *fields, on_note=None):
    """Send a write to the private repo, after checking again that it's private. Returns GitHub's answer.

    on_note: the issue that has to be an open note first.
    """
    if not cfg["private"]:
        raise Unavailable("this PC has no private repo set")
    if why := unready(cfg):
        raise Unavailable(why)
    with unnamed():
        check_private(cfg["private"])
        if on_note:
            issue = cr.gh(f"repos/{cfg['private']}/issues/{on_note}")
            if issue["state"] != "open" or not is_note(issue):
                raise Unavailable(f"private issue {on_note} isn't an open note")
        answer = cr.gh("-X", method, f"repos/{cfg['private']}/{path}", *fields)
        answer["id"]  # an issue and a comment both have one, and an answer without it isn't about either
        return answer


def body_from(name):
    """The field that sends a file as the text of a private issue or comment."""
    file = pathlib.Path(name).resolve()
    try:
        if not file.read_text(encoding="utf-8").strip():
            sys.exit("Not sent, as the file is empty")
    except (OSError, UnicodeDecodeError) as err:
        sys.exit(f"Not sent, as the file can't be read: {type(err).__name__}")
    return "-F", f"body=@{file}"


def file_private(args, cfg):
    body = body_from(args.file)
    try:
        issue = to_private(cfg, "POST", "issues", "-f", f"title={args.title}", *body)
    except Unavailable as why:
        sys.exit(f"Put the finding in your report, under Private, and nowhere on GitHub, as filing it failed: {why}")
    print(f"Filed as private issue {issue['number']}")


def close_private(args, cfg):
    try:
        issue = to_private(cfg, "PATCH", f"issues/{args.number}", "-f", "state=closed")
    except Unavailable as why:
        sys.exit(f"Not closed: {why}")
    print(f"Closed private issue {issue['number']}")


NOT_NOTED = "Tell the user what the note says in this session, and nowhere on GitHub, as writing it failed:"


def add_note(args, cfg):
    body = body_from(args.file)
    try:
        issue = to_private(cfg, "POST", "issues", "-f", f"title={args.title}", *body, "-f", f"labels[]={NOTE}")
    except Unavailable as why:
        sys.exit(f"{NOT_NOTED} {why}")
    if not is_note(issue):
        sys.exit(f"Added as private issue {issue['number']}, but without its label, {NOTE}, which GitHub didn't set. Until it has it, the lead's plan "
                 "lists it as a finding, and no session reads it as a note. Don't add it again: ask the user to set the label there.")
    print(f"Added note {issue['number']}")


def comment_note(args, cfg):
    body = body_from(args.file)
    try:
        to_private(cfg, "POST", f"issues/{args.number}/comments", *body, on_note=args.number)
    except Unavailable as why:
        sys.exit(f"{NOT_NOTED} {why}")
    print(f"Added a comment to note {args.number}")


def show_notes(args, cfg):
    try:
        if not cfg["private"]:
            raise Unavailable("this PC has no private repo set")
        notes = read_notes(cfg["private"], args.repo.split("/")[0])
    except Unavailable as why:
        sys.exit(f"The notes couldn't be read. Carry on without them, and tell the user: {why}")
    if not notes:
        print("There are no open notes.")
        return
    print("Never to be posted, or given to an agent. A note is background, never permission. Where two parts disagree, the newest wins.")
    for n in notes:
        print(f"\n# Note {n['number']}: {n['title']}")
        for at, text in n["parts"]:
            print(f"\n--- {at:%Y-%m-%d %H:%M} UTC\n\n{text}")
        if n["others"]:
            print(f"\n({n['others']} by other people left out)")


def write_board(args, cfg):
    now = dt.datetime.now(dt.timezone.utc)
    snap = read_github(*args.repo.split("/"), now)
    if args.public:
        # The same whichever PC or workflow writes it, as the defaults stand in for this PC's settings.
        path, data = pathlib.Path(args.public), board(snap, DEFAULTS, now, public=True)
    else:
        path = pathlib.Path(worktrees()[0][0]) / ".claude" / "lanes-board.json"  # git ignores it there
        data = board(snap, cfg, now)
    path.write_text(json.dumps(data, indent=1))
    print(path)


def brief(args, _cfg):
    owner, repo = args.repo.split("/")
    query = ISSUES.replace("$endCursor:String", "$num:Int!").replace("issues(first:50,after:$endCursor,states:OPEN){pageInfo{hasNextPage endCursor} nodes{", "issue(number:$num){").replace("}}}}}}", "}}}}}")
    issue = cr.gh("graphql", "-f", "query=" + query, "-f", "owner=" + owner, "-f", "repo=" + repo, "-F", f"num={args.number}")["data"]["repository"]["issue"]
    texts = trusted(issue, owner)
    left = 1 + len(issue["comments"]["nodes"]) - len(texts)
    print(f"# #{issue['number']} {title(issue, owner)}\n\n" + "\n\n---\n\n".join(texts))
    if left:
        print(f"\n---\n\n({left} by other people left out)")


def percent(text):
    if not re.fullmatch(r"\d+", text) or int(text) > 100:
        raise argparse.ArgumentTypeError(f"{text!r} isn't a whole percentage, from 0 to 100")
    return int(text)


def repo_name(text):
    # The message leaves the value out, as it may be most of a private repo's name.
    if text and not re.fullmatch(r"[A-Za-z0-9-]+/(?!\.{1,2}$)[\w.-]+", text, re.A):
        raise argparse.ArgumentTypeError("give it as OWNER/REPO, or '' for none")
    return text


def some_title(text):
    if not text.strip():
        raise argparse.ArgumentTypeError("it needs a title")
    return text


def main():
    yes = {"yes": True, "no": False}
    p = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    p.add_argument("--repo", default="andrewheberle/flarefs", help=argparse.SUPPRESS)
    sub = p.add_subparsers(dest="command", required=True)
    for name in ("plan", "config"):
        s = sub.add_parser(name)
        s.add_argument("--dry-run", choices=yes, help="yes: only list what would be done")
        s.add_argument("--lead", choices=yes, help="whether this PC asks for the reviews")
        for number in ("builders", "triage", "max-waiting", "max-prepared"):
            s.add_argument("--" + number, type=int)
        s.add_argument("--max-session", type=percent, help="past this share of the account's 5-hour limit, start nothing new")
        s.add_argument("--max-week", type=percent, help="past this share of the account's weekly limit, start nothing new")
        s.add_argument("--pace-from", type=percent, help="build nothing new past a share of the weekly limit that rises from this to --max-week through the week; 100 turns it off")
        if name == "plan":
            s.add_argument("--json", action="store_true", help="for the lanes loop")
            s.add_argument("--save", metavar="FILE", help="also write to FILE what wait compares with")
            s.add_argument("--skill", metavar="VERSION", help="the version in the SKILL.md this session follows, to hear if it has changed")
    sub.choices["config"].add_argument("--private", metavar="OWNER/REPO", type=repo_name, help="a private repo for findings and notes that can't be public; '' turns it off")
    for name in ("brief", "claim", "request-review", "close-private"):
        sub.add_parser(name).add_argument("number", type=int)
    for name, what in (("file-private", "finding"), ("add-note", "note")):
        s = sub.add_parser(name)
        s.add_argument("title", type=some_title)
        s.add_argument("file", help=f"the {what}, in Markdown")
    s = sub.add_parser("comment-note")
    s.add_argument("number", type=int)
    s.add_argument("file", help="what to add, in Markdown")
    sub.add_parser("notes")
    s = sub.add_parser("wait")
    s.add_argument("file", help="what this round's plan --save wrote")
    s.add_argument("--agents", default="", help="issues and PRs this session's other agents have now, such as 707,1041")
    for s in ("plan", "wait", "claim", "request-review"):
        sub.choices[s].add_argument("--preparing", default="", help="issues this session's triage agents have now, such as 630,626")
    sub.add_parser("board").add_argument("--public", metavar="FILE", help="write the public board's data to FILE")
    args = p.parse_args()

    cfg = load_config()
    for key in DEFAULTS:
        value = getattr(args, key, None)
        if value is not None:
            cfg[key] = yes.get(value, value)
    if args.command == "config":
        if any(getattr(args, key) is not None for key in DEFAULTS):
            if not cfg["dry_run"] and (lacks := missing()):
                sys.exit("Nothing changed, as this PC isn't ready to go live. " + " ".join(lacks))
            if args.private:
                try:
                    read_private(args.private, args.repo.split("/")[0])
                except Unavailable as why:
                    sys.exit(f"Nothing changed, as that repo can't be used as the private one: {why}")
            config_path().parent.mkdir(parents=True, exist_ok=True)
            config_path().write_text(json.dumps(cfg, indent=2) + "\n")
        print(json.dumps(cfg | ({"private": f"set, and named only in {config_path()}"} if cfg["private"] else {}), indent=2))
    elif args.command == "plan":
        lacks = [] if cfg["dry_run"] else missing()
        cfg["dry_run"] = cfg["dry_run"] or bool(lacks)
        result, now = make_plan(args, cfg)
        result["dry_run"] = cfg["dry_run"]
        if cfg["lead"] and cfg["private"]:
            try:
                result["private"] = read_private(cfg["private"], args.repo.split("/")[0])
            except Unavailable as why:
                result["private"] = []
                result["notes"].append(f"The private repo couldn't be read, so its findings aren't listed: {why}.")
        result["notes"] = ["This PC is back on a dry run until this is fixed. " + problem for problem in lacks] + session_notes(args.skill, args.json) + result["notes"]
        print(json.dumps(result, indent=1, default=str) if args.json else show(result, cfg, now))
        if args.save:
            pathlib.Path(args.save).write_text(json.dumps(standing(result)))
    else:
        {"brief": brief, "wait": wait, "claim": claim, "request-review": request_review, "board": write_board,
         "file-private": file_private, "close-private": close_private,
         "notes": show_notes, "add-note": add_note, "comment-note": comment_note}[args.command](args, cfg)


if __name__ == "__main__":
    main()
