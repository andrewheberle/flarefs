#!/bin/sh
# Checks out one of the last two releases, for the integration tests
# (client/internal/integration) to run this checkout's client against its
# server. previous-releases.sh says which those are. Releases have no server to
# download, and a server needs more of its checkout than server/, so this
# takes the whole tag.
#
# It leaves the checkout at <out folder>/<tag>, and prints the tag. Its
# packages aren't installed: run "npm ci" in its server/. If there's no such
# release yet, it prints only a notice, on stderr, and passes. One that can't
# be checked out fails.
#
# Usage, with gh signed in or GH_TOKEN set:
#   packaging/linux/get-previous-server.sh <owner/repo> <manifest> <1 or 2> <new out folder>
# 1 is the newest release, and 2 the one before it. RETRY_WAIT is how many
# seconds to wait before the second try, 5 by default, and twice that before
# the third.
set -eu

. "$(dirname "$0")/previous-releases.sh"

usage="usage: get-previous-server.sh <owner/repo> <manifest> <1 or 2> <new out folder>"
repository=${1:?$usage}
manifest=${2:?$usage}
place=${3:?$usage}
out=${4:?$usage}

case $place in
1 | 2) ;;
*)
	echo "$usage" >&2
	exit 1
	;;
esac

# A new folder, so that no earlier run's server is in it.
mkdir "$out"

fetch() {
	rm -rf "${out:?}/$1" &&
		gh repo clone "$repository" "$out/$1" -- --quiet --config advice.detachedHead=false --depth 1 --branch "$1" >&2
}

previous_releases "$repository" "$manifest" "$out/releases.json"
tag=$(printf '%s\n' "$tags" | sed -n "${place}p")
if [ -z "$tag" ]; then
	echo "::notice::$repository has no release $place of the last 2, so no test runs the client against its server" >&2
	exit 0
fi
try fetch "$tag"
echo "$tag"
