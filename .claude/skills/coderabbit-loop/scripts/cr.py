#!/usr/bin/env python3
"""Read CodeRabbit's state on a GitHub pull request. Never writes to GitHub.

  cr.py state <PR url>                      print the state as JSON
  cr.py wait  <PR url>                      block until CodeRabbit has answered, then print it

Anyone can comment on a public repo, so only the comments of the account that
owns the repo, and CodeRabbit's, are given in full. Other people's are counted,
with links, and other bots' are left out.

wait returns when no review is requested or running, every open thread that
the owner replied to has been answered or resolved, and every PR comment the
owner addressed to @coderabbitai has been answered.
Exit status: 0 done, 8 timed out (the state is still printed), 1 error.
"""
import argparse, html, json, re, subprocess, sys, time

BOT = re.compile(r"^coderabbitai(\[bot\])?$")
REQUEST = re.compile(r"\s*@coderabbitai\s+(full )?review\s*", re.I)
QUERY = """
query($owner:String!,$repo:String!,$num:Int!,$endCursor:String){
 repository(owner:$owner,name:$repo){pullRequest(number:$num){
  state isDraft labels(first:50){nodes{name}} headRefName headRefOid baseRefName isCrossRepository maintainerCanModify
  reviews(last:100){nodes{author{login __typename} submittedAt url commit{oid} body}}
  comments(last:100){nodes{author{login __typename} createdAt url body}}
  reviewThreads(first:50,after:$endCursor){pageInfo{hasNextPage endCursor}
   nodes{id isResolved isOutdated path line
    first:comments(first:1){nodes{databaseId url}}
    comments(last:30){totalCount nodes{databaseId url author{login __typename} createdAt body}}}}
 }}}"""


def gh(*args):
    r = subprocess.run(["gh", "api", *args], capture_output=True, text=True)
    if r.returncode:
        raise RuntimeError(r.stderr.strip() or r.stdout.strip())
    return json.loads(r.stdout)


def login(node):
    return (node.get("author") or {}).get("login") or ""


def by_owner(node, owner):
    """Whether the account that owns the repo wrote it. It's the one account agents take decisions and
    requests from, as anyone can write on a public repo. In an organization's repo no account matches."""
    return login(node).lower() == owner.lower()


def by_bot(node):
    """Whether an app wrote it, such as CodeRabbit or Renovate, rather than a person."""
    return (node.get("author") or {}).get("__typename") == "Bot"


def is_bot(node):
    """Whether CodeRabbit wrote it."""
    return bool(BOT.match(login(node)))


def asks_for_review(comment, owner):
    """Whether a comment asks CodeRabbit for a review. Only the owner's do, as each spends the allowance."""
    return by_owner(comment, owner) and bool(REQUEST.fullmatch(comment["body"]))


def clean(body):
    """Drop markup and tool logs that carry no finding."""
    body = re.sub(r"<details>\s*<summary>Analysis chain</summary>.*?</details>", "", body, flags=re.S)
    body = re.sub(r"<!--.*?-->|<picture>.*?</picture>", "", body, flags=re.S)
    # Only the tags CodeRabbit lays comments out with: "<ID>" or "Vec<T>" is content.
    body = re.sub(r"</?(?:details|summary|dl|dd|dt|br|div|sub|sup|img|a|ol|ul|li|h[1-6]|strong|em|code|table|thead|tbody|tr|t[hd]|source|p)(?:\s[^>]*)?/?>", "", body)
    return re.sub(r"\n\s*\n+", "\n\n", html.unescape(body)).strip()


def body_findings(body):
    """Findings in a review body that have no thread of their own.

    The 'Prompt to fix all issues' block lists every finding as plain text, in
    sections split by '---'. Inline ones have threads, so only the rest is kept.
    Without that block the whole body is returned, so nothing is lost silently.
    """
    m = re.search(r"Prompt to fix all issues.*?\x60\x60\x60\n(.*?)\n\x60\x60\x60", body, flags=re.S)
    if not m:
        return clean(body)
    kept = []
    for i, part in enumerate(re.split(r"\n---\n", m.group(1))):
        if i == 0:  # the preamble comes before the first section
            part = part.partition("\n\n")[2]
        part = re.split(r"\n\nAfter applying the fix", part)[0].strip()
        if part and not part.startswith("Inline comments:"):
            kept.append(part)
    return "\n\n".join(kept)


