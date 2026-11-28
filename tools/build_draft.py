#!/usr/bin/env python3
"""Build the static frontend draft from mock data.

usage: python3 tools/build_draft.py [OUT_DIR]   (default dist/draft)

Produces plain HTML, CSS and JS that open from disk or from any static web server.
This is a prototype of what the Go server will render; the templates here are the
reference markup for it. AGPL-3.0.
"""
import datetime, html, json, os, shutil, subprocess, sys

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
sys.path.insert(0, os.path.join(ROOT, "tools"))
import layout  # noqa: E402

OUT = os.path.abspath(sys.argv[1] if len(sys.argv) > 1 else os.path.join(ROOT, "dist", "draft"))
MOCK = os.path.join(ROOT, "dist", "mock")
STATIC = os.path.join(ROOT, "web", "static")
SITE = "Reirista"

esc = lambda s: html.escape(str(s), quote=True)
MONTHS = ["January", "February", "March", "April", "May", "June", "July",
          "August", "September", "October", "November", "December"]


# ------------------------------------------------------------------ data
def load():
    if not os.path.exists(os.path.join(MOCK, "data.json")):
        subprocess.run([sys.executable, "-I", os.path.join(ROOT, "tools", "make_mock.py"), MOCK], check=True)
    with open(os.path.join(MOCK, "data.json")) as f:
        d = json.load(f)
    byid = {p["id"]: p for p in d["photos"]}
    for p in d["photos"]:
        p["ar"] = p["w"] / p["h"]
        p["dt"] = datetime.datetime.strptime(p["date"], "%Y-%m-%dT%H:%M:%S")
    return d, byid


def fmt_day(dt):
    return "%d %s %d" % (dt.day, MONTHS[dt.month - 1], dt.year)


def date_range(dts):
    """irista's dateRange filter style: 12 – 18 September 2015 / 28 Apr – 3 May 2015."""
    a, b = min(dts), max(dts)
    if a.date() == b.date():
        return fmt_day(a)
    if (a.year, a.month) == (b.year, b.month):
        return "%d – %d %s %d" % (a.day, b.day, MONTHS[a.month - 1], a.year)
    if a.year == b.year:
        return "%d %s – %d %s %d" % (a.day, MONTHS[a.month - 1][:3], b.day, MONTHS[b.month - 1][:3], a.year)
    return "%d %s %d – %d %s %d" % (a.day, MONTHS[a.month - 1][:3], a.year, b.day, MONTHS[b.month - 1][:3], b.year)


def count_text(n):
    return "%d photo" % n if n == 1 else "%d photos" % n


# ------------------------------------------------------------------ fragments
def icon(name, cls=""):
    return '<svg class="icon %s" aria-hidden="true"><use xlink:href="#i-%s"></use></svg>' % (cls, name)


def page(rel, title, body, body_class="", og_image=None, desc=""):
    with open(os.path.join(STATIC, "icons", "icons.svg")) as f:
        sprite = f.read()
    og = ""
    if og_image:
        og = ('<meta property="og:title" content="%s">\n<meta property="og:image" content="%s">\n'
              '<meta property="og:description" content="%s">\n' % (esc(title), esc(og_image), esc(desc)))
    return """<!DOCTYPE html>
<html class="no-js" lang="en">
<head>
<meta charset="utf-8">
<meta http-equiv="X-UA-Compatible" content="IE=edge">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>%s</title>
<meta name="description" content="%s">
<link rel="icon" href="%sstatic/icons/favicon.ico">
<link rel="apple-touch-icon" href="%sstatic/icons/apple-touch-icon.png">
<link rel="apple-touch-icon" sizes="120x120" href="%sstatic/icons/apple-touch-icon-120.png">
<link rel="icon" sizes="192x192" href="%sstatic/icons/icon-192.png">
<meta name="theme-color" content="#CC0000">
%s<link rel="stylesheet" href="%sstatic/css/reirista.css">
<meta name="color-scheme" content="light dark">
<link rel="stylesheet" href="%sstatic/css/dark.css" media="(prefers-color-scheme: dark)">
</head>
<body%s>
%s
%s
<script src="%sstatic/js/reirista.js"></script>
</body>
</html>
""" % (esc(title), esc(desc), rel, rel, rel, rel, og, rel, rel, ' class="%s"' % body_class if body_class else "", sprite, body, rel)


def logo(rel, cls="logo"):
    return '<a class="%s" href="%sindex.html" title="Reirista home">rI<span class="sr"> Reirista</span></a>' % (cls, rel)


