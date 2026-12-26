#!/bin/sh
# Checks the apt repository that publish-apt.sh makes (client.yml), with the
# .deb packages in a GoReleaser dist folder. It publishes them to an S3
# server on this machine, signed with a throwaway key, and uses the
# repository with apt in a Debian container: flarefs installs and runs, a
# newer version is an upgrade, publishing it again repairs a run that was cut
# off, an older one published again changes nothing, and an index signed with another key is refused.
#
# It needs docker, deb-s3, the AWS CLI and python3, and FLAREFS_VERSITYGW as
# the path of a versitygw. It needs no secrets.
#
# Usage: packaging/linux/test-apt.sh <dist folder>
set -eu

dist=${1:?usage: test-apt.sh <dist folder>}
versitygw=${FLAREFS_VERSITYGW:?want the path of a versitygw}
publish=$(dirname "$0")/publish-apt.sh
real=$(dirname "$0")/flarefs-apt.asc
s3=http://127.0.0.1:7070
web=http://127.0.0.1:7071
list=/etc/apt/sources.list.d/flarefs.list

fail() {
	echo "$*" >&2
	exit 1
}

tmp=$(mktemp -d)
container=
pids=
cleanup() {
	status=$?
	[ -z "$container" ] || docker rm -f "$container" >/dev/null
	for pid in $pids; do kill "$pid" || true; done
	GNUPGHOME="$tmp/gnupg" gpgconf --kill all || true
	[ "$status" -eq 0 ] || cat "$tmp"/*.log || true
	rm -rf "$tmp"
}
trap cleanup EXIT

# versitygw keeps a bucket as a folder, which python serves as the bucket's
# public address does.
mkdir -p "$tmp/buckets/packages" "$tmp/debs"
export AWS_ACCESS_KEY_ID=test-apt AWS_SECRET_ACCESS_KEY=fake-secret-for-the-local-versitygw
ROOT_ACCESS_KEY=$AWS_ACCESS_KEY_ID ROOT_SECRET_KEY=$AWS_SECRET_ACCESS_KEY \
	"$versitygw" --port 127.0.0.1:7070 --region auto posix "$tmp/buckets" >"$tmp/versitygw.log" 2>&1 &
pids="$pids $!"
python3 -m http.server --bind 127.0.0.1 --directory "$tmp/buckets/packages" 7071 >"$tmp/web.log" 2>&1 &
pids="$pids $!"
for url in "$s3" "$web"; do
	# Any answer will do: versitygw refuses a request that isn't signed.
	curl -s -o /dev/null --retry 10 --retry-delay 1 --retry-connrefused "$url" || fail "nothing answers at $url"
done

# Throwaway keys, for signing only. key prints a new one's ID.
export GNUPGHOME="$tmp/gnupg"
mkdir -m 700 "$GNUPGHOME"
key() {
	gpg --batch --quiet --passphrase '' --quick-generate-key "$1" ed25519 sign never
	gpg --batch --with-colons --list-keys "=$1" | awk -F: '$1 == "fpr" { print $10; exit }'
}
key=$(key "FlareFS test")
other=$(key "Somebody else")

# repack makes the snapshot's packages again as another version.
repack() {
	for arch in amd64 arm64; do
		rm -rf "$tmp/repack"
		dpkg-deb -R "$(echo "$dist"/flarefs_*_"$arch".deb)" "$tmp/repack"
		sed -i "s/^Version: .*/Version: $1/" "$tmp/repack/DEBIAN/control"
		dpkg-deb --root-owner-group -Zgzip -z1 -b "$tmp/repack" "$tmp/debs/flarefs_$1_$arch.deb" >/dev/null
	done
}
first=$(dpkg-deb -f "$(echo "$dist"/flarefs_*_amd64.deb)" Version)
second=9998.0.0
third=9999.0.0
repack "$second"
repack "$third"

publish() {
	signer=$1
	shift
	gpg --batch --armor --export "$signer" >"$tmp/public.asc"
	"$publish" "$s3" packages "$signer" "$tmp/public.asc" "$@"
}
# listed wants one version in the index of each architecture.
listed() {
	for arch in amd64 arm64; do
		got=$(sed -n 's/^Version: //p' "$tmp/buckets/packages/flarefs/dists/stable/main/binary-$arch/Packages")
		[ "$got" = "$1" ] || fail "the $arch index lists: $got, want only $1"
	done
}

