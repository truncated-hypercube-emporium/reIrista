#!/usr/bin/env node
/*
 * Checks the browser RAW developer (web/static/js/raw/) against dcraw, in Node.
 *
 *   node tools/test/raw_checks.js OUT_DIR file.CR2 [file.CRW ...]
 *
 * For each CR2/CRW: decodes the raw mosaic and compares every pixel of the image area
 * with `dcraw -D -4` (untouched raw values); checks black level, white level and
 * white balance multipliers against `dcraw -v`; then develops it (AHD) and writes
 * OUT_DIR/<name>.ppm plus timings. CR3 and sRAW files must yield an embedded JPEG.
 * Needs dcraw installed. AGPL-3.0.
 */
"use strict";
var fs = require("fs"), path = require("path"), vm = require("vm"), cp = require("child_process");

var root = path.join(__dirname, "..", "..", "web", "static", "js", "raw");
var sandbox = { console: console, Math: Math, Date: Date };
sandbox.self = sandbox;
vm.createContext(sandbox);
["canon-data.js", "raw-decode.js"].forEach(function (f) {
  vm.runInContext(fs.readFileSync(path.join(root, f), "utf8"), sandbox, { filename: f });
});
var Raw = sandbox.ReiristaRaw;
var out = process.argv[2], files = process.argv.slice(3), fails = 0;

function ok(cond, msg) { console.log((cond ? "PASS " : "FAIL ") + msg); if (!cond) { fails++; } }

function readPGM16(buf) { // P5 header, then big-endian 16-bit samples
  var s = buf.toString("latin1", 0, 64), m = /^P5\s+(\d+)\s+(\d+)\s+(\d+)\s/.exec(s);
  var off = m[0].length, w = +m[1], h = +m[2], px = new Uint16Array(w * h), i;
  for (i = 0; i < w * h; i++) { px[i] = buf.readUInt16BE(off + i * 2); }
  return { w: w, h: h, px: px };
}

function abuf(b) { return b.buffer.slice(b.byteOffset, b.byteOffset + b.byteLength); }

