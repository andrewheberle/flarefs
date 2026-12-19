#!/bin/sh
# Checks the container image (Dockerfile, ADR 0045) that a GoReleaser
# snapshot left in the local Docker (client.yml): there's one for each
# platform, and the amd64 one runs the version given, isn't root, and works
# with a read-only root filesystem. It backs up from a server that has no
# Volumes, so a run gets as far as using the folder and the network.
#
# Usage: packaging/linux/check-image.sh <repository> <version>
set -eu

repository=${1:?usage: check-image.sh <repository> <version>}
version=${2:?usage: check-image.sh <repository> <version>}

fail() {
	echo "$*" >&2
	exit 1
}

# image prints the ID of the repository's one image for an architecture.
image() {
	found=$(docker image ls --quiet --no-trunc "$repository" | sort -u |
		xargs -r docker image inspect --format '{{.Architecture}} {{.Id}}' | awk -v arch="$1" '$1 == arch { print $2 }')
	[ "$(echo "$found" | grep -c .)" -eq 1 ] || fail "want one $1 image of $repository, got: $found"
	echo "$found"
}
amd64=$(image amd64)
image arm64 >/dev/null

user=$(docker image inspect --format '{{.Config.User}}' "$amd64")
[ "$user" = 65532 ] || fail "the image runs as the user $user, want 65532"
got=$(docker run --rm --read-only "$amd64" version)
echo "$got"
echo "$got" | grep -qF "$version" || fail "the image isn't version $version"

tmp=$(mktemp -d)
server=
trap '[ -z "$server" ] || kill "$server"; rm -rf "$tmp"' EXIT
mkdir "$tmp/www" "$tmp/writable" "$tmp/readonly"
chmod 755 "$tmp" "$tmp/readonly"
chmod 777 "$tmp/writable"
# In the form of a service key, and no server's.
printf 'flarefs_sa_%032d_%043d\n' 0 0 >"$tmp/key"
chmod 644 "$tmp/key"

# It answers 404 to everything, as a server without the Volume does. Port 0
# takes a free one, which it prints.
python3 -u -m http.server --bind 127.0.0.1 --directory "$tmp/www" 0 >"$tmp/server.log" 2>&1 &
server=$!
port=
for _ in 1 2 3 4 5 6 7 8 9 10; do
	port=$(sed -n 's/.*port \([0-9]*\).*/\1/p' "$tmp/server.log" | head -n 1)
	[ -z "$port" ] || break
	sleep 1
done
[ -n "$port" ] || fail "the test server didn't start: $(cat "$tmp/server.log")"

# backup runs "flarefs backup run" in the image with docker run's flags, and
# wants it to exit with 1 and an error that says so.
backup() {
	want=$1
	shift
	status=0
	out=$(docker run --rm --read-only --network host \
		--mount "type=bind,source=$tmp/key,target=/run/secrets/key,readonly" "$@" \
		"$amd64" backup run --service-key-file /run/secrets/key "http://127.0.0.1:$port" builds /backup 2>&1) || status=$?
	echo "$out"
	[ "$status" -eq 1 ] || fail "flarefs backup run exited with $status, want 1"
	echo "$out" | grep -qF "$want" || fail "flarefs backup run didn't say: $want"
}
echo "Backing up to a folder that isn't there"
backup "doesn't exist"
echo "Backing up to a folder it can't write to"
backup "permission denied" --mount "type=bind,source=$tmp/readonly,target=/backup"
echo "Backing up a Volume the server hasn't got"
backup "has no Volume" --mount "type=bind,source=$tmp/writable,target=/backup"
[ -e "$tmp/writable/lock" ] || fail "the run didn't lock its folder"
echo "The image works"
