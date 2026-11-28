import sys, json
from playwright.sync_api import sync_playwright
B = "http://127.0.0.1:8765/"
SHOTS = sys.argv[1] if len(sys.argv) > 1 else "dist/shots"
import os; os.makedirs(SHOTS, exist_ok=True)
PAGES = [("home", "index.html"), ("album", "a/ring-road/index.html"), ("photo", "a/ring-road/p003.html"),
         ("library", "admin/index.html"), ("albums", "admin/albums.html"), ("upload", "admin/upload.html")]
VIEWS = [("1024x768", 1024, 768, False), ("1440x900", 1440, 900, False), ("iphone5", 320, 568, True), ("ipad", 768, 1024, True)]
GRID_JS = """() => {
  var out = {overflow: document.documentElement.scrollWidth > window.innerWidth, rows: 0, badRows: 0, maxDiff: 0};
  document.querySelectorAll('.jrow').forEach(function(r){
    var hs = Array.prototype.map.call(r.querySelectorAll('.jtile .ratio'), function(x){return x.getBoundingClientRect().height;});
    if (!hs.length) return; out.rows++;
    var d = Math.max.apply(null, hs) - Math.min.apply(null, hs); if (d > out.maxDiff) out.maxDiff = d; if (d > 1.5) out.badRows++;
    var rr = r.getBoundingClientRect(), last = r.lastElementChild.getBoundingClientRect();
    if (last.right > rr.right + 1) out.badRows++;
    var full = !r.querySelector('.jspace') && !/jsingle-row/.test(r.className) && r.children.length > 1;
    if (full && Math.abs(last.right - rr.right) > 1.5) { out.badRows++; out.unfilled = (out.unfilled||0) + 1; }
    if (r.children.length === 1 && !/jsingle-row/.test(r.className) && Math.abs(r.children[0].getBoundingClientRect().width - rr.width) > 1.5) { out.badRows++; out.unfilled = (out.unfilled||0) + 1; }
  });
  return out; }"""
res = []
with sync_playwright() as p:
    br = p.chromium.launch()
    for js in (True, False):
        for vname, w, h, touch in VIEWS:
            ctx = br.new_context(viewport={"width": w, "height": h}, has_touch=touch, is_mobile=touch,
                                 java_script_enabled=js, device_scale_factor=1)
            pg = ctx.new_page()
            errs = []
            pg.on("pageerror", lambda e: errs.append(str(e)))
            pg.on("console", lambda m: errs.append(m.text) if m.type == "error" else None)
            for name, url in PAGES:
                pg.goto(B + url); pg.wait_for_timeout(350)
                g = pg.evaluate(GRID_JS)
                res.append({"js": js, "view": vname, "page": name, **g, "errors": errs[:]})
                errs.clear()
                if name in ("album", "photo", "library", "home") or vname == "1024x768":
                    pg.screenshot(path="%s/%s-%s-%s.png" % (SHOTS, name, vname, "js" if js else "nojs"), full_page=(name != "photo"))
            ctx.close()
    br.close()
bad = [r for r in res if r["overflow"] or r["badRows"] or r["errors"]]
print("checked %d page/view combos; problems: %d" % (len(res), len(bad)))
for r in bad: print(json.dumps(r))
# parity: server rows (no JS) vs browser rows (JS) at 1024
with sync_playwright() as p:
    br = p.chromium.launch()
    sig = "() => Array.prototype.map.call(document.querySelectorAll('.jrow'), function(r){return r.querySelectorAll('.jtile').length;}).join(',')"
    for name, url in PAGES:
        out = []
        for js in (False, True):
            ctx = br.new_context(viewport={"width": 1024, "height": 768}, java_script_enabled=js); pg = ctx.new_page()
            pg.goto(B + url); pg.wait_for_timeout(300); out.append(pg.evaluate(sig)); ctx.close()
        print("parity %-8s %s" % (name, "same" if out[0] == out[1] else "DIFF %s vs %s" % tuple(out)))
    br.close()
print("max row height spread px:", max(r["maxDiff"] for r in res))
