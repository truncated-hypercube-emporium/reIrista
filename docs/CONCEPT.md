# Reirista — Project Concept

> Status: steps 1–5 done (UI spec, static draft, backend, local hosting, power features).

## 1. What it is

Reirista is a **self-hosted portfolio and gallery** whose frontend recreates, as faithfully as
possible, the layout and workflow of Canon's **irista** (2014–2020). One owner uploads and
organizes photos; anyone can view the gallery without logging in.

License: **AGPL-3.0**. Not affiliated with Canon.

### Fidelity rules
- **Match irista as closely as possible:** layout, information architecture, spacing,
  grid behavior, navigation, viewer, and light minimal chrome.
- **Don't ship Canon property:** no Canon/irista logos, wordmarks, proprietary icons,
  images, or copy. Reirista gets its own name and logo, and its icons and fonts are
  recreated or openly licensed.
- **References:** irista is offline, so screenshots and Wayback captures go in `reference/`
  (tracked through LFS). The UI spec gets written from them before any frontend code.

## 2. Decisions made

| Topic | Decision |
|---|---|
| Scope | Single-owner self-hosted portfolio/gallery |
| Viewer access | Public, no login and no per-album access controls. Only upload/admin requires login. |
| Layout | As true to irista as possible |
| Minimum desktop viewport | **1024×768**, fully usable with no horizontal scroll |
| Mobile floor | **2014-era smartphones:** iOS 7/8 Safari, Android 4.4 browser/Chrome, Windows Phone 8.1 IE11 |
| Graphics | No WebGL, canvas effects, or other heavy modern rendering |
| License | AGPL-3.0 |
| Portability | Runs on any host via Docker Compose or a single binary (see `deploy/`) |
| Large files | Git LFS for images, RAW files, fonts, and archives |

## 3. Compatibility contract (2014 floor)

Pages must work on the oldest target first. Newer browsers get the same page.

- **Server-rendered HTML:** every page works with JavaScript disabled. JS only enhances
  (lightbox, keyboard navigation, drag-and-drop upload).
- **JavaScript:** hand-written **ES5**, no frameworks, no build step required. No `fetch`,
  `Promise`, `class`, arrow functions, or modules. Uses `XMLHttpRequest` and plain DOM APIs.
- **CSS:** floats/inline-block plus `-webkit-` prefixed flexbox only where it's safe.
  No CSS Grid, custom properties, `object-fit`, or `position: sticky`.
- **Images:** JPEG only (no WebP/AVIF). `srcset` with `x` descriptors only, since `w`
  descriptors need iOS 9+. Multiple fixed thumbnail sizes are generated server-side.
- **Justified grid:** row layout computed **on the server** from stored image dimensions,
  so the grid looks right without JS. An ES5 script just reflows it on resize.
- **Layout breakpoints:** 1024px desktop baseline, then 768px tablet and 320px phone
  (iPhone 5 width).
- **Network:** TLS 1.2 supported. Pages stay light (target under 100 KB of HTML/CSS/JS before images).
- **Testing:** BrowserStack or emulators for iOS 7/8 and Android 4.4, plus a real 1024×768 window.

## 4. Features (irista parity)

| Area | Reirista |
|---|---|
| Library | All photos in a justified grid, grouped by capture date |
| Timeline | Year → month → day navigation built from EXIF dates (plain links, no JS required) |
| Albums | Owner-created albums with cover images and ordering |
| Photo viewer | Full-size view, prev/next, and an EXIF panel (camera, lens, aperture, shutter, ISO, focal length) |
| Public gallery | Clean shared view of the portfolio and each album |
| Filters | By date, camera, lens, and rating |
| Ratings/favorites | Star ratings (owner) |
| Upload (owner) | Drag-and-drop with an `<input type=file multiple>` fallback; JPEG plus Canon RAW (CR2/CR3) |
| Extras | Direct image links and embed codes (HTML/BBCode/Markdown) |

## 5. Proposed architecture

```
 Browser (HTML + ES5 JS)  ──►  Reirista server (Go)  ──►  SQLite (metadata)
                                     │
                                     ├──► background worker: thumbnails (libvips),
                                     │    RAW preview + EXIF (LibRaw / exiftool)
                                     │
                                     └──► data/ directory: originals + thumbnails
```

- **Go server with `html/template`:** one binary, server-rendered pages, no Node runtime in production.
- **Pure-Go imaging:** thumbnails with `golang.org/x/image/draw` and EXIF via `goexif`, instead of libvips/LibRaw, so the binary is static (`CGO_ENABLED=0`) and runs on any Linux, NAS or Pi. RAW support (step 5) may add an optional external decoder.
- **SQLite:** a single file in `data/`, ideal for one owner and easy to move.
- **Local disk storage** by default. An S3-compatible option can be added later.
- **Deploy:** Docker Compose as the primary target, with a standalone binary plus systemd
  as the fallback. Moving to another machine means copying `deploy/.env` and `data/`.

## 6. Repository layout (current and planned)

```
Reirista/
├── LICENSE              AGPL-3.0
├── README.md
├── .gitattributes       Git LFS patterns
├── .gitignore           excludes data/, .env, *.db
├── docs/CONCEPT.md      this file
├── reference/           irista screenshots and captures (LFS)
├── deploy/              Docker Compose, Caddy, systemd units, hosting guide
├── cmd/reirista/        (planned) server entry point
├── internal/            (planned) handlers, storage, imaging, layout
├── web/templates/       (planned) HTML templates
└── web/static/          (planned) ES5 JS, CSS, icons
```

## 7. Roadmap

1. **Reference and UI spec:** collect irista captures and document every screen at
   1024×768 and on a phone, with design tokens and a new logo.
2. **Static frontend draft:** HTML/CSS/ES5 versions of Library, Timeline, Album, Viewer,
   and Upload using mock data, tested against the 2014 floor.
3. **Backend MVP:** upload, thumbnail/EXIF pipeline, SQLite, admin login.
4. **Local hosting:** Dockerfile, docker-compose, Caddyfile, systemd unit, backup script.
   Run it on your hardware.
5. **Power features:** ~~RAW support~~ (done: in-browser Canon RAW development, see `docs/RAW.md`), search and filters, embeds, bulk edit (done, see `docs/UI-SPEC.md` 6c).

## 8. Still open

- **Reference material:** do you have irista screenshots, or should I collect Wayback captures?
- **Remote:** where the repo should be pushed (GitHub, Gitea, or local only). That host needs LFS support.
- **Stack:** Go + SQLite is my recommendation. Say if you'd rather use something else.
