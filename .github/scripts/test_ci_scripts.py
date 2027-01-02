"""Tests the scripts that decide which checks a pull request runs.

Run from the repo's root: python3 -m unittest discover -v .github/scripts
"""

import json
import os
import re
import subprocess
import tempfile
import unittest
from pathlib import Path

SCRIPTS = Path(__file__).resolve().parent
REPO = SCRIPTS.parent.parent

LOGOS = (
    "docs/brand/web/favicon.svg",
    "docs/brand/lockups/flarefs-horizontal.svg",
    "docs/brand/lockups/flarefs-horizontal-reversed-transparent.svg",
)
RELEASE = ("CHANGELOG.md", ".release-please-manifest.json", "release-please-config.json")


def what_changed(*files):
    """The names of the outputs that are true."""
    result = subprocess.run(
        [SCRIPTS / "what-changed.sh"],
        input="".join(f + "\n" for f in files),
        capture_output=True,
        text=True,
        check=True,
    )
    outputs = dict(line.split("=") for line in result.stdout.splitlines())
    assert set(outputs) == {"client", "code", "release", "skills"}, outputs
    assert set(outputs.values()) <= {"true", "false"}, outputs
    return {name for name, value in outputs.items() if value == "true"}


class WhatChanged(unittest.TestCase):
    def test_choice(self):
        everything = {"client", "code"}
        for name, files, want in (
            ("nothing listed, as on a push to main", [], everything | {"skills"}),
            ("docs only", ["README.md", "docs/adr/0001-x.md", "client/README.md", "web/README.md"], set()),
            ("a skill", [".claude/skills/lanes/SKILL.md"], {"skills"}),
            ("web/ only", ["web/src/main.tsx", "web/package-lock.json"], {"code"}),
            ("web/ and docs", ["web/src/main.tsx", "docs/operating.md"], {"code"}),
            ("web/ and the client", ["web/src/main.tsx", "client/go.mod"], everything),
            *((logo, [logo], everything) for logo in LOGOS),
            ("another logo", ["docs/brand/lockups/flarefs-stacked.svg"], set()),
            ("the user guide, which goes into the archives", ["docs/using.md"], everything),
            ("a generated page on a command, which a test checks", ["docs/cli/flarefs_mount.md"], everything),
            ("a name that only starts like docs/cli/", ["docs/client.md"], set()),
            ("LICENSE", ["LICENSE"], everything),
            ("the server", ["server/src/worker.ts"], everything),
            ("the schema", ["proto/flarefs/v1/flarefs.proto"], everything),
            ("a rename from client/ to docs/", ["docs/notes.md", "client/notes.md"], everything),
            ("a rename from web/ to docs/", ["docs/notes.md", "web/notes.md"], {"code"}),
            ("a rename from docs/ to spikes/", ["spikes/x/notes.md", "docs/notes.md"], set()),
            ("a file nobody listed", ["new/file"], everything),
            ("a file nobody listed, after docs", ["README.md", "Makefile"], everything),
            ("a name that only starts like docs", ["README.md.txt"], everything),
            ("Renovate's settings", ["renovate.json"], set()),
            ("a spike", ["spikes/s7-winfsp-name-join/main.go"], set()),
            ("another workflow", [".github/workflows/release.yml", ".github/workflows/s9-spike.yml"], set()),
            ("the Skills workflow", [".github/workflows/skills.yml"], {"skills"}),
            ("client.yml", [".github/workflows/client.yml"], everything),
            ("changes.yml", [".github/workflows/changes.yml"], everything | {"skills"}),
            ("server.yml", [".github/workflows/server.yml"], {"code"}),
            ("web.yml", [".github/workflows/web.yml"], {"code"}),
            ("codecov.yml", [".github/workflows/codecov.yml"], {"code"}),
            ("CI's scripts", [".github/scripts/what-changed.sh"], everything),
            ("CI's actions", [".github/actions/scenario-times/action.yml"], everything),
            ("the release's files", RELEASE, {"release"}),
            ("the release's usual files", RELEASE[:2], {"release"}),
            ("the changelog alone", RELEASE[:1], {"release"}),
            ("the release's files and code", [*RELEASE, "client/go.mod"], everything),
            ("the release's files and docs", ["README.md", *RELEASE], everything),
            ("the release's files and a skill", [*RELEASE, ".claude/skills/x/SKILL.md"], everything | {"skills"}),
        ):
            with self.subTest(name):
                self.assertEqual(what_changed(*files), want)

    def test_docs_that_code_reads(self):
        """A file under docs/ that a build or a test opens by its path runs
        everything."""
        listed = subprocess.run(
            ["git", "ls-files", "-z", "client", "server", "web", "proto"],
            cwd=REPO, capture_output=True, text=True, check=True,
        ).stdout.split("\0")
        found = set()
        for name in filter(None, listed):
            path = REPO / name
            if path.suffix == ".md" or not path.is_file():
                continue
            text = path.read_text(encoding="utf-8", errors="ignore")
            found |= set(re.findall(r"\.\./(docs/[\w./-]*\.\w+)", text))
        self.assertLessEqual({*LOGOS, "docs/using.md"}, found)
        for file in sorted(found):
            with self.subTest(file):
                self.assertEqual(what_changed(file), {"client", "code"})

    def test_workflows_that_checks_call(self):
        """A workflow that the checks call runs everything, as the others are
        skipped."""
        for name in ("client", "server", "web", "codecov"):
            text = (REPO / f".github/workflows/{name}.yml").read_text()
            called = re.findall(r"uses: \./(\.github/workflows/\S+)", text)
            self.assertTrue(called, name)
            for file in called:
                with self.subTest(workflow=name, calls=file):
                    self.assertLessEqual({"client", "code"}, what_changed(file))


