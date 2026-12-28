#!/bin/sh
# Checks the files on a draft release against the checksums.txt that this
# run made, before release.yml publishes it. Each file listed has to be there
# and match, and nothing else may be, apart from checksums.txt and its
# signature, which have to be this run's own.
#
# Usage: check-release-files.sh <folder of the draft's files> <folder of this run's checksums.txt and signature>
set -eu

usage="usage: check-release-files.sh <folder of the draft's files> <folder of this run's checksums.txt and signature>"
draft=$(cd "${1:?$usage}" && pwd)
run=$(cd "${2:?$usage}" && pwd)

failed=0
for name in checksums.txt checksums.txt.sigstore.json; do
	cmp "$run/$name" "$draft/$name" || {
		echo "the draft's $name isn't the one this run made" >&2
		failed=1
	}
done

(cd "$draft" && sha256sum --check --strict "$run/checksums.txt") || failed=1

for path in "$draft"/* "$draft"/.[!.]* "$draft"/..?*; do
	[ -e "$path" ] || [ -L "$path" ] || continue
	name=${path##*/}
	case $name in
	checksums.txt | checksums.txt.sigstore.json) continue ;;
	esac
	name="$name" awk '$2 == ENVIRON["name"] { found = 1 } END { exit !found }' "$run/checksums.txt" || {
		echo "the draft has a file that checksums.txt doesn't list: $name" >&2
		failed=1
	}
done

[ "$failed" -eq 0 ] || exit 1
echo "The draft has the files that checksums.txt lists, and no others"
