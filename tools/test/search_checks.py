#!/usr/bin/env python3
"""Browser checks of search, filters, links and bulk edit on a seeded Reirista server.

usage: python3 tools/test/search_checks.py http://127.0.0.1:8080 admin PASSWORD [SHOT_DIR]

Run tools/seed_dev.py first. Can be re-run against the same server. AGPL-3.0.
"""
import os, re, sys
from playwright.sync_api import sync_playwright

B, USER, PASS = sys.argv[1].rstrip("/"), sys.argv[2], sys.argv[3]
SHOTS = sys.argv[4] if len(sys.argv) > 4 else None
HERE = os.path.dirname(os.path.abspath(__file__))
CONTRAST_JS = re.search(r'CONTRAST_JS = """(.*?)"""', open(os.path.join(HERE, "theme_checks.py")).read(), re.S).group(1).replace("\\\\", "\\")
fails = []


def ok(cond, msg):
    print(("PASS " if cond else "FAIL ") + str(msg))
    if not cond:
        fails.append(msg)


def tiles(q):
    return q.evaluate("document.querySelectorAll('.jgrid .jtile').length")


def shot(q, name):
    if SHOTS:
        q.screenshot(path=os.path.join(SHOTS, name + ".png"))


with sync_playwright() as p:
    br = p.chromium.launch()
    if os.environ.get("REIRISTA_TEST_INSECURE"):
        _nc = br.new_context
        br.new_context = lambda **kw: _nc(ignore_https_errors=True, **kw)
    ctx = br.new_context(viewport={"width": 1024, "height": 768})
    q = ctx.new_page()
    errs = []
    q.on("pageerror", lambda e: errs.append(str(e)))
    q.goto(B + "/admin/login")
    q.fill('input[name="user"]', USER); q.fill('input[name="password"]', PASS); q.click('button[type="submit"]')
    q.wait_for_url(B + "/admin/")
    state = ctx.storage_state()

    # ---- bulk edit with JS
    mark = "run%d" % os.getpid()
    q.click(".apphdr .findlink"); q.wait_for_selector(".find")
    ok(q.evaluate("document.activeElement.name") == "q", "owner: header search opens the form with the cursor in it")
    q.click(".jtile >> nth=0 >> .pick")
    q.click(".sel-all")
    n = tiles(q)
    ok(q.inner_text(".selbar .n") == "%d selected" % n, "owner: select all ticks the page (%d)" % n)
    q.click(".sel-clear")
    for i in (0, 2, 4):
        q.click(".jtile >> nth=%d >> .pick" % i)
    with q.expect_download() as d:
        q.click('.selbar button[value="download"]')
    ok(d.value.suggested_filename == "photos.zip", "owner: download selected photos as a zip")
    q.click('.selbar button[value="edit"]'); q.wait_for_selector(".bulk")
    ok("Edit 3 photos" in q.inner_text("h2"), "owner: bulk edit opens for 3 photos")
    ok(q.evaluate("Array.prototype.every.call(document.querySelectorAll('.bulk select'), function(s){return s.value === '';})"),
       "owner: bulk edit starts with no changes chosen (no album picked)")
    q.select_option('select[name="rating"]', "4"); q.fill('input[name="addtags"]', mark + ", Night sky")
    shot(q, "bulk-1024")
    q.click('.bulk button[type="submit"]'); q.wait_for_url(re.compile(r".*msg=edited.*"))
    ok("Changed 3 photos" in q.inner_text(".notice").replace("photo(s)", "photos"), "owner: bulk edit saves and returns")

    # ---- owner search
    q.fill('.find input[name="q"]', mark); q.press('.find input[name="q"]', "Enter"); q.wait_for_url(re.compile(r".*q=" + mark + ".*"))
    ok(q.url == B + "/admin/?q=" + mark, "search: empty fields stay out of the address (%s)" % q.url[len(B):])
    ok(tiles(q) == 3, "owner: the new tag finds 3 photos")
    q.click(".find-toggle")
    ok(q.is_visible('.filters select[name="tag"]'), "search: Filter button opens the filters")
    q.select_option('.filters select[name="rating"]', "5"); q.click('.find button[type="submit"]'); q.wait_for_url(re.compile(r".*rating=5.*"))
    ok(tiles(q) == 0 and "any photos matching" in q.inner_text(".main"), "search: no matches shows irista's message")
    ok(q.is_visible(".filters") and len(q.query_selector_all(".chip")) == 2, "search: active filters stay open and are listed")
    q.click(".chip >> nth=1"); q.wait_for_url(re.compile(r".*q=" + mark + "$"))
    ok(tiles(q) == 3, "search: removing one filter keeps the other")
    q.go_back(); q.go_back(); q.go_forward()
    ok(q.evaluate("document.querySelectorAll('.find [disabled]').length") == 0, "search: fields usable after Back")
    q.goto(B + "/admin/?q=" + mark)
    q.click(".jtile >> nth=0 >> .tlink"); q.wait_for_selector("#viewer")
    seen = 1
    while q.query_selector(".viewer-nav.next") and seen < 10:
        u = q.url; q.keyboard.press("ArrowRight"); q.wait_for_function("u => location.href !== u", arg=u); q.wait_for_timeout(100); seen += 1
    ok(seen == 3 and "q=" + mark in q.url, "owner: viewer steps through the 3 results only")
    # typing in the panel must not navigate or toggle it
    u = q.url
    q.click('.info input[name="title"]'); q.keyboard.type("hi i"); q.keyboard.press("ArrowLeft")
    ok(q.url == u and q.input_value('.info input[name="title"]').endswith("hi i") and not q.evaluate("document.querySelector('#viewer').className.indexOf('info-off') > -1"),
       "viewer: typing and arrow keys in a field don't move the viewer")
    q.keyboard.press("Escape"); q.wait_for_timeout(100)
    ok(q.query_selector("#viewer") is not None, "viewer: Esc in a field only leaves the field")
    q.keyboard.press("Escape"); q.wait_for_timeout(400)
    ok(q.query_selector("#viewer") is None and q.url == B + "/admin/?q=" + mark, "viewer: Esc again returns to the results")

    # ---- single photo: rating and tags
    q.goto(B + "/admin/?q=" + mark); href = q.get_attribute(".tlink", "href"); q.goto(B + href)
    q.select_option('.info select[name="rating"]', "2"); q.fill('.info input[name="tags"]', mark + ", solo"); q.click('.info .edit button')
    q.wait_for_url(re.compile(r".*msg=saved.*"))
    ok(q.input_value('.info input[name="tags"]') == mark + ", solo" and "q=" + mark in q.url, "owner: rating and tags save from the info panel, search kept")
    ok(q.evaluate("document.querySelectorAll('.info .code').length") == 5, "owner: published photo offers 5 links")

    # ---- visitors
    c = br.new_context(viewport={"width": 1440, "height": 900}, permissions=["clipboard-read", "clipboard-write"])
    v = c.new_page(); v.on("pageerror", lambda e: errs.append(str(e)))
    v.goto(B + "/"); v.click(".hdr-search"); v.wait_for_url(B + "/search")
    total = int(re.search(r"(\d+) photos", v.inner_text(".meta")).group(1))
    for _ in range(12):
        v.mouse.wheel(0, 4000); v.wait_for_timeout(200)
    ok(tiles(v) == total, "visitor: search lists every published photo, loading as you scroll (%d)" % total)
    v.goto(B + "/search"); v.click(".find-toggle")
    lens = v.evaluate("document.querySelector('select[name=lens] option:nth-child(2)').value")
    want = int(re.search(r"\((\d+)\)$", v.evaluate("document.querySelector('select[name=lens] option:nth-child(2)').text")).group(1))
    v.select_option('select[name="lens"]', lens); v.click('.find button[type="submit"]'); v.wait_for_url(re.compile(r".*lens=.*"))
    ok(("%d photo" % want) in v.inner_text(".meta"), "visitor: lens filter matches the count it advertised (%d)" % want)
    v.click(".jtile >> nth=0"); v.wait_for_selector("#viewer")
    code = v.input_value(".code >> nth=2 >> input")
    v.click(".code >> nth=2 >> .copy"); v.wait_for_timeout(200)
    ok(v.evaluate("navigator.clipboard.readText()") == code and "copied" in v.get_attribute(".code >> nth=2 >> .copy", "class"), "visitor: Copy copies the HTML code")
    ok(mark not in v.content(), "visitor: private tags are not shown")
    shot(v, "viewer-share")
    img = re.search(r'src="([^"]+)"', code).group(1); r = v.request.get(img.replace(re.match(r"https?://[^/]+", img).group(0), B))
    ok(r.status == 200 and r.headers["content-type"] == "image/jpeg", "visitor: the embedded image URL serves a JPEG")

    # ---- layout, contrast; bulk page and search, JS on/off
    bad = []
    for js in (True, False):
        for vn, w, h, touch in (("1024x768", 1024, 768, False), ("1440x900", 1440, 900, False), ("iphone5", 320, 568, True), ("landscape", 568, 320, True), ("ultrawide", 2560, 720, False)):
            for scheme in ("light", "dark"):
                c2 = br.new_context(viewport={"width": w, "height": h}, is_mobile=touch, has_touch=touch, java_script_enabled=js, storage_state=state, color_scheme=scheme)
                x = c2.new_page()
                x.goto(B + "/admin/?q=" + mark)
                if js:
                    x.evaluate("document.querySelectorAll('.pick input').forEach(function(b){b.checked=true;}); document.querySelector('.pick input').dispatchEvent(new Event('change',{bubbles:true}))")
                    x.wait_for_timeout(150)
                    fit = x.evaluate("""() => { var b = document.querySelector('.selbar').getBoundingClientRect(), o = [];
                      document.querySelectorAll('.selbar button, .selbar select, .selbar .n').forEach(function(e){ var r = e.getBoundingClientRect();
                        if (r.width && (r.left < -1 || r.right > innerWidth + 1 || r.bottom > b.bottom + 1 || r.top < b.top - 1)) o.push(e.title || e.className); }); return o; }""")
                    if fit: bad.append((vn, scheme, "selbar", fit))
                    if scheme == "light": shot(x, "selbar-" + vn)
                else:
                    x.check(".jtile >> nth=0 >> .pick input")
                x.evaluate("1")
                x.click('.selbar button[value="edit"]'); x.wait_for_selector(".bulk")
                over = x.evaluate("document.documentElement.scrollWidth > innerWidth + 1")
                con = x.evaluate(CONTRAST_JS)["bad"]
                if over or con: bad.append((vn, scheme, "bulk js=%s" % js, over, con[:3]))
                if js and vn in ("1024x768", "iphone5"): shot(x, "bulk-%s-%s" % (vn, scheme))
                if js and vn in ("1024x768", "iphone5"):
                    x.goto(B + "/search?q=canon&rating=1"); x.wait_for_timeout(400); shot(x, "search-%s-%s" % (vn, scheme))
                    x.goto(B + "/admin/?q=" + mark + "&rating=1"); x.wait_for_timeout(400); shot(x, "find-%s-%s" % (vn, scheme))
                c2.close()
    ok(not bad, "layout: selection bar fits, bulk edit has no overflow and AA contrast, 5 shapes x light/dark x JS on/off %s" % bad[:6])

    # ---- no JavaScript
    c3 = br.new_context(viewport={"width": 1024, "height": 768}, java_script_enabled=False, storage_state=state)
    x = c3.new_page()
    x.goto(B + "/search"); ok(x.is_visible(".filters"), "no-JS: filters are always open")
    x.select_option('select[name="rating"]', "1"); x.click('.find button[type="submit"]')
    ok("rating=1" in x.url and x.evaluate("document.querySelectorAll('.chip').length") == 1, "no-JS: search form works")
    x.goto(B + "/admin/?q=" + mark); x.check(".jtile >> nth=0 >> .pick input"); x.click('.selbar button[value="edit"]')
    x.check('input[value="shift"]'); x.fill('input[name="hours"]', "soon"); x.click('.bulk button[type="submit"]')
    ok(x.is_visible(".form-err") and x.input_value('input[name="hours"]') == "soon", "no-JS: a mistake explains itself and keeps the form")
    x.fill('input[name="hours"]', "1"); x.click('.bulk button[type="submit"]')
    ok("Changed 1 photo" in x.inner_text(".notice"), "no-JS: bulk edit saves")
    c3.close()
    ok(not errs, "no script errors %s" % errs[:3])
    br.close()

print("\n%d failure(s)" % len(fails))
sys.exit(1 if fails else 0)
