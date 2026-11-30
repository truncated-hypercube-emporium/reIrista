# Draft tests

Run against a local server for `dist/draft`:

```sh
python3 -m http.server 8765 --bind 127.0.0.1 --directory dist/draft &
python3 tools/test/layout_checks.py dist/shots   # 4 viewports x JS on/off: overflow, row heights, full rows, server/JS parity
python3 tools/test/interactions.py               # viewer overlay, keys, Back, slideshow, selection, upload, no-JS navigation
node tools/test/es5check.js web/static/js/reirista.js   # needs `npm i acorn`; fails on anything newer than ES5
```

Setup: `python3 -m venv .venv && .venv/bin/pip install -r tools/requirements-dev.txt && .venv/bin/python -m playwright install --with-deps chromium`.

These run in current Chromium with 2014 viewport sizes. They don't replace testing on
real iOS 7/8 and Android 4.4 devices or emulators. The ES5 parse check and the CSS
rules in the stylesheet header are what keep the code inside that floor.

## Against the real server

```sh
go test ./...
python3 tools/seed_dev.py http://127.0.0.1:8080 admin PASSWORD          # needs exiftool for EXIF in the mock photos
python3 tools/test/server_checks.py http://127.0.0.1:8080 admin PASSWORD [SHOT_DIR]
```

`server_checks.py` covers layout on every public and owner page (4 viewports, JS on/off,
server rows vs browser rows), and the owner flows: sign-in, selection, add to album,
XHR upload, album paging on scroll, delete with confirmation, and the same flows
without JavaScript. It can be re-run against the same server.

`aspect_checks.py` (same arguments) runs every page at 10 extreme viewports, from 9:21 phones
and portrait monitors to landscape phones, 21:9 and 32:9. It checks the footer is at the
bottom, there is no sideways scrolling, rows stay justified and under 80% of the screen
height, the viewer and slideshow photo is fully on screen and fills it, and fixed bars
leave room for photos.

`theme_checks.py` (same arguments) checks the theme matrix (system light/dark × Auto, Light,
Dark), WCAG AA contrast of every visible text element in both themes at desktop and phone
sizes with JS on and off, and the no-JS theme links.

`search_checks.py` (same arguments) covers search and filters for the owner and visitors, links
and Copy, bulk edit, and the selection bar and bulk page in 5 shapes × light/dark × JS on/off.

## Canon RAW

```sh
node tools/test/raw_checks.js OUT_DIR FILE.CR2 FILE.CRW FILE.CR3 ...   # needs dcraw; compares every raw pixel with dcraw -D
python3 tools/test/raw_upload_checks.py http://127.0.0.1:8080 admin PASSWORD FILE.CR2 ...   # develop + upload in Chromium
```

```sh
NUFRAW_BATCH=/path/to/nufraw-batch node tools/test/nufraw_compare.js TMP_DIR FILE.CR2 ...   # pixel comparison with nUFRaw
```

CC0 sample files: https://raw.pixls.us (check each file's licence column).
