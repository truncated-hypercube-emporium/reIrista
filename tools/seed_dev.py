#!/usr/bin/env python3
"""Fill a running Reirista server with the mock albums, through its own HTTP API.

usage: python3 tools/seed_dev.py http://127.0.0.1:8080 admin PASSWORD

Uses the mock photos from tools/make_mock.py and writes their EXIF with exiftool
(if installed), so uploads exercise the server's real EXIF reader. AGPL-3.0.
"""
import http.cookiejar, json, os, re, shutil, subprocess, sys, tempfile, urllib.parse, urllib.request, uuid

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
MOCK = os.path.join(ROOT, "dist", "mock")
base, user, password = sys.argv[1].rstrip("/"), sys.argv[2], sys.argv[3]

if not os.path.exists(os.path.join(MOCK, "data.json")):
    subprocess.run([sys.executable, "-I", os.path.join(ROOT, "tools", "make_mock.py"), MOCK], check=True)
data = json.load(open(os.path.join(MOCK, "data.json")))
byid = {p["id"]: p for p in data["photos"]}

jar = http.cookiejar.CookieJar()
handlers = [urllib.request.HTTPCookieProcessor(jar)]
if os.environ.get("REIRISTA_TEST_INSECURE"):  # accept a local test certificate (Caddy's "localhost" CA)
    import ssl
    handlers.append(urllib.request.HTTPSHandler(context=ssl._create_unverified_context()))
op = urllib.request.build_opener(*handlers)


def post(path, fields):
    body = urllib.parse.urlencode(fields, doseq=True).encode()
    return op.open(urllib.request.Request(base + path, data=body))


def csrf():
    html = op.open(base + "/admin/settings").read().decode()
    return re.search(r'name="csrf" value="([0-9a-f]+)"', html).group(1)


def upload(token, album, paths):
    boundary = uuid.uuid4().hex
    parts = []
    for k, v in (("csrf", token), ("album", album)):
        parts.append(('--%s\r\nContent-Disposition: form-data; name="%s"\r\n\r\n%s\r\n' % (boundary, k, v)).encode())
    for p in paths:
        parts.append(('--%s\r\nContent-Disposition: form-data; name="files"; filename="%s"\r\nContent-Type: image/jpeg\r\n\r\n'
                      % (boundary, os.path.basename(p))).encode() + open(p, "rb").read() + b"\r\n")
    parts.append(("--%s--\r\n" % boundary).encode())
    req = urllib.request.Request(base + "/admin/upload", data=b"".join(parts), headers={
        "Content-Type": "multipart/form-data; boundary=" + boundary, "X-Requested-With": "XMLHttpRequest"})
    return json.load(op.open(req))


post("/admin/login", {"user": user, "password": password, "next": "/admin/"})
token = csrf()
post("/admin/settings", {"csrf": token, "owner": data["owner"]["name"], "bio": data["owner"]["bio"]})

tmp = tempfile.mkdtemp()
have_exiftool = shutil.which("exiftool") is not None
try:
    for a in data["albums"]:
        post("/admin/albums", {"csrf": token, "title": a["title"]})
        slug = re.sub(r"[^a-z0-9]+", "-", a["title"].lower()).strip("-")
        paths = []
        for pid in a["photos"]:
            p = byid[pid]
            dst = os.path.join(tmp, p["file"].rsplit(".", 1)[0] + ".JPG")
            shutil.copy(os.path.join(MOCK, "photos", pid + "_l.jpg"), dst)
            if have_exiftool:
                e = p["exif"]
                args = ["exiftool", "-q", "-overwrite_original",
                        "-DateTimeOriginal=" + p["date"].replace("-", ":").replace("T", " "),
                        "-Make=Canon", "-Model=" + e["camera"], "-LensModel=" + e["lens"],
                        "-FNumber=" + e["aperture"].replace("f/", ""), "-ExposureTime=" + e["shutter"].replace('"', ""),
                        "-ISO=%s" % e["iso"], "-FocalLength=" + e["focal"].replace(" mm", ""),
                        "-WhiteBalance=" + ("Manual" if e["wb"] not in ("Auto", "") else "Auto"),
                        "-EXIF:Flash#=" + ("16" if e["flash"] else "0"),
                        "-Artist=" + p["author"], "-Copyright=" + p["copyright"], dst]
                subprocess.run(args, check=True)
            paths.append(dst)
        res = upload(token, slug, paths)
        bad = [r for r in res if r.get("error")]
        print("%-22s %d uploaded%s" % (a["title"], len(res) - len(bad), (", errors: %s" % bad) if bad else ""))
        for r, pid in zip(res, a["photos"]):
            if byid[pid]["title"] and r.get("id"):
                post("/admin/p/" + r["id"], {"csrf": token, "title": byid[pid]["title"], "caption": ""})
finally:
    shutil.rmtree(tmp, ignore_errors=True)
print("seeded %s (exif: %s)" % (base, "yes" if have_exiftool else "no, install exiftool"))
