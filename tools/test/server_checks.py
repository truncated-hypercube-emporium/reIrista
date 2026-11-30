#!/usr/bin/env python3
"""Browser checks against a running, seeded Reirista server.

usage: python3 tools/test/server_checks.py http://127.0.0.1:8080 admin PASSWORD [SHOT_DIR]

Run tools/seed_dev.py first. Checks layout on every page at 2014-era viewports with
JS on and off, then drives the owner flows: sign-in, selection, add to album
(with and without JS), XHR upload, confirmed delete, album paging. AGPL-3.0.
"""
import os, re, subprocess, sys, tempfile
from playwright.sync_api import sync_playwright

B, USER, PASS = sys.argv[1].rstrip("/"), sys.argv[2], sys.argv[3]
SHOTS = sys.argv[4] if len(sys.argv) > 4 else None
VIEWS = [("1024x768", 1024, 768, False), ("1440x900", 1440, 900, False), ("iphone5", 320, 568, True), ("ipad", 768, 1024, True)]
fails = []


def ok(cond, msg):
    print(("PASS " if cond else "FAIL ") + msg)
    if not cond:
        fails.append(msg)


GRID_JS = """() => {
  var out = {overflow: document.documentElement.scrollWidth > window.innerWidth + 1, bad: 0};
  document.querySelectorAll('.jrow').forEach(function(r){
    var hs = Array.prototype.map.call(r.querySelectorAll('.jtile .ratio'), function(x){return x.getBoundingClientRect().height;});
    if (!hs.length) return;
    if (Math.max.apply(null, hs) - Math.min.apply(null, hs) > 1.5) out.bad++;
    var rr = r.getBoundingClientRect(), last = r.lastElementChild.getBoundingClientRect();
    var full = !r.querySelector('.jspace') && !/jsingle-row/.test(r.className);
    if (full && Math.abs(last.right - rr.right) > 1.5) out.bad++;
  });
  return out; }"""
SIG = "() => Array.prototype.map.call(document.querySelectorAll('.jrow'), function(r){return r.querySelectorAll('.jtile').length;}).join(',')"


def login(ctx):
    pg = ctx.new_page()
    pg.goto(B + "/admin/login")
    pg.fill('input[name="user"]', USER)
    pg.fill('input[name="password"]', PASS)
    pg.click('button[type="submit"]')
    pg.wait_for_url(B + "/admin/")
    return pg


