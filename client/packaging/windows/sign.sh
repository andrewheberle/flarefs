#!/bin/sh
# Authenticode-sign a Windows file with Azure Artifact Signing, through jsign
# (ADR 0033). GoReleaser runs it after building each binary, before it's
# archived, and release.yml runs it on the MSI.
#
# Usage: packaging/windows/sign.sh <goos> <file>
#
# It does nothing for a <goos> other than windows, or unless FLAREFS_SIGN is
# 1, so snapshots in CI and local builds stay unsigned. With FLAREFS_SIGN=1,
# a missing setting fails, so a release can't go out unsigned. It needs:
#   JSIGN_JAR          the path of jsign's jar
#   SIGNING_TOKEN      an Entra access token for https://codesigning.azure.net
#   SIGNING_ENDPOINT   the Artifact Signing endpoint, such as swn.codesigning.azure.net
#   SIGNING_ACCOUNT    the Artifact Signing account
#   SIGNING_PROFILE    its certificate profile
set -eu

if [ $# -ne 2 ]; then
	echo "usage: $0 <goos> <file>" >&2
	exit 2
fi

goos=$1
file=$2

if [ "$goos" != windows ]; then
	exit 0
fi
if [ "${FLAREFS_SIGN:-}" != 1 ]; then
	echo "not signing $file: FLAREFS_SIGN isn't 1"
	exit 0
fi

for name in JSIGN_JAR SIGNING_TOKEN SIGNING_ENDPOINT SIGNING_ACCOUNT SIGNING_PROFILE; do
	eval "value=\${$name:-}"
	if [ -z "$value" ]; then
		echo "FLAREFS_SIGN is 1, but $name isn't set" >&2
		exit 1
	fi
done

# Artifact Signing's certificates last three days, so the signature needs
# Microsoft's timestamp to stay valid after that.
java -jar "$JSIGN_JAR" \
	--storetype TRUSTEDSIGNING \
	--keystore "$SIGNING_ENDPOINT" \
	--storepass "$SIGNING_TOKEN" \
	--alias "$SIGNING_ACCOUNT/$SIGNING_PROFILE" \
	--tsaurl http://timestamp.acs.microsoft.com \
	--tsmode RFC3161 \
	--alg SHA-256 \
	"$file"
echo "signed $file"