def is_review(node):
    """Whether CodeRabbit posted it as a review. A reply in a thread is a review to GitHub too, but has no body."""
    return is_bot(node) and bool(node["body"].strip())


def reviewed(conclusion, title, start, reviews):
    """Whether a completed check run reviewed the PR, from CodeRabbit's reviews of it.

    A run can fail after posting its review, so one that failed counts if a review came after its start.
    A skipped or rate limited run reviewed nothing.
    """
    conclusion = (conclusion or "").lower()
    if conclusion == "skipped" or "limit" in (title or "").lower():
        return False
    return conclusion == "success" or any(r["submittedAt"] >= (start or "") for r in reviews)


def under_way(start, done, finished):
    """Whether a check run is still going, from when it started and when the finished reviews did.

    CodeRabbit can start a review again in a new check run, and leave the first in progress for good.
    """
    return not done and not any(f > (start or "") for f in finished)


def review_status(comments, runs, reviews, owner):
    """none, requested, in_progress or done."""
    # The marker also covers a push made during a review, when the check is on the old commit.
    finished = [r["started_at"] or "" for r in runs if r["status"] == "completed" and reviewed(r["conclusion"], r["title"], r["started_at"], reviews)]
    if any(under_way(r["started_at"], r["status"] == "completed", finished) for r in runs) or any(
        is_bot(c) and "review in progress by coderabbit.ai" in c["body"] for c in comments
    ):
        return "in_progress"
    # The check appears some seconds after the request. One that never starts is
    # given up on after ten minutes, as without the right label none will.
    recent = time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime(time.time() - 600))
    asked = max((c["createdAt"] for c in comments if asks_for_review(c, owner)), default="")
    started = any(
        (r["started_at"] or "") >= asked and (r["conclusion"] != "skipped" or "rate limit" in (r["title"] or "").lower())
        for r in runs
    )
    if asked > recent and not started and not any(r["submittedAt"] >= asked for r in reviews):
        return "requested"
    return "done" if reviews or any(r["conclusion"] == "success" for r in runs) else "none"


