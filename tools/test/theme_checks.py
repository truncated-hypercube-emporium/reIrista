#!/usr/bin/env python3
"""Light/dark theme checks against a running, seeded Reirista server.

usage: python3 tools/test/theme_checks.py http://127.0.0.1:8080 admin PASSWORD [SHOT_DIR]

1. With the system set to light and to dark, and the visitor choice Auto / Light / Dark,
   every page uses the expected theme (Auto follows the system).
2. In both themes, every visible piece of text meets WCAG AA contrast against the colour
   actually behind it (4.5:1, or 3:1 for large text).
3. The theme links work without JavaScript and return to the same page. AGPL-3.0.
"""
import os, re, sys
from playwright.sync_api import sync_playwright

B, USER, PASS = sys.argv[1].rstrip("/"), sys.argv[2], sys.argv[3]
SHOTS = sys.argv[4] if len(sys.argv) > 4 else None
fails = []


def ok(cond, msg):
    print(("PASS " if cond else "FAIL ") + msg)
    if not cond:
        fails.append(msg)


# Text contrast against the nearest opaque background behind each element (alpha-blended
# up the tree). Elements over photos are skipped: their background is the image.
CONTRAST_JS = """() => {
  function rgba(s) { var m = s.match(/rgba?\\(([^)]+)\\)/); if (!m) return [0,0,0,0];
    var p = m[1].split(',').map(parseFloat); return [p[0], p[1], p[2], p.length > 3 ? p[3] : 1]; }
  function lum(c) { var a = c.slice(0,3).map(function(v){ v /= 255; return v <= .03928 ? v/12.92 : Math.pow((v+.055)/1.055, 2.4); });
    return .2126*a[0] + .7152*a[1] + .0722*a[2]; }
  function blend(top, bot) { var a = top[3]; return [top[0]*a + bot[0]*(1-a), top[1]*a + bot[1]*(1-a), top[2]*a + bot[2]*(1-a), 1]; }
  function bgOf(el) {
    var layers = [];
    for (var e = el; e && e.nodeType === 1; e = e.parentElement) {
      var cs = getComputedStyle(e);
      if (cs.backgroundImage && cs.backgroundImage !== 'none' && !/gradient/.test(cs.backgroundImage)) return null; // over a photo
      if (e.tagName === 'IMG') return null;
      var c = rgba(cs.backgroundColor); if (c[3] > 0) { layers.push(c); if (c[3] >= 1) break; }
    }
    var root = rgba(getComputedStyle(document.documentElement).backgroundColor);
    var base = root[3] > 0 ? root : [255,255,255,1];
    for (var i = layers.length - 1; i >= 0; i--) base = blend(layers[i], base);
    return base;
  }
  function overPhoto(el) { // text drawn on top of a photo tile or the viewer's image
    for (var e = el; e && e.nodeType === 1; e = e.parentElement) {
      if (e.classList && (e.classList.contains('ratio') || e.classList.contains('viewer-stage') || e.classList.contains('show-slide'))) return true;
    }
    return false;
  }
  var bad = [], n = 0, seen = new Set();
  var walker = document.createTreeWalker(document.body, NodeFilter.SHOW_TEXT);
  while (walker.nextNode()) {
    var t = walker.currentNode, el = t.parentElement;
    if (!t.nodeValue.trim() || !el || seen.has(el)) continue;
    seen.add(el);
    var cs = getComputedStyle(el), r = el.getBoundingClientRect();
    if (cs.visibility === 'hidden' || cs.display === 'none' || r.width < 1 || r.height < 1 || parseFloat(cs.opacity) === 0) continue;
    if (el.closest('.sr, noscript, script, svg, option, select, [aria-hidden="true"]')) continue; // decorative or not shown
    if (overPhoto(el)) continue;
    var bg = bgOf(el); if (!bg) continue;
    var fg = rgba(cs.color); var op = 1;
    for (var e = el; e && e.nodeType === 1; e = e.parentElement) op *= parseFloat(getComputedStyle(e).opacity);
    fg = blend([fg[0], fg[1], fg[2], fg[3] * op], bg);
    var L1 = lum(fg), L2 = lum(bg), ratio = (Math.max(L1, L2) + .05) / (Math.min(L1, L2) + .05);
    var size = parseFloat(cs.fontSize), large = size >= 24 || (size >= 18.66 && parseInt(cs.fontWeight, 10) >= 600);
    n++;
    if (ratio < (large ? 3 : 4.5)) bad.push(t.nodeValue.trim().slice(0, 28) + ' ' + ratio.toFixed(2) + ' (' + cs.color + ' on rgb(' + bg.slice(0,3).map(Math.round).join(',') + '))');
  }
  return {n: n, bad: bad};
}"""
THEME_JS = """() => { var c = getComputedStyle(document.body).backgroundColor.match(/\\d+/g).map(Number);
  return (c[0] + c[1] + c[2]) / 3 < 60 ? 'dark' : 'light'; }"""


