# Reirista UI Spec (v0.1)

Recreates the irista web UI as it shipped in its **August 2019 public-gallery build**, the
last stable version before shutdown. It is adapted to Reirista's limits: 1024×768
desktop minimum, 2014-era phones, server-rendered HTML, and ES5 JavaScript.

## 0. Sources and confidence

| Source | What it gave | Confidence |
|---|---|---|
| `gallery.min.js` (2019-08-29 build): 52 embedded Angular templates | Exact DOM structure of the shared gallery, photo viewer, info panel and slideshow | **Exact** |
| Same file, `rowLayoutService` | The justified-grid algorithm and every constant | **Exact** |
| `gallery.min.css` (2019-09) | Colors, sizes, spacing, type, breakpoints | **Exact** |
| `languages/en.json` | UI labels | **Exact** |
| `icons.svg` | Icon inventory (~190 symbols) | Names exact; we draw our own |
| Canon marketing images (2017–2019) showing the logged-in app | Library/timeline header and date grouping | **Approximate**, measured from images |

The logged-in library app was never archived (it sat behind a login). Its screens are
reconstructed from marketing images and the shared CSS, and are marked **[approx]** below.
Run `reference/fetch-references.sh` to re-download every source into
`reference/archive/` (gitignored, because it is Canon material).

### Not carried over
- Canon/irista logos, the `icon_canon_irista` mark, "© Canon Europe Ltd.", and Canon's icon artwork. We draw our own icons using the same names and metaphors.
- **Gotham SSm** (commercial Hoefler&Co font). Substitute **Montserrat** (SIL OFL), self-hosted as WOFF and TTF, with the same fallback stack.
- Promotions, app-store bars, the photobook upsell, cookie banners, the image editor, comments, Google Tag Manager.

---

## 1. Design tokens

### Color (from CSS frequency and context)
| Token | Value | Used for |
|---|---|---|
| `bg` | `#FFFFFF` | Page background, header |
| `bg-alt` | `#FAFAFA` | Library background **[approx]** |
| `footer-bg` | `#F0F0F0` | Footer bar |
| `text-strong` | `#595959` | Titles (h1/h2), default icon fill, viewer nav buttons |
| `text` | `#333333` | Body default, menu items |
| `text-muted` | `#6B6B6B` (irista: `#7F7F7F`, darkened for WCAG AA) | Meta line, footer text, date headers |
| `divider-dot` | `#CCCCCC` | `•` separators in the meta line; photo placeholder background |
| `hairline` | `#E5E5E5` | Section rules |
| `disabled` | `#B2B2B2` | Disabled icons |
| `accent` | `#EE0000` | Icon hover, active tab underline, focus caret |
| `accent-dark` | `#CC0000` | Logo fill (Reirista uses this for its own mark) |
| `viewer-bg` | `#333333` | Photo viewer background |
| `viewer-shade` | `#333333` at 70% | Layer over the blurred backdrop |
| `ink` | `#0A0A0A` | Slideshow title-slide background |
| `on-dark` | `#FFFFFF`; labels at 70% opacity, values at 90% | Info panel text |

### Type
- **Family:** `Montserrat, "Helvetica Neue", Helvetica, Arial, sans-serif` (decided)
- **Root:** `html { font-size: 10px }`, so `1rem = 10px`. Body is 14px with line-height 1.42857 and weight 300 (irista used 200/300 Gotham; Montserrat 300 is the closest visual match).
- **rem support:** iOS 7 and Android 4.4 both support `rem`. A px fallback is set before each `rem` anyway.

| Role | Size | Weight | Line height | Other |
|---|---|---|---|---|
| Album title (h2) | 39px | 400 | 1.23 | letter-spacing −0.3px, `#595959` |
| Meta line | 12px | 400 | 1.67 | `#7F7F7F` |
| Info panel title | 18px | 500 | — | letter-spacing −0.3px |
| Info section label | 12px | 400 | 1.33 | 70% opacity |
| Info value | 14px | 300 | 1.43 | 90% opacity |
| Footer | 12px | 300 | 20px | `#7F7F7F` |
| Slideshow title | 64px | 500 | 72px | letter-spacing −1.5px |
| Slideshow date | 24px | 300 | 32px | |
| Text card | 19px | 300 | 32px | `#595959` |

