#!/usr/bin/env python3
"""Checks the skills in this folder for what Claude Code's validator lets through.

`claude plugin validate --strict .claude/skills` fails on frontmatter that doesn't parse or has
no description. This also fails when a skill
  - has a frontmatter field Claude Code doesn't know, such as a misspelt disable-model-invocation
  - has a name that isn't its folder's
  - links, in its Markdown, to a file that doesn't exist, or names a file of its own that doesn't

The Skills workflow runs both. From the repo's root:

  python3 -m unittest discover .claude/skills
"""
import pathlib, re, tempfile, unittest, urllib.parse

HERE = pathlib.Path(__file__).resolve().parent

# The fields in Claude Code's frontmatter reference, https://code.claude.com/docs/en/skills.
# Claude Code ignores any other field without a word, so a misspelt one turns nothing on.
FIELDS = {
    "name", "description", "when_to_use", "argument-hint", "arguments", "disable-model-invocation",
    "user-invocable", "allowed-tools", "disallowed-tools", "model", "effort", "context", "agent",
    "background", "hooks", "paths", "shell", "metadata", "license", "compatibility",
}


def frontmatter(text):
    """The top-level fields of a SKILL.md's frontmatter and their plain values, or None if it has none.

    The validator checks that the frontmatter parses, so this reads only what the checks need."""
    lines = text.splitlines()
    if not lines or lines[0].rstrip() != "---":
        return None
    end = next((i for i in range(1, len(lines)) if lines[i].rstrip() == "---"), None)
    if end is None:
        return None
    fields = {}
    for line in lines[1:end]:
        if m := re.match(r"([\w-]+):(?:\s+(.*))?$", line):
            value = (m[2] or "").strip()
            # A quoted value keeps a #, and a plain one ends at a comment.
            fields[m[1]] = value[1:-1] if len(value) > 1 and value[0] in ("'", '"') and value[-1] == value[0] else re.sub(r"(^|\s+)#.*", "", value)
    return fields


def prose(text):
    """Markdown without its code, as a link in code is only text."""
    out, fence = [], None
    for line in text.splitlines():
        if fence is None and (m := re.match(r" {0,3}(`{3,}|~{3,})", line)):
            fence = m[1]
            continue
        # A fence closes on a line of its own character, as long as it or longer.
        if fence is not None and (m := re.fullmatch(r" {0,3}(`{3,}|~{3,})\s*", line)) and m[1].startswith(fence):
            fence = None
            continue
        if fence is None:
            out.append(re.sub(r"(`+).*?\1", "", line))
    return "\n".join(out)


def links(text):
    """The targets of the relative links in Markdown, without their #fragment."""
    text = prose(text)
    inline = re.findall(r"\]\(\s*(<[^>]*>|[^)\s]+)", text)
    references = re.findall(r"^ {0,3}\[(?!\^)[^\]]+\]:\s*(<[^>]*>|\S+)", text, re.M)  # [^1]: is a footnote
    for target in inline + references:
        target = urllib.parse.unquote(target.strip("<>").split("#")[0].split("?")[0])
        # Not a URL, a link within the page, or an absolute path.
        if target and not re.match(r"[A-Za-z][\w+.-]*:|/", target):
            yield target


def own_files(text, skill):
    """The paths of the skill's own files that Markdown names, in code or not.

    That's a path after <skill-dir>/, and a relative path that starts in one of the skill's
    folders and ends in a file name with an extension, such as scripts/lanes.py."""
    for path in re.findall(r"<skill-dir>/([\w.-]+(?:/[\w.-]+)*)", text):
        yield path.rstrip(".")
    for path in re.findall(r"(?<![\w./<>@:~-])(\w[\w.-]*(?:/[\w.-]+)+)", text):
        path = path.rstrip(".")
        if re.search(r"\w\.\w+$", path.rsplit("/", 1)[1]) and (skill / path.split("/")[0]).is_dir():
            yield path


def problems(skill):
    """What's wrong with the skill in the folder skill, one line each."""
    fields = frontmatter((skill / "SKILL.md").read_text(encoding="utf-8"))
    if fields is None:
        found = [f"{skill.name}/SKILL.md: has no frontmatter, between --- lines at its start"]
    else:
        found = [f"{skill.name}/SKILL.md: Claude Code doesn't know the field {f}" for f in fields if f not in FIELDS]
        # Without a name, Claude Code names a skill after its folder.
        if (name := fields.get("name", skill.name)) != skill.name:
            found.append(f"{skill.name}/SKILL.md: named {name}, not after its folder {skill.name}")
    for md in sorted(skill.rglob("*.md")):
        where, text = f"{skill.name}/{md.relative_to(skill).as_posix()}", md.read_text(encoding="utf-8")
        linked = dict.fromkeys(links(text))
        found += [f"{where}: links to {t}, which doesn't exist" for t in linked if not (md.parent / t).exists()]
        found += [f"{where}: names {p}, which isn't in the skill" for p in dict.fromkeys(own_files(text, skill))
                  if p not in linked and not (skill / p).exists() and not (md.parent / p).exists()]
    return found


