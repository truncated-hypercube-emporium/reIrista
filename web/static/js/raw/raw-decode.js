/*
 * Reirista RAW developer: decodes Canon RAW files in the browser and develops them
 * the way UFRaw does, so the owner can upload a finished JPEG.
 *
 * Ported to ES5 from UFRaw 0.22 and checked against nUFRaw 0.43-3 (ufraw_developer.c, dcraw_indi.c, dcraw_api.cc and
 * its copy of dcraw.cc), (c) Udi Fuchs and Dave Coffin, GPL-2.0-or-later, and
 * distributed here as part of Reirista under AGPL-3.0.
 *
 *   CR2  (2004-2020 EOS):  full RAW decode (lossless JPEG with CR2 slices) + develop
 *   CRW  (2000-2004 EOS):  full RAW decode (Canon compressed CIFF) + develop
 *   CR3, sRAW/mRAW CR2:    the camera's embedded full-size JPEG (UFRaw cannot read
 *                          CR3, and sRAW is already demosaiced in camera)
 *
 * Develop pipeline, as UFRaw with its defaults:
 *   black level (masked sensor border) -> camera ("as shot") white balance ->
 *   AHD demosaic (or PPG) -> highlight clip -> Canon exposure normalisation ->
 *   camera matrix to sRGB -> UFRaw gamma curve (gamma 0.45, linearity 0.10)
 *
 * Works in a Web Worker and in Node (for tests). No DOM use, ES5 only.
 */
