#!/bin/sh
# The .deb and .rpm run this after installing, upgrading or removing the
# client, so the system manager reads the units they install or remove
# (contrib/systemd). It never enables, starts or restarts a unit: both are
# templates, one instance per Volume. Without systemd running, such as in a
# container, it does nothing.
set -e
if [ -d /run/systemd/system ]; then
	systemctl daemon-reload || true
fi