### Spacing and sizes
- **Header:** 56px tall. The inner row is 32px tall with a 12px top margin and 24px side margins.
- **Icons:** header action icons are 32×32 with 7px side margins. The viewer back arrow is 24×24.
- **Content:** max width 1440px, centered, 80px bottom margin.
- **Title block:** 66.66% wide (80% below 1024px), 16px side padding, 56px top and 44px bottom margin.
- **Footer:** 52px tall; inner bar is 92% wide with 16px/4% padding.
- **Photo viewer:** info panel 408px wide, full height, lying over the photo. The photo area has no padding (irista: 128px/96px, with the panel beside it).
- **Viewer arrows:** 48px circles, `#595959` at 60%, 24px from the edges (or from the open info panel), centered vertically.

### Breakpoints (taken from irista's own code)
`415`, `769`, `1025`, `1281`, `1441` (grid), `580` (header icons and footer stack), `1024` (title width, viewer stacks), `600` (info panel goes full width).

---

## 2. The justified grid: irista's exact algorithm

Taken from `rowLayoutService.calcLayout`. Reirista ports it to **both Go** (server-side first
paint) and **ES5** (reflow on resize). This is the most important piece to get right.

```
imageMargin(w)    = w < 415 ? 8  : w < 769 ? 12 : 16           // px gap, also the outer margin
minAspectRatio(w) = w < 415 ? 0  : w < 769 ? 1  : w < 1025 ? 3 : w < 1281 ? 4 : w < 1441 ? 5 : 5.5
maxAspectRatio    = 3 × minAspectRatio
textMargin(w)     = w < 415 ? 32 : w < 769 ? 48 : 64
PANORAMA_ASPECT   = 2.5
GRID_COLUMNS = 12 (w >= 1024) else 10
Single-item widths, in grid columns: portrait 6, landscape 10, text card 8; panoramas span the full width.

for each image (aspect = width/height; undefined → 1, 0 → 0.2):
    add it to the row; rowAR += aspect
    if rowAR >= minAR or it is the last image:
        if rowAR > maxAR and the row has >1 item: drop the last image back to the next row
        rowAR = max(rowAR, minAR)        // stops a short final row stretching to full width
        rowHeight = (containerWidth − margin × (n+1)) / rowAR
        place items left to right: width = rowHeight × aspect, gap = margin
        y += floor(rowHeight) + margin
```

Notes:
- Because of `max(rowAR, minAR)`, an incomplete last row keeps normal height and sits left-aligned. It is not stretched.
- At **1024px** (our desktop floor), `minAR = 3`, so rows fill at an aspect sum of 3 and the gutter is 16px. Example: two 3:2 landscapes already reach an aspect sum of 3, so each row holds two of them and is about 325px tall ((1024 − 3×16) ÷ 3).
- On phones under 415px, `minAR = 0`, so every photo gets its own full-width row with an 8px gutter.
- A **text card** (`type: 't'`) is a note displayed between photos: single item, 8 columns wide, centered, with `textMargin` above and below. Reirista keeps these as optional album captions.

### 2014-compatible rendering
irista positioned every tile absolutely with `translate3d` from JavaScript. Without JS, that gives a blank page. Reirista instead does this:
1. **Server:** runs the algorithm at the reference width for each breakpoint band and emits rows as normal block elements. Each tile gets a **percentage** width (`aspect / rowAR × 100%`) and a `padding-bottom` ratio box, so rows scale smoothly and look correct with no JS.
2. **Gutters:** horizontal gutters use `padding` inside `box-sizing: border-box` tiles, plus a negative row margin, so they stay at whole pixels. No `calc()` is needed.
3. **ES5 enhancement:** on load and on resize (debounced 150ms), JS re-runs the same algorithm at the real container width and rewrites the row breaks. It uses only `getBoundingClientRect`, `className`, and `style`.
4. **Lazy loading:** images use `data-src` and a 500px-ahead scroll check (irista used `distance=500`). A `<noscript><img></noscript>` fallback is included. Placeholder background is `#CCC`, and images fade in over 0.2s on browsers that support transitions.
5. **Paging:** 50 items per page, matching irista's `pageSize = 50`. Without JS, `?page=2` links. With JS, pages are appended through XHR when the user scrolls past 92%.

---

## 3. Screens

