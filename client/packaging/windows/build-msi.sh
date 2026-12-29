#!/bin/sh
# Build the FlareFS client's MSI with wixl, from msitools (ADR 0033).
#
# Usage: packaging/windows/build-msi.sh <version> <flarefs.exe> <output.msi>
#
# <version> is major.minor.patch, the version GoReleaser stamped into the
# exe's version resource, which this checks. The exe is the amd64 one, as
# wixl 0.106 can't build an MSI for arm64.
set -eu

if [ $# -ne 3 ]; then
	echo "usage: $0 <version> <flarefs.exe> <output.msi>" >&2
	exit 2
fi

version=$1
exe=$2
output=$3

# 0.106 is the first release with <Condition> inside <Component>, and the
# one the CI container pins.
wixl_version=$(wixl --version)
if [ "$(printf '%s\n%s\n' 0.106 "$wixl_version" | sort -V | head -n 1)" != 0.106 ]; then
	echo "wixl $wixl_version found, but 0.106 or later is needed" >&2
	exit 1
fi

here=$(cd "$(dirname "$0")" && pwd)

# Windows Installer compares the version the MSI gives the exe with the
# installed exe's, so the exe must carry the same one.
"$here/check-exe-version.sh" "$exe" "$version"

wixl --arch x64 \
	-D Version="$version" \
	-D Exe="$exe" \
	-D License="$here/../../../LICENSE" \
	-D Notice="$here/NOTICE.txt" \
	-o "$output" \
	"$here/flarefs.wxs"
echo "built $output"