files.forEach(function (file) {
  var name = path.basename(file), bytes = fs.readFileSync(file);
  console.log("\n== " + name);
  var kind = Raw.detect(new Uint8Array(abuf(bytes.subarray(0, 16))));
  if (kind === "cr3") {
    var r3 = Raw.decode(abuf(bytes), {});
    ok(r3.kind === "jpeg" && r3.size && r3.size.width >= 6000, "CR3 gives the embedded full-size JPEG (" + (r3.size ? r3.size.width + "x" + r3.size.height : "none") + ")");
    ok(!!r3.info.model && !!r3.info.exposure && !!r3.info.dateTimeOriginal, "CR3 metadata: " + [r3.info.model, r3.info.lens, r3.info.iso, r3.info.dateTimeOriginal].join(" | "));
    fs.writeFileSync(path.join(out, name + ".jpg"), Buffer.from(r3.jpeg));
    return;
  }
  var t0 = Date.now(), m = Raw.decode(abuf(bytes), { rawOnly: true });
  if (m.kind === "jpeg") {
    ok(/sRAW/.test(m.notes.reason) && m.size && m.size.width > 4000, "sRAW falls back to the embedded JPEG (" + m.size.width + "x" + m.size.height + ")");
    return;
  }
  var tDecode = Date.now() - t0;
  var geo = Raw._internal.geometry(m.rawWidth, m.rawHeight, m.sensorInfo, m.info, m.modelId);
  var ref = readPGM16(cp.execFileSync("dcraw", ["-D", "-4", "-c", file], { maxBuffer: 1 << 30 }));
  var same = ref.w === geo.width && ref.h === geo.height;
  // When the crop differs (cameras newer than UFRaw's table use the camera's own image
  // area), compare the overlap, assuming dcraw's margins are on the left and top.
  var dl = same ? geo.left : m.rawWidth - ref.w, dt = same ? geo.top : m.rawHeight - ref.h;
  ok(same || (geo.source === "camera sensor info" && geo.width <= ref.w && geo.height <= ref.h),
     "image area " + geo.width + "x" + geo.height + " (" + geo.source + ")" + (same ? " matches" : " is inside") + " dcraw " + ref.w + "x" + ref.h);
  var bad = 0, firstBad = -1, row, col, a, b, n0 = 0;
  for (row = Math.max(geo.top, dt); row < Math.min(geo.top + geo.height, dt + ref.h); row++) {
    for (col = Math.max(geo.left, dl); col < Math.min(geo.left + geo.width, dl + ref.w); col++) {
      a = m.raw[row * m.rawWidth + col];
      b = ref.px[(row - dt) * ref.w + (col - dl)];
      n0++;
      if (a !== b) { bad++; if (firstBad < 0) { firstBad = row * m.rawWidth + col; } }
    }
  }
  ok(bad === 0 && n0 > 0, "raw values identical to dcraw -D for all " + n0 + " compared pixels (" + bad + " differ), decoded in " + tDecode + " ms");

  // develop for real
  var stages = [];
  t0 = Date.now();
  var last = Date.now();
  var dev = Raw.decode(abuf(bytes), { interpolation: process.env.RAW_INTERP || "ahd" }, function (stage) {
    if (stages.length && stages[stages.length - 1].split(" ")[0] === stage) { return; }
    var now = Date.now();
    if (stages.length) { stages[stages.length - 1] += " " + (now - last) + "ms"; }
    stages.push(stage); last = now;
  });
  stages[stages.length - 1] += " " + (Date.now() - last) + "ms";
  var tDev = Date.now() - t0;
  var n = dev.notes, verbose = cp.spawnSync("dcraw", ["-v", "-w", "-c", "-h", file], { maxBuffer: 1 << 30, stdio: ["ignore", "ignore", "pipe"] }).stderr.toString();
  var mDark = /darkness (\d+), saturation (\d+)/.exec(verbose), mMul = /multipliers\s+([\d.]+)\s+([\d.]+)\s+([\d.]+)/.exec(verbose);
  ok(mDark && Math.abs(+mDark[1] - n.black) <= 1, "black level " + n.black + " (dcraw " + (mDark && mDark[1]) + ")");
  ok(mDark && Math.abs(+mDark[2] - n.white) <= 2, "white level " + n.white + " (dcraw saturation " + (mDark && mDark[2]) + "; UFRaw range = white - black = " + (n.white - n.black) + ")");
  if (mMul) {
    var dm = [+mMul[1], +mMul[2], +mMul[3]], g = dm[1], ours = n.multipliers, rel = [ours[0] / ours[1], ours[2] / ours[1]];
    ok(Math.abs(rel[0] - dm[0] / g) < 0.01 && Math.abs(rel[1] - dm[2] / g) < 0.01,
       "white balance R/G " + rel[0].toFixed(3) + " B/G " + rel[1].toFixed(3) + " (dcraw " + (dm[0] / g).toFixed(3) + ", " + (dm[2] / g).toFixed(3) + ")");
  }
  ok(dev.width === geo.width && dev.rgba.length === dev.width * dev.height * 4, "developed " + dev.width + "x" + dev.height + " with " + n.interpolation + " in " + tDev + " ms (" + stages.join(" > ") + ")");
  console.log("     camera " + n.camera + "; WB " + n.whiteBalance + "; Canon exposure normalisation x" + n.exposureNorm.toFixed(3) +
              "; " + [dev.info.model, dev.info.lens, dev.info.iso && "ISO " + dev.info.iso, dev.info.dateTimeOriginal].join(" | "));
  // PPM for viewing
  var hdr = Buffer.from("P6\n" + dev.width + " " + dev.height + "\n255\n"), px = Buffer.alloc(dev.width * dev.height * 3), i, j;
  for (i = 0, j = 0; i < dev.rgba.length; i += 4, j += 3) { px[j] = dev.rgba[i]; px[j + 1] = dev.rgba[i + 1]; px[j + 2] = dev.rgba[i + 2]; }
  fs.writeFileSync(path.join(out, name + ".ppm"), Buffer.concat([hdr, px]));
});
console.log("\n" + fails + " failure(s)");
process.exit(fails ? 1 : 0);
