#!/bin/sh
# Waits for main's client-ok, server-ok and web-ok on the commit that a
# release's pull request is based on, and passes only if all three passed.
# They're what any other pull request has to pass. changes.yml runs this, as
# the release's pull request runs none of those checks itself.
#
# It goes by those jobs and not by their whole runs, which can fail on a job
# that no pull request needs, such as posix, or end as cancelled when only
# scenarios-record was.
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
# merges queued for runners. A look takes up to four requests, three
# workflows wait at once, and the repo's workflows share 1,000 an hour.
poll=${WAIT_POLL:-90}
looks=${WAIT_LOOKS:-80}
start=${WAIT_START:-5}

again="then re-run the failed jobs of this check's own run"

if ! base=$(gh api "repos/$repo/compare/main...$head" --jq '.merge_base_commit.sha // empty') || [ -z "$base" ]; then
	echo "GitHub didn't say which commit of main this is based on: re-run the failed jobs of this check's own run"
	exit 1
fi
commit="https://github.com/$repo/commit/$base"
echo "Based on $commit"

look=0
passed=
while :; do
	look=$((look + 1))
	failed=
	waiting=
	# Only main's own pushes: a pull request's run can have the same commit.
	if runs=$(gh api "repos/$repo/actions/runs?head_sha=$base&branch=main&event=push&per_page=100" \
		--jq '.workflow_runs[] | "\(.path) \(.id) \(.status) \(.html_url)"'); then
		for name in client server web; do
			case " $passed " in *" $name "*) continue ;; esac
			# The newest, which GitHub lists first. A re-run is the same run.
			run=$(printf '%s\n' "$runs" | awk -v path=".github/workflows/$name.yml" '$1 == path { print; exit }')
			if [ -z "$run" ]; then
				if [ "$look" -ge "$start" ]; then
					failed="$failed main has no $name.yml run on $commit, so there's none to re-run: this pull request needs a newer commit of main under it."
				else
					waiting="$waiting $name-ok (its run hasn't started)"
				fi
				continue
			fi
			read -r _ id status url <<-END
				$run
			END
			# The jobs of the run's latest attempt, which has the results of
			# the jobs it didn't run again. The -ok job isn't listed until
			# the jobs it needs have ended.
			if ! job=$(gh api "repos/$repo/actions/runs/$id/jobs?per_page=100" \
				--jq ".jobs[] | select(.name == \"$name-ok\") | \"\(.status) \(.conclusion)\""); then
				waiting="$waiting $name-ok (GitHub didn't list the jobs of $url)"
				continue
			fi
			case $job in
			"completed success") passed="$passed $name" ;;
			"completed "*) failed="$failed main's $name-ok ended as ${job#completed }: re-run the failed jobs of $url, $again." ;;
			"")
				if [ "$status" = completed ]; then
					failed="$failed main's $name-ok never ran: re-run $url, $again."
				else
					waiting="$waiting $name-ok ($url)"
				fi
				;;
			*) waiting="$waiting $name-ok ($url)" ;;
			esac
		done
	else
		waiting=" GitHub, which didn't list main's runs"
	fi

	if [ -n "$failed" ]; then
		echo "${failed# }"
		exit 1
	fi
	if [ -z "$waiting" ]; then
		echo "main's client-ok, server-ok and web-ok passed on $commit"
		exit 0
	fi
	if [ "$look" -ge "$looks" ]; then
		echo "Gave up waiting for main's checks on $commit:$waiting. Once they pass, re-run the failed jobs of this check's own run."
		exit 1
	fi
	echo "Waiting for$waiting"
	sleep "$poll"
done
