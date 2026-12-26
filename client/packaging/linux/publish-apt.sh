#!/bin/sh
# Publishes a release's .deb packages, one for each architecture, to the apt
# repository under flarefs/ in an S3 bucket, with deb-s3, which signs its
# index. It uploads the public key file beside it, as pubkey.gpg. release.yml
# runs it for the real repository, whose public key is flarefs-apt.asc, and
# test-apt.sh for one on this machine.
#
# The index lists only the newest version. If it already has a newer one than
# the packages given, nothing changes, so an old release's job can be run
# again. The same version is published again, which finishes a run that was
# cut off. Two runs at once would overwrite each other's index, so the caller
# runs one at a time.
#
# gpg's keyring must hold the signing key, without a passphrase. The bucket's
# credentials are AWS_ACCESS_KEY_ID and AWS_SECRET_ACCESS_KEY.
#
# Usage: packaging/linux/publish-apt.sh <S3 endpoint> <bucket> <GPG key ID> <public key file> <.deb>...
set -eu

usage="usage: publish-apt.sh <S3 endpoint> <bucket> <GPG key ID> <public key file> <.deb>..."
endpoint=${1:?$usage}
bucket=${2:?$usage}
key=${3:?$usage}
public=${4:?$usage}
shift 4
: "${1:?$usage}"
prefix=flarefs

# R2 doesn't take the checksums that newer AWS SDKs add to each request.
export AWS_REQUEST_CHECKSUM_CALCULATION=WHEN_REQUIRED
export AWS_RESPONSE_CHECKSUM_VALIDATION=WHEN_REQUIRED

fail() {
	echo "$*" >&2
	exit 1
}

# deb-s3 puts the ID in a shell command as it is, so spaces would break it.
case $key in
*[!0-9A-Za-z]*) fail "want the GPG key's ID or fingerprint without spaces, got: $key" ;;
esac

version=
for deb in "$@"; do
	name=$(dpkg-deb -f "$deb" Package)
	[ "$name" = flarefs ] || fail "$deb is the package $name, want flarefs"
	this=$(dpkg-deb -f "$deb" Version)
	[ -n "$this" ] || fail "$deb has no version"
	[ "${version:=$this}" = "$this" ] || fail "$deb is version $this, and another package is $version"
done

# deb-s3 signs last, once it has replaced the package lists, and apt refuses
# lists that don't match the signed index. So a key that can't sign, or that
# isn't the one users have, has to fail here, before anything is uploaded.
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
echo test | gpg --batch --local-user "$key" --clearsign >"$tmp/signed" || fail "gpg can't sign with the key $key"
# With a keyring that has only the public key file.
mkdir -m 700 "$tmp/users"
gpg --homedir "$tmp/users" --batch --quiet --import "$public"
gpg --homedir "$tmp/users" --batch --quiet --verify "$tmp/signed" ||
	fail "the signing key $key isn't the one in $public, which users have: $(gpg --batch --show-keys --with-colons "$public" | awk -F: '$1 == "fpr" { print $10 }')"

# repo runs a deb-s3 command on the repository. With no ACL (nil), as R2 has
# none.
repo() {
	command=$1
	shift
	deb-s3 "$command" --bucket "$bucket" --prefix "$prefix" --endpoint "$endpoint" --s3-region auto \
		--codename stable --component main --visibility nil "$@"
}

# An empty list is a new repository. deb-s3 fails if it can't read the bucket.
repo list >"$tmp/list"
echo "The repository has:"
cat "$tmp/list"
for listed in $(awk '$1 == "flarefs" { print $2 }' "$tmp/list"); do
	if dpkg --compare-versions "$listed" gt "$version"; then
		echo "It has $listed, which is newer than $version, so nothing changes"
		# A run for the newer version was cut off between architectures.
		[ "$(awk '$1 == "flarefs" { print $2 }' "$tmp/list" | sort -u | wc -l)" -eq 1 ] ||
			echo "WARNING: its architectures list different versions: run the newest release's job again" >&2
		exit 0
	fi
done

echo "Publishing $version"
aws s3 cp "$public" "s3://$bucket/$prefix/pubkey.gpg" --endpoint-url "$endpoint" --region auto
# One upload for every package, so the index is signed once. It replaces the
# version listed before, whose files stay in the bucket.
repo upload --sign "$key" "$@"