BASE = "a" * 40
HEAD = "b" * 40

# Answers as gh does, from looks/1, looks/2 and so on, one for each look at
# the runs, and then the last one again. A look has the runs, and the jobs of
# each. It runs the real jq, so that the script's filters are tested too. An
# answer of "error" fails, as GitHub can.
GH = r"""#!/bin/sh
set -eu
[ "$1" = api ] && [ "$3" = --jq ]
printf '%s\n' "$2" >> "$FAKE/asked"
n=$(cat "$FAKE/look" 2>/dev/null || echo 0)
case $2 in
repos/o/r/compare/main...*) answer=$FAKE/compare ;;
"repos/o/r/actions/runs?head_sha=$BASE&branch=main&event=push&per_page=100")
	n=$((n + 1))
	[ -d "$FAKE/looks/$n" ] || n=$((n - 1))
	echo "$n" > "$FAKE/look"
	answer=$FAKE/looks/$n/runs
	;;
repos/o/r/actions/runs/*/jobs\?per_page=100)
	id=${2#repos/o/r/actions/runs/}
	answer=$FAKE/looks/$n/jobs-${id%%/*}
	;;
*) echo "asked for $2" >&2; exit 1 ;;
esac
[ "$(cat "$answer")" != error ] || { echo "HTTP 502" >&2; exit 1; }
jq -r "$4" "$answer"
"""

WORKFLOWS = {"client": 1, "server": 2, "web": 3}


