# Canon RAW in Reirista

The owner can upload Canon RAW files. They are developed **in the browser**, on the
owner's own device, and only the finished JPEG is uploaded. The server never sees or
stores RAW data, so it stays a small static Go binary with no RAW libraries.

Code: `web/static/js/raw/` (ES5, runs in a Web Worker, falls back to the page itself).

| Format | Cameras | What happens |
|---|---|---|
| **CR2** | EOS, 2004–2020 | Full RAW decode and develop (UFRaw method) |
| **CRW** | EOS D30–300D/10D, PowerShots, 2000–2004 | Full RAW decode and develop (UFRaw method) |
| **CR2 sRAW/mRAW** | EOS, small-RAW modes | Camera's embedded full-size JPEG (already demosaiced in camera) |
| **CR3** | EOS R, M50 and later, 2018+ | Camera's embedded full-size JPEG: UFRaw cannot read CR3 (Canon's CRX codec) |

The upload page also offers **Use the camera's JPEG** for any RAW, an **Exposure**
control (UFRaw's, −1 to +1 EV), and **AHD** (UFRaw's default) or **PPG** (faster)
demosaicing. These choices are remembered in the browser.

## The develop, as UFRaw / nUFRaw do it with their defaults

Ported from UFRaw 0.22 (`ufraw_developer.c`, `ufraw_ufraw.c`, `dcraw_indi.c`,
`dcraw_api.cc`, and its copy of dcraw), then checked against a build of nUFRaw 0.43-3, the
maintained fork, whose camera tables and model overrides are used:

1. **Decode:** CR2 lossless JPEG with Canon's slice layout (`lossless_jpeg_load_raw`);
   CRW Canon compressed blocks with low bits (`canon_load_raw`, `parse_ciff`).
2. **Crop:** nUFRaw's Canon geometry table and per-model overrides. Cameras newer than the table use the
   camera's own image area (makernote SensorInfo).
3. **Black level:** the average of the masked (light-shielded) sensor border per CFA
   colour, then the minimum (`crop_masked_pixels`, `dcraw_api.cc`).
4. **White balance:** the camera's "as shot" levels from makernote ColorData
   (`parse_makernote` 0x4001), applied before demosaicing (`dcraw_finalize_raw`).
5. **Demosaic:** AHD (`ahd_interpolate_INDI`), or PPG.
6. **Highlights:** clipped at the green saturation point when the total exposure is 1 or
   more; below that, detail is restored in LCH (`develop_linear`), as UFRaw does.
7. **Exposure:** Canon EOS normalisation, 4095 ÷ the largest as-shot multiplier ×
   (white − black) ÷ white, times 2^EV.
8. **Colour:** the camera matrix (Adobe-derived `cam_xyz` from dcraw's `adobe_coeff`)
   converted to camera→sRGB (`cam_xyz_coeff`), with UFRaw's luminance compression
   above full scale.
9. **Tone:** UFRaw's linearised gamma curve, gamma 0.45, linearity 0.10.
10. **JPEG:** canvas encode at quality 85 (UFRaw's default), with a new EXIF block:
    make, model, lens, exposure, aperture, ISO, focal length, flash, white balance,
    capture date, orientation, author and copyright. The EXIF Software tag says how the
    file was made.

## How it was checked

**Against nUFRaw itself** (`tools/test/nufraw_compare.js`): 5D Mark III, 350D, 80D and 10D
CRW, each with AHD at −1, −0.5, 0, +0.5 and +1 EV and with PPG at 0 EV. In all 24 cases the sizes are
identical, 99.6–99.98% of 8-bit values are within 1 of nUFRaw's, the mean error is at most
0.08, and highlight colours match. The few larger differences (up to 33 at defaults, 204 on
the worst 80D pixels) are isolated AHD pixels; the cause was not traced, but tiny rounding
differences flipping AHD's direction choice would explain them.
nUFRaw was built from SourceForge's nufraw-0.43-3.tar.gz with `--with-gtk=no`, plus six
renamed exiv2 calls for exiv2 0.28. Run it with `OMP_NUM_THREADS=1`: its threaded PPG has a
data race and is not repeatable.

This comparison found and fixed an exposure error (images were up to 12% too bright), missing
highlight restoration at negative EV, unrecognised regional camera names (Rebel, Kiss), and
non-Bayer PowerShots that would have been developed with wrong colours.


`tools/test/raw_checks.js` (Node, needs `dcraw`) and
`tools/test/raw_upload_checks.py` (Chromium against a running server), on CC0 samples
from raw.pixls.us (5D Mark III, 350D, 80D, 7D sRAW, 10D CRW, EOS R CR3):

- **Raw values:** identical to `dcraw -D` for every pixel of every CR2 and CRW
  (22.4 million for the 5D Mark III).
- **Levels:** black level, white level and as-shot white balance match dcraw's.
- **Browser:** a 22 MP CR2 develops with AHD in about 6–8 s in desktop Chromium
  (about 1 s to decode).
- **End to end:** the uploaded JPEGs have the right size and full EXIF in Reirista's
  info panel, and the RAW file is never sent.

## Limits

- **UFRaw's look, including its flaws:** bright near-white areas can go faintly pink with
  Canon exposure normalisation (the 80D sample's sky). nUFRaw renders the same pink. Use the
  camera JPEG or a lower exposure where it shows.
- **Not Bayer:** PowerShot G1, Pro90, Pro70, A5, A50 and 600 use the camera JPEG. Only the
  four cameras above were compared; other models rely on the same code and tables.
- **Colour matrices:** 97 Canon models, the same set as nUFRaw 0.43-3. Regional names are
  resolved by Canon's model id. Other cameras use the 5D Mark III matrix, and the upload
  queue says "approximate colour".
- **Memory:** a 22–30 MP develop needs a few hundred MB, which is fine on a desktop.
  2014-era phones can run it in principle (ES5, typed arrays, workers), but it will be
  slow, and large canvases are halved automatically if the device can't hold them.
  The camera-JPEG option is light enough for any device.
- **No JavaScript:** RAW files can't be processed, and the server explains that when
  one is posted.

## Licensing

The ported code comes from UFRaw 0.22 (© Udi Fuchs, Dave Coffin) and the camera data from
nUFRaw 0.43-3 (© Dave Coffin, Udi Fuchs and the nUFRaw authors), both GPL-2.0-or-later.
That licence allows including them in Reirista, which is
AGPL-3.0. The file headers in `web/static/js/raw/` say which parts came from where.
