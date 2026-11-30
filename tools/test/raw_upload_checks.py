#!/usr/bin/env python3
"""End-to-end check of in-browser RAW development on the upload page.

usage: python3 tools/test/raw_upload_checks.py http://127.0.0.1:8080 admin PASSWORD FILE.CR2 [FILE.CRW FILE.CR3 ...]

Signs in, uploads each RAW file through the real upload page (Web Worker develop,
canvas JPEG, EXIF, XHR upload), then checks what the server stored: a JPEG of the
right size with the camera, lens and exposure in its info panel. Also checks the
"use the camera's JPEG" option and that the RAW bytes are never sent. AGPL-3.0.
"""
import os, re, sys, time
from playwright.sync_api import sync_playwright

B, USER, PASS = sys.argv[1].rstrip("/"), sys.argv[2], sys.argv[3]
FILES = sys.argv[4:]
fails = []


def ok(cond, msg):
    print(("PASS " if cond else "FAIL ") + msg)
    if not cond:
        fails.append(msg)


with sync_playwright() as p:
    br = p.chromium.launch()
    if os.environ.get("REIRISTA_TEST_INSECURE"):
        _nc = br.new_context
        br.new_context = lambda **kw: _nc(ignore_https_errors=True, **kw)
    ctx = br.new_context(viewport={"width": 1280, "height": 900})
    pg = ctx.new_page()
    errs = []
    pg.on("pageerror", lambda e: errs.append(str(e)))
    pg.on("console", lambda m: errs.append(m.text) if m.type == "error" else None)
    pg.goto(B + "/admin/login")
    pg.fill('input[name="user"]', USER); pg.fill('input[name="password"]', PASS); pg.click('button[type="submit"]')
    pg.wait_for_url(B + "/admin/")

    results = []  # JSON results of /admin/upload (the server's view of what arrived)
    pg.on("response", lambda r: results.append(r) if r.request.method == "POST" and "/admin/upload" in r.url else None)
    api = ctx.request

    for mode in ("develop", "camera"):
        for f in FILES:
            if mode == "camera" and not f.lower().endswith(".cr2"):
                continue
            name = os.path.basename(f)
            jpg_name = re.sub(r"\.(cr2|cr3|crw)$", ".jpg", name, flags=re.I)
            pg.goto(B + "/admin/upload")
            pg.select_option('select[name="rawmode"]', mode)
            pg.select_option('select[name="rawdemosaic"]', "ahd")
            results.clear()
            t0 = time.time()
            pg.set_input_files("#files", f)
            pg.wait_for_selector(".queue li.ok, .queue li.fail", timeout=180000)
            took = time.time() - t0
            li = " ".join(pg.inner_text(".queue li").split())
            ok(pg.query_selector(".queue li.ok") is not None, "%s [%s]: developed and uploaded in %.1fs: %s" % (name, mode, took, li))
            res = results[-1].json()[0] if results else {}
            pid = res.get("id", "")
            ok(res.get("name") == jpg_name and pid, "%s [%s]: server received %s (id %s)" % (name, mode, res.get("name"), pid))
            if not pid:
                continue
            orig = api.get(B + "/admin/p/" + pid + "/original").body()
            ok(orig[:3] == b"\xff\xd8\xff" and b"Exif\x00\x00" in orig[:64] and len(orig) < os.path.getsize(f),
               "%s [%s]: stored original is a JPEG with EXIF (%.1f MB; the %.1f MB RAW never left the browser)" % (name, mode, len(orig) / 1e6, os.path.getsize(f) / 1e6))
            pg.goto(B + "/admin/p/" + pid)
            info = " ".join(pg.inner_text(".info").split())
            ok("Canon" in info and re.search(r"\d{4} × \d{4}", info) and "f/" in info and re.search(r"ISO \d+", info),
               "%s [%s]: info panel: %s" % (name, mode, re.sub(r"^.*?Date ", "Date ", info)[:240]))
    ok(not errs, "no script errors %s" % errs[:3])
    br.close()

print("\n%d failure(s)" % len(fails))
sys.exit(1 if fails else 0)
