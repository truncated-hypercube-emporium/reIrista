"""irista's justified-grid algorithm (rowLayoutService.calcLayout, Aug 2019 build).

Kept identical to web/static/js/reirista.js `Layout.rows` so the server-rendered
first paint matches what the browser script produces at the same width.
AGPL-3.0.
"""

GRID_BREAKPOINT = 1024
GRID_COLUMNS = 12
SMALL_GRID_COLUMNS = 10
SINGLE_PORTRAIT = 6
SINGLE_LANDSCAPE = 10
PANORAMA = 2.5

# Width the server lays out for. 1024 is the desktop floor, and the browser script
# re-runs the layout at the real width when it differs.
SERVER_WIDTH = 1024


def margin(w):
    return 8 if w < 415 else 12 if w < 769 else 16


def min_ar(w):
    if w < 415: return 0
    if w < 769: return 1
    if w < 1025: return 3
    if w < 1281: return 4
    if w < 1441: return 5
    return 5.5


def single_width(ar, w):
    cols = GRID_COLUMNS if w >= GRID_BREAKPOINT else SMALL_GRID_COLUMNS
    if ar > PANORAMA:
        return w
    return w * (SINGLE_LANDSCAPE if ar >= 1 else SINGLE_PORTRAIT) / cols


def rows(ars, w=SERVER_WIDTH, mode="gallery"):
    """ars: list of aspect ratios. Returns dicts: start, count, sum, ar, single.

    mode "gallery" = irista calcLayout (shared albums); mode "image" = irista
    calcImageLayout (library timeline: always clamps, never centres a lone photo).
    """
    lo = min_ar(w)
    hi = 3 * lo
    image = mode == "image"
    out, start, total, n, i = [], 0, 0.0, len(ars), 0
    while i < n:
        a = ars[i]
        a = 1 if a is None else (0.2 if a == 0 else a)
        total += a
        if total >= lo or i == n - 1:
            count = i - start + 1
            if image:
                if total <= hi:
                    eff = max(total, lo)
                else:
                    if count > 1:
                        total -= a
                        count -= 1
                        i -= 1
                    eff = total
            else:
                if total > hi and count > 1:
                    total -= a
                    count -= 1
                    i -= 1
                eff = max(total, lo) if start > 0 else total  # irista: first row is never clamped
            out.append({"start": start, "count": count, "sum": total, "ar": eff,
                        "single": (not image) and count == 1 and n == 1})
            start = i + 1
            total = 0.0
        i += 1
    return out
