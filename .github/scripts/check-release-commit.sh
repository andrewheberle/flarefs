#!/bin/sh
# Checks that a release's tag is on the commit of a release-please pull
# request: one on main that changes only the changelog and the version.
# release.yml runs it before it builds anything. It needs main's history.
#
# Usage: check-release-commit.sh <tag or commit> <main's ref>
set -eu

usage="usage: check-release-commit.sh <tag or commit> <main's ref>"
ref=${1:?$usage}
main=${2:?$usage}

commit=$(git rev-parse --verify "$ref^{commit}")
git rev-parse --verify --quiet "$main^{commit}" >/dev/null || {
	echo "there's no $main to look for $ref on" >&2
	exit 1
}
if ! git merge-base --is-ancestor "$commit" "$main"; then
	echo "$ref ($commit) isn't on $main" >&2
	exit 1
fi

# Against the first parent, so a merge counts all it brings in. A rename
# counts both its names.
files=$(git diff --no-renames --name-only "$commit^1" "$commit")
if [ -z "$files" ]; then
	echo "$ref ($commit) changes no files, so it isn't a release's commit" >&2
	exit 1
fi
others=$(printf '%s\n' "$files" | grep -vxF -e CHANGELOG.md -e .release-please-manifest.json || true)
if [ -n "$others" ]; then
	echo "$ref ($commit) isn't a release's commit, as it also changes:" >&2
	printf '%s\n' "$others" >&2
	exit 1
fi
echo "$ref ($commit) is a release's commit on $main"
