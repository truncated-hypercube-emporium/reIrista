/*
 * Reirista: turns a Canon RAW file into a JPEG in the browser before upload.
 * AGPL-3.0. ES5 for the 2014 floor (FileReader, Worker, canvas, Blob).
 *
 *   ReiristaRawUpload.isRaw(name)
 *   ReiristaRawUpload.prepare(file, opts, onStatus(text, 0..1), done(err, result))
 *     result: { blob, name, note }
 *
 * CR2/CRW are developed with the UFRaw method (raw-decode.js) in a Web Worker,
 * encoded to JPEG with a canvas, and given an EXIF block with the camera, lens,
 * exposure, date and orientation so Reirista's info panel stays complete.
 * CR3 and sRAW use the camera's embedded full-size JPEG, also with that EXIF.
 */
(function (window, document) {
  "use strict";

  var RAW_RE = /\.(cr2|cr3|crw)$/i, base = "", worker = null, seq = 0, jobs = {};
  (function () { // folder of this script, for the worker URL (no document.currentScript on iOS 7)
    var s = document.getElementsByTagName("script"), i, src;
    for (i = 0; i < s.length; i++) {
      src = s[i].getAttribute("src") || "";
      if (/raw-upload\.js/.test(src)) { base = src.replace(/raw-upload\.js.*$/, ""); }
    }
  })();

  function isRaw(name) { return RAW_RE.test(name || ""); }

  // ---------------------------------------------------------------- run the developer
  function develop(buf, opts, onStatus, done) {
    if (window.Worker) {
      if (!worker) {
        worker = new window.Worker(base + "raw-worker.js");
        worker.onmessage = function (e) {
          var d = e.data, job = jobs[d.id];
          if (!job) { return; }
          if (d.error) { delete jobs[d.id]; job.done(new Error(d.error)); return; }
          if (!d.done) { job.onStatus(d.stage, d.progress); return; }
          delete jobs[d.id];
          job.done(null, d);
        };
        worker.onerror = function (e) {
          var k;
          for (k in jobs) { if (jobs.hasOwnProperty(k)) { jobs[k].done(new Error(e.message || "the RAW developer stopped (out of memory?)")); } }
          jobs = {};
          worker = null;
        };
      }
      var id = ++seq;
      jobs[id] = { onStatus: onStatus, done: done };
      worker.postMessage({ id: id, buf: buf, opts: opts }, [buf]);
      return;
    }
    // No workers: develop on the page (it pauses while it works).
    setTimeout(function () {
      try {
        var res = window.ReiristaRaw.decode(buf, opts, onStatus);
        if (res.kind === "rgba") { res.rgba = res.rgba.buffer; } else { res.jpeg = res.jpeg.buffer.slice(res.jpeg.byteOffset, res.jpeg.byteOffset + res.jpeg.length); }
        done(null, res);
      } catch (err) { done(err); }
    }, 30);
  }

  // ---------------------------------------------------------------- RGBA -> JPEG
  var QUALITY = 0.85; // UFRaw's default JPEG compression (85)

  function halve(rgba, w, h) { // 2x2 box filter, used when the canvas is too large for the device
    var nw = w >> 1, nh = h >> 1, out = new Uint8ClampedArray(nw * nh * 4), x, y, c, i, j;
    for (y = 0; y < nh; y++) {
      for (x = 0; x < nw; x++) {
        i = ((y * 2) * w + x * 2) * 4;
        j = (y * nw + x) * 4;
        for (c = 0; c < 4; c++) { out[j + c] = (rgba[i + c] + rgba[i + 4 + c] + rgba[i + w * 4 + c] + rgba[i + w * 4 + 4 + c] + 2) >> 2; }
      }
    }
    return { rgba: out, w: nw, h: nh };
  }

  function toCanvas(rgba, w, h) {
    var canvas = document.createElement("canvas"), ctx;
    canvas.width = w; canvas.height = h;
    ctx = canvas.width === w && canvas.height === h && canvas.getContext("2d");
    if (!ctx) { return null; }
    try {
      var img = ctx.createImageData(w, h);
      img.data.set(rgba);
      ctx.putImageData(img, 0, 0);
      // Over-size canvases fail silently on some phones: check a pixel came through.
      if (ctx.getImageData(w - 1, h - 1, 1, 1).data[3] !== 255) { return null; }
    } catch (e) { return null; }
    return canvas;
  }

  function dataURLBytes(url) {
    var bin = window.atob(url.substring(url.indexOf(",") + 1)), out = new Uint8Array(bin.length), i;
    for (i = 0; i < bin.length; i++) { out[i] = bin.charCodeAt(i); }
    return out;
  }

  function encodeJPEG(rgba, w, h, done) {
    var canvas, tries = 0, cur = { rgba: rgba, w: w, h: h };
    while (!(canvas = toCanvas(cur.rgba, cur.w, cur.h)) && tries < 3) { cur = halve(cur.rgba, cur.w, cur.h); tries++; }
    if (!canvas) { done(new Error("this device could not create an image this large")); return; }
    var scaled = tries > 0;
    if (canvas.toBlob && window.FileReader) {
      canvas.toBlob(function (blob) {
        var fr = new window.FileReader();
        fr.onload = function () { done(null, new Uint8Array(fr.result), cur.w, cur.h, scaled); };
        fr.onerror = function () { done(new Error("could not read the encoded JPEG")); };
        fr.readAsArrayBuffer(blob);
      }, "image/jpeg", QUALITY);
    } else {
      done(null, dataURLBytes(canvas.toDataURL("image/jpeg", QUALITY)), cur.w, cur.h, scaled);
    }
  }

  // ---------------------------------------------------------------- EXIF
  function ascii(s) { var a = [], i; s = String(s || ""); for (i = 0; i < s.length; i++) { a.push(s.charCodeAt(i) & 0x7F); } a.push(0); return a; }
  function u16(v) { return [v & 255, (v >> 8) & 255]; }
  function u32(v) { return [v & 255, (v >>> 8) & 255, (v >>> 16) & 255, (v >>> 24) & 255]; }

  // Little-endian TIFF with IFD0 + Exif IFD. entries: [tag, type, count, bytes]
  function buildExif(info, w, h, software) {
    var ifd0 = [], exif = [], e;
    function str(list, tag, v) { if (v) { var b = ascii(v); list.push([tag, 2, b.length, b]); } }
    function short(list, tag, v) { if (v >= 0) { list.push([tag, 3, 1, u16(v)]); } }
    function long(list, tag, v) { if (v >= 0) { list.push([tag, 4, 1, u32(v)]); } }
    function rat(list, tag, v) { if (v && v[1]) { list.push([tag, 5, 1, u32(v[0]).concat(u32(v[1]))]); } }
    str(ifd0, 0x010F, info.make);
    str(ifd0, 0x0110, info.model);
    short(ifd0, 0x0112, info.orientation || 1);
    str(ifd0, 0x0131, software || "Reirista");
    str(ifd0, 0x0132, info.dateTime || info.dateTimeOriginal);
    str(ifd0, 0x013B, info.artist);
    str(ifd0, 0x8298, info.copyright);
    ifd0.push([0x8769, 4, 1, [0, 0, 0, 0]]); // Exif IFD offset, patched below
    rat(exif, 0x829A, info.exposure);
    rat(exif, 0x829D, info.fnumber);
    if (info.iso) { short(exif, 0x8827, Math.min(65535, info.iso)); }
    str(exif, 0x9003, info.dateTimeOriginal);
    if (info.flash >= 0) { short(exif, 0x9209, info.flash); }
    rat(exif, 0x920A, info.focal);
    long(exif, 0xA002, w);
    long(exif, 0xA003, h);
    if (info.whiteBalance >= 0) { short(exif, 0xA403, info.whiteBalance); }
    str(exif, 0xA434, info.lens);

    function ifdBytes(list, start) { // start: offset of this IFD from the TIFF header
      var head = 2 + list.length * 12 + 4, data = [], out = u16(list.length), i, v;
      list.sort(function (a, b) { return a[0] - b[0]; });
      for (i = 0; i < list.length; i++) {
        e = list[i];
        out = out.concat(u16(e[0]), u16(e[1]), u32(e[2]));
        if (e[3].length <= 4) {
          v = e[3].slice(0);
          while (v.length < 4) { v.push(0); }
          out = out.concat(v);
        } else {
          out = out.concat(u32(start + head + data.length));
          data = data.concat(e[3]);
          if (data.length & 1) { data.push(0); }
        }
      }
      return out.concat(u32(0), data);
    }
    var first = ifdBytes(ifd0, 8);
    var exifOff = 8 + first.length, i;
    for (i = 0; i < ifd0.length; i++) { if (ifd0[i][0] === 0x8769) { ifd0[i][3] = u32(exifOff); } }
    first = ifdBytes(ifd0, 8); // same length, now with the real offset
    var tiff = [0x49, 0x49, 0x2A, 0x00].concat(u32(8), first, ifdBytes(exif, exifOff));
    var body = [0x45, 0x78, 0x69, 0x66, 0, 0].concat(tiff); // "Exif\0\0"
    return new Uint8Array([0xFF, 0xE1, (body.length + 2) >> 8, (body.length + 2) & 255].concat(body));
  }

  // Replace any Exif APP1 in a JPEG with ours, placed right after SOI.
  function withExif(jpeg, app1) {
    var parts = [jpeg.subarray(0, 2), app1], p = 2, start = 2, len, m;
    while (p + 4 < jpeg.length && jpeg[p] === 0xFF) {
      m = jpeg[p + 1];
      if (m === 0xDA || m === 0xD9) { break; }
      len = jpeg[p + 2] << 8 | jpeg[p + 3];
      if (m === 0xE1 && jpeg[p + 4] === 0x45 && jpeg[p + 5] === 0x78 && jpeg[p + 6] === 0x69 && jpeg[p + 7] === 0x66) {
        if (p > start) { parts.push(jpeg.subarray(start, p)); }
        start = p + 2 + len;
      }
      p += 2 + len;
    }
    parts.push(jpeg.subarray(start));
    var total = 0, i, out, o = 0;
    for (i = 0; i < parts.length; i++) { total += parts[i].length; }
    out = new Uint8Array(total);
    for (i = 0; i < parts.length; i++) { out.set(parts[i], o); o += parts[i].length; }
    return out;
  }

  // ---------------------------------------------------------------- prepare
  function prepare(file, opts, onStatus, done) {
    var fr = new window.FileReader();
    onStatus("Reading", 0);
    fr.onerror = function () { done(new Error("could not read the file")); };
    fr.onload = function () {
      develop(fr.result, opts, function (stage, p) { onStatus(stage, p); }, function (err, res) {
        if (err) { done(err); return; }
        var name = file.name.replace(RAW_RE, ".jpg");
        function finish(bytes, w, h, note) {
          var software = res.kind === "jpeg" ? "Reirista (camera JPEG from " + res.format + ")" : "Reirista RAW developer (UFRaw method, " + res.notes.interpolation + ")";
          var blob = new window.Blob([withExif(bytes, buildExif(res.info, w, h, software))], { type: "image/jpeg" });
          done(null, { blob: blob, name: name, note: note });
        }
        if (res.kind === "jpeg") {
          var why = res.format === "CR3" ? "camera JPEG (CR3)" : opts.useEmbedded ? "camera JPEG" : res.format === "CRW" ? "camera JPEG (sensor not supported)" : "camera JPEG (sRAW)";
          finish(new Uint8Array(res.jpeg), res.size ? res.size.width : 0, res.size ? res.size.height : 0, why);
          return;
        }
        onStatus("Encoding JPEG", 0.95);
        encodeJPEG(new Uint8ClampedArray(res.rgba), res.width, res.height, function (e2, bytes, w, h, scaled) {
          if (e2) { done(e2); return; }
          finish(bytes, w, h, "developed from " + res.format + " (" + res.notes.interpolation + ", " +
                 (res.notes.whiteBalance === "camera" ? "camera WB" : "daylight WB") + (res.notes.knownCamera ? "" : ", approximate colour: camera not in table") + (scaled ? ", reduced to " + w + "×" + h : "") + ")");
        });
      });
    };
    fr.readAsArrayBuffer(file);
  }

  window.ReiristaRawUpload = { isRaw: isRaw, prepare: prepare, _buildExif: buildExif, _withExif: withExif };
})(window, document);
