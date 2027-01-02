# Which releases are the last two, for get-previous-client.sh and
# get-previous-server.sh, which read this file with ".": the two newest
# published vX.Y.Z that aren't newer than the version in the checkout's
# .release-please-manifest.json. Pre-releases count, as every release is one
# while the version is 0.x, so GitHub's "latest" release can't be used.
# shellcheck shell=sh

# try runs a command up to 3 times, until it succeeds. The shell ignores
# "set -e" in what it runs, so a function's commands are joined with &&.
# RETRY_WAIT is how many seconds it waits before the second try, 5 by default,
# and twice that before the third.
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

list_releases() {
	gh api --paginate "repos/$1/releases?per_page=100" >"$2"
}

# previous_releases <owner/repo> <manifest> <file> sets $tags to the last two
# releases' tags, newest first, or to fewer if there are fewer. It leaves
# GitHub's list of releases in the file.
previous_releases() {
	try list_releases "$1" "$3"
	tags=$(jq -rs --slurpfile manifest "$2" '
		def version: ltrimstr("v") | split(".") | map(tonumber);
		($manifest[0]["."] | version) as $current
		| [.[][] | select(.draft | not) | .tag_name
			| select(test("^v[0-9]+\\.[0-9]+\\.[0-9]+$"))
			| select(version <= $current)]
		| sort_by(version) | reverse | .[:2][]' "$3")
	# On Windows, jq ends its lines with CRLF.
	tags=$(printf '%s' "$tags" | tr -d '\r')
}