with sync_playwright() as p:
    br = p.chromium.launch()
    if os.environ.get("REIRISTA_TEST_INSECURE"):  # accept a local test certificate (Caddy's "localhost" CA)
        _new_context = br.new_context
        br.new_context = lambda **kw: _new_context(ignore_https_errors=True, **kw)

    # ---- discover URLs
    ctx = br.new_context()
    pg = login(ctx)
    home_html = pg.goto(B + "/").text()
    album = re.search(r'href="(/a/[a-z0-9-]+/)"', home_html).group(1)
    pg.goto(B + album)
    photo = pg.eval_on_selector(".jtile", "e => e.getAttribute('href')")
    slug = album.split("/")[2]
    public_pages = [("home", "/"), ("album", album), ("photo", photo), ("license", "/license"), ("search", "/search"), ("search-open", "/search?q=canon&rating=1&from=2001-01-01"), ("search-results", "/search?q=canon")]
    owner_pages = [("library", "/admin/"), ("albums", "/admin/albums"), ("album-edit", "/admin/albums/" + slug),
                   ("upload", "/admin/upload"), ("settings", "/admin/settings"), ("find", "/admin/?find=1"), ("find-open", "/admin/?q=canon&from=2001-01-01")]
    state = ctx.storage_state()
    ctx.close()

    # ---- layout at every viewport, JS on/off
    problems = 0
    for js in (True, False):
        for vname, w, h, touch in VIEWS:
            for owner in (False, True):
                c = br.new_context(viewport={"width": w, "height": h}, is_mobile=touch, has_touch=touch,
                                   java_script_enabled=js, storage_state=state if owner else None)
                pgx = c.new_page()
                errs = []
                pgx.on("pageerror", lambda e: errs.append(str(e)))
                for name, url in (owner_pages if owner else public_pages):
                    r = pgx.goto(B + url)
                    pgx.wait_for_timeout(250)
                    g = pgx.evaluate(GRID_JS)
                    if r.status != 200 or g["overflow"] or g["bad"] or errs:
                        problems += 1
                        print("  problem:", vname, "js" if js else "nojs", name, r.status, g, errs)
                    errs.clear()
                    if SHOTS and js and vname in ("1024x768", "iphone5"):
                        pgx.screenshot(path=os.path.join(SHOTS, "srv-%s-%s.png" % (name, vname)))
                c.close()
    ok(problems == 0, "layout: %d pages x 4 viewports x JS on/off, no overflow or uneven rows" % (len(public_pages) + len(owner_pages)))

    # ---- server rows == browser rows at 1024
    diffs = []
    for name, url in public_pages[:2] + owner_pages[:3]:
        sigs = []
        for js in (False, True):
            c = br.new_context(viewport={"width": 1024, "height": 768}, java_script_enabled=js, storage_state=state)
            q = c.new_page(); q.goto(B + url); q.wait_for_timeout(250); sigs.append(q.evaluate(SIG)); c.close()
        if sigs[0] != sigs[1]:
            diffs.append(name)
    ok(not diffs, "server layout matches browser layout at 1024px %s" % (diffs or ""))

    # ---- public: viewer overlay and slideshow
    c = br.new_context(viewport={"width": 1440, "height": 900})
    q = c.new_page(); errs = []; q.on("pageerror", lambda e: errs.append(str(e)))
    q.goto(B + album); q.click(".jtile >> nth=1"); q.wait_for_selector("#viewer")
    ok("/a/" in q.url and q.url != B + album, "public: tile opens viewer overlay with its own URL")
    q.keyboard.press("ArrowRight"); q.wait_for_timeout(300); q.keyboard.press("Escape"); q.wait_for_timeout(300)
    ok(q.query_selector("#viewer") is None and q.url == B + album, "public: arrows and Esc work, URL restored")
    q.click(".slideshow"); q.wait_for_timeout(3800)
    ok(q.evaluate("!!document.querySelector('.show .show-a.on, .show .show-b.on')"), "public: slideshow reaches the first photo")
    q.keyboard.press("Escape")
    r = q.goto(B + "/media/t/" + "a" * 12 + ".jpg")
    ok(r.status == 404, "public: unknown media 404s")
    ok(not errs, "public: no script errors %s" % (errs or ""))
    c.close()

    # ---- owner flows with JS
    c = br.new_context(viewport={"width": 1024, "height": 768}, storage_state=state)
    q = c.new_page(); errs = []; q.on("pageerror", lambda e: errs.append(str(e)))
    q.on("dialog", lambda d: d.accept())
    q.goto(B + "/admin/albums")
    title = "Everything %d" % os.getpid()
    q.fill('input[name="title"]', title); q.click('form.inline-form button')
    q.wait_for_url(re.compile(r".*/admin/albums/everything-.*"))
    ev = q.url.split("/admin/albums/")[1].split("?")[0]
    ok("Album created" in q.inner_text(".notice"), "owner: create album shows notice")
    q.goto(B + "/admin/")
    n_tiles = q.evaluate("document.querySelectorAll('.jtile').length")
    q.click(".jtile >> nth=0 >> .pick"); q.click(".jtile >> nth=3 >> .pick")
    ok(q.inner_text(".selbar .n") == "2 selected", "owner: ticking two photos shows '2 selected'")
    q.click(".jtile >> nth=5 >> .tlink"); q.wait_for_timeout(150)
    ok(q.inner_text(".selbar .n") == "3 selected" and q.query_selector("#viewer") is None, "owner: clicking a photo while selecting adds it")
    q.select_option('.selbar select', ev)
    q.click('.selbar button[value="add"]'); q.wait_for_url(re.compile(".*/admin/albums/" + ev + ".*"))
    ok(q.evaluate("document.querySelectorAll('.jtile').length") == 3, "owner: Add to album puts 3 photos in the album")
    # select all remaining photos and add, to build a 50+ photo album for paging
    q.goto(B + "/admin/")
    q.evaluate("document.querySelectorAll('.pick input').forEach(function(b){b.checked=true;}); document.querySelector('.pick input').dispatchEvent(new Event('change', {bubbles: true}))")
    q.select_option('.selbar select', ev); q.click('.selbar button[value="add"]')
    q.wait_for_url(re.compile(".*/admin/albums/" + ev + ".*"))
    # upload 6 new photos through the XHR uploader
    tmp = tempfile.mkdtemp()
    files = []
    for i in range(6):
        f = os.path.join(tmp, "UP_%02d.JPG" % i)
        subprocess.run(["convert", "-size", "%dx%d" % (900 + i * 40, 600), "gradient:#%02x6688-#223344" % (i * 30), f], check=True)
        files.append(f)
    q.goto(B + "/admin/upload")
    q.select_option('select[name="album"]', ev)
    q.set_input_files("#files", files)
    q.wait_for_selector(".queue-done", timeout=60000)
    ok(q.evaluate("document.querySelectorAll('.queue li.ok').length") == 6, "owner: XHR upload finishes 6 files with progress rows")
    q.goto(B + "/a/" + ev + "/")
    total = int(re.search(r"(\d+) photos", q.inner_text(".meta")).group(1))
    first = q.evaluate("document.querySelectorAll('.jtile').length")
    for _ in range(12):
        q.mouse.wheel(0, 4000); q.wait_for_timeout(250)
    after = q.evaluate("document.querySelectorAll('.jtile').length")
    ok(first == 50 and after == total and total > 50, "public: album pages 50 at a time and loads the rest on scroll (%d -> %d of %d)" % (first, after, total))
    g = q.evaluate(GRID_JS)
    ok(not g["bad"], "public: rows stay justified after appending a page")
    # delete one upload with confirm
    q.goto(B + "/admin/")
    q.click(".jtile >> nth=0 >> .pick")
    q.click('.selbar button[value="delete"]'); q.wait_for_url(re.compile(r".*msg=deleted.*"))
    ok("Deleted 1 photo" in q.inner_text(".notice"), "owner: delete asks to confirm, then deletes")
    ok(not errs, "owner: no script errors %s" % (errs or ""))
    c.close()

    # ---- owner flows without JS
    c = br.new_context(viewport={"width": 1024, "height": 768}, storage_state=state, java_script_enabled=False)
    q = c.new_page()
    q.goto(B + "/admin/albums/" + ev)
    before = q.evaluate("document.querySelectorAll('.jtile').length")
    q.check(".jtile >> nth=0 >> .pick input")
    q.click('.selbar button[value="remove"]')
    ok("Removed 1 photo" in q.inner_text(".notice") and q.evaluate("document.querySelectorAll('.jtile').length") == before - 1,
       "no-JS: tick a photo and Remove from album")
    q.goto(B + "/admin/")
    q.check(".jtile >> nth=0 >> .pick input")
    q.click('.selbar button[value="delete"]')
    ok("cannot be undone" in q.content(), "no-JS: delete shows a confirmation page")
    q.click('button.danger-fill')
    ok("Deleted 1 photo" in q.inner_text(".notice"), "no-JS: confirming deletes")
    q.goto(B + "/admin/upload")
    q.set_input_files("#files", files[:2])
    q.click('form.drop button[type="submit"]')
    ok("msg=uploaded" in q.url, "no-JS: plain form upload works (duplicates are skipped)")
    c.close()

    # ---- signed-out and login errors
    c = br.new_context()
    q = c.new_page()
    q.goto(B + "/admin/albums")
    ok("/admin/login" in q.url, "signed out: owner pages redirect to sign-in")
    q.fill('input[name="user"]', USER); q.fill('input[name="password"]', "wrong-password"); q.click('button[type="submit"]')
    ok("don't match" in q.content(), "sign-in: wrong password shows an error")
    c.close()
    br.close()

print("\n%d failure(s)" % len(fails))
sys.exit(1 if fails else 0)
