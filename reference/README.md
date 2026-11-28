# irista reference material

`docs/UI-SPEC.md` was written from archived irista files (Wayback Machine, 2017–2019).

- `fetch-references.sh` downloads them into `archive/` and extracts the 52 HTML
  templates embedded in irista's gallery script.
- `tools/extract-templates.py` pulls Angular `$templateCache` entries out of a JS bundle.
- `tools/css-grep.py FILE PATTERN...` prints the CSS rules whose selectors match the patterns,
  with their `@media` context.
  Example: `python3 -I tools/css-grep.py archive/gallery.css '^\.toolbar'`

`archive/` is **gitignored**: it is Canon's copyrighted material, used only for
measurement and never shipped or committed. Your own screenshots can go directly in
this folder (Git LFS stores them); prefer naming like `library-1024x768-2016.png`.
