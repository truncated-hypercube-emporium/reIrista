#!/usr/bin/env python3
"""Extreme aspect-ratio checks against a running, seeded Reirista server.

usage: python3 tools/test/aspect_checks.py http://127.0.0.1:8080 admin PASSWORD [SHOT_DIR]

Viewports run from 9:21 portrait phones to 32:9 monitors, plus landscape phones and
short windows. For every page it checks: no horizontal scrolling; footer at the bottom
of the window on short pages; justified rows that are no taller than 80% of the screen;
the viewer and slideshow photo fully on screen and filling it; and that the library's
fixed bars leave most of a landscape phone screen for photos. AGPL-3.0.
"""
import os, re, sys
from playwright.sync_api import sync_playwright

B, USER, PASS = sys.argv[1].rstrip("/"), sys.argv[2], sys.argv[3]
SHOTS = sys.argv[4] if len(sys.argv) > 4 else None
VIEWS = [  # name, w, h, mobile
    ("portrait-9x21", 360, 840, True),
    ("portrait-iphone5", 320, 568, True),
    ("tall-window", 480, 1600, False),
    ("rotated-monitor", 1080, 1920, False),
    ("landscape-iphone5", 568, 320, True),
    ("landscape-iphone6", 667, 375, True),
    ("landscape-19.5x9", 844, 390, True),
    ("short-window", 1440, 500, False),
    ("ultrawide-21x9", 2560, 1080, False),
    ("superwide-32x9", 1920, 540, False),
]
fails = []


def ok(cond, msg):
    if not cond:
        fails.append(msg)
        print("FAIL " + msg)
    return cond


PAGE_JS = """() => {
  var vw = window.innerWidth, vh = window.innerHeight, d = document.documentElement, out = {};
  out.overflow = d.scrollWidth > vw + 1;
  var f = document.querySelector('.footer');
  if (f) {
    var fb = f.getBoundingClientRect().bottom + window.pageYOffset;
    out.footerGap = Math.round(Math.max(d.scrollHeight, vh) - fb);   // 0 = footer touches the bottom
  }
  out.badRows = 0; out.tallRows = 0; out.maxRowH = 0;
  document.querySelectorAll('.jrow').forEach(function(r){
    var hs = Array.prototype.map.call(r.querySelectorAll('.jtile .ratio'), function(x){return x.getBoundingClientRect().height;});
    if (!hs.length) return;
    var mx = Math.max.apply(null, hs); if (mx > out.maxRowH) out.maxRowH = Math.round(mx);
    if (mx - Math.min.apply(null, hs) > 1.5) out.badRows++;
    var rr = r.getBoundingClientRect(), last = r.lastElementChild.getBoundingClientRect();
    var full = !r.querySelector('.jspace') && !/jsingle-row/.test(r.className);
    if (full && Math.abs(last.right - rr.right) > 1.5) out.badRows++;
    if (mx > 0.8 * vh + 2) out.tallRows++;
  });
  var chrome = 0;
  ['.apphdr', '.tabbar', '.selbar'].forEach(function(s){ var e = document.querySelector(s);
    if (e && getComputedStyle(e).display !== 'none' && getComputedStyle(e).position === 'fixed') chrome += e.getBoundingClientRect().height; });
  out.chrome = chrome / vh;
  return out; }"""

FIT_JS = """(sel) => {
  var i = document.querySelector(sel); if (!i) return null;
  var r = i.getBoundingClientRect(), vw = window.innerWidth, vh = window.innerHeight;
  return {inside: r.top >= -1 && r.left >= -1 && r.bottom <= vh + 1 && r.right <= vw + 1,
          fill: Math.max(r.width / vw, r.height / vh), w: Math.round(r.width), h: Math.round(r.height)}; }"""


def login(br):
    ctx = br.new_context()
    pg = ctx.new_page()
    pg.goto(B + "/admin/login")
    pg.fill('input[name="user"]', USER)
    pg.fill('input[name="password"]', PASS)
    pg.click('button[type="submit"]')
    pg.wait_for_url(B + "/admin/")
    home = pg.goto(B + "/").text()
    # prefer the seeded album of full-size photos over albums made by other test runs
    album = "/a/ring-road-iceland/" if "/a/ring-road-iceland/" in home else re.search(r'href="(/a/[a-z0-9-]+/)"', home).group(1)
    pg.goto(B + album)
    photos = pg.eval_on_selector_all(".jtile", "es => es.map(e => e.getAttribute('href'))")
    state = ctx.storage_state()
    ctx.close()
    return state, album, photos


