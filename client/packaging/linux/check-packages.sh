#!/bin/sh
# Checks the Linux packages in a GoReleaser dist folder (client.yml): the
# amd64 .deb and .rpm hold the systemd units (contrib/systemd) at their
# vendor paths, with the reload script; the .deb installs them where
# systemd-analyze verify accepts them; the backup units run; and removing it
# takes them away. It installs the .deb and starts units, so run it on a
# throwaway machine, such as a CI runner, as root or with sudo. In a
# container without systemd running, it skips running the units. Don't start
# systemd in a privileged container for it: that takes over the host's
# consoles, and ends the desktop session on one.
#
# Usage: packaging/linux/check-packages.sh <dist folder>
set -eu

dist=${1:?usage: check-packages.sh <dist folder>}
user_unit=/usr/lib/systemd/user/flarefs@.service
system_unit=/usr/lib/systemd/system/flarefs-service@.service
backup_unit=/usr/lib/systemd/system/flarefs-backup@.service
backup_timer=/usr/lib/systemd/system/flarefs-backup@.timer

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
for unit in "$user_unit" "$system_unit" "$backup_unit" "$backup_timer"; do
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
server=
trap '[ -z "$server" ] || kill "$server"; rm -rf "$tmp"' EXIT
mkdir "$tmp/units" "$tmp/www"
# verify needs an instance of a template. It checks the user unit with the
# system manager's settings too, as --user needs a user manager running,
# which a runner or a container hasn't got; the unit's options are the same.
cp "$user_unit" "$tmp/units/flarefs@home.service"
cp "$system_unit" "$tmp/units/flarefs-service@builds.service"
cp "$backup_unit" "$tmp/units/flarefs-backup@builds.service"
cp "$backup_timer" "$tmp/units/flarefs-backup@builds.timer"
systemd-analyze verify "$tmp"/units/*
for timer in /etc/systemd/system/*.wants/flarefs-backup@*; do
	[ ! -e "$timer" ] || { echo "installing the .deb enabled $timer" >&2; exit 1; }
done

# run_backup starts the backup service, and wants it to fail with the exit
# status and the log line given.
backup=flarefs-backup@builds
run_backup() {
	since=$(date +%s)
	if $sudo systemctl start "$backup.service"; then
		echo "$backup.service succeeded, want exit status $1" >&2
		exit 1
	fi
	$sudo journalctl --sync
	log=$($sudo journalctl -u "$backup.service" --since "@$since" --no-pager -o cat)
	echo "$log"
	status=$(systemctl show -P ExecMainStatus "$backup.service")
	[ "$status" = "$1" ] || { echo "$backup.service exited with $status, want $1" >&2; exit 1; }
	echo "$log" | grep -qF "$2" || { echo "$backup.service didn't log: $2" >&2; exit 1; }
}

# check_backup_units sets the backup units up as docs/operating.md does, for
# a server that has no Volumes. So a run gets as far as reading its key,
# locking its folder and asking the server, then fails.
check_backup_units() {
	folder=/mnt/backups/builds
	alert=/run/flarefs-backup-alert
	$sudo install -d -m 700 /etc/flarefs
	# In the form of a service key, and no server's.
	printf 'flarefs_sa_%032d_%043d\n' 0 0 | $sudo install -m 600 /dev/stdin /etc/flarefs/backup-key
	$sudo mkdir -p "$folder"

	echo "Running $backup.service without its settings"
	run_backup 78 "are not both set"

	# It answers 404 to everything, as a server without the Volume does.
	# Port 0 takes a free one, which it prints.
	python3 -u -m http.server --bind 127.0.0.1 --directory "$tmp/www" 0 >"$tmp/server.log" 2>&1 &
	server=$!
	port=
	for _ in 1 2 3 4 5 6 7 8 9 10; do
		port=$(sed -n 's/.*port \([0-9]*\).*/\1/p' "$tmp/server.log" | head -n 1)
		[ -z "$port" ] || break
		sleep 1
	done
	[ -n "$port" ] || { echo "the test server didn't start: $(cat "$tmp/server.log")" >&2; exit 1; }

	$sudo install -d "/etc/systemd/system/$backup.service.d"
	$sudo tee "/etc/systemd/system/$backup.service.d/override.conf" >/dev/null <<-EOF
		[Unit]
		OnFailure=backup-failed@%n.service
		[Service]
		Environment=FLAREFS_SERVER=http://127.0.0.1:$port
		Environment=FLAREFS_BACKUP_FOLDER=$folder
		Environment="FLAREFS_BACKUP_FLAGS=--limit-rate 5Mi"
	EOF
	$sudo tee /etc/systemd/system/backup-failed@.service >/dev/null <<-EOF
		[Service]
		Type=oneshot
		ExecStart=/bin/sh -c 'echo "%i failed" >$alert'
	EOF
	$sudo systemctl daemon-reload

	echo "Running $backup.service for a Volume the server hasn't got"
	run_backup 1 "has no Volume"
	$sudo test -e "$folder/lock" || { echo "the run didn't lock its folder" >&2; exit 1; }
	for _ in 1 2 3 4 5 6 7 8 9 10; do
		[ ! -s "$alert" ] || break
		sleep 1
	done
	grep -qxF "$backup.service failed" "$alert" || { echo "OnFailure= didn't report the failed run" >&2; exit 1; }

	echo "Enabling $backup.timer"
	$sudo systemctl enable --now "$backup.timer"
	systemctl list-timers --no-pager "$backup.timer"
	next=$(systemctl show -P NextElapseUSecRealtime "$backup.timer")
	[ -n "$next" ] || { echo "$backup.timer has no next run" >&2; exit 1; }
	$sudo systemctl disable --now "$backup.timer"

	$sudo rm -r "/etc/systemd/system/$backup.service.d" /etc/systemd/system/backup-failed@.service \
		/etc/flarefs/backup-key "$folder" "$alert"
	$sudo systemctl daemon-reload
}
if [ -d /run/systemd/system ]; then
	check_backup_units
elif [ "${CI:-}" = true ]; then
	echo "systemd isn't running, so the backup units can't be checked" >&2
	exit 1
else
	echo "Skipping the run of the backup units, as systemd isn't running"
fi

echo "Removing it"
$sudo apt-get -q remove -y flarefs
for unit in "$user_unit" "$system_unit" "$backup_unit" "$backup_timer"; do
	[ ! -e "$unit" ] || { echo "removing the .deb left $unit" >&2; exit 1; }
done
echo "The packages install and remove the systemd units, and the backup units run"
