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