def footer(owner, rel):
    return """<div class="footer"><div class="footer-in">
  <div class="footer-l">&copy; %s</div>
  <div class="footer-r"><a href="%sadmin/index.html">Sign in</a><span class="slash">/</span><a href="https://www.gnu.org/licenses/agpl-3.0.html">Source code</a><span class="slash">/</span><span>Powered by Reirista</span></div>
</div></div>""" % (esc(owner), rel)


def flex(pct):
    # flex-grow is the share in percent, so the grow values in a row sum to 100. A sum
    # below 1 would make flexbox hand out only part of the free space.
    return ("width:%.3f%%;-webkit-box-flex:%.4f;-webkit-flex:%.4f 1 0px;-ms-flex:%.4f 1 0px;flex:%.4f 1 0px"
            % (pct, pct, pct, pct, pct))


def tile_style(ar_i, row):
    return flex(ar_i / row["ar"] * 100)


def grid(items, render_tile, mode="gallery"):
    """items: objects with 'ar'. render_tile(item, style, index) -> html."""
    ars = [it["ar"] for it in items]
    W = layout.SERVER_WIDTH
    inner = W - 2 * layout.margin(W)
    out = ['<div class="jgrid"%s>' % (' data-mode="%s"' % mode if mode != "gallery" else "")]
    for r in layout.rows(ars, W, mode):
        if r["single"]:
            it = items[r["start"]]
            sw = min(layout.single_width(it["ar"], W), inner)
            out.append('<div class="jrow jsingle-row" style="display:block">')
            out.append(render_tile(it, "float:none;padding-right:0;margin:0 auto;width:%.3f%%" % (sw / inner * 100), r["start"]))
            out.append("</div>")
            continue
        out.append('<div class="jrow">')
        for j in range(r["start"], r["start"] + r["count"]):
            out.append(render_tile(items[j], tile_style(items[j]["ar"], r), j))
        if r["ar"] > r["sum"] + 1e-4:
            g = r["ar"] - r["sum"]
            out.append('<span class="jspace" style="%s"></span>' % flex(g / r["ar"] * 100))
        out.append("</div>")
    out.append("</div>")
    return "\n".join(out)


EAGER = 12  # first tiles load immediately; the rest load lazily, 500px ahead


def img_tag(src, alt, idx):
    if idx < EAGER:
        return '<img src="%s" alt="%s">' % (esc(src), esc(alt))
    blank = "data:image/gif;base64,R0lGODlhAQABAIAAAAAAAP///yH5BAEAAAAALAAAAAABAAEAAAIBRAA7"
    return ('<img class="lazy" src="%s" data-src="%s" alt="%s"><noscript><img src="%s" alt="%s"></noscript>'
            % (blank, esc(src), esc(alt), esc(src), esc(alt)))


def ratio_box(src, alt, ar, idx):
    return '<span class="ratio" style="padding-bottom:%.4f%%">%s</span>' % (100 / ar, img_tag(src, alt, idx))


# ------------------------------------------------------------------ pages
def album_page(d, byid, album):
    rel = "../../"
    photos = [byid[i] for i in album["photos"]]
    owner = d["owner"]["name"]
    media = rel + "media/"

    def tile(p, style, idx):
        badge = icon("panorama", "icon-24") if p["ar"] > layout.PANORAMA else ""
        return ('<a class="jtile" data-viewer data-ar="%.4f" href="%s.html" style="%s">%s%s</a>'
                % (p["ar"], p["id"], style, ratio_box(media + p["id"] + "_t.jpg", p["title"] or album["title"], p["ar"], idx),
                   '<span class="badge">%s</span>' % badge if badge else ""))

    acts = []
    if len(photos) > 2:
        acts.append('<button type="button" class="act slideshow js-only" title="Play slideshow">%s<span class="sr">Play slideshow</span></button>' % icon("play"))
    if album["download"]:
        acts.append('<a class="act" href="#download" title="Download album">%s<span class="sr">Download album</span></a>' % icon("download"))
    rng = date_range([p["dt"] for p in photos])
    show = {"title": album["title"], "date": rng, "photos": [{"src": media + p["id"] + "_l.jpg"} for p in photos]}
    body = """<div class="frame"><div class="frame-top">
<div class="hdr"><div class="hdr-in">
  <div class="hdr-logo">%s</div>
  <div class="hdr-actions">%s</div>
</div></div>
<div class="main" role="main">
  <div class="titleblock">
    <h1>%s</h1>
    <p class="meta"><span>%s</span><span class="dot" aria-hidden="true">&bull;</span><span>By %s</span><span class="dot" aria-hidden="true">&bull;</span><span>%s</span></p>
  </div>
%s
</div>
</div>
<div class="frame-foot">%s</div></div>
<script type="application/json" id="album-data">%s</script>""" % (
        logo(rel), "".join(acts), esc(album["title"]), esc(rng), esc(owner), count_text(len(photos)),
        grid(photos, tile), footer(owner, rel), json.dumps(show).replace("</", "<\\/"))
    return page(rel, album["title"], body, og_image=media + album["cover"] + "_l.jpg", desc="By " + owner)