### 3.1 Public album page (the irista "shared gallery"): **exact**
```
┌───────────────────────────────────────────────────────────────┐ 56px, #fff
│ [Reirista mark]                              [▶ slideshow] [⇩] │ icons #595959, hover #E00
├───────────────────────────────────────────────────────────────┤
│        Album title                         (39px/400 #595959) │ 56px above
│        12 – 18 May 2019 • By Owner Name • 48 photos           │ 12px #7F7F7F, • #CCC
│                                                               │ 44px below
│  ┌──────┐┌──────────┐┌─────┐  justified grid, 16px gutters    │
│  └──────┘└──────────┘└─────┘  (max 1440px, centered)          │
│  …                                                            │
├───────────────────────────────────────────────────────────────┤ 80px gap
│ © Owner Name                         Terms / Privacy / About  │ #F0F0F0, 52px
└───────────────────────────────────────────────────────────────┘
```
- The slideshow icon shows only on desktop and only when the album has more than 2 items. The download icon is shown if the owner allows downloads (a per-album setting). Header icons are hidden below 580px.
- The meta line hides any empty part. The date range is formatted the way irista's `dateRange` filter did it: "12 – 18 May 2019", "28 Apr – 3 May 2019".
- Below 580px, the footer stacks centered and the slashes are hidden.
- The page `<title>` and Open Graph tags use the album title and cover photo (1080px), as irista did.

### 3.2 Photo viewer (irista "detailPage"): **adapted**
Reirista departs from irista here: the photo fills the window edge to edge (whole, and
enlarged if it is small), and the info panel lies over it on its own copy of the blurred backdrop,
under an 80% shade. Without JS the panel can't be hidden, so it stays beside the photo.
A click on the photo shows it at one photo pixel per screen pixel, around the clicked point;
dragging and the cursor keys move it, and a second click (or Esc) fits it to the page again.
On phones (600px wide and under, or 960px and under if 500px tall or less) the photo fills
the screen, cropped, and is dragged about; a tap switches to native size and back. The info
panel starts closed and slides down from the top with the toolbar's information button. irista's layout is drawn below.

A full-screen layer with a `#333` background. On desktop it shows a blurred copy of the photo (`blur(50px)`) under a 70% `#333` shade. Phones, tablets and IE get the flat background. Reirista applies the blur only through `-webkit-filter`/`filter` when supported, with flat `#333` as the fallback.

```
┌───────────────────────────────────────────────┬──────────────┐
│ ←                        [ⓘ] [⇩] [⋮]          │              │ toolbar: 12/24px padding,
│                                               │ Information  │ 32px icons, white at 70% → 100%
│ (●)                                       (●) │ ──────────── │
│               [   photo, contained   ]        │ Title/caption│ panel 408px, white text
│                                               │ ★★★★☆        │ sections split by 1px white
│                                               │ Date         │ at 30%; 24px gaps
│                                               │ Format/File/ │
│                                               │ Size/Dims    │
│                                               │ Camera, Lens │
│                                               │ EXIF 2×3 grid│
│                                               │ Author/©     │
└───────────────────────────────────────────────┴──────────────┘
```
- **Info panel order** (exact): title and caption, rating; date, then file (format; table of File / Size / Dimensions); device (Camera, Lens); EXIF; ownership (Author, Copyright). Owner-only sections (tags, albums, upload source) appear only in the admin area.
- **EXIF grid** (exact, 3 rows × 2): Aperture | Shutter speed / Focal length | ISO / White balance | Flash. Each cell has a 24px icon and a label/value. Empty cells dim the icon to 35%.
- **At 1024px or less**, the panel stacks **below** the photo and the page scrolls, as irista did. This makes 1024×768 an intentional stacked layout. Below 600px, the panel is full width with 32px padding.
- **No-JS:** each photo has its own URL, `/a/<album>/<photo>`, rendered server-side with prev/next links. JS turns it into an overlay over the grid, and the back arrow and the browser's Back return to the grid at the same scroll position, also when the grid has to be loaded again (a reload, or a phone dropping the page): its history entry remembers the place, and further pages are fetched until the opened photo is there.
- **Keys** (JS): ←/→ to navigate, Esc to go back, `i` to toggle the info panel.
- **Not carried over:** zoom slider, image editor, panorama viewer, and video player (video is a later phase).

### 3.3 Slideshow: **exact**
- Starts with a title slide: `#0A0A0A` background, album title at 64px/500 and date at 24px, color `#FAFAFA`.
- Then a crossfade every 5 seconds.
- Controls sit at the top right in a pill (`rgba(75,79,96,.3)`, 8px radius): previous, play/pause, next, then fullscreen as a separate segment. The controls fade after inactivity.
- On old phones, fullscreen falls back to a fixed-position overlay. `requestFullscreen` is used only when it exists.