GOOD = """\
---
name: tidy  # after its folder
description: Tidies things, such as: drawers.
disable-model-invocation: true
allowed-tools:
- Read
- Bash(git status:*)
metadata:
  owner: someone
---

# Tidy

Follow [the reference](REFERENCE.md#rules "Rules"), its [examples][ex], and
[the repo's agents](https://example.com/AGENTS.md), and see [below](#tidy).
`[code](isnt-a-link.md)`

```
python3 <skill-dir>/scripts/tidy.py
```md
[nor](is-this.md)
```

Read `<skill-dir>/TIDYING.md`. scripts/tidy.py, in this skill, tidies, as [it says](scripts/tidy.py).[^1]
`docs/agents/lanes.md`, `board/now` and `.claude/skills/tidy/scripts/gone.py` aren't its own.

[ex]: <reference/examples.md>
[^1]: Ask someone.
"""
GOOD_FILES = {"REFERENCE.md": "", "reference/examples.md": "Back to [the skill](../SKILL.md).\n", "TIDYING.md": "", "scripts/tidy.py": "", "board/index.html": ""}


def without(path):
    return {k: v for k, v in GOOD_FILES.items() if k != path}


class TheChecks(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.root = pathlib.Path(tmp.name)

    def skill(self, text=GOOD, files=GOOD_FILES, folder="tidy"):
        """A skill's folder, in a folder of its own, holding SKILL.md with text, and files by path."""
        path = pathlib.Path(tempfile.mkdtemp(dir=self.root)) / folder
        for name, content in {"SKILL.md": text, **files}.items():
            (path / name).parent.mkdir(parents=True, exist_ok=True)
            (path / name).write_text(content)
        return path

    def assertOneProblem(self, skill, *words):
        found = problems(skill)
        self.assertEqual(len(found), 1, found)
        for word in words:
            self.assertIn(word, found[0])

    def test_a_good_skill(self):
        self.assertEqual(problems(self.skill()), [])

    def test_a_name_that_isnt_its_folders(self):
        self.assertOneProblem(self.skill(folder="tidy-up"), "tidy-up")

    def test_no_frontmatter(self):
        self.assertOneProblem(self.skill("# Tidy\n\nTidies things.\n"), "frontmatter")

    def test_a_field_claude_code_doesnt_know(self):
        self.assertOneProblem(self.skill(GOOD.replace("disable-model-invocation", "disable-model-invokation")), "disable-model-invokation")

    def test_a_link_to_a_file_that_doesnt_exist(self):
        for name, files, where, missing in [
            ("inline", without("REFERENCE.md"), "SKILL.md", "REFERENCE.md"),
            ("by reference", without("reference/examples.md"), "SKILL.md", "reference/examples.md"),
            ("from another file", {**GOOD_FILES, "reference/examples.md": "Back to [the skill](../SKIL.md)."}, "reference/examples.md", "../SKIL.md"),
            ("to a file of its own", without("scripts/tidy.py"), "SKILL.md", "scripts/tidy.py"),
        ]:
            with self.subTest(name):
                self.assertOneProblem(self.skill(files=files), where, missing)

    def test_a_file_of_its_own_that_doesnt_exist(self):
        for name, text, missing in [
            ("in the skill's folder", GOOD.replace("<skill-dir>/TIDYING.md", "<skill-dir>/TIDY.md"), "TIDY.md"),
            ("in code", GOOD.replace("<skill-dir>/scripts/tidy.py", "<skill-dir>/scripts/tidier.py"), "scripts/tidier.py"),
            ("in a folder of its own", GOOD.replace("scripts/tidy.py, in", "scripts/tidy.sh, in"), "scripts/tidy.sh"),
        ]:
            with self.subTest(name):
                self.assertOneProblem(self.skill(text), "SKILL.md", missing)


class TheSkills(unittest.TestCase):
    def test_have_no_problems(self):
        skills = sorted(path.parent for path in HERE.glob("*/SKILL.md"))
        self.assertTrue(skills, f"no skills in {HERE}")
        for skill in skills:
            with self.subTest(skill.name):
                self.assertEqual(problems(skill), [])


if __name__ == "__main__":
    unittest.main()
