#!/usr/bin/env python3
"""Generate mock photos and album data for the static frontend draft.

Photos are abstract placeholders made with ImageMagick (`convert`), so the draft
uses nobody's real photographs. The output is deterministic: same seeds, same images.

usage: python3 tools/make_mock.py OUT_DIR
writes OUT_DIR/data.json and OUT_DIR/photos/<id>_{t,l}.jpg
"""
import json, os, random, subprocess, sys

OUT = sys.argv[1] if len(sys.argv) > 1 else "dist/mock"
PHOTOS = os.path.join(OUT, "photos")
os.makedirs(PHOTOS, exist_ok=True)

# (sky top, horizon, ground a, ground b) colour sets
PALETTES = [
    ("#6f8fb3", "#d9e2ea", "#3d4a3a", "#7c6a4a"),   # overcast highland
    ("#2c3e63", "#e9a86b", "#2a2522", "#6b4a3a"),   # dusk
    ("#8fb8d8", "#f3efe4", "#c9b48a", "#e6d7b4"),   # beach
    ("#4a6b7d", "#a9c4c9", "#1f3a3f", "#4e7a6d"),   # fjord
    ("#c7cfd6", "#f4f4f2", "#8a9096", "#cfd3d6"),   # snow
    ("#1b2233", "#5a4b6b", "#121417", "#3a2f45"),   # night
    ("#b5c9a8", "#eef0dc", "#4c6b34", "#a3b56b"),   # meadow
    ("#d9a066", "#f6dcb4", "#7a3e22", "#c46a3a"),   # autumn
]

RATIOS = [1.5, 1.5, 1.5, 0.667, 1.333, 1.778, 1.0, 0.75, 1.5, 2.9]

CAMERAS = [
    ("Canon EOS 5D Mark III", ["EF24-70mm f/2.8L II USM", "EF70-200mm f/2.8L IS II USM", "EF16-35mm f/4L IS USM"]),
    ("Canon EOS 70D", ["EF-S18-135mm f/3.5-5.6 IS STM", "EF50mm f/1.8 STM"]),
    ("Canon EOS M3", ["EF-M22mm f/2 STM", "EF-M11-22mm f/4-5.6 IS STM"]),
]
APERTURES = ["f/2.8", "f/4", "f/5.6", "f/8", "f/11", "f/1.8"]
SHUTTERS = ["1/30", "1/60", "1/125", "1/250", "1/500", "1/1000", "1/4", "2\""]
ISOS = [100, 100, 200, 400, 800, 1600, 3200]
FOCALS = [16, 24, 35, 50, 70, 105, 135, 200]
WB = ["Auto", "Auto", "Daylight", "Cloudy", "Shade"]

ALBUMS = [
    ("ring-road", "Ring Road, Iceland", "2015-09-12", 18, [0, 3, 4, 1]),
    ("coastline", "Coastline", "2015-07-03", 12, [2, 3, 0]),
    ("after-dark", "After Dark", "2015-11-21", 9, [5, 1]),
    ("autumn-fields", "Autumn Fields", "2015-10-13", 11, [7, 6]),
]


def run(args):
    subprocess.run(args, check=True, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)


def make_photo(pid, ratio, pal, seed):
    sky, horizon, ga, gb = pal
    W = 1600 if ratio >= 1 else int(round(1600 * ratio))
    H = int(round(W / ratio)) if ratio >= 1 else 1600
    large = os.path.join(PHOTOS, pid + "_l.jpg")
    thumb = os.path.join(PHOTOS, pid + "_t.jpg")
    if not (os.path.exists(large) and os.path.exists(thumb)):
        rnd = random.Random(seed)
        horizon_y = int(H * rnd.uniform(0.38, 0.62))
        # Work small (1/8 scale) and scale up: fast, and the upscale gives soft
        # photographic gradients instead of noise.
        w, sh, gh = max(W // 8, 8), max(horizon_y // 8, 4), max((H - horizon_y) // 8, 4)
        run([
            "convert",
            "-size", "%dx%d" % (w, sh), "gradient:%s-%s" % (sky, horizon),
            "(", "-size", "%dx%d" % (w, gh), "-seed", str(seed), "plasma:fractal",
                 "-colorspace", "gray", "-blur", "0x1.2", "-auto-level",
                 "+level-colors", "%s,%s" % (ga, gb), ")",
            "-append",
            "-resize", "%dx%d!" % (W, H),
            "-modulate", "100,%d" % rnd.randint(80, 105),
            "(", "-size", "%dx%d" % (W, H), "radial-gradient:white-grey62", ")",
            "-compose", "multiply", "-composite",
            "-quality", "82", large,
        ])
        # grid thumbnail: 400px tall (irista served ~400px "url_detail" tiles)
        run(["convert", large, "-resize", "x400", "-quality", "78", thumb])
    return W, H


def main():
    rnd = random.Random(2014)
    albums, photos = [], []
    n = 0
    for slug, title, start, count, pals in ALBUMS:
        y, m, d = [int(x) for x in start.split("-")]
        ids = []
        for i in range(count):
            n += 1
            pid = "p%03d" % n
            ratio = RATIOS[(n * 7 + i) % len(RATIOS)]
            pal = PALETTES[pals[i % len(pals)]]
            W, H = make_photo(pid, ratio, pal, 1000 + n)
            cam, lenses = CAMERAS[rnd.randrange(len(CAMERAS))]
            day = d + i // 4
            photos.append({
                "id": pid,
                "album": slug,
                "w": W, "h": H,
                "date": "%04d-%02d-%02dT%02d:%02d:00" % (y, m, day, 8 + (i * 3) % 11, (i * 17) % 60),
                "title": "" if i % 3 else "%s %d" % (title.split(",")[0], i + 1),
                "caption": "",
                "rating": rnd.choice([0, 0, 3, 4, 5]),
                "format": "JPG" if i % 4 else "CR2",
                "file": "IMG_%04d.%s" % (2000 + n, "JPG" if i % 4 else "CR2"),
                "size": "%.1f MB" % (rnd.uniform(5.5, 9.5) if i % 4 else rnd.uniform(22, 31)),
                "exif": {
                    "camera": cam,
                    "lens": rnd.choice(lenses),
                    "aperture": rnd.choice(APERTURES),
                    "shutter": rnd.choice(SHUTTERS),
                    "focal": "%d mm" % rnd.choice(FOCALS),
                    "iso": rnd.choice(ISOS),
                    "wb": rnd.choice(WB),
                    "flash": "Off" if i % 5 else "",
                },
                "author": "Alex Sample",
                "copyright": "© 2015 Alex Sample",
            })
            ids.append(pid)
        albums.append({"slug": slug, "title": title, "photos": ids,
                       "cover": ids[0], "download": slug != "after-dark"})
    data = {
        "owner": {"name": "Alex Sample",
                  "bio": "Landscape and travel photography"},
        "albums": albums,
        "photos": photos,
    }
    with open(os.path.join(OUT, "data.json"), "w") as f:
        json.dump(data, f, indent=1, ensure_ascii=False)
    print("%d photos in %d albums -> %s" % (len(photos), len(albums), OUT))


if __name__ == "__main__":
    main()
