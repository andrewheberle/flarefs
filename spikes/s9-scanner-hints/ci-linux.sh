#!/bin/bash
# Runs KDE's Baloo and updatedb beside a mount of type fuse.flarefs, in a
# Debian container of its own, as root:
#
#   ci-linux.sh S9-BINARY
#
# It makes a user, installs packages and changes /etc/updatedb.conf, so don't
# run it on a PC.
set -euo pipefail
bin=$1

export DEBIAN_FRONTEND=noninteractive LANG=C.UTF-8 LC_ALL=C.UTF-8
apt-get update -qq
apt-get install -qq -y --no-install-recommends baloo6 dbus dbus-user-session fuse3 plocate procps >/dev/null
echo "## Linux"
echo
echo "$(. /etc/os-release && echo "$PRETTY_NAME"), kernel $(uname -r)"
dpkg-query -W -f '- ${Package} ${Version}\n' baloo6 plocate fuse3 libkf6solid6
echo

# start NAME TYPE: a new user, with a mount in the home folder and a local
# file beside it that an indexer should find.
start() {
	user=$1 home=/home/$1
	useradd -m -s /bin/bash "$user"
	runuser -u "$user" -- mkdir -p "$home/FlareFS/s9" "$home/Documents"
	runuser -u "$user" -- sh -c "echo 'the control word is s9local' > $home/Documents/local.txt"
	runuser -u "$user" -- "$bin" mount --at "$home/FlareFS/s9" --type "$2" --log "$home/s9.log" >/dev/null &
	for _ in $(seq 50); do grep -q " $home/FlareFS/s9 " /proc/self/mountinfo && return; sleep 0.2; done
	echo "the mount didn't start" >&2
	exit 1
}
mark() { runuser -u "$user" -- stat "$home/FlareFS/s9/s9-mark-$1" >/dev/null 2>&1 || true; }
stop() {
	mark stop
	sleep 2
	runuser -u "$user" -- "$bin" report "$home/s9.log"
	cp "$home/s9.log" "${OUT:-/tmp}/linux-$user.log"
	echo
}

# baloo [EXCLUDED]: runs the indexer as the user for a while, turned on as KDE
# has it. Debian's package turns it off.
baloo() {
	local exe
	mkdir -p "$home/.config"
	{
		printf '[Basic Settings]\nIndexing-Enabled=true\n'
		if [ -n "${1:-}" ]; then printf '\n[General]\nexclude folders[$e]=%s\n' "$1"; fi
	} >"$home/.config/baloofilerc"
	chown -R "$user:" "$home/.config"
	exe=$(dpkg -L baloo6 | grep '/baloo_file$')
	runuser -u "$user" -- env HOME="$home" XDG_CONFIG_HOME="$home/.config" QT_QPA_PLATFORM=offscreen \
		dbus-run-session -- bash -c '
			QT_LOGGING_RULES="kf.baloo*=true" "$1" >"$HOME/baloo.log" 2>&1 &
			for _ in $(seq 45); do sleep 2; baloosearch6 s9local 2>/dev/null | grep -q local.txt && break; done
			sleep 25
			echo "- finds the local control file: $(baloosearch6 s9local | grep -c local.txt)"
			echo "- finds a file on the mount by its content: $(baloosearch6 s9word01 | grep -c FlareFS)"
			balooctl6 status >"$HOME/baloo-status.log" 2>&1
			balooctl6 config list includeFolders >>"$HOME/baloo-status.log" 2>&1
			kill %1' _ "$exe"
	cp "$home/baloo.log" "${OUT:-/tmp}/baloo-$user.log"
	cp "$home/baloo-status.log" "${OUT:-/tmp}/baloo-status-$user.log"
	echo
}

echo "### Baloo, with the mount at ~/FlareFS/s9 and KDE's default settings"
start kde flarefs
mark baloo
baloo
stop

echo "### The same, with the type fuse.sshfs, which KDE knows"
start kdeknown sshfs
mark baloo
baloo
stop

echo "### The same as the first, with the folder left out of KDE's file search"
start kdeexcluded flarefs
mark baloo
baloo "$home/FlareFS/"
stop

echo "### updatedb"
start locate flarefs
echo "Debian's default: $(grep '^PRUNEFS' /etc/updatedb.conf)"
echo
found() { plocate -d "$1" report-01.docx | grep -c "$home/FlareFS" || true; }
mark updatedb-as-root
updatedb -o /tmp/root.db
echo "- as root: finds $(found /tmp/root.db) of 1"
mark updatedb-as-the-user
runuser -u "$user" -- updatedb -l 0 -U "$home" -o "$home/user.db"
echo "- as the user: finds $(found "$home/user.db") of 1"
sed -i 's/^PRUNEFS="/&fuse.flarefs /' /etc/updatedb.conf
mark updatedb-pruned
runuser -u "$user" -- updatedb -l 0 -U "$home" -o "$home/pruned.db"
echo "- as the user, with fuse.flarefs in PRUNEFS: finds $(found "$home/pruned.db") of 1"
echo
stop