(function (root) {
  "use strict";

  var DATA = root.ReiristaCanonData;

  // ---------------------------------------------------------------- byte reader
  function Reader(buf, le) {
    this.buf = buf;
    this.u8 = new Uint8Array(buf);
    this.dv = new DataView(buf);
    this.le = le !== false;
  }
  Reader.prototype.u16 = function (o) { return this.dv.getUint16(o, this.le); };
  Reader.prototype.u32 = function (o) { return this.dv.getUint32(o, this.le); };
  Reader.prototype.i32 = function (o) { return this.dv.getInt32(o, this.le); };
  Reader.prototype.str = function (o, n) {
    var s = "", i, c;
    for (i = 0; i < n && o + i < this.u8.length; i++) {
      c = this.u8[o + i];
      if (c === 0) { break; }
      s += String.fromCharCode(c);
    }
    return s.replace(/\s+$/, "");
  };
  Reader.prototype.tag4 = function (o) {
    return String.fromCharCode(this.u8[o], this.u8[o + 1], this.u8[o + 2], this.u8[o + 3]);
  };

  function RawError(msg) { this.message = msg; this.name = "RawError"; }
  RawError.prototype = new Error();

  // ---------------------------------------------------------------- TIFF
  var TYPE_SIZE = [0, 1, 1, 2, 4, 8, 1, 1, 2, 4, 8, 4, 8];

  function readIFD(r, off) {
    if (off <= 0 || off + 2 > r.u8.length) { return null; }
    var n = r.u16(off), tags = {}, i, e, type, count, size, vo;
    if (n > 1000) { return null; }
    for (i = 0; i < n; i++) {
      e = off + 2 + i * 12;
      type = r.u16(e + 2);
      count = r.u32(e + 4);
      size = (TYPE_SIZE[type] || 1) * count;
      vo = size > 4 ? r.u32(e + 8) : e + 8;
      tags[r.u16(e)] = { type: type, count: count, off: vo };
    }
    return { tags: tags, next: r.u32(off + 2 + n * 12) };
  }

  function tagNum(r, t, i) {
    if (!t) { return 0; }
    var o = t.off + (TYPE_SIZE[t.type] || 1) * (i || 0);
    switch (t.type) {
      case 1: case 7: return r.u8[o];
      case 3: return r.u16(o);
      case 4: return r.u32(o);
      case 8: return r.dv.getInt16(o, r.le);
      case 9: return r.i32(o);
      case 5: return r.u32(o + 4) ? r.u32(o) / r.u32(o + 4) : 0;
      case 10: return r.i32(o + 4) ? r.i32(o) / r.i32(o + 4) : 0;
    }
    return 0;
  }
  function tagRational(r, t) {
    if (!t || (t.type !== 5 && t.type !== 10)) { return null; }
    return [r.u32(t.off), r.u32(t.off + 4)];
  }
  function tagStr(r, t) { return t ? r.str(t.off, t.count) : ""; }
  function tagShorts(r, t) {
    var out = [], i;
    if (!t) { return out; }
    for (i = 0; i < t.count; i++) { out.push(tagNum(r, t, i)); }
    return out;
  }

  // Standard EXIF fields Reirista shows, read from IFD0 / Exif IFD / Canon makernote.
  function readExif(r, ifd0, exif, mk) {
    var t0 = ifd0 ? ifd0.tags : {}, te = exif ? exif.tags : {}, tm = mk ? mk.tags : {};
    var info = {
      make: tagStr(r, t0[0x10F]) || "Canon",
      model: tagStr(r, t0[0x110]),
      orientation: tagNum(r, t0[0x112]) || 1,
      dateTime: tagStr(r, t0[0x132]),
      artist: tagStr(r, t0[0x13B]),
      copyright: tagStr(r, t0[0x8298]),
      exposure: tagRational(r, te[0x829A]),
      fnumber: tagRational(r, te[0x829D]),
      iso: tagNum(r, te[0x8827]),
      dateTimeOriginal: tagStr(r, te[0x9003]),
      flash: te[0x9209] ? tagNum(r, te[0x9209]) : -1,
      focal: tagRational(r, te[0x920A]),
      whiteBalance: te[0xA403] ? tagNum(r, te[0xA403]) : -1,
      lens: tagStr(r, te[0xA434]) || tagStr(r, tm[0x0095])
    };
    if (info.orientation < 1 || info.orientation > 8) { info.orientation = 1; }
    return info;
  }

  // ---------------------------------------------------------------- Huffman (dcraw make_decoder_ref)
  // Table: [0] = max code length; [1 + code] = length << 8 | value.
  function makeDecoder(u8, p) {
    var count = [], max, len, h, i, j, huff;
    for (i = 1; i <= 16; i++) { count[i] = u8[p + i - 1]; }
    p += 16;
    for (max = 16; max && !count[max]; max--) { /* find longest code */ }
    huff = new Uint16Array(1 + (1 << max));
    huff[0] = max;
    for (h = len = 1; len <= max; len++) {
      for (i = 0; i < count[len]; i++, p++) {
        for (j = 0; j < 1 << (max - len); j++) {
          if (h <= 1 << max) { huff[h++] = len << 8 | u8[p]; }
        }
      }
    }
    return { huff: huff, next: p };
  }

  // ---------------------------------------------------------------- bit reader (dcraw getbithuff)
  function Bits(u8, pos, end, zeroAfterFF) {
    this.u8 = u8; this.pos = pos; this.end = end; this.zff = zeroAfterFF;
    this.buf = 0; this.vbits = 0; this.reset = false;
  }
  Bits.prototype.fill = function (n) {
    var u8 = this.u8, c;
    while (!this.reset && this.vbits < n && this.pos < this.end) {
      c = u8[this.pos++];
      if (this.zff && c === 0xFF) {
        if (u8[this.pos++] !== 0) { this.reset = true; break; }
      }
      this.buf = (this.buf << 8 | c) >>> 0;
      this.vbits += 8;
    }
    if (this.vbits < n) { // past the end or at a marker: pad with zeros (dcraw would derror)
      this.buf = (this.buf << (n - this.vbits)) >>> 0;
      this.vbits = n;
    }
  };
  Bits.prototype.get = function (n) {
    if (n === 0) { return 0; }
    if (this.vbits < n) { this.fill(n); }
    var v = (this.buf << (32 - this.vbits)) >>> (32 - n);
    this.vbits -= n;
    return v;
  };
  Bits.prototype.huff = function (huff) {
    var n = huff[0];
    if (this.vbits < n) { this.fill(n); }
    var e = huff[1 + ((this.buf << (32 - this.vbits)) >>> (32 - n))];
    this.vbits -= e >> 8;
    return e & 0xFF;
  };
  Bits.prototype.restart = function () { this.buf = 0; this.vbits = 0; this.reset = false; };

  // ---------------------------------------------------------------- lossless JPEG (dcraw ljpeg_*)
  function ljpegStart(u8, p, end) {
    var jh = { restart: 1e15, huff: [], psv: 1, bits: 0, high: 0, wide: 0, clrs: 0, sraw: 0 };
    if (u8[p] !== 0xFF || u8[p + 1] !== 0xD8) { throw new RawError("raw data is not a lossless JPEG"); }
    p += 2;
    var tag, len, d, c, t;
    do {
      tag = u8[p] << 8 | u8[p + 1];
      len = (u8[p + 2] << 8 | u8[p + 3]) - 2;
      if (tag <= 0xFF00 || len < 0) { throw new RawError("bad lossless JPEG header"); }
      d = p + 4;
      switch (tag) {
        case 0xFFC3:
          jh.sraw = ((u8[d + 7] >> 4) * (u8[d + 7] & 15) - 1) & 3;
          /* falls through */
        case 0xFFC1:
        case 0xFFC0:
          jh.bits = u8[d];
          jh.high = u8[d + 1] << 8 | u8[d + 2];
          jh.wide = u8[d + 3] << 8 | u8[d + 4];
          jh.clrs = u8[d + 5] + jh.sraw;
          break;
        case 0xFFC4:
          while (d < p + 4 + len && !((c = u8[d++]) & -20)) {
            t = makeDecoder(u8, d);
            jh.huff[c] = t.huff;
            d = t.next;
          }
          break;
        case 0xFFDA:
          jh.psv = u8[d + 1 + u8[d] * 2];
          jh.bits -= u8[d + 3 + u8[d] * 2] & 15;
          break;
        case 0xFFDD:
          jh.restart = u8[d] << 8 | u8[d + 1];
          break;
      }
      p += 4 + len;
    } while (tag !== 0xFFDA && p < end);
    for (c = 0; c < 19; c++) { if (!jh.huff[c + 1]) { jh.huff[c + 1] = jh.huff[c]; } }
    if (!jh.huff[0] || jh.clrs < 1 || jh.clrs > 6) { throw new RawError("unsupported lossless JPEG"); }
    jh.data = p;
    return jh;
  }

  // Decodes every row and hands it to onRow(jrow, rowValues). Port of dcraw ljpeg_row.
  function ljpegDecode(u8, jh, end, onRow) {
    var bits = new Bits(u8, jh.data, end, true), wide = jh.wide, clrs = jh.clrs, jwide = wide * clrs;
    var rows = [new Int32Array(jwide), new Int32Array(jwide)], vpred = [0, 0, 0, 0, 0, 0];
    var jrow, col, c, i, len, diff, pred, cur, prev, half = 1 << (jh.bits - 1), psv = jh.psv, huffs = jh.huff;
    for (jrow = 0; jrow < jh.high; jrow++) {
      if ((jrow * wide) % jh.restart === 0) {
        for (c = 0; c < 6; c++) { vpred[c] = half; }
        if (jrow) { // skip to the restart marker
          bits.pos -= 2;
          while (bits.pos < end - 1 && !(u8[bits.pos] === 0xFF && (u8[bits.pos + 1] & 0xF0) === 0xD0)) { bits.pos++; }
          bits.pos += 2;
        }
        bits.restart();
      }
      cur = rows[jrow & 1];
      prev = rows[(jrow + 1) & 1];
      for (col = 0, i = 0; col < wide; col++) {
        for (c = 0; c < clrs; c++, i++) {
          len = bits.huff(huffs[c]);
          if (len === 16) {
            diff = -32768;
          } else {
            diff = bits.get(len);
            if (len && (diff & (1 << (len - 1))) === 0) { diff -= (1 << len) - 1; }
          }
          if (col) { pred = cur[i - clrs]; } else { pred = (vpred[c] += diff) - diff; }
          if (jrow && col) {
            switch (psv) {
              case 1: break;
              case 2: pred = prev[i]; break;
              case 3: pred = prev[i - clrs]; break;
              case 4: pred = pred + prev[i] - prev[i - clrs]; break;
              case 5: pred = pred + ((prev[i] - prev[i - clrs]) >> 1); break;
              case 6: pred = prev[i] + ((pred - prev[i - clrs]) >> 1); break;
              case 7: pred = (pred + prev[i]) >> 1; break;
              default: pred = 0;
            }
          }
          cur[i] = (pred + diff) & 0xFFFF;
        }
      }
      onRow(jrow, cur);
    }
  }

  // Raw mosaic from a CR2 raw IFD (dcraw lossless_jpeg_load_raw with cr2_slice).
  function loadCR2Raw(r, rawIFD) {
    var t = rawIFD.tags, start = tagNum(r, t[0x111]), size = tagNum(r, t[0x117]);
    if (!start || !size) { throw new RawError("no raw image data in this CR2"); }
    var end = Math.min(start + size, r.u8.length);
    var jh = ljpegStart(r.u8, start, end);
    if (jh.sraw) { return { sraw: true }; }
    var slice = t[0xC640] ? tagShorts(r, t[0xC640]) : [0, 0, 0];
    var jwide = jh.wide * jh.clrs, rh = jh.high;
    var rw = slice[0] ? slice[0] * slice[1] + slice[2] : jwide;
    if (slice[0] === 0) { slice = [0, 0, 0]; }
    var raw = new Uint16Array(rw * rh), s0 = slice[0], s1 = slice[1], s2 = slice[2], maxv = 0;
    // dcraw walks the JPEG samples through the slices: slice i is s1 wide (the last
    // one s2) and full height. Same mapping, kept as counters instead of divisions.
    var sl = 0, sw = s0 ? (s0 > 0 ? s1 : s2) : rw, sx = 0, srow = 0, sbase = 0, row = 0, col = 0;
    var shift3984 = rw === 3984;
    ljpegDecode(r.u8, jh, end, function (jrow, vals) {
      var jcol, val, rr, cc;
      for (jcol = 0; jcol < jwide; jcol++) {
        val = vals[jcol];
        if (val > maxv) { maxv = val; }
        if (s0) {
          rr = srow; cc = sbase + sx;
          if (++sx >= sw) {
            sx = 0;
            if (++srow >= rh) { srow = 0; sl++; sbase += s1; sw = sl >= s0 ? s2 : s1; }
          }
        } else {
          rr = row; cc = col;
          if (++col >= rw) { col = 0; row++; }
        }
        if (shift3984 && (cc -= 2) < 0) { cc += rw; rr--; }
        if (rr >= 0 && rr < rh) { raw[rr * rw + cc] = val; }
      }
    });
    var atMax = 0, i;
    for (i = 0; i < raw.length; i++) { if (raw[i] === maxv) { atMax++; } }
    return { raw: raw, rawWidth: rw, rawHeight: rh, bits: jh.bits, max: maxv, atMax: atMax };
  }

  // ---------------------------------------------------------------- colour (dcraw cam_xyz_coeff)
  var XYZ_RGB = [[0.412453, 0.357580, 0.180423], [0.212671, 0.715160, 0.072169], [0.019334, 0.119193, 0.950227]];
  var D65 = [0.950456, 1, 1.088754];

  function invert3(m) {
    var a = m[0][0], b = m[0][1], c = m[0][2], d = m[1][0], e = m[1][1], f = m[1][2], g = m[2][0], h = m[2][1], k = m[2][2];
    var det = a * (e * k - f * h) - b * (d * k - f * g) + c * (d * h - e * g);
    return [[(e * k - f * h) / det, (c * h - b * k) / det, (b * f - c * e) / det],
            [(f * g - d * k) / det, (a * k - c * g) / det, (c * d - a * f) / det],
            [(d * h - e * g) / det, (b * g - a * h) / det, (a * e - b * d) / det]];
  }

  // cam_xyz (x10000, 3x3) -> rgb_cam (camera RGB to linear sRGB) and daylight multipliers.
  function camXyzCoeff(camXyz) {
    var camRgb = [[0, 0, 0], [0, 0, 0], [0, 0, 0]], preMul = [0, 0, 0], i, j, k, num;
    for (i = 0; i < 3; i++) {
      for (j = 0; j < 3; j++) {
        for (k = 0; k < 3; k++) { camRgb[i][j] += camXyz[i * 3 + k] / 10000 * XYZ_RGB[k][j]; }
      }
    }
    for (i = 0; i < 3; i++) {
      for (num = 0, j = 0; j < 3; j++) { num += camRgb[i][j]; }
      for (j = 0; j < 3; j++) { camRgb[i][j] /= num; }
      preMul[i] = 1 / num;
    }
    return { rgbCam: invert3(camRgb), preMul: preMul };
  }

  function findCamera(model, modelId) {
    // dcraw identify(): the numeric model id wins over the (regional) model name
    var byId = modelId >= 0x80000000 ? DATA.modelIds[String(modelId - 0x80000000)] : null;
    if (byId) { model = byId; }
    var name = /^Canon /.test(model) ? model : "Canon " + model, best = null, k;
    for (k in DATA.matrices) {
      if (DATA.matrices.hasOwnProperty(k) && name.indexOf(k) === 0 && (!best || k.length > best.length)) { best = k; }
    }
    return best;
  }

  // ---------------------------------------------------------------- CFA helpers
  // dcraw FC(): colour at (row, col) of the cropped image for a 32-bit "filters" pattern.
  function fcTable(filters) {
    var t = new Uint8Array(16), r, c;
    for (r = 0; r < 8; r++) {
      for (c = 0; c < 2; c++) { t[r * 2 + c] = (filters >>> ((((r << 1) & 14) | c) << 1)) & 3; }
    }
    return t;
  }

  // ---------------------------------------------------------------- geometry, black, white balance
  function geometry(rw, rh, sensorInfo, info, modelId) {
    var g = null, i, row;
    for (i = 0; i < DATA.geometry.length; i++) {
      row = DATA.geometry[i];
      if (row[0] === rw && row[1] === rh) { g = row; break; }
    }
    var out = { filters: 0x94949494, masks: [0, 0, 0, 0] };
    if (g) {
      out.left = g[2]; out.top = g[3];
      out.width = rw - g[2] - (g[4] || 0);
      out.height = rh - g[3] - (g[5] || 0);
      out.masks = [g[6] || 0, g[7] || 0, g[8] || 0, g[9] || 0];
      if (g[10]) { out.filters = (g[10] * 0x01010101) >>> 0; }
      out.source = "nUFRaw table";
    } else if (sensorInfo && sensorInfo.length > 8 && sensorInfo[7] > sensorInfo[5]) {
      // Canon makernote 0xE0 SensorInfo: left/top/right/bottom borders of the image area.
      out.left = sensorInfo[5]; out.top = sensorInfo[6];
      out.width = sensorInfo[7] - sensorInfo[5] + 1;
      out.height = sensorInfo[8] - sensorInfo[6] + 1;
      out.source = "camera sensor info";
    } else {
      out.left = 0; out.top = 0; out.width = rw; out.height = rh; out.source = "full sensor";
    }
    // Per-model overrides from dcraw identify()
    var model = (info && info.model) || "";
    if (modelId && ((modelId | 0x20000) >>> 0) === 0x2720000) { out.left = 8; out.top = 16; }
    if (/EOS 80D$/.test(model) && g) { out.top -= 2; out.height += 2; }
    if (/PowerShot SX220 HS$/.test(model)) { out.masks[3] = 4; }
    // Keep the Bayer phase: dcraw's filters describe the cropped image.
    return out;
  }

  // Black level from the masked (light-shielded) border, as dcraw crop_masked_pixels:
  // per CFA position, then UFRaw folds it into one value (the minimum).
  function blackLevel(raw, rw, rh, geo, fc4) {
    var m = geo.masks, regions = [], sum = [0, 0, 0, 0], cnt = [0, 0, 0, 0], zero = 0;
    var top = geo.top, bot = geo.top + geo.height, i, row, col, c, v, rg;
    // mask[0][1] = mask[1][1] += 2 ... (dcraw's own quirk: both start from the second entry)
    var l0 = m[2] + 2, r0 = geo.left - m[1] - 2, l1 = geo.left + geo.width + m[2] + 2, r1 = rw - m[3];
    if (geo.source !== "nUFRaw table") {
      // Newer cameras: the sensor-info borders mark the image area, not the end of the
      // masked area, so measure a band well inside it (every Canon mask is wider).
      l0 = 4; r0 = Math.min(geo.left - 12, 132); l1 = r1 = 0;
    }
    regions.push([top, l0, bot, r0], [top, l1, bot, r1]);
    for (i = 0; i < regions.length; i++) {
      rg = regions[i];
      for (row = Math.max(rg[0], 0); row < Math.min(rg[2], rh); row++) {
        for (col = Math.max(rg[1], 0); col < Math.min(rg[3], rw); col++) {
          c = fc4[((row - top) & 7) * 2 + ((col - geo.left) & 1)];
          v = raw[row * rw + col];
          sum[c] += v; cnt[c]++;
          if (!v) { zero++; }
        }
      }
    }
    if (zero < cnt[0] && cnt[1] && cnt[2] && cnt[3]) {
      var b = Infinity;
      for (c = 0; c < 4; c++) { b = Math.min(b, Math.floor(sum[c] / cnt[c])); }
      return b;
    }
    return 0;
  }

  // Canon makernote 0x4001 ColorData: "as shot" RGGB levels (dcraw parse_makernote).
  function camMul(r, mk) {
    var t = mk && mk.tags[0x4001];
    if (!t || t.count <= 500) { return null; }
    var len = t.count, i = len === 582 ? 50 : len === 653 ? 68 : len === 5120 ? 142 : 126;
    var o = t.off + i, mul = [0, 0, 0, 0], c;
    for (c = 0; c < 4; c++) { mul[c ^ (c >> 1)] = r.u16(o + c * 2); }
    return mul; // [R, G, B, G2]
  }

  // ---------------------------------------------------------------- demosaic (dcraw_indi.c)
  function borderInterpolate(img, w, h, fc, border) {
    var row, col, y, x, f, c, sum = new Int32Array(8), p;
    for (row = 0; row < h; row++) {
      for (col = 0; col < w; col++) {
        if (col === border && row >= border && row < h - border) { col = w - border; }
        for (c = 0; c < 8; c++) { sum[c] = 0; }
        for (y = row - 1; y !== row + 2; y++) {
          for (x = col - 1; x !== col + 2; x++) {
            if (y >= 0 && y < h && x >= 0 && x < w) {
              f = fc[(y & 7) * 2 + (x & 1)];
              sum[f] += img[(y * w + x) * 3 + f];
              sum[f + 4]++;
            }
          }
        }
        f = fc[(row & 7) * 2 + (col & 1)];
        p = (row * w + col) * 3;
        for (c = 0; c < 3; c++) { if (c !== f && sum[c + 4]) { img[p + c] = (sum[c] / sum[c + 4]) | 0; } }
      }
    }
  }

  function clip16(v) { return v < 0 ? 0 : v > 65535 ? 65535 : v; }
  function ulim(v, a, b) { var lo = a < b ? a : b, hi = a < b ? b : a; return v < lo ? lo : v > hi ? hi : v; }

  function ppgInterpolate(img, w, h, fc) {
    var dir = [1, w, -1, -w, 1], row, col, c, d, i, p, diff = [0, 0], guess = [0, 0], dd;
    borderInterpolate(img, w, h, fc, 3);
    for (row = 3; row < h - 3; row++) { // green
      col = 3 + (fc[(row & 7) * 2 + 1] & 1);
      c = fc[(row & 7) * 2 + (col & 1)];
      for (; col < w - 3; col += 2) {
        p = row * w + col;
        for (i = 0; i < 2; i++) {
          d = dir[i];
          guess[i] = (img[(p - d) * 3 + 1] + img[p * 3 + c] + img[(p + d) * 3 + 1]) * 2 - img[(p - 2 * d) * 3 + c] - img[(p + 2 * d) * 3 + c];
          diff[i] = (Math.abs(img[(p - 2 * d) * 3 + c] - img[p * 3 + c]) + Math.abs(img[(p + 2 * d) * 3 + c] - img[p * 3 + c]) +
                     Math.abs(img[(p - d) * 3 + 1] - img[(p + d) * 3 + 1])) * 3 +
                    (Math.abs(img[(p + 3 * d) * 3 + 1] - img[(p + d) * 3 + 1]) + Math.abs(img[(p - 3 * d) * 3 + 1] - img[(p - d) * 3 + 1])) * 2;
        }
        i = diff[0] > diff[1] ? 1 : 0;
        d = dir[i];
        img[p * 3 + 1] = ulim(guess[i] >> 2, img[(p + d) * 3 + 1], img[(p - d) * 3 + 1]);
      }
    }
    for (row = 1; row < h - 1; row++) { // red and blue at green pixels
      col = 1 + (fc[(row & 7) * 2 + 0] & 1);
      c = fc[(row & 7) * 2 + ((col + 1) & 1)];
      for (; col < w - 1; col += 2) {
        p = row * w + col;
        for (i = 0, dd = c; i < 2; dd = 2 - dd, i++) {
          d = dir[i];
          img[p * 3 + dd] = clip16((img[(p - d) * 3 + dd] + img[(p + d) * 3 + dd] + 2 * img[p * 3 + 1] - img[(p - d) * 3 + 1] - img[(p + d) * 3 + 1]) >> 1);
        }
      }
    }
    for (row = 1; row < h - 1; row++) { // blue at red and vice versa
      col = 1 + (fc[(row & 7) * 2 + 1] & 1);
      c = 2 - fc[(row & 7) * 2 + (col & 1)];
      for (; col < w - 1; col += 2) {
        p = row * w + col;
        for (i = 0; i < 2; i++) {
          d = dir[i] + dir[i + 1];
          diff[i] = Math.abs(img[(p - d) * 3 + c] - img[(p + d) * 3 + c]) + Math.abs(img[(p - d) * 3 + 1] - img[p * 3 + 1]) + Math.abs(img[(p + d) * 3 + 1] - img[p * 3 + 1]);
          guess[i] = img[(p - d) * 3 + c] + img[(p + d) * 3 + c] + 2 * img[p * 3 + 1] - img[(p - d) * 3 + 1] - img[(p + d) * 3 + 1];
        }
        img[p * 3 + c] = diff[0] !== diff[1] ? clip16(guess[diff[0] > diff[1] ? 1 : 0] >> 1) : clip16((guess[0] + guess[1]) >> 2);
      }
    }
  }

  // AHD, UFRaw's default (dcraw_indi.c ahd_interpolate_INDI), tile size 512.
  // Split into one small function per stage so the JIT optimises each of them.
  var AHD_TS = 512;

  function ahdGreen(img, w, h, fc, top, left, rgb, plane) {
    var TS = AHD_TS, W3 = w * 3, row, col, c, pix, rix, val, lo, hi, n1, n2;
    for (row = top; row < top + TS && row < h - 2; row++) {
      col = left + (fc[(row & 7) * 2 + (left & 1)] & 1);
      c = fc[(row & 7) * 2 + (col & 1)];
      for (; col < left + TS && col < w - 2; col += 2) {
        pix = (row * w + col) * 3;
        rix = ((row - top) * TS + (col - left)) * 3 + 1;
        n1 = img[pix - 2]; n2 = img[pix + 4];
        val = ((n1 + img[pix + c] + n2) * 2 - img[pix - 6 + c] - img[pix + 6 + c]) >> 2;
        if (n1 < n2) { lo = n1; hi = n2; } else { lo = n2; hi = n1; }
        rgb[rix] = val < lo ? lo : val > hi ? hi : val;
        n1 = img[pix - W3 + 1]; n2 = img[pix + W3 + 1];
        val = ((n1 + img[pix + c] + n2) * 2 - img[pix - 2 * W3 + c] - img[pix + 2 * W3 + c]) >> 2;
        if (n1 < n2) { lo = n1; hi = n2; } else { lo = n2; hi = n1; }
        rgb[plane + rix] = val < lo ? lo : val > hi ? hi : val;
      }
    }
  }

  function ahdRedBlueLab(img, w, h, fc, top, left, rgb, lab, d, cbrt, x) {
    var TS = AHD_TS, TS3 = TS * 3, W3 = w * 3, row, col, c, pix, rix, val, R, G, B, X, Y, Z, off = d * TS * TS * 3;
    for (row = top + 1; row < top + TS - 1 && row < h - 3; row++) {
      for (col = left + 1; col < left + TS - 1 && col < w - 3; col++) {
        pix = (row * w + col) * 3;
        rix = off + ((row - top) * TS + (col - left)) * 3;
        if ((c = 2 - fc[(row & 7) * 2 + (col & 1)]) === 1) {
          c = fc[((row + 1) & 7) * 2 + (col & 1)];
          val = img[pix + 1] + ((img[pix - 3 + 2 - c] + img[pix + 3 + 2 - c] - rgb[rix - 2] - rgb[rix + 4]) >> 1);
          rgb[rix + 2 - c] = val < 0 ? 0 : val > 65535 ? 65535 : val;
          val = img[pix + 1] + ((img[pix - W3 + c] + img[pix + W3 + c] - rgb[rix - TS3 + 1] - rgb[rix + TS3 + 1]) >> 1);
        } else {
          val = rgb[rix + 1] + ((img[pix - W3 - 3 + c] + img[pix - W3 + 3 + c] + img[pix + W3 - 3 + c] + img[pix + W3 + 3 + c] -
                 rgb[rix - TS3 - 2] - rgb[rix - TS3 + 4] - rgb[rix + TS3 - 2] - rgb[rix + TS3 + 4] + 1) >> 2);
        }
        rgb[rix + c] = val < 0 ? 0 : val > 65535 ? 65535 : val;
        c = fc[(row & 7) * 2 + (col & 1)];
        rgb[rix + c] = img[pix + c];
        // cielab_INDI
        R = rgb[rix]; G = rgb[rix + 1]; B = rgb[rix + 2];
        X = 0.5 + x[0] * R + x[1] * G + x[2] * B;
        Y = 0.5 + x[3] * R + x[4] * G + x[5] * B;
        Z = 0.5 + x[6] * R + x[7] * G + x[8] * B;
        X = cbrt[X < 0 ? 0 : X > 65535 ? 65535 : X | 0];
        Y = cbrt[Y < 0 ? 0 : Y > 65535 ? 65535 : Y | 0];
        Z = cbrt[Z < 0 ? 0 : Z > 65535 ? 65535 : Z | 0];
        lab[rix] = 64 * (116 * Y - 16);
        lab[rix + 1] = 64 * 500 * (X - Y);
        lab[rix + 2] = 64 * 200 * (Y - Z);
      }
    }
  }

  function ahdHomogeneity(w, h, top, left, lab, homo) {
    var TS = AHD_TS, TS3 = TS * 3, plane = TS * TS * 3, row, col, tr, tc, i, j, k, t1, t2, leps, abeps;
    var L0, A0, B0, L1, A1, B1, l00, l01, l02, l03, l10, l11, l12, l13, a00, a01, a02, a03, a10, a11, a12, a13;
    for (row = top + 2; row < top + TS - 2 && row < h - 4; row++) {
      tr = row - top;
      for (col = left + 2; col < left + TS - 2 && col < w - 4; col++) {
        tc = col - left;
        i = (tr * TS + tc) * 3;
        j = i + plane;
        L0 = lab[i]; A0 = lab[i + 1]; B0 = lab[i + 2]; L1 = lab[j]; A1 = lab[j + 1]; B1 = lab[j + 2];
        l00 = L0 - lab[i - 3]; if (l00 < 0) { l00 = -l00; }
        l01 = L0 - lab[i + 3]; if (l01 < 0) { l01 = -l01; }
        l02 = L0 - lab[i - TS3]; if (l02 < 0) { l02 = -l02; }
        l03 = L0 - lab[i + TS3]; if (l03 < 0) { l03 = -l03; }
        t1 = A0 - lab[i - 2]; t2 = B0 - lab[i - 1]; a00 = t1 * t1 + t2 * t2;
        t1 = A0 - lab[i + 4]; t2 = B0 - lab[i + 5]; a01 = t1 * t1 + t2 * t2;
        t1 = A0 - lab[i - TS3 + 1]; t2 = B0 - lab[i - TS3 + 2]; a02 = t1 * t1 + t2 * t2;
        t1 = A0 - lab[i + TS3 + 1]; t2 = B0 - lab[i + TS3 + 2]; a03 = t1 * t1 + t2 * t2;
        l10 = L1 - lab[j - 3]; if (l10 < 0) { l10 = -l10; }
        l11 = L1 - lab[j + 3]; if (l11 < 0) { l11 = -l11; }
        l12 = L1 - lab[j - TS3]; if (l12 < 0) { l12 = -l12; }
        l13 = L1 - lab[j + TS3]; if (l13 < 0) { l13 = -l13; }
        t1 = A1 - lab[j - 2]; t2 = B1 - lab[j - 1]; a10 = t1 * t1 + t2 * t2;
        t1 = A1 - lab[j + 4]; t2 = B1 - lab[j + 5]; a11 = t1 * t1 + t2 * t2;
        t1 = A1 - lab[j - TS3 + 1]; t2 = B1 - lab[j - TS3 + 2]; a12 = t1 * t1 + t2 * t2;
        t1 = A1 - lab[j + TS3 + 1]; t2 = B1 - lab[j + TS3 + 2]; a13 = t1 * t1 + t2 * t2;
        t1 = l00 > l01 ? l00 : l01; t2 = l12 > l13 ? l12 : l13; leps = t1 < t2 ? t1 : t2;
        t1 = a00 > a01 ? a00 : a01; t2 = a12 > a13 ? a12 : a13; abeps = t1 < t2 ? t1 : t2;
        k = tr * TS + tc;
        homo[k] = (l00 <= leps && a00 <= abeps ? 1 : 0) + (l01 <= leps && a01 <= abeps ? 1 : 0) +
                  (l02 <= leps && a02 <= abeps ? 1 : 0) + (l03 <= leps && a03 <= abeps ? 1 : 0);
        homo[TS * TS + k] = (l10 <= leps && a10 <= abeps ? 1 : 0) + (l11 <= leps && a11 <= abeps ? 1 : 0) +
                            (l12 <= leps && a12 <= abeps ? 1 : 0) + (l13 <= leps && a13 <= abeps ? 1 : 0);
      }
    }
  }

  function ahdCombine(img, w, h, top, left, rgb, homo) {
    var TS = AHD_TS, TT = TS * TS, plane = TT * 3, row, col, tr, tc, k, hm0, hm1, pix, rix, q;
    for (row = top + 3; row < top + TS - 3 && row < h - 5; row++) {
      tr = row - top;
      for (col = left + 3; col < left + TS - 3 && col < w - 5; col++) {
        tc = col - left;
        k = tr * TS + tc;
        hm0 = homo[k - TS - 1] + homo[k - TS] + homo[k - TS + 1] + homo[k - 1] + homo[k] + homo[k + 1] + homo[k + TS - 1] + homo[k + TS] + homo[k + TS + 1];
        q = k + TT;
        hm1 = homo[q - TS - 1] + homo[q - TS] + homo[q - TS + 1] + homo[q - 1] + homo[q] + homo[q + 1] + homo[q + TS - 1] + homo[q + TS] + homo[q + TS + 1];
        pix = (row * w + col) * 3;
        rix = k * 3;
        if (hm0 !== hm1) {
          if (hm1 > hm0) { rix += plane; }
          img[pix] = rgb[rix]; img[pix + 1] = rgb[rix + 1]; img[pix + 2] = rgb[rix + 2];
        } else {
          img[pix] = (rgb[rix] + rgb[plane + rix]) >> 1;
          img[pix + 1] = (rgb[rix + 1] + rgb[plane + rix + 1]) >> 1;
          img[pix + 2] = (rgb[rix + 2] + rgb[plane + rix + 2]) >> 1;
        }
      }
    }
  }

  function ahdInterpolate(img, w, h, fc, rgbCam, progress) {
    var TS = AHD_TS, cbrt = new Float32Array(0x10000), x = new Float64Array(9), i, j, k, rr, top, left;
    for (i = 0; i < 0x10000; i++) {
      rr = i / 65535;
      cbrt[i] = rr > 0.008856 ? Math.pow(rr, 1 / 3) : 7.787 * rr + 16 / 116;
    }
    for (i = 0; i < 3; i++) {
      for (j = 0; j < 3; j++) {
        for (k = 0; k < 3; k++) { x[i * 3 + j] += XYZ_RGB[i][k] * rgbCam[k][j] / D65[i]; }
      }
    }
    borderInterpolate(img, w, h, fc, 5);
    var rgb = new Uint16Array(2 * TS * TS * 3), lab = new Int16Array(2 * TS * TS * 3), homo = new Uint8Array(2 * TS * TS);
    var plane = TS * TS * 3;
    for (top = 2; top < h - 5; top += TS - 6) {
      if (progress) { progress(top / h); }
      for (left = 2; left < w - 5; left += TS - 6) {
        ahdGreen(img, w, h, fc, top, left, rgb, plane);
        ahdRedBlueLab(img, w, h, fc, top, left, rgb, lab, 0, cbrt, x);
        ahdRedBlueLab(img, w, h, fc, top, left, rgb, lab, 1, cbrt, x);
        ahdHomogeneity(w, h, top, left, lab, homo);
        ahdCombine(img, w, h, top, left, rgb, homo);
      }
    }
  }

  // ---------------------------------------------------------------- UFRaw develop
  // UFRaw's linearised gamma curve (ufraw_developer.c developer_prepare), 16-bit -> 8-bit.
  function gammaTable(gamma, linear) {
    var lut = new Uint8Array(0x10000), i, g, a, b, c, v;
    if (linear < 1) {
      g = gamma * (1 - linear) / (1 - gamma * linear);
      a = 1 / (1 + linear * (g - 1));
      b = linear * (g - 1) * a;
      c = Math.pow(a * linear + b, g) / linear;
    } else { a = b = g = 0; c = 1; }
    for (i = 0; i < 0x10000; i++) {
      v = i < 0x10000 * linear ? Math.min(c * i, 0xFFFF) : Math.min(Math.pow(a * i / 0x10000 + b, g) * 0x10000, 0xFFFF);
      lut[i] = v >> 8;
    }
    return lut;
  }

  // UFRaw uf_rgb_to_cielch / uf_cielch_to_rgb, used to restore highlight detail.
  var RGB_XYZ = [[3.24048, -1.53715, -0.498536], [-0.969255, 1.87599, 0.0415559], [0.0556466, -0.204041, 1.05731]];
  function cubeRootLab(v) {
    v = v < 0 ? 0 : v > 65535 ? 65535 : v | 0;
    v /= 65535;
    return v > 0.008856 ? Math.pow(v, 1 / 3) : 7.787 * v + 16 / 116;
  }
  function rgbToLab(r, g, b, out) {
    var x = cubeRootLab(0.5 + XYZ_RGB[0][0] * r + XYZ_RGB[0][1] * g + XYZ_RGB[0][2] * b);
    var y = cubeRootLab(0.5 + XYZ_RGB[1][0] * r + XYZ_RGB[1][1] * g + XYZ_RGB[1][2] * b);
    var z = cubeRootLab(0.5 + XYZ_RGB[2][0] * r + XYZ_RGB[2][1] * g + XYZ_RGB[2][2] * b);
    out[0] = 116 * y - 16; out[1] = 500 * (x - y); out[2] = 200 * (y - z);
  }
  function labToRgb(l, a, b, out) {
    var eps = 0.008856, kap = 903.3, c, v;
    var yr = l <= kap * eps ? l / kap : Math.pow((l + 16) / 116, 3);
    var fy = yr <= eps ? (kap * yr + 16) / 116 : (l + 16) / 116, fz = fy - b / 200, fx = a / 500 + fy;
    var zr = fz * fz * fz <= eps ? (116 * fz - 16) / kap : fz * fz * fz;
    var xr = fx * fx * fx <= eps ? (116 * fx - 16) / kap : fx * fx * fx;
    xr = xr * 65535 - 0.5; yr = yr * 65535 - 0.5; zr = zr * 65535 - 0.5;
    for (c = 0; c < 3; c++) {
      v = RGB_XYZ[c][0] * xr + RGB_XYZ[c][1] * yr + RGB_XYZ[c][2] * zr;
      out[c] = v < 0 ? 0 : v;
    }
  }

  // develop_linear + matrix, highlight handling and gamma. Writes RGBA. As in UFRaw,
  // highlights are clipped when the total exposure is >= 1, and otherwise restored in
  // LCH: lightness from the unclipped pixel, chroma and hue from the clipped one.
  function developToRGBA(img, w, h, maxMul, exposure, rgbCam, lut, progress) {
    var out = new Uint8ClampedArray(w * h * 4), n = w * h, i, p, o, dmax = 0x10000 / maxMul, scale = exposure * 0x10000 / dmax;
    var m00 = rgbCam[0][0], m01 = rgbCam[0][1], m02 = rgbCam[0][2], m10 = rgbCam[1][0], m11 = rgbCam[1][1], m12 = rgbCam[1][2],
        m20 = rgbCam[2][0], m21 = rgbCam[2][1], m22 = rgbCam[2][2];
    var restore = exposure < 1, full = exposure * 0x10000, un = [0, 0, 0], cl = [0, 0, 0], px = [0, 0, 0], over;
    var r, g, b, R, G, B, mx, lum, step = Math.max(1, Math.floor(n / 50));
    for (i = 0, p = 0, o = 0; i < n; i++, p += 3, o += 4) {
      r = img[p]; g = img[p + 1]; b = img[p + 2];
      over = restore && (r > dmax || g > dmax || b > dmax);
      if (!over) {
        if (r > dmax) { r = dmax; }
        if (g > dmax) { g = dmax; }
        if (b > dmax) { b = dmax; }
      }
      r *= scale; g *= scale; b *= scale; // now 0x10000 = full exposure
      R = m00 * r + m01 * g + m02 * b; if (R < 0) { R = 0; }
      G = m10 * r + m11 * g + m12 * b; if (G < 0) { G = 0; }
      B = m20 * r + m21 * g + m22 * b; if (B < 0) { B = 0; }
      if (over) {
        rgbToLab(R, G, B, un);
        if (r > full) { r = full; }
        if (g > full) { g = full; }
        if (b > full) { b = full; }
        R = m00 * r + m01 * g + m02 * b; if (R < 0) { R = 0; }
        G = m10 * r + m11 * g + m12 * b; if (G < 0) { G = 0; }
        B = m20 * r + m21 * g + m22 * b; if (B < 0) { B = 0; }
        rgbToLab(R, G, B, cl);
        labToRgb(un[0], cl[1], cl[2], px);
        R = px[0]; G = px[1]; B = px[2];
      }
      mx = R > G ? (R > B ? R : B) : (G > B ? G : B);
      if (mx > 0xFFFF && !over) {
        lum = 0xFFFF + (mx - 0xFFFF) / 4;
        R = R * lum / mx; G = G * lum / mx; B = B * lum / mx;
      }
      out[o] = lut[R > 0xFFFF ? 0xFFFF : R | 0];
      out[o + 1] = lut[G > 0xFFFF ? 0xFFFF : G | 0];
      out[o + 2] = lut[B > 0xFFFF ? 0xFFFF : B | 0];
      out[o + 3] = 255;
      if (progress && i % step === 0) { progress(i / n); }
    }
    return out;
  }

  // Shared develop path once a Bayer mosaic is decoded.
  function develop(m, opts, report) {
    var info = m.info, rw = m.rawWidth, rh = m.rawHeight, raw = m.raw;
    var geo = geometry(rw, rh, m.sensorInfo, info, m.modelId);
    if (m.geometry) { geo = m.geometry; }
    // 4-colour pattern to measure black per CFA position (dcraw marks the 2nd green as 3)
    var f = geo.filters;
    var f4 = (f | (((f >>> 2) & 0x22222222) | ((f << 2) & 0x88888888)) & (f << 1)) >>> 0;
    var fc4 = fcTable(f4), fc = fcTable((f & ~((f & 0x55555555) << 1)) >>> 0);
    var black = m.black !== undefined ? m.black : blackLevel(raw, rw, rh, geo, fc4);
    var cam = findCamera(info.model, m.modelId), cal = cam ? DATA.matrices[cam] : null;
    // White level: UFRaw's table, else the file's own: where clipped pixels pile up
    // (at least 1 in 20000 pixels at the maximum), else the full bit depth.
    var white = (cal && cal[1]) || m.white || 0;
    if (!white) {
      white = (1 << m.bits) - 1;
      if (m.max && m.max < white && m.atMax > raw.length / 20000) { white = m.max; }
    }
    if (cal && cal[0] && !m.black) { black = Math.max(black, cal[0]); }
    if (!cal) { cal = DATA.matrices["Canon EOS 5D Mark III"]; } // colour only; see notes.camera
    var coeff = camXyzCoeff(cal[2]);
    // white balance: camera "as shot", else daylight from the matrix (UFRaw falls back the same way)
    var cm = m.camMul, mul = [1, 1, 1], wbSource = "camera";
    if (cm && cm[0] > 0 && cm[2] > 0 && opts.whiteBalance !== "daylight") {
      mul = [cm[0], cm[1] || cm[3], cm[2]];
    } else {
      mul = coeff.preMul.slice(); wbSource = "daylight";
    }
    var minMul = Math.min(mul[0], mul[1], mul[2]), c;
    for (c = 0; c < 3; c++) { mul[c] /= minMul; }
    var maxMul = Math.max(mul[0], mul[1], mul[2]);
    // Canon EOS exposure normalisation (ufraw_ufraw.c, developer_prepare):
    //   ExposureNorm = largest raw multiplier * white / 4095   (white before black subtraction)
    //   exposure    *= (white - black) / ExposureNorm          (developer rgbMax is after it)
    var exposure = Math.pow(2, opts.exposure || 0), norm = 1;
    if (wbSource === "camera" && /EOS/.test(info.model)) {
      var maxCam = Math.max(cm[0], cm[1], cm[2], cm[3] || 0);
      if (maxCam >= 100) { norm = 4095 / maxCam * (white - black) / white; exposure *= norm; }
    }
    // black subtraction + white balance into a 3-channel 16-bit image (dcraw_finalize_raw)
    var w = geo.width, h = geo.height, img = new Uint16Array(w * h * 3), range = white - black;
    var k = [0, 0, 0], row, col, src, dst, v, ff;
    for (c = 0; c < 3; c++) { k[c] = mul[c] / maxMul * 65535 / range; }
    report("Preparing", 0.05);
    for (row = 0; row < h; row++) {
      src = (row + geo.top) * rw + geo.left;
      dst = row * w * 3;
      for (col = 0; col < w; col++, src++, dst += 3) {
        ff = fc[(row & 7) * 2 + (col & 1)];
        v = (raw[src] - black) * k[ff];
        img[dst + ff] = v < 0 ? 0 : v > 65535 ? 65535 : v;
      }
    }
    m.raw = raw = null; // let it be collected before the demosaic allocates
    report(opts.interpolation === "ppg" ? "Demosaicing (PPG)" : "Demosaicing (AHD)", 0.1);
    if (opts.interpolation === "ppg") {
      ppgInterpolate(img, w, h, fc);
    } else {
      ahdInterpolate(img, w, h, fc, coeff.rgbCam, function (x) { report("Demosaicing (AHD)", 0.1 + 0.7 * x); });
    }
    report("Developing", 0.8);
    var rgba = developToRGBA(img, w, h, maxMul, exposure, coeff.rgbCam, gammaTable(0.45, 0.10),
      function (x) { report("Developing", 0.8 + 0.2 * x); });
    return {
      kind: "rgba", width: w, height: h, rgba: rgba, info: info,
      notes: {
        camera: cam || "unknown (using the 5D Mark III matrix)", knownCamera: !!cam, geometry: geo.source, black: black, white: white,
        whiteBalance: wbSource, multipliers: mul, exposureNorm: norm, interpolation: opts.interpolation === "ppg" ? "PPG" : "AHD"
      }
    };
  }

  // ---------------------------------------------------------------- embedded JPEG helpers
  function isJPEG(u8, o) { return u8[o] === 0xFF && u8[o + 1] === 0xD8 && u8[o + 2] === 0xFF; }
  function jpegSize(u8, o, end) { // dimensions from the first SOF marker
    var p = o + 2, m, len;
    while (p + 9 < end) {
      if (u8[p] !== 0xFF) { return null; }
      m = u8[p + 1];
      len = u8[p + 2] << 8 | u8[p + 3];
      if ((m >= 0xC0 && m <= 0xC3) || (m >= 0xC5 && m <= 0xCB) || (m >= 0xCD && m <= 0xCF)) {
        return { height: u8[p + 5] << 8 | u8[p + 6], width: u8[p + 7] << 8 | u8[p + 8] };
      }
      if (m === 0xDA) { return null; }
      p += 2 + len;
    }
    return null;
  }

  // ---------------------------------------------------------------- CR2
  function parseCR2(buf, opts, report) {
    var r = new Reader(buf, true);
    if (r.tag4(0) === "MM\x00*") { r.le = false; }
    var ifds = [], off = r.u32(4), ifd;
    while (off && ifds.length < 8 && (ifd = readIFD(r, off))) { ifds.push(ifd); off = ifd.next; }
    if (!ifds.length) { throw new RawError("not a CR2 file"); }
    var exif = ifds[0].tags[0x8769] ? readIFD(r, tagNum(r, ifds[0].tags[0x8769])) : null;
    var mk = exif && exif.tags[0x927C] ? readIFD(r, exif.tags[0x927C].off) : null;
    var info = readExif(r, ifds[0], exif, mk);
    var jpegOff = tagNum(r, ifds[0].tags[0x111]), jpegLen = tagNum(r, ifds[0].tags[0x117]);
    function embedded(reason) {
      if (!jpegOff || !isJPEG(r.u8, jpegOff)) { throw new RawError(reason + ", and the file has no full-size preview"); }
      return { kind: "jpeg", jpeg: new Uint8Array(buf, jpegOff, jpegLen), info: info, size: jpegSize(r.u8, jpegOff, jpegOff + jpegLen),
               notes: { reason: reason } };
    }
    if (opts.useEmbedded) { return embedded("camera JPEG chosen"); }
    var rawIFD = null, i;
    for (i = ifds.length - 1; i >= 0; i--) {
      if (tagNum(r, ifds[i].tags[0x103]) === 6 && ifds[i].tags[0x111] && i > 0) { rawIFD = ifds[i]; break; }
    }
    if (!rawIFD) { return embedded("no raw image data found"); }
    report("Decoding", 0);
    var m = loadCR2Raw(r, rawIFD);
    if (m.sraw) { return embedded("sRAW/mRAW files are already demosaiced in camera"); }
    m.info = info;
    m.sensorInfo = mk && mk.tags[0xE0] ? tagShorts(r, mk.tags[0xE0]) : null;
    m.camMul = camMul(r, mk);
    m.modelId = mk && mk.tags[0x10] ? tagNum(r, mk.tags[0x10]) : 0;
    if (opts.rawOnly) { return m; }
    return develop(m, opts, report);
  }

  // ---------------------------------------------------------------- CR3 (ISO base media)
  function boxes(r, start, end, fn) {
    var p = start, size, type, hdr;
    while (p + 8 <= end) {
      size = r.u32(p); type = r.tag4(p + 4); hdr = 8;
      if (size === 1) { size = r.u32(p + 8) * 4294967296 + r.u32(p + 12); hdr = 16; }
      if (size === 0) { size = end - p; }
      if (size < hdr || p + size > end) { break; }
      if (fn(type, p + hdr, p + size, p) === false) { return; }
      p += size;
    }
  }
  function parseCR3(buf, opts) {
    var r = new Reader(buf, false), meta = {}, jpeg = null, trakNo = 0;
    boxes(r, 0, r.u8.length, function (type, s, e) {
      if (type !== "moov") { return; }
      boxes(r, s, e, function (t2, s2, e2) {
        if (t2 === "uuid") { // Canon metadata: CMT1 IFD0, CMT2 Exif, CMT3 makernote (each a TIFF)
          boxes(r, s2 + 16, e2, function (t3, s3, e3) { if (/^CMT[1-3]$/.test(t3)) { meta[t3] = s3; } });
        }
        if (t2 === "trak" && ++trakNo === 1) { // track 1 holds the full-size JPEG
          var off = 0, size = 0;
          (function walk(a, b) {
            boxes(r, a, b, function (t, s, e) {
              if (t === "mdia" || t === "minf" || t === "stbl") { walk(s, e); }
              if (t === "stsz") { size = r.u32(s + 4) || r.u32(s + 12); }
              if (t === "co64") { off = r.u32(s + 8) * 4294967296 + r.u32(s + 12); }
              if (t === "stco") { off = r.u32(s + 8); }
            });
          })(s2, e2);
          if (off && size && off + size <= r.u8.length && isJPEG(r.u8, off)) { jpeg = { off: off, len: size }; }
        }
      });
    });
    function tiffAt(o) {
      if (o === undefined) { return null; }
      var t = new Reader(buf, r.u8[o] === 0x49), sub = new Reader(buf.slice(o), r.u8[o] === 0x49);
      return { r: sub, ifd: readIFD(sub, sub.u32(4)) };
    }
    var c1 = tiffAt(meta.CMT1), c2 = tiffAt(meta.CMT2), c3 = tiffAt(meta.CMT3);
    var info = c1 ? readExif(c1.r, c1.ifd, null, null) : { make: "Canon", model: "", orientation: 1 };
    if (c2) {
      var ex = readExif(c2.r, null, c2.ifd, c3 ? c3.ifd : null), k;
      for (k in ex) { if (ex.hasOwnProperty(k) && ex[k] && !/^(make|model|orientation)$/.test(k)) { info[k] = ex[k]; } }
      if (!info.lens && c3) { info.lens = tagStr(c3.r, c3.ifd.tags[0x0095]); }
    }
    if (!jpeg) { throw new RawError("this CR3 has no full-size preview to use"); }
    return { kind: "jpeg", jpeg: new Uint8Array(buf, jpeg.off, jpeg.len), info: info, size: jpegSize(r.u8, jpeg.off, jpeg.off + jpeg.len),
             notes: { reason: "CR3 raw data uses Canon's CRX codec, which UFRaw does not read; using the camera's full-size JPEG" } };
  }

  // ---------------------------------------------------------------- CRW (CIFF), dcraw parse_ciff + canon_load_raw
  // dcraw crw_init_tables(): first_tree / second_tree, copied from UFRaw 0.22 dcraw.cc
  var CRW_FIRST = [
    [0x00, 0x01, 0x04, 0x02, 0x03, 0x01, 0x02, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x04, 0x03, 0x05, 0x06, 0x02, 0x07, 0x01, 0x08, 0x09, 0x00, 0x0a, 0x0b, 0xff],
    [0x00, 0x02, 0x02, 0x03, 0x01, 0x01, 0x01, 0x01, 0x02, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x03, 0x02, 0x04, 0x01, 0x05, 0x00, 0x06, 0x07, 0x09, 0x08, 0x0a, 0x0b, 0xff],
    [0x00, 0x00, 0x06, 0x03, 0x01, 0x01, 0x02, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x06, 0x05, 0x07, 0x04, 0x08, 0x03, 0x09, 0x02, 0x00, 0x0a, 0x01, 0x0b, 0xff]
  ];
  var CRW_SECOND = [
    [0x00, 0x02, 0x02, 0x02, 0x01, 0x04, 0x02, 0x01, 0x02, 0x05, 0x01, 0x01, 0x00, 0x00, 0x00, 0x8b, 0x03, 0x04, 0x02, 0x05, 0x01, 0x06, 0x07, 0x08, 0x12, 0x13, 0x11, 0x14, 0x09, 0x15, 0x22, 0x00, 0x21, 0x16, 0x0a, 0xf0, 0x23, 0x17, 0x24, 0x31, 0x32, 0x18, 0x19, 0x33, 0x25, 0x41, 0x34, 0x42, 0x35, 0x51, 0x36, 0x37, 0x38, 0x29, 0x79, 0x26, 0x1a, 0x39, 0x56, 0x57, 0x28, 0x27, 0x52, 0x55, 0x58, 0x43, 0x76, 0x59, 0x77, 0x54, 0x61, 0xf9, 0x71, 0x78, 0x75, 0x96, 0x97, 0x49, 0xb7, 0x53, 0xd7, 0x74, 0xb6, 0x98, 0x47, 0x48, 0x95, 0x69, 0x99, 0x91, 0xfa, 0xb8, 0x68, 0xb5, 0xb9, 0xd6, 0xf7, 0xd8, 0x67, 0x46, 0x45, 0x94, 0x89, 0xf8, 0x81, 0xd5, 0xf6, 0xb4, 0x88, 0xb1, 0x2a, 0x44, 0x72, 0xd9, 0x87, 0x66, 0xd4, 0xf5, 0x3a, 0xa7, 0x73, 0xa9, 0xa8, 0x86, 0x62, 0xc7, 0x65, 0xc8, 0xc9, 0xa1, 0xf4, 0xd1, 0xe9, 0x5a, 0x92, 0x85, 0xa6, 0xe7, 0x93, 0xe8, 0xc1, 0xc6, 0x7a, 0x64, 0xe1, 0x4a, 0x6a, 0xe6, 0xb3, 0xf1, 0xd3, 0xa5, 0x8a, 0xb2, 0x9a, 0xba, 0x84, 0xa4, 0x63, 0xe5, 0xc5, 0xf3, 0xd2, 0xc4, 0x82, 0xaa, 0xda, 0xe4, 0xf2, 0xca, 0x83, 0xa3, 0xa2, 0xc3, 0xea, 0xc2, 0xe2, 0xe3, 0xff, 0xff],
    [0x00, 0x02, 0x02, 0x01, 0x04, 0x01, 0x04, 0x01, 0x03, 0x03, 0x01, 0x00, 0x00, 0x00, 0x00, 0x8c, 0x02, 0x03, 0x01, 0x04, 0x05, 0x12, 0x11, 0x06, 0x13, 0x07, 0x08, 0x14, 0x22, 0x09, 0x21, 0x00, 0x23, 0x15, 0x31, 0x32, 0x0a, 0x16, 0xf0, 0x24, 0x33, 0x41, 0x42, 0x19, 0x17, 0x25, 0x18, 0x51, 0x34, 0x43, 0x52, 0x29, 0x35, 0x61, 0x39, 0x71, 0x62, 0x36, 0x53, 0x26, 0x38, 0x1a, 0x37, 0x81, 0x27, 0x91, 0x79, 0x55, 0x45, 0x28, 0x72, 0x59, 0xa1, 0xb1, 0x44, 0x69, 0x54, 0x58, 0xd1, 0xfa, 0x57, 0xe1, 0xf1, 0xb9, 0x49, 0x47, 0x63, 0x6a, 0xf9, 0x56, 0x46, 0xa8, 0x2a, 0x4a, 0x78, 0x99, 0x3a, 0x75, 0x74, 0x86, 0x65, 0xc1, 0x76, 0xb6, 0x96, 0xd6, 0x89, 0x85, 0xc9, 0xf5, 0x95, 0xb4, 0xc7, 0xf7, 0x8a, 0x97, 0xb8, 0x73, 0xb7, 0xd8, 0xd9, 0x87, 0xa7, 0x7a, 0x48, 0x82, 0x84, 0xea, 0xf4, 0xa6, 0xc5, 0x5a, 0x94, 0xa4, 0xc6, 0x92, 0xc3, 0x68, 0xb5, 0xc8, 0xe4, 0xe5, 0xe6, 0xe9, 0xa2, 0xa3, 0xe3, 0xc2, 0x66, 0x67, 0x93, 0xaa, 0xd4, 0xd5, 0xe7, 0xf8, 0x88, 0x9a, 0xd7, 0x77, 0xc4, 0x64, 0xe2, 0x98, 0xa5, 0xca, 0xda, 0xe8, 0xf3, 0xf6, 0xa9, 0xb2, 0xb3, 0xf2, 0xd2, 0x83, 0xba, 0xd3, 0xff, 0xff],
    [0x00, 0x00, 0x06, 0x02, 0x01, 0x03, 0x03, 0x02, 0x05, 0x01, 0x02, 0x02, 0x08, 0x0a, 0x00, 0x75, 0x04, 0x05, 0x03, 0x06, 0x02, 0x07, 0x01, 0x08, 0x09, 0x12, 0x13, 0x14, 0x11, 0x15, 0x0a, 0x16, 0x17, 0xf0, 0x00, 0x22, 0x21, 0x18, 0x23, 0x19, 0x24, 0x32, 0x31, 0x25, 0x33, 0x38, 0x37, 0x34, 0x35, 0x36, 0x39, 0x79, 0x57, 0x58, 0x59, 0x28, 0x56, 0x78, 0x27, 0x41, 0x29, 0x77, 0x26, 0x42, 0x76, 0x99, 0x1a, 0x55, 0x98, 0x97, 0xf9, 0x48, 0x54, 0x96, 0x89, 0x47, 0xb7, 0x49, 0xfa, 0x75, 0x68, 0xb6, 0x67, 0x69, 0xb9, 0xb8, 0xd8, 0x52, 0xd7, 0x88, 0xb5, 0x74, 0x51, 0x46, 0xd9, 0xf8, 0x3a, 0xd6, 0x87, 0x45, 0x7a, 0x95, 0xd5, 0xf6, 0x86, 0xb4, 0xa9, 0x94, 0x53, 0x2a, 0xa8, 0x43, 0xf5, 0xf7, 0xd4, 0x66, 0xa7, 0x5a, 0x44, 0x8a, 0xc9, 0xe8, 0xc8, 0xe7, 0x9a, 0x6a, 0x73, 0x4a, 0x61, 0xc7, 0xf4, 0xc6, 0x65, 0xe9, 0x72, 0xe6, 0x71, 0x91, 0x93, 0xa6, 0xda, 0x92, 0x85, 0x62, 0xf3, 0xc5, 0xb2, 0xa4, 0x84, 0xba, 0x64, 0xa5, 0xb3, 0xd2, 0x81, 0xe5, 0xd3, 0xaa, 0xc4, 0xca, 0xf2, 0xb1, 0xe4, 0xd1, 0x83, 0x63, 0xea, 0xc3, 0xe2, 0x82, 0xf1, 0xa3, 0xc2, 0xa1, 0xc1, 0xe3, 0xa2, 0xe1, 0xff, 0xff]
  ];
  function crwTables(table) {
    if (table > 2) { table = 2; }
    var u1 = new Uint8Array(CRW_FIRST[table]), u2 = new Uint8Array(CRW_SECOND[table]);
    var h1 = makeDecoder(u1, 0).huff, h2 = makeDecoder(u2, 0).huff;
    return [h1, h2];
  }

  function parseCRW(buf, opts, report) {
    var r = new Reader(buf, true);
    var hlen = r.u32(2), info = { make: "Canon", model: "", orientation: 1 }, rawOff = 0, table = 0, rw = 0, rh = 0;
    var camMulV = null, jpg = null, ts = 0, wbi = -1, wbTable = null;
    (function ciff(off, len, depth) { // dcraw parse_ciff
      var end = off + len, nrecs, i, p, type, sz, vo, aoff;
      if (len < 6 || depth > 127) { return; }
      aoff = off + r.u32(end - 4);
      nrecs = r.u16(aoff);
      for (i = 0; i < nrecs && i < 1000; i++) {
        p = aoff + 2 + i * 10;
        type = r.u16(p);
        sz = r.u32(p + 2);
        vo = off + r.u32(p + 6);
        if ((((type >> 8) + 8) | 8) === 0x38) { ciff(vo, sz, depth + 1); continue; } // sub-tables
        switch (type) {
          case 0x0810: info.artist = r.str(vo, 64); break;
          case 0x080a: info.make = r.str(vo, 64); info.model = r.str(vo + info.make.length + 1, 64); break;
          case 0x1810: // width, height, pixel aspect, rotation in degrees (dcraw main: 90 -> 6, 180 -> 3, 270 -> 5)
            info.orientation = { 0: 1, 90: 6, 180: 3, 270: 8 }[((r.i32(vo + 12) % 360) + 360) % 360] || 1; break;
          case 0x1835: table = r.u32(vo); break; // decoder table (tiff_compress)
          case 0x2005: rawOff = vo; break;
          case 0x2007: jpg = { off: vo, len: sz }; break;
          case 0x180e: ts = r.u32(vo); break;
          case 0x102a: // shot info
            info.iso = Math.round(Math.pow(2, r.u16(vo + 4) / 32 - 4) * 50);
            var av = r.dv.getInt16(vo + 8, true), tv = r.dv.getInt16(vo + 10, true);
            info.fnumber = [Math.round(Math.pow(2, av / 64) * 10), 10];
            info.exposure = tv > 0 ? [1, Math.round(Math.pow(2, tv / 32))] : [Math.round(Math.pow(2, -tv / 32)), 1];
            wbi = r.u16(vo + 14);
            if (wbi > 17) { wbi = 0; }
            break;
          case 0x10a9: wbTable = { off: vo, len: sz }; break; // D60, 10D, 300D: resolved after the pass
          case 0x1031: rw = r.u16(vo + 2); rh = r.u16(vo + 4); break; // raw width, height
          case 0x5029: // focal length lives in the length field
            info.focalMM = sz >>> 16;
            if ((sz & 0xFFFF) === 2) { info.focalMM /= 32; }
            break;
        }
      }
    })(hlen, r.u8.length - hlen, 0);
    if (wbTable) { // dcraw: if (len > 66) wbi = "0134567028"[wbi]; fseek(2 + wbi*8); FORC4 cam_mul[c ^ (c >> 1)]
      var w = wbi < 0 ? 0 : wbi, cc;
      if (wbTable.len > 66) { w = +"0134567028".charAt(w) || 0; }
      camMulV = [0, 0, 0, 0];
      for (cc = 0; cc < 4; cc++) { camMulV[cc ^ (cc >> 1)] = r.u16(wbTable.off + 2 + w * 8 + cc * 2); }
    }
    if (info.focalMM) { info.focal = [info.focalMM, 1]; }
    if (ts) { var d = new Date(ts * 1000); info.dateTimeOriginal = d.getUTCFullYear() + ":" + pad(d.getUTCMonth() + 1) + ":" + pad(d.getUTCDate()) + " " + pad(d.getUTCHours()) + ":" + pad(d.getUTCMinutes()) + ":" + pad(d.getUTCSeconds()); }
    // Four-colour (CYGM/RGBE) and non-Bayer sensors, which this developer does not do
    var notBayer = /PowerShot (Pro90 IS|G1|Pro70|A5|A5 Zoom|A50|600)$/.test(info.model);
    if (notBayer && !jpg) { throw new RawError("this camera's sensor is not supported, and the file has no preview"); }
    if (!rawOff || !rw || !rh || notBayer || opts.useEmbedded) {
      if (jpg && isJPEG(r.u8, jpg.off)) { return { kind: "jpeg", jpeg: new Uint8Array(buf, jpg.off, jpg.len), info: info, size: jpegSize(r.u8, jpg.off, jpg.off + jpg.len), notes: { reason: notBayer ? "this camera does not have an RGB Bayer sensor" : "camera JPEG" } }; }
      throw new RawError("unsupported CRW file");
    }
    report("Decoding", 0);
    // canon_load_raw: 8x8 blocks of differences, plus 2 low bits per pixel stored separately
    var huff = crwTables(table), raw = new Uint16Array(rw * rh), lowbits = canonHasLowbits(r, rawOff);
    var bits = new Bits(r.u8, 540 + lowbits * rh * rw / 4, r.u8.length, true);
    var base = [0, 0], carry = 0, pnum = 0, row, block, i, j, leaf, len, diff, save, val, nblocks, c;
    var block64 = new Int32Array(64), outp = 0, pix;
    for (row = 0; row < rh; row += 8) {
      pix = new Uint16Array(rw * 8);
      nblocks = Math.min(8, rh - row) * rw >> 6;
      for (block = 0; block < nblocks; block++) {
        for (i = 0; i < 64; i++) { block64[i] = 0; }
        for (i = 0; i < 64; i++) {
          leaf = bits.huff(i ? huff[1] : huff[0]);
          if (leaf === 0 && i) { break; }
          if (leaf === 0xff) { continue; }
          i += leaf >> 4;
          len = leaf & 15;
          if (len === 0) { continue; }
          diff = bits.get(len);
          if ((diff & (1 << (len - 1))) === 0) { diff -= (1 << len) - 1; }
          if (i < 64) { block64[i] = diff; }
        }
        block64[0] += carry;
        carry = block64[0];
        for (i = 0; i < 64; i++) {
          if (pnum++ % rw === 0) { base[0] = base[1] = 512; }
          val = (base[i & 1] += block64[i]);
          pix[block * 64 + i] = val & 0xFFFF;
        }
      }
      if (lowbits) { // two extra low bits per pixel, four pixels per byte
        save = 26 + row * rw / 4;
        for (i = 0; i < rw * 2 && save + i < r.u8.length; i++) {
          c = r.u8[save + i];
          for (j = 0; j < 4; j++) {
            val = (pix[i * 4 + j] << 2) + ((c >> (j * 2)) & 3);
            if (rw === 2672 && val < 512) { val += 2; }
            pix[i * 4 + j] = val;
          }
        }
      }
      for (i = 0; i < 8 && row + i < rh; i++) { raw.set(pix.subarray(i * rw, (i + 1) * rw), (row + i) * rw); }
      report("Decoding", row / rh * 0.05);
    }
    var m = { raw: raw, rawWidth: rw, rawHeight: rh, bits: lowbits ? 12 : 10, info: info, camMul: camMulV, sensorInfo: null, max: 0 };
    if (!lowbits) { m.white = 0x3ff; } // dcraw: if (!lowbits) maximum = 0x3ff
    if (opts.rawOnly) { return m; }
    return develop(m, opts, report);
  }
  function canonHasLowbits(r, rawOff) {
    // dcraw canon_has_lowbits: low bits exist unless the bytes at 540.. look like a pure 10-bit stream
    var ret = 1, i;
    for (i = 540; i < 540 + 0x4000 - 1 && i + 1 < r.u8.length; i++) {
      if (r.u8[i] === 0xFF) {
        if (r.u8[i + 1]) { return 1; }
        ret = 0;
      }
    }
    return ret;
  }
  function pad(n) { return n < 10 ? "0" + n : "" + n; }

  // ---------------------------------------------------------------- entry point
  function detect(u8) {
    if (u8[0] === 0x49 && u8[1] === 0x49 && u8[8] === 0x43 && u8[9] === 0x52) { return "cr2"; }
    if (u8[4] === 0x66 && u8[5] === 0x74 && u8[6] === 0x79 && u8[7] === 0x70 && u8[8] === 0x63 && u8[9] === 0x72 && u8[10] === 0x78) { return "cr3"; }
    if (u8[0] === 0x49 && u8[1] === 0x49 && u8[6] === 0x48 && u8[7] === 0x45 && u8[8] === 0x41 && u8[9] === 0x50) { return "crw"; } // "HEAPCCDR"
    return "";
  }

  // decode(arrayBuffer, {interpolation: "ahd"|"ppg", exposure: EV, whiteBalance: "camera"|"daylight",
  //                      useEmbedded: bool}, onProgress(stage, 0..1))
  function decode(buf, opts, onProgress) {
    opts = opts || {};
    var report = onProgress || function () {};
    var kind = detect(new Uint8Array(buf, 0, Math.min(16, buf.byteLength)));
    var res;
    if (kind === "cr2") { res = parseCR2(buf, opts, report); }
    else if (kind === "cr3") { res = parseCR3(buf, opts, report); }
    else if (kind === "crw") { res = parseCRW(buf, opts, report); }
    else { throw new RawError("not a Canon RAW file (CR2, CR3 or CRW)"); }
    res.format = kind.toUpperCase();
    return res;
  }

  root.ReiristaRaw = {
    decode: decode, detect: detect, RawError: RawError,
    // exposed for tests
    _internal: { parseCR2: parseCR2, parseCRW: parseCRW, fcTable: fcTable, loadCR2Raw: loadCR2Raw, geometry: geometry, Reader: Reader, readIFD: readIFD,
                 camXyzCoeff: camXyzCoeff, gammaTable: gammaTable, findCamera: findCamera }
  };
})(typeof self !== "undefined" ? self : this);