def info_panel(p):
    e = p["exif"]
    secs = []
    if p["title"] or p["caption"]:
        secs.append('<div class="section"><p class="val ptitle">%s</p>%s</div>' % (
            esc(p["title"]), '<p class="val">%s</p>' % esc(p["caption"]) if p["caption"] else ""))
    secs.append("""<div class="section">
  <h4 class="sub">Date</h4><p class="val">%s, %02d:%02d</p>
  <h4 class="sub">Format</h4><p class="val">%s</p>
  <table><tr><th class="sub">File</th><th class="sub">Size</th><th class="sub">Dimensions</th></tr>
  <tr><td class="val">%s</td><td class="val">%s</td><td class="val">%d &times; %d</td></tr></table>
</div>""" % (fmt_day(p["dt"]), p["dt"].hour, p["dt"].minute, esc(p["format"]), esc(p["file"]), esc(p["size"]), p["w"], p["h"]))
    secs.append('<div class="section"><h4 class="sub">Camera</h4><p class="val">%s</p><h4 class="sub">Lens</h4><p class="val">%s</p></div>'
                % (esc(e["camera"] or "–"), esc(e["lens"] or "–")))
    cells = [("aperture", "Aperture", e["aperture"]), ("clock", "Shutter speed", e["shutter"]),
             ("focal", "Focal length", e["focal"]), ("iso", "ISO", e["iso"]),
             ("wb", "White balance", e["wb"]), ("flash", "Flash", e["flash"])]
    rows = []
    for k in range(0, 6, 2):
        tds = []
        for ic, label, val in cells[k:k + 2]:
            tds.append('<td class="%s">%s<div class="ev"><p class="el">%s</p><span class="vv">%s</span></div></td>'
                       % ("" if val else "nodata", icon(ic, "icon-24"), label, esc(val) if val else "–"))
        rows.append("<tr>%s</tr>" % "".join(tds))
    secs.append('<div class="section"><h4 class="sub">EXIF</h4><table class="exif">%s</table></div>' % "".join(rows))
    if p["author"] or p["copyright"]:
        secs.append('<div class="section"><h4 class="sub">Author</h4><p class="val">%s</p><h4 class="sub">Copyright</h4><p class="val">%s</p></div>'
                    % (esc(p["author"] or "–"), esc(p["copyright"] or "–")))
    return '<div class="info"><h3 class="info-title">Information</h3>%s</div>' % "\n".join(secs)


def photo_page(d, byid, album, idx):
    rel = "../../"
    media = rel + "media/"
    ids = album["photos"]
    p = byid[ids[idx]]
    large = media + p["id"] + "_l.jpg"
    nav = ""
    if idx > 0:
        q = ids[idx - 1]
        nav += '<a class="viewer-nav prev" href="%s.html" data-preload="%s" title="Previous">%s</a>' % (q, media + q + "_l.jpg", icon("left"))
    if idx < len(ids) - 1:
        q = ids[idx + 1]
        nav += '<a class="viewer-nav next" href="%s.html" data-preload="%s" title="Next">%s</a>' % (q, media + q + "_l.jpg", icon("right"))
    title = "%s – %s" % (p["title"] or "Photo %d of %d" % (idx + 1, len(ids)), album["title"])
    dl = ('<a class="tool" href="%s" download title="Download">%s<span class="sr">Download</span></a>' % (large, icon("download"))) if album["download"] else ""
    body = """<div id="viewer" class="viewer %s" data-title="%s">
  <div class="viewer-bg" style="background-image:url(%s)"></div><div class="viewer-shade"></div>
  <div class="viewer-bar">
    <a class="back" href="index.html" title="Back">%s<span class="sr">Back</span></a>
    <div class="tools"><button type="button" class="tool info-toggle js-only" title="Information">%s<span class="sr">Information</span></button>%s</div>
  </div>
  <div class="viewer-main">
    <div class="viewer-stage"><img src="%s" alt="%s" width="%d" height="%d"></div>
    %s
  </div>
  <div class="viewer-info">%s</div>
</div>""" % ("wide" if p["w"] >= p["h"] else "tall", esc(title), large, icon("back", "icon-24"), icon("info"), dl, large, esc(p["title"] or album["title"]),
             p["w"], p["h"], nav, info_panel(p))
    return page(rel, title, body, og_image=large, desc="By " + d["owner"]["name"])