def run(workflow, ok="success", conclusion="success", number=0, jobs=None):
    """A run on main, and its jobs. ok is how its -ok job ended, or its status
    if it hasn't, or None if it isn't listed. conclusion is how the whole run
    ended, or None if it hasn't."""
    listed = [{"name": "changes / what changed", "status": "completed", "conclusion": "success"}]
    if ok in ("queued", "in_progress", "waiting", "pending"):
        listed.append({"name": f"{workflow}-ok", "status": ok, "conclusion": None})
    elif ok:
        listed.append({"name": f"{workflow}-ok", "status": "completed", "conclusion": ok})
    # A job that no pull request needs, and that decides how the run ended.
    listed.append({"name": "posix", "status": "completed" if conclusion else "in_progress", "conclusion": conclusion})
    id = WORKFLOWS.get(workflow, 9) + number * 10
    return {
        "id": id,
        "path": f".github/workflows/{workflow}.yml",
        "status": "completed" if conclusion else "in_progress",
        "conclusion": conclusion,
        "html_url": f"https://github.com/o/r/actions/runs/{id}",
        "jobs": listed if jobs is None else jobs,
    }


OTHERS = [run("server"), run("web")]
PASSED = [run("skills"), run("client"), *OTHERS]


class WaitForMain(unittest.TestCase):
    def wait(self, *looks, compare=None):
        """Runs the script against each look's runs in turn. Gives whether it
        passed, its last line, and how many looks it took."""
        folder = tempfile.TemporaryDirectory()
        self.addCleanup(folder.cleanup)
        fake = Path(folder.name)
        (fake / "compare").write_text(compare or json.dumps({"merge_base_commit": {"sha": BASE}}))
        for n, runs in enumerate(looks, 1):
            look = fake / "looks" / str(n)
            look.mkdir(parents=True)
            if runs == "error":
                (look / "runs").write_text(runs)
                continue
            (look / "runs").write_text(json.dumps({"workflow_runs": [{k: v for k, v in r.items() if k != "jobs"} for r in runs]}))
            for r in runs:
                jobs = r["jobs"]
                (look / f"jobs-{r['id']}").write_text(jobs if jobs == "error" else json.dumps({"jobs": jobs}))
        gh = fake / "gh"
        gh.write_text(GH)
        gh.chmod(0o755)
        env = dict(os.environ, PATH=f"{fake}:{os.environ['PATH']}", FAKE=str(fake), BASE=BASE)
        env.update(WAIT_POLL="0", WAIT_LOOKS="5", WAIT_START="3")
        result = subprocess.run(
            [SCRIPTS / "wait-for-main.sh", "o/r", HEAD], env=env, capture_output=True, text=True, timeout=60
        )
        self.assertIn(result.returncode, (0, 1), result.stderr)
        asked = (fake / "asked").read_text().splitlines()
        self.assertEqual(asked[0], f"repos/o/r/compare/main...{HEAD}")
        return result.returncode == 0, result.stdout.splitlines()[-1], sum("head_sha" in a for a in asked)

    def test_passed(self):
        passed, said, looks = self.wait(PASSED)
        self.assertTrue(passed, said)
        self.assertIn(BASE, said)
        self.assertEqual(looks, 1)

    def test_ok_passed_whatever_the_run_did(self):
        """A job that no pull request needs failed, was cancelled, or is still
        going."""
        for conclusion in ("failure", "cancelled", None):
            for workflow in WORKFLOWS:
                with self.subTest(conclusion=conclusion, workflow=workflow):
                    runs = [r for r in PASSED if workflow not in r["path"]] + [run(workflow, conclusion=conclusion)]
                    passed, said, looks = self.wait(runs)
                    self.assertTrue(passed, said)
                    self.assertEqual(looks, 1)

    def test_ok_did_not_pass(self):
        for ok in ("failure", "cancelled", "timed_out", "skipped", "neutral"):
            for conclusion in ("success", "failure", "cancelled", None):
                for workflow, id in WORKFLOWS.items():
                    with self.subTest(ok=ok, conclusion=conclusion, workflow=workflow):
                        runs = [r for r in PASSED if workflow not in r["path"]] + [run(workflow, ok, conclusion)]
                        passed, said, _ = self.wait(runs)
                        self.assertFalse(passed)
                        self.assertIn(f"{workflow}-ok ended as {ok}", said)
                        self.assertIn(f"https://github.com/o/r/actions/runs/{id}, then re-run the failed jobs", said)

    def test_ok_never_ran(self):
        for conclusion in ("success", "failure", "cancelled", "startup_failure"):
            with self.subTest(conclusion):
                passed, said, looks = self.wait([run("client", None, conclusion), *OTHERS])
                self.assertFalse(passed)
                self.assertIn("client-ok never ran", said)
                self.assertIn("runs/1,", said)
                self.assertEqual(looks, 1)

    def test_says_every_failure(self):
        _, said, _ = self.wait([run("client", "failure"), run("server", "cancelled"), run("web")])
        self.assertIn("runs/1,", said)
        self.assertIn("runs/2,", said)
        self.assertNotIn("runs/3", said)

    def test_waits_for_ok(self):
        """Its job isn't listed until those it needs have ended."""
        for ok in (None, "queued", "in_progress", "waiting", "pending"):
            with self.subTest(ok):
                going = [run("client", ok, None), *OTHERS]
                passed, said, looks = self.wait(going, going, PASSED)
                self.assertTrue(passed, said)
                self.assertEqual(looks, 3)
                passed, said, looks = self.wait(going, [run("client", "failure"), *OTHERS])
                self.assertFalse(passed)
                self.assertIn("client-ok ended as failure", said)
                self.assertEqual(looks, 2)

    def test_re_run(self):
        """The latest attempt counts. It lists no jobs at first, and then
        those that it doesn't run again with their results."""
        nothing_yet = [run("client", None, None, jobs=[]), *OTHERS]
        going = [run("client", None, None), *OTHERS]
        passed, said, looks = self.wait(nothing_yet, going, PASSED)
        self.assertTrue(passed, said)
        self.assertEqual(looks, 3)

    def test_gives_up(self):
        passed, said, looks = self.wait([run("client", None, None), *OTHERS])
        self.assertFalse(passed)
        self.assertIn("Gave up", said)
        self.assertIn("client-ok (https://github.com/o/r/actions/runs/1)", said)
        self.assertNotIn("web-ok", said)
        self.assertIn("re-run the failed jobs", said)
        self.assertEqual(looks, 5)

    def test_run_that_starts_late(self):
        passed, said, looks = self.wait([], PASSED)
        self.assertTrue(passed, said)
        self.assertEqual(looks, 2)

    def test_run_that_never_starts(self):
        passed, said, looks = self.wait([run("client"), run("web")])
        self.assertFalse(passed)
        self.assertIn("no server.yml run", said)
        self.assertIn(BASE, said)
        self.assertEqual(looks, 3)

    def test_newest_run_counts(self):
        passed, said, _ = self.wait([run("client", number=1), run("client", "failure"), *OTHERS])
        self.assertTrue(passed, said)
        passed, said, _ = self.wait([run("client", "failure", number=1), run("client"), *OTHERS])
        self.assertFalse(passed)

    def test_other_jobs_do_not_count(self):
        """Only the workflow's own -ok job does."""
        jobs = [{"name": name, "status": "completed", "conclusion": "success"} for name in ("web-ok", "client-ok 2")]
        passed, said, _ = self.wait([run("client", jobs=jobs), *OTHERS])
        self.assertFalse(passed)
        self.assertIn("client-ok never ran", said)

    def test_github_fails_for_a_while(self):
        for failing in ("error", [run("client", jobs="error"), *OTHERS]):
            with self.subTest(str(failing)[:5]):
                passed, said, looks = self.wait(failing, PASSED)
                self.assertTrue(passed, said)
                self.assertEqual(looks, 2)
                passed, said, looks = self.wait(failing)
                self.assertFalse(passed)
                self.assertEqual(looks, 5)

    def test_no_base(self):
        for compare in ("error", "{}"):
            with self.subTest(compare):
                passed, said, looks = self.wait(PASSED, compare=compare)
                self.assertFalse(passed, said)
                self.assertEqual(looks, 0)


if __name__ == "__main__":
    unittest.main()
