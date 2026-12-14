#!/bin/sh
# Checks the Linux packages in a GoReleaser dist folder (client.yml): the
# amd64 .deb and .rpm hold the systemd units (contrib/systemd) at their
# vendor paths, with the reload script; the .deb installs them where
# systemd-analyze verify accepts them; and removing it takes them away.
# It installs the .deb, so run it on a throwaway machine, such as a CI
# runner or a container, as root or with sudo.
#
# Usage: packaging/linux/check-packages.sh <dist folder>
set -eu

dist=${1:?usage: check-packages.sh <dist folder>}
user_unit=/usr/lib/systemd/user/flarefs@.service
system_unit=/usr/lib/systemd/system/flarefs-service@.service

sudo=
[ "$(id -u)" -eq 0 ] || sudo=sudo

# one prints the one file in the dist folder whose name matches the pattern.
one() {
	found=$(find "$dist" -maxdepth 1 -name "$1")
	if [ -z "$found" ] || [ "$(echo "$found" | wc -l)" -ne 1 ]; then
		echo "want one $1 in $dist, got: $found" >&2
		exit 1
	fi
	echo "$found"
}
deb=$(one '*_amd64.deb')
rpm=$(one '*.x86_64.rpm')
export DEBIAN_FRONTEND=noninteractive

if ! command -v rpm >/dev/null || ! command -v systemd-analyze >/dev/null; then
	$sudo apt-get -q update
	$sudo apt-get -q install -y --no-install-recommends rpm systemd
fi

echo "Checking $deb"
debfiles=$(dpkg-deb -c "$deb" | awk '{print $6}' | sed 's|^\.||')
debcontrol=$(dpkg-deb -I "$deb")
echo "Checking $rpm"
rpmfiles=$(rpm -qlp "$rpm")
rpmscripts=$(rpm -qp --scripts "$rpm")
for unit in "$user_unit" "$system_unit"; do
	echo "$debfiles" | grep -qxF "$unit" || { echo "$deb has no $unit" >&2; exit 1; }
	echo "$rpmfiles" | grep -qxF "$unit" || { echo "$rpm has no $unit" >&2; exit 1; }
done
for script in postinst postrm; do
	echo "$debcontrol" | grep -qw "$script" || { echo "$deb has no $script" >&2; exit 1; }
done
for script in postinstall postuninstall; do
	echo "$rpmscripts" | grep -q "^$script scriptlet" || { echo "$rpm has no $script scriptlet" >&2; exit 1; }
done

echo "Installing $deb"
$sudo apt-get -q install -y "$(realpath "$deb")"
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
# verify needs an instance of a template. It checks the user unit with the
# system manager's settings too, as --user needs a user manager running,
# which a runner or a container hasn't got; the unit's options are the same.
cp "$user_unit" "$tmp/flarefs@home.service"
cp "$system_unit" "$tmp/flarefs-service@builds.service"
systemd-analyze verify "$tmp/flarefs@home.service" "$tmp/flarefs-service@builds.service"

echo "Removing it"
$sudo apt-get -q remove -y flarefs
for unit in "$user_unit" "$system_unit"; do
	[ ! -e "$unit" ] || { echo "removing the .deb left $unit" >&2; exit 1; }
done
echo "The packages install and remove the systemd units"
