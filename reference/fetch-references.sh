#!/bin/sh
# Re-downloads the archived irista files the UI spec was written from.
# They are Canon's copyrighted material: they go into reference/archive/,
# which is gitignored, and are used only for measurement, never shipped.
set -eu
cd "$(dirname "$0")"
OUT=archive
mkdir -p "$OUT/img" "$OUT/tpl"
CDN=https://d2gbfimz0vwl0i.cloudfront.net/assets
WWW=https://www.irista.com/assets

get() { # timestamp url outfile
  [ -s "$OUT/$3" ] && { echo "have $3"; return; }
  echo "get  $3"
  curl -fsSL --retry 3 --retry-delay 5 --max-time 180 \
    "https://web.archive.org/web/$1id_/$2" -o "$OUT/$3"
  sleep 2
}

# Public gallery app (Aug 2019 build): templates, layout code, styles, strings, icons
get 20190902220355 "$CDN/gallery.min.69b8a627cd3bcf97.js"   gallery.js
get 20190902220352 "$CDN/gallery.min.5f08bce7c75572fa.css"  gallery.css
get 20190827120150 "$CDN/languages/en.aa3543a015ccce62.json" en.json
get 20190722203125 "$CDN/icons.48fc3e4b9d2517cd.svg"         icons.svg
get 20171116132831 "$CDN/images/empty-gallery.0695343474e31b24.svg"  img/empty-gallery.svg
get 20171116144658 "$CDN/images/empty-timeline.ec11a9e68c3c576e.svg" img/empty-timeline.svg
get 20190905171111 "https://www.irista.com/gallery/04ikk6oallwr" gallery-shell.html

# Marketing images that show the logged-in library app
get 20170323021107 "$CDN/images/home/device-macbook@2x.642840b9459cf11f.png" img/library-desktop.png
get 20170323021116 "$CDN/images/home/i-phone-screen@2x.2b8203303e61984f.jpg" img/library-phone.jpg
get 20191002002053 "$WWW/images/homepage/5-Search.c4a1c654dda5940b.jpg"      img/search.jpg

# Some captures are gzip-encoded
if [ "$(head -c2 "$OUT/en.json" | od -An -tx1 | tr -d ' ')" = "1f8b" ]; then
  gunzip -c "$OUT/en.json" > "$OUT/en.json.tmp" && mv "$OUT/en.json.tmp" "$OUT/en.json"
fi

python3 -I tools/extract-templates.py "$OUT/gallery.js" "$OUT/tpl"
echo "done: see reference/archive/"
