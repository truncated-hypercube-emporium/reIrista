# Deployment

Reirista must run on any machine, not just the one it was developed on. Everything the
host needs lives in this folder plus one data directory.

## Targets

1. **Docker Compose (primary):** `docker compose up -d` on any Linux/Windows/macOS box,
   NAS, or VPS. The image will bundle the app and libvips, so the host only needs Docker.
2. **Single binary (works today):** `CGO_ENABLED=0 go build -o reirista ./cmd/reirista` gives a
   static binary. Cross-compile for a Pi with `GOOS=linux GOARCH=arm64`. Run it next to a
   `.env` file; it creates the data directory on first start. Fits a Raspberry Pi or a home server.

## Self-hosting at home (once the draft is ready)

- Copy `.env.example` to `.env`, set `REIRISTA_BASE_URL` and the admin password.
- Point `REIRISTA_DATA_DIR` at a disk with room for the photo library; back it up.
- For access from outside the LAN: a reverse proxy (Caddy) for HTTPS, plus port forwarding
  or a tunnel. Keep TLS 1.2 enabled so 2014-era phones can still connect.
- Files to be added here when building: `docker-compose.yml`, `Dockerfile`, `Caddyfile`,
  `reirista.service` (systemd), and backup/restore scripts.

## Moving to another machine

Copy `deploy/.env` and the data directory, then start the stack. No other state exists.