# The container shares this machine's network, to reach the web server. Its
# tag isn't pinned, so this tests with the apt that Debian has now.
container=$(docker run -d --network host debian:trixie sleep infinity)
in_container() {
	docker exec -e DEBIAN_FRONTEND=noninteractive "$container" "$@"
}
# candidate wants the version that apt would install.
candidate() {
	got=$(in_container apt-cache policy flarefs | sed -n 's/^ *Candidate: //p')
	[ "$got" = "$1" ] || fail "apt offers flarefs ${got:-(none)}, want $1"
}
installed() {
	got=$(in_container dpkg-query -W -f '${Version}' flarefs)
	[ "$got" = "$1" ] || fail "flarefs $got is installed, want $1"
}

echo "Publishing with a key that isn't the real repository's"
if out=$("$publish" "$s3" packages "$key" "$real" "$dist"/flarefs_*.deb 2>&1); then
	fail "it published with the wrong key: $out"
fi
echo "$out"
echo "$out" | grep -qF "isn't the one in $real" || fail "it failed for another reason"
[ -z "$(ls -A "$tmp/buckets/packages")" ] || fail "it uploaded something first"

echo "Publishing $first"
publish "$key" "$dist"/flarefs_*.deb
listed "$first"

echo "Installing it, with the commands in docs/using.md and the throwaway key"
in_container apt-get -q update
in_container apt-get -q install -y --no-install-recommends curl ca-certificates
in_container install -d /etc/apt/keyrings
# apt's own user has to read the key, whatever root's umask is.
in_container sh -c "umask 077 && curl -fsSL $web/flarefs/pubkey.gpg -o /etc/apt/keyrings/flarefs.asc"
in_container chmod 644 /etc/apt/keyrings/flarefs.asc
echo "deb [signed-by=/etc/apt/keyrings/flarefs.asc] $web/flarefs stable main" |
	docker exec -i "$container" tee "$list"
in_container apt-get -q update
in_container apt-get -q install -y flarefs
installed "$first"
in_container flarefs version
# The arm64 package can't run here, but apt can fetch it and check it.
in_container dpkg --add-architecture arm64
in_container apt-get -q update
in_container sh -c "cd /tmp && apt-get -q download flarefs:arm64 && dpkg-deb -f flarefs_*_arm64.deb Architecture"

echo "Publishing $second, cut off after the amd64 lists"
s3cp() {
	aws s3 cp --quiet --endpoint-url "$s3" --region auto "$@"
}
s3cp --recursive s3://packages/flarefs/dists/stable "$tmp/before"
publish "$key" "$tmp"/debs/flarefs_"$second"_*.deb
# Through S3, as deb-s3 skips a file whose stored checksum is right.
for file in main/binary-arm64/Packages main/binary-arm64/Packages.gz Release InRelease Release.gpg; do
	s3cp "$tmp/before/$file" "s3://packages/flarefs/dists/stable/$file"
done
in_container sh -c "rm -rf /var/lib/apt/lists/*"
if in_container apt-get -q update; then
	fail "apt took a package list that doesn't match the signed index"
fi
out=$(publish "$key" "$dist"/flarefs_*.deb 2>&1)
echo "$out" | grep -qF "WARNING: its architectures list different versions" || fail "no warning about the lists: $out"

echo "Publishing $second again, and upgrading to it"
publish "$key" "$tmp"/debs/flarefs_"$second"_*.deb
listed "$second"
in_container apt-get -q update
candidate "$second"
in_container apt-get -q upgrade -y
installed "$second"
in_container flarefs version

echo "Publishing $first again"
publish "$key" "$dist"/flarefs_*.deb
listed "$second"
in_container apt-get -q update
candidate "$second"

echo "Publishing $third with another key"
publish "$other" "$tmp"/debs/flarefs_"$third"_*.deb
listed "$third"
# apt warns, and goes on with the index it had.
in_container apt-get -q update
candidate "$second"
# With no index from before, it fails.
in_container sh -c "rm -rf /var/lib/apt/lists/*"
if out=$(in_container apt-get -q update 2>&1); then
	fail "apt took an index signed with another key: $out"
fi
echo "$out"
echo "$out" | grep -qF "$web/flarefs stable InRelease' is not signed" || fail "apt failed for another reason"
# It was the key: with the other one, the same index is fine.
in_container curl -fsSL "$web/flarefs/pubkey.gpg" -o /etc/apt/keyrings/flarefs.asc
in_container apt-get -q update
candidate "$third"

echo "The apt repository works"