def home_page(d, byid):
    rel = ""
    owner = d["owner"]
    cards = []
    for a in d["albums"]:
        c = byid[a["cover"]]
        cards.append({"ar": c["ar"], "a": a, "c": c})

    def tile(it, style, idx):
        a = it["a"]
        return ('<a class="jtile card" data-ar="%.4f" href="a/%s/index.html" style="%s">%s'
                '<span class="card-meta"><span class="card-title">%s</span><span class="card-count">%s</span></span></a>'
                % (it["ar"], a["slug"], style, ratio_box("media/" + a["cover"] + "_t.jpg", a["title"], it["ar"], idx),
                   esc(a["title"]), count_text(len(a["photos"]))))

    body = """<div class="frame"><div class="frame-top">
<div class="hdr"><div class="hdr-in"><div class="hdr-logo">%s</div></div></div>
<div class="main" role="main">
  <div class="titleblock">
    <h1>%s</h1>
    <p class="meta"><span>%s</span><span class="dot" aria-hidden="true">&bull;</span><span>%d albums</span><span class="dot" aria-hidden="true">&bull;</span><span>%s</span></p>
  </div>
%s
</div>
</div>
<div class="frame-foot">%s</div></div>""" % (logo(rel), esc(owner["name"]), esc(owner["bio"]), len(d["albums"]), count_text(len(d["photos"])),
         grid(cards, tile), footer(owner["name"], rel))
    return page(rel, owner["name"], body, og_image="media/" + d["albums"][0]["cover"] + "_l.jpg", desc=owner["bio"])


def app_header(rel, active, title):
    def tab(name, href, ic, label):
        return '<a class="tab%s" href="%s" title="%s">%s<span class="lbl">%s</span></a>' % (
            " on" if name == active else "", href, label, icon(ic), label)
    tabs = tab("timeline", "index.html", "timeline", "Timeline") + tab("albums", "albums.html", "albums", "Albums")
    return """<div class="apphdr">
  %s
  <div class="ptitle">%s</div>
  <div class="tabs">%s</div>
  <div class="right"><a class="add" href="upload.html" title="Upload">%s<span class="sr">Upload</span></a><button type="button" title="Menu">%s<span class="sr">Menu</span></button></div>
</div>
<div class="tabbar">%s</div>""" % (logo(rel, "logo logo-lg"), title, tabs, icon("add"), icon("dots"), tabs)


def library_page(d, byid):
    rel = "../"
    album_of = {}
    for a in d["albums"]:
        for pid in a["photos"]:
            album_of[pid] = a["slug"]
    groups = {}
    for p in d["photos"]:
        groups.setdefault(p["dt"].date(), []).append(p)
    parts = []
    n = 0
    for day in sorted(groups, reverse=True):
        ps = sorted(groups[day], key=lambda p: p["dt"])

        def tile(p, style, idx, base=n):
            # same markup as web/templates/base.html "pick" tiles
            return ('<div class="jtile" data-viewer data-ar="%.4f" style="%s">'
                    '<label class="pick" title="Select"><input type="checkbox" name="id" value="%s">'
                    '<span class="off">%s</span><span class="on">%s</span></label>'
                    '<a class="tlink" href="../a/%s/%s.html">%s</a></div>'
                    % (p["ar"], style, p["id"], icon("unselected"), icon("selected"), album_of[p["id"]], p["id"],
                       ratio_box("../media/" + p["id"] + "_t.jpg", p["title"], p["ar"], base + idx)))
        parts.append('<div class="datehdr">%s</div>' % fmt_day(datetime.datetime(day.year, day.month, day.day)))
        parts.append(grid(ps, tile, "image"))
        n += len(ps)
    body = """%s
<div class="main" role="main">
%s
</div>
<a class="fab" href="upload.html" title="Upload">%s<span class="sr">Upload</span></a>
<div class="selbar"><span class="n"></span><div class="acts">
  <button type="button" title="Add to album">%s</button><button type="button" title="Download">%s</button>
  <button type="button" title="Set date">%s</button><button type="button" title="Delete">%s</button>
  <button type="button" class="sel-clear" title="Clear selection">%s</button></div></div>""" % (
        app_header(rel, "timeline", "Photos"), "\n".join(parts), icon("add"),
        icon("albums"), icon("download"), icon("calendar"), icon("trash"), icon("close"))
    return page(rel, "Timeline – " + SITE, body, body_class="app")