with sync_playwright() as p:
    br = p.chromium.launch()
    if os.environ.get("REIRISTA_TEST_INSECURE"):  # accept a local test certificate (Caddy's "localhost" CA)
        _new_context = br.new_context
        br.new_context = lambda **kw: _new_context(ignore_https_errors=True, **kw)
    state, album, photos = login(br)
    slug = album.split("/")[2]
    public = [("home", "/"), ("album", album), ("license", "/license"), ("search", "/search"), ("search-open", "/search?q=canon&rating=1&from=2001-01-01"), ("search-results", "/search?q=canon"), ("error", "/a/no-such-album/")]
    owner = [("library", "/admin/"), ("albums", "/admin/albums"), ("album-edit", "/admin/albums/" + slug),
             ("upload", "/admin/upload"), ("settings", "/admin/settings"), ("find", "/admin/?find=1"), ("find-open", "/admin/?q=canon&from=2001-01-01")]
    checked = 0
    for js in (True, False):
        for vname, w, h, mobile in VIEWS:
            for is_owner, pages in ((False, public), (True, owner)):
                ctx = br.new_context(viewport={"width": w, "height": h}, is_mobile=mobile, has_touch=mobile,
                                     java_script_enabled=js, storage_state=state if is_owner else None)
                pg = ctx.new_page()
                errs = []
                pg.on("pageerror", lambda e: errs.append(str(e)))
                for name, url in pages:
                    pg.goto(B + url)
                    pg.wait_for_timeout(250)
                    r = pg.evaluate(PAGE_JS)
                    tag = "%s %s %s" % (vname, "js" if js else "nojs", name)
                    checked += 1
                    ok(not r["overflow"], tag + ": horizontal overflow")
                    ok(not r["badRows"], tag + ": %d uneven or unfilled rows" % r["badRows"])
                    if "footerGap" in r:
                        ok(abs(r["footerGap"]) <= 1, tag + ": footer %dpx above the bottom" % r["footerGap"])
                    if js:  # without JS the server's 1024px layout is used, which cannot know the height
                        ok(not r["tallRows"], tag + ": %d rows taller than 80%% of the screen (max %dpx of %d)" % (r["tallRows"], r["maxRowH"], h))
                    ok(r["chrome"] <= 0.4, tag + ": fixed bars cover %d%% of the screen" % (r["chrome"] * 100))
                    if js and name == "library":  # selection bar: every control reachable
                        pg.click(".jtile >> nth=0 >> .pick")
                        pg.wait_for_timeout(100)
                        sb = pg.evaluate("""() => { var bar = document.querySelector('.selbar').getBoundingClientRect(), vis = 0, tot = 0;
                          document.querySelectorAll('.selbar .acts button, .selbar select').forEach(function(b){
                            if (getComputedStyle(b).display === 'none') return; tot++; var r = b.getBoundingClientRect();
                            if (r.top >= bar.top - 1 && r.bottom <= bar.bottom + 1 && r.left >= 0 && r.right <= window.innerWidth + 1) vis++; });
                          return [vis, tot]; }""")
                        ok(sb[0] == sb[1], tag + ": selection bar shows %d of %d controls" % (sb[0], sb[1]))
                        pg.click(".jtile >> nth=0 >> .pick")
                    ok(not errs, tag + ": script errors %s" % errs)
                    errs.clear()
                    if SHOTS and js:
                        pg.screenshot(path=os.path.join(SHOTS, "%s-%s.png" % (vname, name)))
                ctx.close()

            # viewer: standalone page (works without JS) and, with JS, the overlay too
            ctx = br.new_context(viewport={"width": w, "height": h}, is_mobile=mobile, has_touch=mobile, java_script_enabled=js)
            pg = ctx.new_page()
            for href in (photos[0], photos[2], photos[-1]):  # different shapes from the album
                pg.goto(B + href)
                pg.wait_for_timeout(350)
                f = pg.evaluate(FIT_JS, ".viewer-stage img")
                tag = "%s %s viewer %s" % (vname, "js" if js else "nojs", href.split("/")[-1])
                checked += 1
                ok(f["inside"], tag + ": photo not fully on screen (%dx%d)" % (f["w"], f["h"]))
                ok(f["fill"] >= 0.5, tag + ": photo too small, fills %d%%" % (f["fill"] * 100))
                for b in pg.query_selector_all(".viewer-nav"):
                    bb = b.bounding_box()
                    ok(bb and bb["y"] >= 0 and bb["y"] + bb["height"] <= h, tag + ": prev/next button off screen")
                if SHOTS and js and href == photos[2]:
                    pg.screenshot(path=os.path.join(SHOTS, "%s-viewer.png" % vname))
            if js:
                pg.goto(B + album)
                pg.click(".slideshow") if pg.is_visible(".slideshow") else pg.evaluate("document.querySelector('.slideshow').click()")
                pg.wait_for_timeout(3900)
                f = pg.evaluate(FIT_JS, ".show-slide.on img")
                tag = "%s slideshow" % vname
                checked += 1
                if ok(f is not None, tag + ": no photo showing"):
                    ok(f["inside"] and f["fill"] >= 0.6, tag + ": photo %dx%d, fills %d%%" % (f["w"], f["h"], f["fill"] * 100))
                if SHOTS:
                    pg.screenshot(path=os.path.join(SHOTS, "%s-slideshow.png" % vname))
            ctx.close()
    br.close()

print("%d page/viewport checks, %d failure(s)" % (checked, len(fails)))
sys.exit(1 if fails else 0)
