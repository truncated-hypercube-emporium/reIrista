# Hosting Reirista

Reirista is one program plus one data folder. It runs on any Linux, Windows or macOS
machine, a NAS or a Raspberry Pi, and needs nothing from the machine it was developed on.

| You have | Use |
|---|---|
| A NAS, home server or VPS with Docker | [Docker Compose](#docker-compose) |
| A Linux machine or Raspberry Pi without Docker | [systemd](#linux-with-systemd) |
| A Windows or Mac computer | [Run the program](#windows-macos-or-just-trying-it) |

## Docker Compose

Clone with Git LFS (the fonts and icons are LFS files), then:

```sh
git lfs install && git clone <repository> reirista
cd reirista/deploy
cp .env.example .env         # set the URL, site address and password
docker compose up -d --build
```

This starts Reirista, Caddy (HTTPS) and a daily backup. Only Caddy is reachable from
outside. To try it on one computer, set `REIRISTA_SITE_ADDRESS=localhost` and
`REIRISTA_BASE_URL=https://localhost`; the browser will warn about Caddy's own certificate.

In `.env`, Compose treats `$` specially: put a password containing `$` in single quotes.

**Update:** `git pull && git lfs pull && docker compose up -d --build`. Photos are in a
Docker volume and stay. (`docker compose down -v` deletes the volumes, backups included.)

## Linux with systemd

Download or [build](#building-releases) the archive for your machine:

| Archive | Machines |
|---|---|
| `linux-amd64` | Ordinary PCs and servers |
| `linux-arm64` | Raspberry Pi 3, 4, 5 with a 64-bit system; most ARM NAS |
| `linux-armv6` | Any Raspberry Pi with a 32-bit system |
| `linux-386` | Old 32-bit PCs |

```sh
sha256sum -c --ignore-missing SHA256SUMS
tar xzf reirista-*-linux-*.tar.gz
cd reirista-*/
sudo ./install.sh
sudoedit /etc/reirista/reirista.env        # set the URL and password
sudo systemctl enable --now reirista.service reirista-backup.timer
```

| Path | Contents |
|---|---|
| `/etc/reirista/reirista.env` | Settings (root only) |
| `/var/lib/reirista` | Photos and database |
| `/var/backups/reirista` | Daily backups, newest 14 |

For HTTPS, install Caddy from your distribution, put your domain in `Caddyfile.native` and save
it as `/etc/caddy/Caddyfile`, then `sudo systemctl reload caddy`. Without Caddy, on a
home network only, empty `REIRISTA_BIND` and `REIRISTA_TRUSTED_PROXIES` and set
`REIRISTA_BASE_URL=http://<address>:8080`; the password then crosses your network unencrypted.

**Update:** unpack the new archive and run `sudo ./install.sh` again; it restarts the service
and never touches settings or photos. **Logs:** `journalctl -u reirista`.

**Photos on another disk:** set `REIRISTA_DATA_DIR` in `reirista.env`, make the folder owned by
`reirista`, and allow it for both services (`sudo systemctl edit reirista.service`, then
`reirista-backup.service`):

```ini
[Service]
ReadWritePaths=/mnt/photos
```

## Windows, macOS, or just trying it

Unpack the archive, copy `env.example` to `.env`, set a password, run the program from that folder
and open http://localhost:8080. The programs are not code-signed, so Windows
and macOS warn the first time. There is no service installer for these systems: use
Docker Desktop if it should always run.

## Reaching it from the internet

1. Point a domain (or a dynamic-DNS name) at your home address.
2. Forward ports 80 and 443 on your router to the host. Caddy needs both to get its certificate.
3. Never forward 8080.

Some providers share one address between customers (CGNAT), so port forwarding can't work. Use a
tunnel or VPN service, or a small VPS. Whatever sits in front must be listed in
`REIRISTA_TRUSTED_PROXIES` and send `X-Forwarded-For` and `X-Forwarded-Proto`; otherwise
every visitor looks like the proxy and sign-in over HTTPS won't work.

**Source link:** the AGPL asks that visitors to a modified copy can get its source. Set
`REIRISTA_SOURCE_URL` to a repository they can open (not a private one).

## 2014-era devices

They can't verify today's free certificates. `Caddyfile.legacy` (Docker:
`REIRISTA_CADDYFILE=Caddyfile.legacy`; systemd: `Caddyfile.native-legacy`) also serves the public
pages over plain HTTP and adds older ciphers. Sign-in stays HTTPS-only. Visitors on plain
HTTP can be observed or tampered with on their network, so use it only if you need it.

## Backups

A backup is one `.tar.gz` with the photos and a consistent copy of the database, made while the
site runs. It does not contain `.env`/`reirista.env`: keep a copy of that yourself.
Each backup is a full copy, so 14 of them need about 14 times the library's size; lower
`REIRISTA_BACKUP_KEEP` if space is short.

**Backups on the same disk don't survive that disk.** Copy them elsewhere regularly:

```sh
docker compose cp reirista:/backups/. ./my-copies                  # Docker
sudo rsync -a /var/backups/reirista/ othermachine:reirista-backups/ # systemd
```

Make one now: `docker compose exec reirista /reirista backup /backups`, or
`sudo systemctl start reirista-backup`. Schedule: `REIRISTA_BACKUP_EVERY` in `.env` (Docker), or
`sudo systemctl edit reirista-backup.timer`.

### Restoring

The archive is checked completely first; a damaged one changes nothing. Allow free space
for one extra copy of it. Restoring replaces the current library's database.

Docker, from `deploy/`:

```sh
docker compose stop reirista backup
docker compose run --rm --no-deps -T reirista restore -force - < reirista-backup-DATE.tar.gz
docker compose start reirista backup
```

systemd:

```sh
sudo systemctl stop reirista
sudo sh -c 'runuser -u reirista -- env REIRISTA_DATA_DIR=/var/lib/reirista \
  /usr/local/bin/reirista restore -force - < /var/backups/reirista/reirista-backup-DATE.tar.gz'
sudo systemctl start reirista
```

Photos uploaded after the backup was made disappear from the site, though their files stay on disk.

## Moving to another machine

Install Reirista there, copy over the settings file and the newest backup, and restore it as
above. Docker and systemd installs use the same backup format, so you can switch between them.

## Building releases

Needs Go, Python 3 and Git LFS files; works from any machine:

```sh
python3 tools/build_release.py --version 1.0.0     # dist/release/1.0.0/, with SHA256SUMS
```
