/*
 * Web Worker for the Reirista RAW developer: decodes and develops one RAW file off
 * the page's main thread. AGPL-3.0 (developer code: see raw-decode.js).
 *
 * in:  { id, buf: ArrayBuffer (transferred), opts }
 * out: { id, stage, progress }  repeatedly, then
 *      { id, done: true, kind: "rgba", width, height, rgba: ArrayBuffer, info, notes, format }
 *   or { id, done: true, kind: "jpeg", jpeg: ArrayBuffer, info, notes, format, size }
 *   or { id, error }
 */
/* global importScripts, ReiristaRaw */
importScripts("canon-data.js", "raw-decode.js");

self.onmessage = function (e) {
  "use strict";
  var d = e.data, last = 0;
  function progress(stage, p) {
    var now = Date.now();
    if (now - last < 150 && p < 1) { return; }
    last = now;
    self.postMessage({ id: d.id, stage: stage, progress: p });
  }
  try {
    var res = ReiristaRaw.decode(d.buf, d.opts || {}, progress);
    if (res.kind === "rgba") {
      self.postMessage({ id: d.id, done: true, kind: "rgba", width: res.width, height: res.height, rgba: res.rgba.buffer,
                         info: res.info, notes: res.notes, format: res.format }, [res.rgba.buffer]);
    } else {
      var copy = new Uint8Array(res.jpeg.length);
      copy.set(res.jpeg);
      self.postMessage({ id: d.id, done: true, kind: "jpeg", jpeg: copy.buffer, info: res.info, notes: res.notes,
                         format: res.format, size: res.size }, [copy.buffer]);
    }
  } catch (err) {
    self.postMessage({ id: d.id, error: err && err.message ? err.message : String(err) });
  }
};
