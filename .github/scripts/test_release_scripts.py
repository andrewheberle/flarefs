"""Tests the scripts that release.yml checks a release with.

Run from the repo's root: python3 -m unittest discover -v .github/scripts
"""

import hashlib
import os
import subprocess
import tempfile
import unittest
from pathlib import Path

SCRIPTS = Path(__file__).resolve().parent


def run(script, *args, cwd=None, stdin=""):
    return subprocess.run(
        [SCRIPTS / script, *map(str, args)],
        cwd=cwd,
        input=stdin,
        capture_output=True,
        text=True,
    )


class TempFolder(unittest.TestCase):
    def setUp(self):
        folder = tempfile.TemporaryDirectory()
        self.addCleanup(folder.cleanup)
        self.tmp = Path(folder.name)

    def write(self, name, content):
        path = self.tmp / name
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_text(content)

    def assertPasses(self, result):
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)

    def assertFails(self, result, reason):
        self.assertNotEqual(result.returncode, 0, result.stdout)
        self.assertIn(reason, result.stdout + result.stderr)


class ReleaseCommit(TempFolder):
    """check-release-commit.sh, in a fixture repo with a main branch."""

    def setUp(self):
        super().setUp()
        self.git("init", "--quiet", "--initial-branch=main")
        self.commit("feat: a change", "client/main.go", "CHANGELOG.md", ".release-please-manifest.json")

    def git(self, *args):
        # Only the fixture's own config, and none of the caller's repo.
        env = {k: v for k, v in os.environ.items() if not k.startswith("GIT_")}
        env.update(GIT_CONFIG_GLOBAL=os.devnull, GIT_CONFIG_NOSYSTEM="1")
        config = ["-c", "user.name=Test", "-c", "user.email=test@example.com"]
        return subprocess.run(
            ["git", *config, *args], cwd=self.tmp, env=env, check=True, capture_output=True, text=True
        ).stdout.strip()

    def commit(self, message, *files):
        for name in files:
            self.write(name, message)
        self.git("add", "--all")
        self.git("commit", "--quiet", "--allow-empty", "--message", message)
        return self.git("rev-parse", "HEAD")

    def release(self):
        return self.commit("chore(release): v1.0.0", "CHANGELOG.md", ".release-please-manifest.json")

    def check(self, commit):
        return run("check-release-commit.sh", commit, "main", cwd=self.tmp)

    def test_release_commit_on_main(self):
        self.assertPasses(self.check(self.release()))

    def test_release_commit_that_main_has_moved_past(self):
        release = self.release()
        self.commit("feat: another", "client/main.go")
        self.assertPasses(self.check(release))

    def test_annotated_tag(self):
        self.release()
        self.git("tag", "--annotate", "--message", "v1.0.0", "v1.0.0")
        self.assertPasses(self.check("v1.0.0"))

    def test_commit_that_isnt_on_main(self):
        self.git("switch", "--quiet", "--create", "other")
        self.assertFails(self.check(self.release()), "isn't on main")

    def test_commit_that_changes_another_file(self):
        commit = self.commit("chore(release): v1.0.0", "CHANGELOG.md", ".release-please-manifest.json", "client/main.go")
        self.assertFails(self.check(commit), "client/main.go")

    def test_commit_that_moves_a_file_onto_the_changelog(self):
        self.git("mv", "--force", "client/main.go", "CHANGELOG.md")
        self.assertFails(self.check(self.commit("chore(release): v1.0.0")), "client/main.go")

    def test_merge_that_brings_in_another_file(self):
        self.git("switch", "--quiet", "--create", "other")
        self.commit("feat: another", "client/other.go")
        self.git("switch", "--quiet", "main")
        self.release()
        self.git("merge", "--quiet", "--no-ff", "--message", "chore(release): v1.0.0", "other")
        self.assertFails(self.check("HEAD"), "client/other.go")

    def test_commit_that_changes_nothing(self):
        self.assertFails(self.check(self.commit("chore(release): v1.0.0")), "changes no files")

    def test_repo_without_main(self):
        self.release()
        self.assertFails(run("check-release-commit.sh", "HEAD", "origin/main", cwd=self.tmp), "there's no origin/main")

    def test_commit_that_doesnt_exist(self):
        self.assertNotEqual(self.check("0" * 40).returncode, 0)


