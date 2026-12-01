#!/usr/bin/env python3
"""Export a read-only static copy of the public gallery (for GitHub Pages).

usage: python3 tools/static_export.py REIRISTA_BINARY PHOTO_DIR OUT_DIR \
           --base /reIrista --origin https://USER.github.io --owner NAME --album TITLE [--source-url URL]

Runs the real server on a private port with a temporary data folder, uploads the
photos into one album, then saves the public pages. Things that need a server
(sign-in, search, theme cookie, downloads) are removed from the pages. AGPL-3.0.
"""
import argparse, hashlib, http.cookiejar, json, os, re, secrets, shutil, subprocess, sys, tempfile, time
import urllib.error, urllib.parse, urllib.request, uuid

ap = argparse.ArgumentParser()
ap.add_argument("binary"); ap.add_argument("photos"); ap.add_argument("out")
ap.add_argument("--base", default=""); ap.add_argument("--origin", default="")
ap.add_argument("--owner", required=True); ap.add_argument("--album", required=True)
ap.add_argument("--bio", default=""); ap.add_argument("--source-url", default="")
ap.add_argument("--originals", action="store_true",
                help="viewer, slideshow and downloads use the uploaded files byte for byte, EXIF included")
ap.add_argument("--port", type=int, default=18080)
a = ap.parse_args()
BASE = a.base.rstrip("/")
ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
URL = "http://127.0.0.1:%d" % a.port
work = tempfile.mkdtemp()
password = secrets.token_hex(16)
envfile = os.path.join(work, "env")
with open(envfile, "w") as f:
    f.write("REIRISTA_BASE_URL=%s\nREIRISTA_ADMIN_USER=admin\nREIRISTA_ADMIN_PASSWORD=%s\nREIRISTA_BIND=127.0.0.1\n"
            "REIRISTA_PORT=%d\nREIRISTA_DATA_DIR=%s\nREIRISTA_SOURCE_URL=%s\n"
            % (URL, password, a.port, os.path.join(work, "data"), a.source_url))
