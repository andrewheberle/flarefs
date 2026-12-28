#!/bin/sh
# Downloads the clients of the last two releases, for TestUpgrade
# (client/internal/integration) to upgrade from: the two newest published
# vX.Y.Z that aren't newer than the version in the checkout's
# .release-please-manifest.json. Pre-releases count, as every release is one
# while the version is 0.x, so GitHub's "latest" release can't be used. Each
# archive is checked against its release's checksums.txt.
#
# It leaves each client at <out folder>/<tag>/flarefs. A release that doesn't
# exist yet is skipped with a notice, and one that can't be downloaded fails.
#
# Usage, with gh signed in or GH_TOKEN set:
#   packaging/linux/get-previous-client.sh <owner/repo> <manifest> <new out folder>
# RETRY_WAIT is how many seconds to wait before the second try, 5 by default,
# and twice that before the third.
set -eu

usage="usage: get-previous-client.sh <owner/repo> <manifest> <new out folder>"
repository=${1:?$usage}
manifest=${2:?$usage}
out=${3:?$usage}

case $(uname -m) in
x86_64) arch=amd64 ;;
aarch64) arch=arm64 ;;
*)
	echo "no release has a client for $(uname -m)" >&2
	exit 1
	;;
esac

# A new folder, so that no earlier run's clients are in it.
mkdir "$out"

# try runs a command up to 3 times, until it succeeds. The shell ignores
# "set -e" in what it runs, so a function's commands are joined with &&.
try() {
	n=1
	until "$@"; do
		if [ "$n" -eq 3 ]; then
			echo "failed 3 times: $*" >&2
			return 1
		fi
		sleep $((n * ${RETRY_WAIT:-5}))
		n=$((n + 1))
	done
}

list() {
	gh api --paginate "repos/$repository/releases?per_page=100" >"$out/releases.json"
}

fetch() {
	dir=$out/$1
	name=flarefs_${1#v}_linux_$arch.tar.gz
	rm -rf "$dir" &&
		mkdir "$dir" &&
		gh release download "$1" --repo "$repository" --dir "$dir" --pattern "$name" --pattern checksums.txt &&
		awk -v name="$name" '$2 == name' "$dir/checksums.txt" >"$dir/checksum" &&
		(cd "$dir" && sha256sum -c checksum) &&
		tar -xzf "$dir/$name" -C "$dir" flarefs
}

try list
tags=$(jq -rs --arg current "$(jq -er '."."' "$manifest")" '
	def version: ltrimstr("v") | split(".") | map(tonumber);
	[.[][] | select(.draft | not) | .tag_name
		| select(test("^v[0-9]+\\.[0-9]+\\.[0-9]+$"))
		| select(version <= ($current | version))]
	| sort_by(version) | reverse | .[:2][]' "$out/releases.json")

# Both at once.
count=0
pids=
for tag in $tags; do
	count=$((count + 1))
	try fetch "$tag" &
	pids="$pids $!"
done
failed=false
for pid in $pids; do
	wait "$pid" || failed=true
done
[ "$failed" = false ] || exit 1

if [ "$count" -lt 2 ]; then
	echo "::notice::$repository has $count of the 2 releases to upgrade from, so the upgrade test covers no more"
fi
