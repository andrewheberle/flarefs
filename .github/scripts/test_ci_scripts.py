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

# Answers as gh does, from answers/1, answers/2 and so on, one for each look
# at the runs, and then the last one again. It runs the real jq, so that the
# script's filters are tested too. An answer of "error" fails, as GitHub can.
GH = r"""#!/bin/sh
set -eu
[ "$1" = api ] && [ "$3" = --jq ]
printf '%s\n' "$2" >> "$FAKE/asked"
case $2 in
repos/o/r/compare/main...*) answer=$FAKE/compare ;;
"repos/o/r/actions/runs?head_sha=$BASE&branch=main&event=push&per_page=100")
	n=$(($(cat "$FAKE/looks" 2>/dev/null || echo 0) + 1))
	echo "$n" > "$FAKE/looks"
	while [ ! -f "$FAKE/answers/$n" ]; do n=$((n - 1)); done
	answer=$FAKE/answers/$n
	;;
*) echo "asked for $2" >&2; exit 1 ;;
esac
[ "$(cat "$answer")" != error ] || { echo "HTTP 502" >&2; exit 1; }
jq -r "$4" "$answer"
"""


def run(workflow, status="completed", conclusion="success", number=1):
    return {
        "path": f".github/workflows/{workflow}.yml",
        "status": status,
        "conclusion": conclusion if status == "completed" else None,
        "html_url": f"https://github.com/o/r/actions/runs/{workflow}{number}",
    }


PASSED = [run("skills"), run("client"), run("server"), run("web")]


class WaitForMain(unittest.TestCase):
    def wait(self, *answers, compare=None, looks=5):
        """Runs the script against each look's runs in turn. Gives whether it
        passed, its last line, and how many looks it took."""
        folder = tempfile.TemporaryDirectory()
        self.addCleanup(folder.cleanup)
        fake = Path(folder.name)
        (fake / "answers").mkdir()
        (fake / "compare").write_text(compare or json.dumps({"merge_base_commit": {"sha": BASE}}))
        for n, answer in enumerate(answers, 1):
            text = answer if isinstance(answer, str) else json.dumps({"workflow_runs": answer})
            (fake / "answers" / str(n)).write_text(text)
        gh = fake / "gh"
        gh.write_text(GH)
        gh.chmod(0o755)
        env = dict(os.environ, PATH=f"{fake}:{os.environ['PATH']}", FAKE=str(fake), BASE=BASE)
        env.update(WAIT_POLL="0", WAIT_LOOKS=str(looks), WAIT_START="3")
        result = subprocess.run(
            [SCRIPTS / "wait-for-main.sh", "o/r", HEAD], env=env, capture_output=True, text=True, timeout=60
        )
        self.assertIn(result.returncode, (0, 1), result.stderr)
        asked = (fake / "asked").read_text().splitlines()
        self.assertEqual(asked[0], f"repos/o/r/compare/main...{HEAD}")
        return result.returncode == 0, result.stdout.splitlines()[-1], len(asked) - 1

    def test_passed(self):
        passed, said, looks = self.wait(PASSED)
        self.assertTrue(passed, said)
        self.assertIn(BASE, said)
        self.assertEqual(looks, 1)

    def test_ended_badly(self):
        for conclusion in ("failure", "cancelled", "timed_out", "skipped", "startup_failure", "neutral"):
            for workflow in ("client", "server", "web"):
                with self.subTest(conclusion=conclusion, workflow=workflow):
                    runs = [r for r in PASSED if workflow not in r["path"]] + [run(workflow, conclusion=conclusion)]
                    passed, said, _ = self.wait(runs)
                    self.assertFalse(passed)
                    self.assertIn(conclusion, said)
                    self.assertIn(f"re-run https://github.com/o/r/actions/runs/{workflow}1, then re-run the failed jobs", said)

    def test_says_every_failure(self):
        _, said, _ = self.wait([run("client", conclusion="failure"), run("server", conclusion="cancelled"), run("web")])
        self.assertIn("runs/client1", said)
        self.assertIn("runs/server1", said)
        self.assertNotIn("runs/web1", said)

    def test_waits_for_a_run(self):
        for status in ("queued", "in_progress", "waiting", "pending"):
            with self.subTest(status):
                running = [run("client", status), run("server"), run("web")]
                passed, said, looks = self.wait(running, running, PASSED)
                self.assertTrue(passed, said)
                self.assertEqual(looks, 3)

    def test_waits_and_then_fails(self):
        passed, said, looks = self.wait(
            [run("client", "in_progress"), run("server"), run("web")],
            [run("client", conclusion="failure"), run("server"), run("web")],
        )
        self.assertFalse(passed)
        self.assertIn("runs/client1", said)
        self.assertEqual(looks, 2)

    def test_gives_up(self):
        passed, said, looks = self.wait([run("client", "in_progress"), run("server"), run("web")])
        self.assertFalse(passed)
        self.assertIn("Gave up", said)
        self.assertIn("runs/client1", said)
        self.assertIn("re-run the failed jobs", said)
        self.assertEqual(looks, 5)

    def test_run_that_starts_late(self):
        passed, said, looks = self.wait([], PASSED)
        self.assertTrue(passed, said)
        self.assertEqual(looks, 2)

    def test_run_that_never_starts(self):
        passed, said, looks = self.wait([run("client"), run("web")])
        self.assertFalse(passed)
        self.assertIn("no Server run", said)
        self.assertIn(BASE, said)
        self.assertEqual(looks, 3)

    def test_newest_run_counts(self):
        passed, said, _ = self.wait([run("client", number=2), run("client", conclusion="failure"), *PASSED[2:]])
        self.assertTrue(passed, said)

    def test_github_fails_for_a_while(self):
        passed, said, looks = self.wait("error", PASSED)
        self.assertTrue(passed, said)
        self.assertEqual(looks, 2)
        passed, said, _ = self.wait("error")
        self.assertFalse(passed)

    def test_no_base(self):
        for compare in ("error", "{}"):
            with self.subTest(compare):
                passed, said, looks = self.wait(PASSED, compare=compare)
                self.assertFalse(passed, said)
                self.assertEqual(looks, 0)


if __name__ == "__main__":
    unittest.main()
