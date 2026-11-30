#!/usr/bin/env node
/*
 * Compares the browser RAW developer with nUFRaw itself, pixel by pixel.
 *
 *   NUFRAW_BATCH=/path/to/nufraw-batch node tools/test/nufraw_compare.js TMP_DIR FILE.CR2 ...
 *
 * Each file is rendered with AHD at -1, -0.5, 0, +0.5, +1 EV and with PPG at 0 EV. Passes when the
 * sizes match, at least 99.5% of values are within 1/255, the mean error is under 0.1, and
 * the highlights have the same average colour (within 0.5). nUFRaw runs single-threaded:
 * its OpenMP PPG shares a variable between threads and is not repeatable. AGPL-3.0.
 */
"use strict";
var fs = require("fs"), path = require("path"), vm = require("vm"), cp = require("child_process");
var dir = path.join(__dirname, "..", "..", "web", "static", "js", "raw"), sb = {}, fails = 0;
sb.self = sb; vm.createContext(sb);
["canon-data.js", "raw-decode.js"].forEach(function (f) { vm.runInContext(fs.readFileSync(path.join(dir, f), "utf8"), sb); });
var NB = process.env.NUFRAW_BATCH || "nufraw-batch", tmp = process.argv[2];
function ppm(f) {
  var b = fs.readFileSync(f), m = /^P6\s+(\d+)\s+(\d+)\s+(\d+)\s/.exec(b.toString("latin1", 0, 99));
  return { w: +m[1], h: +m[2], p: b.subarray(m[0].length) };
}
process.argv.slice(3).forEach(function (file) {
  var b = fs.readFileSync(file), home = path.join(tmp, "home");
  fs.mkdirSync(home, { recursive: true });
  [["ahd", 0], ["ahd", 0.5], ["ahd", 1], ["ahd", -0.5], ["ahd", -1], ["ppg", 0]].forEach(function (c) {
    cp.execFileSync(NB, ["--wb=camera", "--interpolation=" + c[0], "--exposure=" + c[1], "--rotate=no", "--out-type=ppm",
      "--out-depth=8", "--overwrite", "--out-path=" + tmp, file],
      { env: Object.assign({}, process.env, { HOME: home, OMP_NUM_THREADS: "1" }), stdio: "ignore" });
    var r = ppm(path.join(tmp, path.basename(file).replace(/\.[^.]*$/, ".ppm")));
    var o = sb.ReiristaRaw.decode(b.buffer.slice(b.byteOffset, b.byteOffset + b.length), { interpolation: c[0], exposure: c[1] });
    var same = r.w === o.width && r.h === o.height, i, j, k, d, abs = 0, w1 = 0, n = 0, mx = 0, hr = [0, 0, 0], ho = [0, 0, 0], hi = 0, br;
    for (i = 0, j = 0; same && j < r.p.length; i += 4, j += 3) {
      br = r.p[j] > 235 && r.p[j + 2] > 235;
      if (br) { hi++; }
      for (k = 0; k < 3; k++) {
        d = Math.abs(o.rgba[i + k] - r.p[j + k]); abs += d; n++;
        if (d <= 1) { w1++; }
        if (d > mx) { mx = d; }
        if (br) { hr[k] += r.p[j + k]; ho[k] += o.rgba[i + k]; }
      }
    }
    var hd = 0;
    for (k = 0; k < 3; k++) { hd = Math.max(hd, Math.abs(hr[k] - ho[k]) / (hi || 1)); }
    var ok = same && w1 / n >= 0.995 && abs / n < 0.1 && hd < 0.5;
    if (!ok) { fails++; }
    console.log((ok ? "PASS " : "FAIL ") + path.basename(file) + " " + c[0] + " " + c[1] + " EV: " + o.width + "x" + o.height +
      (same ? "" : " (nUFRaw " + r.w + "x" + r.h + ")") + ", " + (100 * w1 / n).toFixed(2) + "% within 1, mean error " + (abs / n).toFixed(3) +
      ", max " + mx + ", highlight difference " + hd.toFixed(2));
  });
});
console.log(fails + " failure(s)");
process.exit(fails ? 1 : 0);