env = dict(os.environ, REIRISTA_ENV_FILE=envfile)
srv = subprocess.Popen([os.path.abspath(a.binary)], env=env, cwd=work, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
op = urllib.request.build_opener(urllib.request.HTTPCookieProcessor(http.cookiejar.CookieJar()))
anon = urllib.request.build_opener()


def post(path, fields):
    return op.open(urllib.request.Request(URL + path, data=urllib.parse.urlencode(fields).encode()))


def upload(token, album, p):
    b = uuid.uuid4().hex
    name = re.sub(r'["\r\n]', "_", os.path.basename(p))
    body = "".join('--%s\r\nContent-Disposition: form-data; name="%s"\r\n\r\n%s\r\n' % (b, k, v) for k, v in (("csrf", token), ("album", album)))
    body = (body + '--%s\r\nContent-Disposition: form-data; name="files"; filename="%s"\r\nContent-Type: image/jpeg\r\n\r\n' % (b, name)).encode()
    with open(p, "rb") as f:
        body += f.read()
    body += ("\r\n--%s--\r\n" % b).encode()
    return json.load(op.open(urllib.request.Request(URL + "/admin/upload", data=body, headers={
        "Content-Type": "multipart/form-data; boundary=" + b, "X-Requested-With": "XMLHttpRequest"})))


def get(path):
    return anon.open(URL + path).read()


ids = {}
source = {}  # server photo id -> uploaded file


def rewrite(page):
    s = page.decode("utf-8", "replace")  # some EXIF text is not valid UTF-8
    s = re.sub(r'<a class="hdr-search".*?</a>', "", s, flags=re.S)
    s = re.sub(r'<span class="theme-pick">.*?</span><span class="slash">/</span>', "", s, flags=re.S)
    s = re.sub(r'<a href="/admin/">Sign in</a><span class="slash">/</span>', "", s)
    # Camera strings can carry bytes after their terminator: show only the part before it.
    s = re.sub(r'(<p class="val">)([^<\ufffd]*)\ufffd[^<]*', lambda m: m.group(1) + (m.group(2) if len(m.group(2)) > 8 else "–"), s)
    if a.originals:
        s = re.sub(r'(<a class="tool" href=")/a/[^"/]+/([^"/]+)/original"', r'\1/media/l/\2.jpg" download', s)
    s = re.sub(r'<a class="(?:tool|act)" href="/a/[^"]+/(?:original|download\.zip)".*?</a>', "", s, flags=re.S)
    s = re.sub(r'\?page=(\d+)', r'page-\1.html', s)                          # /a/x/?page=2 -> /a/x/page-2.html
    s = re.sub(r'(href="/a/[^"/]+/)([A-Za-z0-9_-]+)(?=")', r'\1\2.html', s)   # photo pages
    s = s.replace(".html.html", ".html")
    s = s.replace('content="%s/' % URL, 'content="%s%s/' % (a.origin, BASE))  # Open Graph
    s = re.sub(r'((?:href|src|data-src|data-preload)=")/(?!/)', r'\1%s/' % BASE, s)
    s = re.sub(r'url\((["\']?)/(?!/)', r'url(\1%s/' % BASE, s)
    s = s.replace('"src":"/media/', '"src":"%s/media/' % BASE)
    s = s.replace("url(&#34;/media/", "url(&#34;%s/media/" % BASE)
    if ids:
        s = re.sub("|".join(map(re.escape, ids)), lambda m: ids[m.group(0)], s)
    return s


def save(path, data):
    full = os.path.join(a.out, path)
    os.makedirs(os.path.dirname(full), exist_ok=True)
    with open(full, "wb") as f:
        f.write(data.encode("utf-8") if isinstance(data, str) else data)


try:
    for _ in range(100):
        try:
            get("/healthz"); break
        except OSError:
            if srv.poll() is not None:
                sys.exit("server exited with %s" % srv.returncode)
            time.sleep(0.1)
    post("/admin/login", {"user": "admin", "password": password, "next": "/admin/"})
    token = re.search(r'name="csrf" value="([0-9a-f]+)"', op.open(URL + "/admin/settings").read().decode()).group(1)
    post("/admin/settings", {"csrf": token, "owner": a.owner, "bio": a.bio, "visitors": "1"})  # embeds/tags off
    post("/admin/albums", {"csrf": token, "title": a.album})
    slug = re.sub(r"[^a-z0-9]+", "-", a.album.lower()).strip("-")
    files = sorted(f for f in os.listdir(a.photos) if f.lower().endswith((".jpg", ".jpeg")))
    ok = 0
    for f in files:
        r = upload(token, slug, os.path.join(a.photos, f))[0]
        if r.get("error"):
            print("skipped %s: %s" % (f, r["error"]))
        else:
            ok += 1
            source.setdefault(r["id"], os.path.join(a.photos, f))
    print("uploaded %d of %d" % (ok, len(files)))

    album = "/a/%s/" % slug
    pages, n = [], 1
    while True:
        p = get(album + ("?page=%d" % n if n > 1 else ""))
        pages.append(p)
        if not re.search(r'class="more" href="[^"]*page=%d"' % (n + 1), p.decode()):
            break
        n += 1
    found = []
    for p in pages:
        for m in re.findall(r'href="%s([A-Za-z0-9_-]+)"' % re.escape(album), p.decode()):
            if m not in found:
                found.append(m)
    if not found:
        sys.exit("no photos exported")
    raw = {}
    for pid in found:
        large = open(source[pid], "rb").read() if a.originals else get("/media/l/%s.jpg" % pid)
        raw[pid] = get(album + pid)
        new = hashlib.sha256(large).hexdigest()[:16]                          # stable across rebuilds
        ids[pid] = new
        save("media/l/%s.jpg" % new, large)
        save("media/t/%s.jpg" % new, get("/media/t/%s.jpg" % pid))
    if len(set(ids.values())) != len(ids):
        print("note: %d photos are identical after scaling" % (len(ids) - len(set(ids.values()))))
    for i, p in enumerate(pages, 1):
        save("a/%s/%s" % (slug, "index.html" if i == 1 else "page-%d.html" % i), rewrite(p))
    for pid, p in raw.items():
        save("a/%s/%s.html" % (slug, ids[pid]), rewrite(p))
    save("index.html", rewrite(get("/")))
    try:
        get("/a/%s/zz" % slug)
    except urllib.error.HTTPError as e:
        save("404.html", rewrite(e.read()))
    shutil.copytree(os.path.join(ROOT, "web", "static"), os.path.join(a.out, "static"), dirs_exist_ok=True)
    shutil.rmtree(os.path.join(a.out, "static", "js", "raw"))                 # uploader only
    save("license.txt", open(os.path.join(ROOT, "LICENSE"), "rb").read())
    save(".nojekyll", b"")
    print("exported %d photos, %d album pages" % (len(found), len(pages)))
finally:
    srv.terminate(); srv.wait()
    shutil.rmtree(work, ignore_errors=True)