### 3.4 Portfolio home: **new, in irista style**
irista had no public index page. Reirista needs one as the portfolio landing page. It uses the album page's header, title block and footer, with the owner's name as the title, an optional bio in the meta line, and a grid of **album cards** (cover photo, title, photo count). The cards are laid out with the same justified algorithm, using each cover's aspect ratio. Everything stays within irista's visual vocabulary.

### 3.5 Owner library / timeline (admin, behind login): **[approx]**
Reconstructed from Canon marketing images:
```
┌────────┬───────────────────────────────────────────────┬────────┐
│ ▇MARK▇ │              [🖼 Timeline]  [❐ Albums]        │  +  ⋮  │ 56px white, soft shadow
└────────┴──────────────── red 2px underline on active ──┴────────┘
  4 May                                         (12px #7F7F7F)
  ┌───────────┐┌────┐┌────┐┌────┐
  │           │└────┘└────┘└────┘   justified grid per date group
  └───────────┘┌────┐┌────┐┌────┐
               └────┘└────┘└────┘
  12 May
```
- **Header:** our mark sits in a solid accent block on the left (irista's trade dress used red; Reirista uses its own mark and color). Tabs in the center show icons, with the label on hover or under 580px. On the right: **+** (upload) and **⋮** (settings, sign out).
- **Phone:** centered page title ("Photos"), a 2px accent rule under the header, date headers at 15px, and a floating upload button (circle with a 2px accent ring) at the bottom right.
- **Timeline:** photos grouped by capture date under date headers. The grid uses the same algorithm per group.
- **Albums tab:** album cards (as in 3.4), plus a "New album" card.
- **Selection:** clicking a tile's tick (`icon_selected`) selects it. A selection bar then offers Add to album, Download, Delete, and Set date.
- **Upload:** a drop overlay with an `<input type=file multiple>` fallback, and a progress list.
- **Empty states:** one simple line illustration plus one sentence, drawn by us, following the idea of irista's `empty-timeline` and `empty-gallery`.

---

## 4. Icon inventory (redrawn as our own SVG plus PNG sprite fallback)

Needed for v1: `arrow_back`, `arrow_left`, `arrow_right`, `playback_play/pause/next/previous`,
`fullscreen`, `fullscreen_exit`, `download`, `info`, `dots` (more), `close`, `add`, `upload`,
`timeline`, `galleries` (albums), `selected`, `rating` (star), `shutter` (aperture),
`clock_exif` (shutter/focal length), `iso`, `white_balance`, `flash`, `camera`, `lens`,
`calendar`, `share`, `link`, `trash`, `panorama`, `search`.

**Compatibility:** inline `<svg><use>` works on iOS 7 and Android 4.4 (Android's stock browser has had SVG since 3.0). Each icon button also carries a text label for screen readers, and a PNG sprite covers anything that fails to render SVG.

---

## 5. Labels (from irista's `en.json`, kept verbatim)

| Key | Text |
|---|---|
| shared by | By {name} |
| count | {n} photo / {n} photos |
| slideshow | Play slideshow |
| download | Download album |
| back | Back |
| info panel | Information |
| sections | Date · Format · File · Size · Dimensions · Camera · Lens · EXIF |
| EXIF | Aperture · Shutter speed · Focal length · ISO · White balance · Flash |

Strings live in one `en` file from day one, so other languages can be added later.

---

## 6. 1024×768 check

| Screen | Behavior at 1024×768 |
|---|---|
| Album page | Grid width 1024 − 2×16 margins, `minAR` 3; two 3:2 landscapes per row, about 325px tall; title at 80% width. No horizontal scroll. |
| Viewer | Stacked: photo area about 672px tall (viewport − 96px), info panel centered below. irista did exactly this at ≤1024px. |
| Library | Header fits: mark, 2 tabs, 2 icons, with room to spare. |
| Slideshow | 64px title fits; long titles wrap. |

---

## 6a. Extreme aspect ratios (Reirista additions)

irista only adapted to width. Reirista also adapts to height, so pages work on landscape
phones, short windows, 21:9 and 32:9 monitors, 9:21 phones and rotated monitors:

- **Footer at the bottom:** public pages use a full-height frame (`display: table`, since
  irista's flex column has min-height bugs on IE11). On short pages the footer sits at the
  bottom of the window; on long pages it follows the content.
- **Row height cap:** in the browser, the row-filling threshold becomes
  `max(minAR(width), (width − 2 × margin) ÷ (0.8 × height))`, so no grid row is taller than
  80% of the screen. A lone photo is capped the same way. The server can't know the height,
  so its first paint stays irista's 1024px layout, and at 1024×768 or taller the browser
  layout is unchanged too.
- **Viewer:** any portrait-shaped screen (aspect ≤ 1:1) uses irista's stacked layout, with
  the info panel below, as it already did at 1024px and under. In the stacked layout the
  script sizes the photo area to the photo: never taller than the screen, and without empty
  space around a wide photo on a tall phone. The photo has no
  padding at any size.
  Without JS, the CSS uses the photo's shape (`.wide` or `.tall`, set by the server).
- **Landscape phones:** in the library, the bottom tab bar moves back into the header, and
  the title block and slideshow title shrink.

Covered by `tools/test/aspect_checks.py` (10 viewports, JS on and off).

## 6b. Dark mode (Reirista addition)

irista had no dark theme. Reirista's extends irista's own dark surfaces (the `#333` viewer
and the `#0A0A0A` slideshow) to the rest of the site.

- **Default: follow the system.** `web/static/css/dark.css` holds only colour overrides and
  loads with `media="(prefers-color-scheme: dark)"`, so it needs no JavaScript and the light
  theme never flashes first. 2014-era browsers don't know the query and stay light.
- **Per-browser choice:** the footer (visitors) and Settings (owner) offer
  Auto / Light / Dark. The choice is a cookie (`reirista_theme`), and the server renders the
  stylesheet link to match: always loaded for Dark, not loaded for Light. Plain links, so it
  works without JavaScript, and Dark works on the 2014 floor too.
- **Head tags:** `color-scheme` (native form controls and scrollbars) and a `theme-color`
  per scheme (`#CC0000` light, `#161616` dark).
- **Palette:** page `#161616`, library `#121212`, surfaces `#1F1F1F`, lines `#333`,
  text `#E6E6E6` / `#CFCFCF` / `#A3A3A3`, accent text `#FF5C5C`. The logo and buttons keep
  irista red. The viewer is `#2B2B2B`, a touch deeper than irista's `#333`, so it reads
  as a layer above the page.
- **Contrast:** every text element in both themes meets WCAG AA (checked by
  `tools/test/theme_checks.py`). The `•` separators are decorative and hidden from screen
  readers.
- **Light-mode muted grey (changed 2026-11-28):** irista's `#7F7F7F` was 4.0:1 on white and
  3.5:1 on the `#F0F0F0` footer. Reirista uses `#6B6B6B`, the lightest grey that passes
  AA on all three light backgrounds (5.3:1 on white, 5.1:1 on `#FAFAFA`, 4.7:1 on `#F0F0F0`).

## 6c. Search, links and bulk edit (step 5)

irista's search lived in the unarchived library, so the layout is **[approx]**; the labels
("Search by tag, camera or lens", "Your filters", "Reset filters", "Edit tags") are irista's.

- **Search:** `/search` for visitors (published photos only), and the magnifier in the library
  header for the owner (everything). Words are matched in any script, all must match; they look in
  title, caption, camera, lens, album title and tags (the owner's search also covers file name and
  author). Filters: tag, camera, lens, minimum rating, from/to date. Plain GET forms: they work
  without JavaScript, and stepping through a result stays inside the results.
- **Tags are private** unless the owner turns on "Let visitors see and search by tags". Ratings
  show on public photo pages, as in irista's info panel.
- **Links:** page link, image link, HTML, BBCode and Markdown on published photos and albums.
  "Show visitors links and embed codes" (Settings) is on by default.
- **Bulk edit:** rating, tags, album, date (set or move), title, caption, author, copyright, on up to
  1000 photos (irista's limit). Nothing is pre-chosen, only filled-in fields change, and the JPEG
  files are never rewritten. The selection bar also gains Select all and Download.

## 7. Decisions

**Settled (2026-11-28):**
- **Accent color:** irista red is kept: `#EE0000` for accents and hover, `#CC0000` for the logo block.
- **Font:** Montserrat (SIL OFL), self-hosted as WOFF and TTF, weights 300/400/500.
- **Logo:** an "rI" monogram (lowercase r, capital I) in Montserrat Medium, white on a solid `#CC0000` square, in irista's header position. It is 32×32 in public headers and 56×56 in the library header. The favicon and home-screen icons use the same square. (Revised from the wordmark option A on 2026-11-28.) The I is kept as Montserrat's plain bar, without serifs, by choice.

**Still open:**
1. **Library [approx] screens:** any details you remember of the logged-in app (tab labels, menu contents) will make these closer to the original.
