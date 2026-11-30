#!/bin/sh
# Install or upgrade Reirista as a systemd service. Run as root from an unpacked release:
#   sudo ./install.sh
# Existing settings, photos and backups are never overwritten. AGPL-3.0.
set -eu
cd "$(dirname "$0")"
[ "$(id -u)" = 0 ] || { echo "run as root (sudo ./install.sh)" >&2; exit 1; }
command -v systemctl >/dev/null || { echo "this machine does not use systemd" >&2; exit 1; }
[ -f reirista ] || { echo "no reirista program next to this script: use a release archive" >&2; exit 1; }
./reirista version >/dev/null || { echo "this build does not run on this machine ($(uname -m))" >&2; exit 1; }

nologin=$(command -v nologin || echo /usr/sbin/nologin)
getent group reirista >/dev/null || groupadd --system reirista
getent passwd reirista >/dev/null || useradd --system --gid reirista --home-dir /var/lib/reirista --no-create-home --shell "$nologin" reirista

install -d -m 0750 -o root -g reirista /etc/reirista
install -d -m 0750 -o reirista -g reirista /var/lib/reirista /var/backups/reirista
fresh=no
if [ ! -f /etc/reirista/reirista.env ]; then
  install -m 0600 reirista.env.example /etc/reirista/reirista.env
  fresh=yes
fi
# Copy then rename: a running program cannot be written over.
install -m 0755 reirista /usr/local/bin/.reirista.new
mv -f /usr/local/bin/.reirista.new /usr/local/bin/reirista
install -m 0644 reirista.service reirista-backup.service reirista-backup.timer /etc/systemd/system/
systemctl daemon-reload
/usr/local/bin/reirista version

if [ "$fresh" = yes ]; then
  echo "Installed. Now set the URL and password:  sudoedit /etc/reirista/reirista.env"
  echo "then start it:  sudo systemctl enable --now reirista.service reirista-backup.timer"
else
  systemctl try-restart reirista.service
  echo "Upgraded; settings and photos are untouched."
fi
