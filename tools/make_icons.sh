#!/bin/sh
# Builds the favicon and home-screen icons for the Reirista logo: the "rI" monogram in
# Montserrat Medium, white on #CC0000. Needs ImageMagick. AGPL-3.0.
set -eu
cd "$(dirname "$0")/.."
FONT=web/static/fonts/Montserrat-Medium.ttf
OUT=web/static/icons
mk() { # size pointsize yoffset out
  convert -size "$1x$1" xc:'#CC0000' -font "$FONT" -fill white -pointsize "$2" \
    -gravity center -annotate +0"$3" rI "$4"
}
mk 16 11 +0 /tmp/reirista-16.png
mk 32 21 +0 /tmp/reirista-32.png
mk 48 31 +0 /tmp/reirista-48.png
convert /tmp/reirista-16.png /tmp/reirista-32.png /tmp/reirista-48.png "$OUT/favicon.ico"
mk 152 92 +0 "$OUT/apple-touch-icon.png"   # iOS 7+ iPad retina
mk 120 73 +0 "$OUT/apple-touch-icon-120.png" # iOS 7+ iPhone retina
mk 192 116 +0 "$OUT/icon-192.png"           # Android Chrome home screen
rm -f /tmp/reirista-16.png /tmp/reirista-32.png /tmp/reirista-48.png
echo "icons written to $OUT"
