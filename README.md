# Reirista

A self-hostable image host and gallery whose frontend recreates the layout and workflow of Canon's former irista service. Not affiliated with Canon.

Licensed under AGPL-3.0.

Status: backend, Canon RAW and hosting (roadmap steps 1–5 done). See [docs/CONCEPT.md](docs/CONCEPT.md).

## Frontend draft

A static draft of every screen, built from mock data (abstract placeholder photos):

```sh
python3 tools/build_draft.py                 # writes dist/draft (needs ImageMagick for the mock photos)
python3 -m http.server 8765 --directory dist/draft
```

Then open http://localhost:8765/draft.html. Layout and compatibility rules are in
[docs/UI-SPEC.md](docs/UI-SPEC.md); tests are in [tools/test](tools/test/README.md).

Fonts: Montserrat, SIL Open Font License ([web/static/fonts/OFL.txt](web/static/fonts/OFL.txt)).

## Running the server

Reirista is one self-contained Go program (pure Go: no C libraries, no ImageMagick) plus a data folder.

```sh
CGO_ENABLED=0 go build -o reirista ./cmd/reirista
cp deploy/.env.example .env      # then set REIRISTA_ADMIN_PASSWORD (10+ characters) and the URL
./reirista                       # reads ./.env, or the file named by REIRISTA_ENV_FILE
```

Open the portfolio at the configured URL and sign in at `/admin/`. Photos, thumbnails and
the SQLite database all live in `REIRISTA_DATA_DIR`; back that folder up, and copy it with
`.env` to move to another machine. For real hosting (Docker, systemd, HTTPS, backups) see
[deploy/README.md](deploy/README.md).

What works now: JPEG upload (drag and drop, progress, duplicate detection), EXIF reading
and orientation, the timeline, albums (create, rename, cover, remove, delete), album
downloads (single originals and zip, can be switched off per album), title and caption
editing, and the public portfolio, album, viewer and slideshow pages. A dark theme follows
the system setting, and visitors can pick Auto, Light or Dark from the footer. Canon RAW files (CR2,
CRW, CR3) are developed in the browser before upload; see [docs/RAW.md](docs/RAW.md). Photos
can be searched and filtered (words, tag, camera, lens, rating, date), shared as links or
HTML/BBCode/Markdown, and edited in bulk.

Tests:

```sh
go test ./...                                                     # layout parity with Python, EXIF/thumbnails, HTTP flows, security
python3 tools/seed_dev.py http://127.0.0.1:8080 admin PASSWORD    # fill a dev server with the mock albums
python3 tools/test/server_checks.py http://127.0.0.1:8080 admin PASSWORD   # browser checks against it
```
