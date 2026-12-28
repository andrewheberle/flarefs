#!/bin/sh
# Waits for main's Client, Server and Web runs on the commit that a release's
# pull request is based on, and passes only if all three passed. changes.yml
# runs it, as such a pull request runs none of those checks itself.
#
# The last line of its stdout is what it found, for client-ok, server-ok and
# web-ok to show. It needs gh, with a token that can read the repo's contents
# and Actions.
#
# Usage: wait-for-main.sh <owner/repo> <the pull request's head commit>
#
# For its tests, WAIT_POLL is how many seconds it waits between looks,
# WAIT_LOOKS how many looks it takes in all, and WAIT_START how many of those
# a run has to appear in.
set -eu

usage="usage: wait-for-main.sh <owner/repo> <the pull request's head commit>"
repo=${1:?$usage}
head=${2:?$usage}
# Two hours in all: a run on main has taken nearly that long when many
# merges queued for runners. One request a minute, as the repo's workflows
# share 1,000 an hour.
poll=${WAIT_POLL:-60}
looks=${WAIT_LOOKS:-120}
start=${WAIT_START:-5}

again="then re-run the failed jobs of this check's own run"

if ! base=$(gh api "repos/$repo/compare/main...$head" --jq '.merge_base_commit.sha // empty') || [ -z "$base" ]; then
	echo "GitHub didn't say which commit of main this is based on: re-run the failed jobs of this check's own run"
	exit 1
fi
commit="https://github.com/$repo/commit/$base"
echo "Based on $commit"

look=0
while :; do
	look=$((look + 1))
	failed=
	waiting=
	# Only main's own pushes: a pull request's run can have the same commit.
	# A re-run keeps its run's place, and counts as running until it ends.
	if runs=$(gh api "repos/$repo/actions/runs?head_sha=$base&branch=main&event=push&per_page=100" \
		--jq '.workflow_runs[] | "\(.path) \(.status) \(.conclusion) \(.html_url)"'); then
		for name in Client Server Web; do
			case $name in
			Client) path=.github/workflows/client.yml ;;
			Server) path=.github/workflows/server.yml ;;
			Web) path=.github/workflows/web.yml ;;
			esac
			# The newest, which GitHub lists first.
			run=$(printf '%s\n' "$runs" | awk -v path="$path" '$1 == path { print; exit }')
			# shellcheck disable=SC2086 # four words with no spaces in them
			set -- $run
			if [ $# -eq 0 ]; then
				if [ "$look" -ge "$start" ]; then
					failed="$failed main has no $name run on $commit, so there's none to re-run: this pull request needs a newer commit of main under it."
				else
					waiting="$waiting $name (not started)"
				fi
			elif [ "$2" != completed ]; then
				waiting="$waiting $name ($4)"
			elif [ "$3" != success ]; then
				failed="$failed main's $name run ended as $3: re-run $4, $again."
			fi
		done
	else
		waiting=" GitHub, which didn't list main's runs"
	fi

	if [ -n "$failed" ]; then
		echo "${failed# }"
		exit 1
	fi
	if [ -z "$waiting" ]; then
		echo "main's Client, Server and Web runs passed on $commit"
		exit 0
	fi
	if [ "$look" -ge "$looks" ]; then
		echo "Gave up waiting for main's runs on $commit:$waiting. Once they pass, re-run the failed jobs of this check's own run."
		exit 1
	fi
	echo "Waiting for$waiting"
	sleep "$poll"
done