def state(owner, repo, num):
    pr, threads, cursor = None, [], None
    while True:
        args = ["graphql", "-f", "query=" + QUERY, "-f", "owner=" + owner, "-f", "repo=" + repo, "-F", f"num={num}"]
        if cursor:
            args += ["-f", "endCursor=" + cursor]
        page = gh(*args)["data"]["repository"]["pullRequest"]
        pr = pr or page
        threads += page["reviewThreads"]["nodes"]
        info = page["reviewThreads"]["pageInfo"]
        if not info["hasNextPage"]:
            break
        cursor = info["endCursor"]

    head = pr["headRefOid"]
    runs = gh(f"repos/{owner}/{repo}/commits/{head}/check-runs?check_name=CodeRabbit&filter=all&per_page=100")["check_runs"]
    runs = [
        {"status": r["status"], "conclusion": r["conclusion"], "title": r["output"]["title"], "started_at": r["started_at"]}
        for r in sorted(runs, key=lambda r: r["started_at"] or "", reverse=True)
        if r["app"]["slug"] == "coderabbitai"
    ]
    reviews = [r for r in pr["reviews"]["nodes"] if is_review(r)]

    def readable(node):
        return is_bot(node) or by_owner(node, owner)

    def stranger(node):
        return not readable(node) and not by_bot(node)

    comments = pr["comments"]["nodes"]
    left_out = [c["url"] for c in comments if stranger(c)] + [r["url"] for r in pr["reviews"]["nodes"] if stranger(r) and r["body"].strip()]
    open_threads, others = [], []
    for t in threads:
        notes = t["comments"]["nodes"]
        starter = notes[0] if t["comments"]["totalCount"] <= len(notes) else None
        if starter and not is_bot(starter) or not any(is_bot(n) for n in notes):
            if not t["isResolved"]:
                others.append(t["first"]["nodes"][0]["url"])
            continue
        if t["isResolved"]:
            continue
        left_out += [n["url"] for n in notes if stranger(n)]
        notes = [n for n in notes if readable(n)]  # CodeRabbit's are among them, so it's never empty
        open_threads.append({
            "status": "needs_action" if is_bot(notes[-1]) else "awaiting_coderabbit",
            "path": t["path"], "line": t["line"], "outdated": t["isOutdated"],
            "reply_to": t["first"]["nodes"][0]["databaseId"], "url": t["first"]["nodes"][0]["url"],
            "comments": [{"author": login(n), "at": n["createdAt"], "body": clean(n["body"])} for n in notes],
        })

    return {
        "pr": f"{owner}/{repo}#{num}", "state": pr["state"], "draft": pr["isDraft"],
        "labels": [l["name"] for l in pr["labels"]["nodes"]],
        "head_branch": pr["headRefName"], "head_sha": head, "base_branch": pr["baseRefName"],
        "from_fork": pr["isCrossRepository"], "maintainer_can_modify": pr["maintainerCanModify"],
        "review": review_status(comments, runs, reviews, owner),
        "coderabbit_checks_on_head": runs,
        "open_threads": open_threads,
        "resolved_threads": sum(t["isResolved"] for t in threads),
        "open_threads_by_others": others,
        "body_findings": [
            {"at": r["submittedAt"], "url": r["url"], "commit": (r["commit"] or {}).get("oid"), "text": f}
            for r in reviews if (f := body_findings(r["body"]))
        ],
        # The owner's and CodeRabbit's, but for the walkthrough: answers to body findings, and CodeRabbit's replies.
        "pr_comments": [
            {"author": login(c), "at": c["createdAt"], "url": c["url"], "body": clean(c["body"])[:3000]}
            for c in comments if readable(c) and "summarize by coderabbit.ai" not in c["body"]
        ],
        # Other people's, on the PR, in its reviews and in CodeRabbit's open threads: to mention, not to read.
        "comments_by_others": {"count": len(left_out), "links": left_out},
    }


def pending(s):
    waits = ["review " + s["review"]] if s["review"] in ("requested", "in_progress") else []
    waits += [t["url"] for t in s["open_threads"] if t["status"] == "awaiting_coderabbit"]
    # An answer to body findings is a PR comment, which CodeRabbit answers with another.
    for c in s["pr_comments"]:
        ask = re.match(r"\s*@coderabbitai\s+(.*)", c["body"], re.S)
        command = ask and re.fullmatch(r"(full )?review|pause|resume|resolve", ask[1].strip(), re.I)
        if ask and not command and not any(BOT.match(o["author"] or "") and o["at"] > c["at"] for o in s["pr_comments"]):
            waits.append(c["url"])
    return waits


def main():
    p = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    p.add_argument("command", choices=["state", "wait"])
    p.add_argument("pr", help="pull request URL")
    p.add_argument("--timeout", type=int, default=540, help="seconds (default 540)")
    p.add_argument("--interval", type=int, default=20, help="seconds between reads (default 20)")
    a = p.parse_args()
    m = re.search(r"github\.com/([^/]+)/([^/]+)/pull/(\d+)", a.pr)
    if not m:
        p.error("expected a URL such as https://github.com/OWNER/REPO/pull/123")
    key = (m[1], m[2], int(m[3]))

    deadline, code = time.monotonic() + a.timeout, 0
    while True:
        try:
            s, err = state(*key), None
        except RuntimeError as e:
            if a.command == "state":
                sys.exit(str(e))
            s, err = None, str(e)  # a blip should not end a long wait
        if a.command == "state":
            break
        left = pending(s) if s else ["GitHub: " + err]
        if s and (not left or s["state"] != "OPEN"):
            break
        if time.monotonic() + a.interval > deadline:
            print("timed out waiting for: " + ", ".join(left), file=sys.stderr)
            code = 8
            break
        time.sleep(a.interval)
    if s:
        print(json.dumps(s, indent=1, ensure_ascii=False))
    sys.exit(code)


if __name__ == "__main__":
    main()