def albums_page(d, byid):
    rel = "../"
    cards = [{"ar": byid[a["cover"]]["ar"], "a": a} for a in d["albums"]]

    def tile(it, style, idx):
        a = it["a"]
        return ('<a class="jtile card" data-ar="%.4f" href="../a/%s/index.html" style="%s">%s'
                '<span class="card-meta"><span class="card-title">%s</span><span class="card-count">%s</span></span></a>'
                % (it["ar"], a["slug"], style, ratio_box("../media/" + a["cover"] + "_t.jpg", a["title"], it["ar"], idx),
                   esc(a["title"]), count_text(len(a["photos"]))))
    body = '%s\n<div class="main" role="main">\n<div class="datehdr">%d albums</div>\n%s\n</div>\n<a class="fab" href="upload.html" title="Upload">%s</a>' % (
        app_header(rel, "albums", "Albums"), len(d["albums"]), grid(cards, tile), icon("add"))
    return page(rel, "Albums – " + SITE, body, body_class="app")


def upload_page():
    rel = "../"
    body = """%s
<div class="main" role="main">
  <form class="drop" action="#" method="post" enctype="multipart/form-data">
    %s
    <h2>Drag photos here to upload</h2>
    <p>JPEG and Canon RAW (CR2, CR3) up to 100 MB each</p>
    <label class="btn">Choose files<input id="files" type="file" name="files" multiple accept="image/jpeg,.cr2,.cr3,.dng"></label>
  </form>
  <ul class="queue"></ul>
</div>""" % (app_header(rel, "", "Upload"), icon("upload"))
    return page(rel, "Upload – " + SITE, body, body_class="app")


def index_of_pages(d):
    """dist/draft/draft.html: a contents page for reviewing the draft."""
    a = d["albums"][0]
    links = [("Portfolio home (public)", "index.html"),
             ("Album page (public)", "a/%s/index.html" % a["slug"]),
             ("Photo viewer (public, standalone page)", "a/%s/%s.html" % (a["slug"], a["photos"][2])),
             ("Library timeline (owner)", "admin/index.html"),
             ("Library albums (owner)", "admin/albums.html"),
             ("Upload (owner)", "admin/upload.html")]
    lis = "".join('<li style="margin:8px 0"><a style="color:#EE0000" href="%s">%s</a></li>' % (h, t) for t, h in links)
    body = ('<div class="main" style="max-width:760px;padding:0 24px"><div class="titleblock" style="width:auto;padding:0">'
            '<h1>Reirista draft</h1><p class="meta"><span>Static frontend draft with mock data. No backend.</span></p></div>'
            '<ul style="padding-left:18px;font-size:15px">%s</ul></div>' % lis)
    return page("", "Reirista draft", body)


# ------------------------------------------------------------------ build
def write(path, text):
    full = os.path.join(OUT, path)
    os.makedirs(os.path.dirname(full), exist_ok=True)
    with open(full, "w", encoding="utf-8") as f:
        f.write(text)


def main():
    d, byid = load()
    if os.path.exists(OUT):
        shutil.rmtree(OUT)
    shutil.copytree(STATIC, os.path.join(OUT, "static"))
    shutil.copytree(os.path.join(MOCK, "photos"), os.path.join(OUT, "media"))
    write("index.html", home_page(d, byid))
    for a in d["albums"]:
        write("a/%s/index.html" % a["slug"], album_page(d, byid, a))
        for i in range(len(a["photos"])):
            write("a/%s/%s.html" % (a["slug"], a["photos"][i]), photo_page(d, byid, a, i))
    write("admin/index.html", library_page(d, byid))
    write("admin/albums.html", albums_page(d, byid))
    write("admin/upload.html", upload_page())
    write("draft.html", index_of_pages(d))
    n = sum(len(fs) for _, _, fs in os.walk(OUT))
    print("draft built: %s (%d files)" % (OUT, n))


if __name__ == "__main__":
    main()