with sync_playwright() as p:
    br = p.chromium.launch()
    if os.environ.get("REIRISTA_TEST_INSECURE"):  # accept a local test certificate (Caddy's "localhost" CA)
        _new_context = br.new_context
        br.new_context = lambda **kw: _new_context(ignore_https_errors=True, **kw)
    ctx = br.new_context()
    pg = ctx.new_page()
    pg.goto(B + "/admin/login")
    pg.fill('input[name="user"]', USER); pg.fill('input[name="password"]', PASS); pg.click('button[type="submit"]')
    pg.wait_for_url(B + "/admin/")
    album = "/a/ring-road-iceland/"
    pg.goto(B + album)
    photo = pg.eval_on_selector(".jtile", "e => e.getAttribute('href')")
    state = ctx.storage_state()
    ctx.close()
    public = [("home", "/"), ("album", album), ("photo", photo), ("license", "/license"), ("search", "/search"), ("search-open", "/search?q=canon&rating=1&from=2001-01-01"), ("search-results", "/search?q=canon"), ("error", "/a/missing/")]
    owner = [("library", "/admin/"), ("albums", "/admin/albums"), ("album-edit", "/admin/albums/ring-road-iceland"),
             ("upload", "/admin/upload"), ("settings", "/admin/settings"), ("find", "/admin/?find=1"), ("find-open", "/admin/?q=canon&from=2001-01-01"), ("owner-photo", "/admin/")]

    # 1. theme selection matrix
    wrong = []
    for scheme in ("light", "dark"):
        for choice in ("auto", "light", "dark"):
            expect = scheme if choice == "auto" else choice
            c = br.new_context(color_scheme=scheme, storage_state=state)
            q = c.new_page()
            q.goto(B + "/theme/%s?back=/" % choice)
            for name, url in public + owner[:-1]:
                q.goto(B + url)
                got = q.evaluate(THEME_JS)
                if got != expect:
                    wrong.append("%s/%s %s: %s" % (scheme, choice, name, got))
            c.close()
    ok(not wrong, "theme matrix: system light/dark x Auto/Light/Dark on %d pages %s" % (len(public) + len(owner) - 1, wrong[:5]))

    # 2. contrast
    for scheme in ("dark", "light"):
        problems, total = [], 0
        for w, h, mobile in ((1024, 768, False), (320, 568, True)):
            for js in (True, False):
                c = br.new_context(color_scheme=scheme, viewport={"width": w, "height": h}, is_mobile=mobile,
                                   has_touch=mobile, java_script_enabled=js, storage_state=state)
                q = c.new_page()
                for name, url in public + owner:
                    q.goto(B + url)
                    if name == "owner-photo":
                        href = q.eval_on_selector(".tlink", "e => e.getAttribute('href')")
                        q.goto(B + href)
                    if name == "library" and js:
                        q.click(".jtile >> nth=0 >> .pick")  # show the selection bar too
                    q.wait_for_timeout(150)
                    r = q.evaluate(CONTRAST_JS)
                    total += r["n"]
                    for b in r["bad"]:
                        problems.append("%dx%d %s %s: %s" % (w, h, "js" if js else "nojs", name, b))
                    if SHOTS and js and w == 1024 and scheme == "dark":
                        q.screenshot(path=os.path.join(SHOTS, "dark-%s.png" % name))
                    if SHOTS and js and w == 320 and scheme == "dark" and name in ("home", "album", "library", "photo"):
                        q.screenshot(path=os.path.join(SHOTS, "dark-phone-%s.png" % name))
                c.close()
        uniq = sorted(set(re.sub(r"^\S+ \S+ ", "", x) for x in problems))
        ok(not problems, "%s contrast: %d text elements checked, %d below WCAG AA %s" % (scheme, total, len(problems), uniq[:8]))

    # slideshow and viewer overlay in dark mode
    c = br.new_context(color_scheme="dark", viewport={"width": 1440, "height": 900})
    q = c.new_page(); errs = []; q.on("pageerror", lambda e: errs.append(str(e)))
    q.goto(B + album); q.click(".jtile >> nth=1"); q.wait_for_selector("#viewer"); q.wait_for_timeout(300)
    r = q.evaluate(CONTRAST_JS)
    ok(not r["bad"], "dark viewer overlay contrast %s" % r["bad"][:4])
    if SHOTS: q.screenshot(path=os.path.join(SHOTS, "dark-viewer-overlay.png"))
    q.keyboard.press("Escape"); q.click(".slideshow"); q.wait_for_timeout(500)
    if SHOTS: q.screenshot(path=os.path.join(SHOTS, "dark-slideshow.png"))
    ok(not errs, "dark: no script errors %s" % errs)
    c.close()

    # 3. no-JS theme links return to the page
    c = br.new_context(color_scheme="light", java_script_enabled=False)
    q = c.new_page()
    q.goto(B + album + "?page=1")
    q.click('.theme-pick a:has-text("Dark")')
    ok(q.url == B + album + "?page=1" and q.evaluate(THEME_JS) == "dark", "no-JS: footer Dark link switches theme and returns to the page")
    ok(q.get_attribute('.theme-pick a.on', 'aria-current') == "true" and q.inner_text('.theme-pick a.on') == "Dark", "footer marks the current choice")
    q.click('.theme-pick a:has-text("Auto")')
    ok(q.evaluate(THEME_JS) == "light", "Auto returns to following the system (light here)")
    c.close()
    br.close()

print("\n%d failure(s)" % len(fails))
sys.exit(1 if fails else 0)
