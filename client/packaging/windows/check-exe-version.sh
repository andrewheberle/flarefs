#!/bin/sh
# Check that a Windows exe's version resource has the file version an MSI
# will give it (ADR 0033). Windows Installer compares the two on an upgrade,
# and wixl doesn't read the exe's own, so they must match.
#
# Usage: packaging/windows/check-exe-version.sh <exe> <version>
#
# <version> is major.minor.patch, and the exe must carry major.minor.patch.0.
set -eu

if [ $# -ne 2 ]; then
	echo "usage: $0 <exe> <version>" >&2
	exit 2
fi

exe=$1
version=$2

if ! printf '%s' "$version" | grep -Eq '^[0-9]+\.[0-9]+\.[0-9]+$'; then
	echo "invalid version: $version, want major.minor.patch" >&2
	exit 2
fi

# The VS_FIXEDFILEINFO starts with its signature, 0xFEEF04BD, and structure
# version, 1.0. dwFileVersionMS and dwFileVersionLS follow, holding the four
# parts as little-endian 16-bit values in the order b, a, d, c.
offset=$(LC_ALL=C grep -obUaP '\xbd\x04\xef\xfe\x00\x00\x01\x00' "$exe" | head -n 1 | cut -d: -f1)
if [ -z "$offset" ]; then
	echo "$exe has no version resource" >&2
	exit 1
fi
got=$(od -A n -j $((offset + 8)) -N 8 -t u2 --endian=little "$exe" |
	awk '{ printf "%d.%d.%d.%d\n", $2, $1, $4, $3 }')

if [ "$got" != "$version.0" ]; then
	echo "$exe has file version $got, want $version.0" >&2
	exit 1
fi
echo "$exe has file version $got"
