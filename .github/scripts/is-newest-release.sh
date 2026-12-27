#!/bin/sh
# Prints true if no published release has a newer version than a tag, and
# false if one has, so that release.yml moves "latest" only forwards. The
# published releases' tags come on stdin, one a line. The tag itself needn't
# be among them.
#
# Usage: is-newest-release.sh <tag>
set -eu

tag=${1:?usage: is-newest-release.sh <tag>}

# sort -V puts a "~" before the end of the version, as a pre-release is
# older than its version, but puts a "-" after it.
newest=$({
	cat
	printf '%s\n' "$tag"
} | tr - '~' | sort -V | tail -n 1 | tr '~' -)
if [ "$newest" = "$tag" ]; then
	echo true
else
	echo false
fi