class ReleaseFiles(TempFolder):
    """check-release-files.sh, on a folder for the draft and one for the run."""

    def setUp(self):
        super().setUp()
        files = {"flarefs_1.0.0_linux_amd64.tar.gz": "archive", "flarefs_1.0.0_windows_amd64.msi": "installer"}
        checksums = "".join(f"{hashlib.sha256(v.encode()).hexdigest()}  {k}\n" for k, v in files.items())
        for folder in ("draft", "run"):
            self.write(f"{folder}/checksums.txt", checksums)
            self.write(f"{folder}/checksums.txt.sigstore.json", "signature")
        for name, content in files.items():
            self.write(f"draft/{name}", content)

    def check(self):
        return run("check-release-files.sh", self.tmp / "draft", self.tmp / "run")

    def test_files_as_built(self):
        self.assertPasses(self.check())

    def test_changed_file(self):
        self.write("draft/flarefs_1.0.0_linux_amd64.tar.gz", "something else")
        self.assertFails(self.check(), "flarefs_1.0.0_linux_amd64.tar.gz: FAILED")

    def test_missing_file(self):
        (self.tmp / "draft/flarefs_1.0.0_windows_amd64.msi").unlink()
        self.assertFails(self.check(), "flarefs_1.0.0_windows_amd64.msi")

    def test_added_file(self):
        self.write("draft/flarefs_1.0.0_darwin_arm64.tar.gz", "extra")
        self.assertFails(self.check(), "flarefs_1.0.0_darwin_arm64.tar.gz")

    def test_added_file_whose_name_is_part_of_a_listed_one(self):
        self.write("draft/flarefs_1.0.0_linux_amd64.tar", "extra")
        self.assertFails(self.check(), "flarefs_1.0.0_linux_amd64.tar")

    def test_added_hidden_file(self):
        self.write("draft/.extra", "extra")
        self.assertFails(self.check(), ".extra")

    def test_added_file_listed_in_the_drafts_own_checksums(self):
        self.write("draft/extra", "extra")
        checksums = self.tmp / "draft/checksums.txt"
        checksums.write_text(checksums.read_text() + f"{hashlib.sha256(b'extra').hexdigest()}  extra\n")
        self.assertFails(self.check(), "checksums.txt")

    def test_changed_signature(self):
        self.write("draft/checksums.txt.sigstore.json", "another signature")
        self.assertFails(self.check(), "checksums.txt.sigstore.json")


class NewestRelease(unittest.TestCase):
    """is-newest-release.sh, with the published releases' tags on stdin."""

    def test_newest(self):
        cases = [
            ("the newest", "v0.11.0", ["v0.11.0", "v0.10.0", "v0.9.0"], "true"),
            ("an older one", "v0.10.0", ["v0.11.0", "v0.10.0", "v0.9.0"], "false"),
            ("by number, not by text", "v0.9.0", ["v0.10.0", "v0.9.0"], "false"),
            ("a fix to an older version, published last", "v0.10.1", ["v0.10.1", "v0.11.0"], "false"),
            ("not listed yet", "v0.12.0", ["v0.11.0"], "true"),
            ("the first", "v0.1.0", [], "true"),
            ("a version after its pre-release", "v1.0.0", ["v1.0.0-rc.1"], "true"),
            ("a pre-release after its version", "v1.0.0-rc.1", ["v1.0.0"], "false"),
        ]
        for name, tag, published, want in cases:
            with self.subTest(name):
                result = run("is-newest-release.sh", tag, stdin="".join(f"{t}\n" for t in published))
                self.assertEqual((result.returncode, result.stdout.strip()), (0, want), result.stderr)


if __name__ == "__main__":
    unittest.main()
