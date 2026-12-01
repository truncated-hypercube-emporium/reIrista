/*
 * Reirista front-end enhancements. AGPL-3.0.
 *
 * Hand-written ES5 for 2014-era browsers (iOS 7, Android 4.4, IE11). No let/const,
 * arrow functions, classes, template strings, Promise, fetch or modules.
 * Every page already works without this file: it only adds the grid reflow,
 * lazy loading, the viewer overlay, the slideshow and library interactions.
 */
(function (window, document) {
  "use strict";

  var docEl = document.documentElement;
  if (!document.querySelector || !window.addEventListener) { return; } // pre-2012 browsers: plain HTML

  // ---------------------------------------------------------------- helpers
  function hasClass(el, c) { return (" " + el.className + " ").indexOf(" " + c + " ") > -1; }
  function addClass(el, c) { if (!hasClass(el, c)) { el.className = (el.className ? el.className + " " : "") + c; } }
  function removeClass(el, c) {
    el.className = (" " + el.className + " ").replace(" " + c + " ", " ").replace(/^\s+|\s+$/g, "");
  }
  function toggleClass(el, c, on) { if (on) { addClass(el, c); } else { removeClass(el, c); } }
  function $(sel, root) { return (root || document).querySelector(sel); }
  function $$(sel, root) { return Array.prototype.slice.call((root || document).querySelectorAll(sel)); }
  function closest(el, c) {
    while (el && el !== document) { if (el.nodeType === 1 && hasClass(el, c)) { return el; } el = el.parentNode; }
    return null;
  }
  function debounce(fn, ms) {
    var t;
    return function () { clearTimeout(t); t = setTimeout(fn, ms); };
  }
  function throttle(fn, ms) {
    var last = 0, t;
    return function () {
      var now = +new Date();
      clearTimeout(t);
      if (now - last >= ms) { last = now; fn(); } else { t = setTimeout(function () { last = +new Date(); fn(); }, ms); }
    };
  }
  function get(url, ok, fail) {
    var x = new XMLHttpRequest();
    x.open("GET", url, true);
    x.onreadystatechange = function () {
      if (x.readyState !== 4) { return; }
      if (x.status === 200 || (x.status === 0 && x.responseText)) { ok(x.responseText); } else if (fail) { fail(); }
    };
    x.send(null);
  }
  function store(key, val) {
    try {
      if (val === undefined) { return window.localStorage.getItem(key); }
      window.localStorage.setItem(key, val);
    } catch (e) { /* private mode on old Safari throws */ }
    return null;
  }
  function viewportH() { return window.innerHeight || docEl.clientHeight; }
  function readJSON(id) {
    var el = document.getElementById(id);
    if (!el || !window.JSON) { return null; }
    try { return JSON.parse(el.textContent || el.innerText); } catch (e) { return null; }
  }

  // feature classes
  docEl.className = docEl.className.replace(/\bno-js\b/, "js");
  var isTouch = "ontouchstart" in window || (window.navigator.msMaxTouchPoints > 0);
  addClass(docEl, isTouch ? "touch" : "desktop");

  // ---------------------------------------------------------------- justified grid
  // Port of irista's rowLayoutService.calcLayout (Aug 2019 build). The constants are
  // irista's own. The server runs the same algorithm (tools/layout.py) at 1024px for
  // the first paint; this re-runs it at the real width.
  var Layout = {
    GRID_BREAKPOINT: 1024, GRID_COLUMNS: 12, SMALL_GRID_COLUMNS: 10,
    SINGLE_PORTRAIT: 6, SINGLE_LANDSCAPE: 10, PANORAMA: 2.5,
    margin: function (w) { return w < 415 ? 8 : w < 769 ? 12 : 16; },
    minAR: function (w) { return w < 415 ? 0 : w < 769 ? 1 : w < 1025 ? 3 : w < 1281 ? 4 : w < 1441 ? 5 : 5.5; },
    // Reirista addition: on short viewports (landscape phones, short windows) raise the
    // row-filling threshold so no row is taller than 80% of the viewport. irista only
    // looked at width. The server lays out without knowing the height, so this only
    // ever applies in the browser; at 1024x768 and taller it changes nothing.
    rowMinAR: function (w, h) {
      var base = this.minAR(w);
      if (!h) { return base; }
      return Math.max(base, (w - 2 * this.margin(w)) / (0.8 * h));
    },
    singleWidth: function (ar, w) {
      var cols = w >= this.GRID_BREAKPOINT ? this.GRID_COLUMNS : this.SMALL_GRID_COLUMNS;
      if (ar > this.PANORAMA) { return w; }
      return ar >= 1 ? w * this.SINGLE_LANDSCAPE / cols : w * this.SINGLE_PORTRAIT / cols;
    },
    // ars: array of aspect ratios. mode "gallery" = irista calcLayout (shared albums);
    // mode "image" = irista calcImageLayout (library timeline: always clamps, never centres).
    // Returns rows: {start, count, sum, ar (effective), single}
    rows: function (ars, w, mode, h) {
      var minAR = this.rowMinAR(w, h), maxAR = 3 * minAR, rows = [], start = 0, sum = 0, n = ars.length, i, a, eff, count;
      var image = mode === "image";
      for (i = 0; i < n; i++) {
        a = ars[i] === undefined ? 1 : (ars[i] === 0 ? 0.2 : ars[i]);
        sum += a;
        if (sum >= minAR || i === n - 1) {
          count = i - start + 1;
          if (image) {
            if (sum <= maxAR) { eff = Math.max(sum, minAR); }
            else { if (count > 1) { sum -= a; count -= 1; i -= 1; } eff = sum; }
          } else {
            if (sum > maxAR && count > 1) { sum -= a; count -= 1; i -= 1; }
            eff = start > 0 ? Math.max(sum, minAR) : sum; // irista: no clamp for the first row
          }
          rows.push({ start: start, count: count, sum: sum, ar: eff, single: !image && count === 1 && n === 1 });
          start = i + 1; sum = 0;
        }
      }
      return rows;
    }
  };
  window.ReiristaLayout = Layout;

  function tileFlex(el, grow) {
    var s = el.style;
    s.webkitBoxFlex = grow; s.webkitFlex = grow + " 1 0px"; s.msFlex = grow + " 1 0px"; s.flex = grow + " 1 0px";
  }

  function layoutGrid(grid, force) {
    var w = grid.clientWidth;
    if (!w) { return; }
    var h = viewportH(), key = Layout.rowMinAR(w, h).toFixed(2) + "|" + (w >= Layout.GRID_BREAKPOINT);
    if (!force && grid.getAttribute("data-band") === key) { return; }
    grid.setAttribute("data-band", key);
    var tiles = $$(".jtile", grid), ars = [], i, j;
    for (i = 0; i < tiles.length; i++) { ars.push(parseFloat(tiles[i].getAttribute("data-ar")) || 1); }
    var rows = Layout.rows(ars, w, grid.getAttribute("data-mode"), h), frag = document.createDocumentFragment();
    for (i = 0; i < rows.length; i++) {
      var r = rows[i], row = document.createElement("div");
      row.className = "jrow";
      if (r.single) {
        var t = tiles[r.start], inner = w - 2 * Layout.margin(w), sw = Math.min(Layout.singleWidth(ars[r.start], w), inner, 0.8 * h * ars[r.start]);
        row.className = "jrow jsingle-row";
        row.style.display = "block";
        t.style.cssText = "float:none;padding-right:0;margin:0 auto;width:" + (sw / inner * 100).toFixed(3) + "%";
        row.appendChild(t);
      } else {
        for (j = r.start; j < r.start + r.count; j++) {
          tiles[j].style.cssText = "width:" + (ars[j] / r.ar * 100).toFixed(3) + "%";
          tileFlex(tiles[j], (ars[j] / r.ar * 100).toFixed(4)); // grow sums to 100: a sum under 1 would leave space unfilled
          row.appendChild(tiles[j]);
        }
        if (r.ar > r.sum + 0.0001) { // short last row keeps normal height
          var sp = document.createElement("span");
          sp.className = "jspace";
          sp.style.width = ((r.ar - r.sum) / r.ar * 100).toFixed(3) + "%";
          tileFlex(sp, ((r.ar - r.sum) / r.ar * 100).toFixed(4));
          row.appendChild(sp);
        }
      }
      frag.appendChild(row);
    }
    var old = $$(".jrow", grid);
    for (i = 0; i < old.length; i++) { old[i].parentNode.removeChild(old[i]); }
    grid.insertBefore(frag, grid.firstChild);
  }

  function layoutAll(force) {
    var grids = $$(".jgrid");
    for (var i = 0; i < grids.length; i++) { layoutGrid(grids[i], force); }
    lazyCheck();
  }

  // ---------------------------------------------------------------- lazy images
  // irista loaded tiles 500px ahead of the viewport (infinite-scroll distance=500).
  function lazyCheck() {
    var imgs = $$("img.lazy[data-src]"), h = viewportH();
    for (var i = 0; i < imgs.length; i++) {
      var img = imgs[i], r = img.getBoundingClientRect();
      if (r.bottom > -500 && r.top < h + 500 && (r.width || r.height)) {
        img.onload = onLazyLoad;
        img.src = img.getAttribute("data-src");
        img.removeAttribute("data-src");
      }
    }
  }
  function onLazyLoad() { removeClass(this, "lazy"); }

  // ---------------------------------------------------------------- photo viewer
  // Photo pages are full server-rendered pages. With JS, they are fetched with XHR
  // and shown as an overlay above the grid, as irista's detail page did.
  var V = { el: null, pushed: false, listUrl: null, place: null, from: null, url: null, seq: 0, busy: false };
  var canPush = !!(window.history && window.history.pushState);

  function viewerFrom(html) {
    var tmp = document.createElement("div");
    tmp.innerHTML = html;
    return $("#viewer", tmp);
  }
  // the same query as the phone layout in the stylesheet
  var PHONE = "only screen and (max-width: 600px), only screen and (max-width: 960px) and (max-height: 500px)";
  function isPhone() { return !!(window.matchMedia && window.matchMedia(PHONE).matches); }
  function applyInfoPref(v) {
    // over the photo on a phone the panel covers most of it, so there it starts closed
    var phone = V.phone = isPhone();
    toggleClass(v, "info-off", phone ? store("reirista.info.phone") !== "on" : store("reirista.info") === "off");
  }
  // Where the list was when a photo was opened from it. The list's own history entry keeps
  // a copy too, for when the list has to be loaded afresh: phones drop background pages.
  // Positions are kept relative to the opened tile, as rows move when the window changes.
  function markPlace(url) {
    var p = { y: window.pageYOffset, w: window.innerWidth, href: url, top: null }, t = tileFor(url);
    if (t) { p.top = t.getBoundingClientRect().top; }
    return p;
  }
  function tileFor(url) {
    var tiles = $$(".jtile[data-viewer]"), i, a;
    for (i = 0; i < tiles.length; i++) {
      a = tiles[i].href ? tiles[i] : $(".tlink", tiles[i]);
      if (a && a.href === url) { return tiles[i]; }
    }
    return null;
  }
  function goToPlace(p) {
    var t = p.top === null ? null : tileFor(p.href), y = p.y, r;
    if (t) {
      r = t.getBoundingClientRect();
      y = r.top + window.pageYOffset - (p.w === window.innerWidth ? p.top : (viewportH() - r.height) / 2);
    }
    if (Math.abs(y - window.pageYOffset) > 1) { window.scrollTo(0, y); }
    lazyCheck();
  }
  // Some browsers put back their own idea of the position just after popstate or load.
  function returnToPlace(p) {
    goToPlace(p);
    raf(function () { if (!V.el) { goToPlace(p); } });
  }
  function ownScroll(on) {
    try { if ("scrollRestoration" in window.history) { window.history.scrollRestoration = on ? "manual" : "auto"; } } catch (e) { /* not offered */ }
  }
  function viewerState(url) { return { viewer: url, list: V.listUrl || V.from, place: V.place }; }

  function showViewer(v, url, mode) {
    zoomOut();
    // before the page is locked: locking drops its scroll position to 0, and browsers
    // record the position when an entry is left
    if (canPush && mode === "push") {
      ownScroll(true); // the new entry inherits it
      window.history.replaceState({ place: V.place }, "", window.location.href);
      window.history.pushState(viewerState(url), "", url);
      V.pushed = true;
    } else if (canPush && mode === "replace") { window.history.replaceState(viewerState(url), "", url); }
    V.url = window.location.href;
    applyInfoPref(v);
    addClass(v, "overlay");
    if (V.el && V.el.parentNode) { V.el.parentNode.replaceChild(v, V.el); } else { document.body.appendChild(v); }
    V.el = v;
    addClass(docEl, "lock");
    sizeViewer(v);
    var t = v.getAttribute("data-title");
    if (t) { document.title = t; }
    preloadNeighbours(v);
  }
  // In the stacked layout the photo area is sized to the photo: never taller than the
  // screen, and not so tall that a wide photo floats in empty space on a narrow phone.
  // CSS does this with vh/calc for no-JS; iOS 7 gets vh wrong after rotation.
  function sizeViewer(v) {
    v = v || V.el;
    if (!v) { return; }
    var main = $(".viewer-main", v), stage = $(".viewer-stage", v), img = stage && $("img", stage);
    if (!main || !img) { return; }
    if (isPhone() !== V.phone) { // turned, or resized into or out of the phone layout
      if (v === V.el) { zoomOut(); }
      removeClass(v, "info-anim"); applyInfoPref(v);
    }
    if (V.phone) {
      main.style.height = "";
      zoomFill(v);
      if (!img.complete) { img.onload = function () { sizeViewer(v); }; }
      return;
    }
    var vw = window.innerWidth || docEl.clientWidth, vh = viewportH();
    if (vw > 1024 && vw > vh) { main.style.height = ""; return; } // side-panel layout: CSS sizes it
    var cs = window.getComputedStyle(stage), num = function (x) { return parseFloat(cs[x]) || 0; };
    var ar = img.naturalWidth && img.naturalHeight ? img.naturalWidth / img.naturalHeight : 1.5;
    var availW = main.clientWidth - num("left") - num("right");
    var need = availW / ar + num("top") + num("bottom");
    var maxH = vh > 600 ? vh - 96 : vh;
    main.style.height = Math.round(Math.max(Math.min(need, maxH), Math.min(240, maxH))) + "px";
    if (!img.complete) { img.onload = function () { sizeViewer(v); }; }
  }

  // back: what the history entry knows about the list, when opening by going forward
  function openViewer(url, mode, back) {
    if (V.busy) { return; }
    V.busy = true;
    var seq = ++V.seq;
    if (!V.el) {
      V.listTitle = document.title;
      V.listUrl = back ? back.list : window.location.href;
      V.place = back ? back.place : markPlace(url);
      V.pushed = !!(back && back.list);
    }
    get(url, function (html) {
      if (seq !== V.seq) { return; } // gone back in the meantime
      V.busy = false;
      var v = viewerFrom(html);
      if (!v) { window.location.href = url; return; }
      showViewer(v, url, mode);
    }, function () { if (seq === V.seq) { V.busy = false; window.location.href = url; } });
  }
  function closeViewer(fromPop) {
    if (!V.el) { return; }
    if (!V.listUrl && !V.pushed) { window.location.href = $(".back", V.el).href; return; } // standalone photo page
    if (V.pushed && !fromPop) { V.pushed = false; window.history.back(); return; } // popstate finishes it
    zoomOut();
    V.el.parentNode.removeChild(V.el);
    V.el = null; V.pushed = false; V.busy = false; V.seq++;
    removeClass(docEl, "lock");
    if (V.listTitle) { document.title = V.listTitle; }
    if (canPush) { window.history.replaceState(null, "", fromPop ? window.location.href : V.listUrl); }
    ownScroll(false);
    layoutAll(false); // the window may have been turned meanwhile
    if (V.place) { returnToPlace(V.place); }
    lazyCheck();
  }
  function preloadNeighbours(v) {
    var links = $$(".viewer-nav", v);
    for (var i = 0; i < links.length; i++) {
      var src = links[i].getAttribute("data-preload");
      if (src) { (new Image()).src = src; }
    }
  }
  function navViewer(dir) {
    if (!V.el) { return; }
    var a = $(".viewer-nav." + dir, V.el);
    if (a) { openViewer(a.href, "replace"); }
  }
  function toggleInfo() {
    if (!V.el) { return; }
    var off = !hasClass(V.el, "info-off");
    addClass(V.el, "info-anim"); // slide it on phones, but not when a page first shows
    toggleClass(V.el, "info-off", off);
    store(isPhone() ? "reirista.info.phone" : "reirista.info", off ? "off" : "on");
    zoomApply();
  }

  // Native-size view: a click on the photo shows it at one photo pixel per screen pixel
  // around the clicked point, a second click fits it to the page again. Meanwhile dragging
  // and the cursor keys move it. The info panel doesn't count as room: the photo's right
  // edge can be brought out from under it.
  var Z = null, zDrag = null, zMoved = false, zKeys = {}, zTimer = null;
  var raf = window.requestAnimationFrame || function (fn) { return setTimeout(fn, 16); };
  var PAN = { 37: [1, 0], 38: [0, 1], 39: [-1, 0], 40: [0, -1] };

  // On phones the photo instead fills the screen (Z.fill), cropped, and is dragged about;
  // a tap switches between that and native size.
  function zoomRoom() {
    var r = Z.stage.getBoundingClientRect(), panel = $(".viewer-panel", V.el);
    var beside = panel && !isPhone() && window.getComputedStyle(panel).position === "absolute";
    return { sw: r.width, w: r.width - (beside ? panel.offsetWidth : 0), h: r.height };
  }
  function zoomApply() {
    if (!Z) { return; }
    var dpr = window.devicePixelRatio || 1, room = zoomRoom(), nw = Z.img.naturalWidth, nh = Z.img.naturalHeight;
    var s = Z.fill ? Math.max(room.w / nw, room.h / nh) : 1 / dpr, w = nw * s, h = nh * s;
    if (Z.w && (Z.w !== w || Z.sw !== room.sw || Z.sh !== room.h)) { // resized: keep the middle in the middle
      Z.x = room.sw / 2 - (Z.sw / 2 - Z.x) * w / Z.w;
      Z.y = room.h / 2 - (Z.sh / 2 - Z.y) * h / Z.h;
    }
    Z.w = w; Z.h = h; Z.sw = room.sw; Z.sh = room.h;
    Z.canPan = w > room.w + 1 || h > room.h + 1;
    Z.x = w <= room.w ? (room.w - w) / 2 : Math.min(0, Math.max(room.w - w, Z.x));
    Z.y = h <= room.h ? (room.h - h) / 2 : Math.min(0, Math.max(room.h - h, Z.y));
    var t = "translate(" + Math.round(Z.x * dpr) / dpr + "px," + Math.round(Z.y * dpr) / dpr + "px)";
    Z.img.style.width = w + "px"; Z.img.style.height = h + "px";
    Z.img.style.webkitTransform = t; Z.img.style.transform = t;
    toggleClass(V.el, "can-pan", Z.canPan);
  }
  // Shows the photo at native or fill size with its point (u, v), 0 to 1, at (cx, cy) on the screen.
  function zoomTo(v, fill, u, w, cx, cy) {
    var stage = $(".viewer-stage", v), img = $("img", stage);
    addClass(v, "zoomed");
    Z = { stage: stage, img: img, fill: fill, x: 0, y: 0 };
    zoomApply(); // sets the size
    var r = stage.getBoundingClientRect();
    Z.x = cx - r.left - u * Z.w; Z.y = cy - r.top - w * Z.h;
    zoomApply();
    zoomBind(stage);
  }
  function zoomPoint(cx, cy) { // the point of the photo at (cx, cy)
    var img = $(".viewer-stage img", V.el), b = img.getBoundingClientRect(), nw = img.naturalWidth, nh = img.naturalHeight;
    var s = Math.min(b.width / nw, b.height / nh);
    var u = (cx - b.left - (b.width - nw * s) / 2) / (nw * s), v = (cy - b.top - (b.height - nh * s) / 2) / (nh * s);
    return { u: Math.min(1, Math.max(0, u)), v: Math.min(1, Math.max(0, v)) };
  }
  function zoomToggle(cx, cy) {
    if (!$(".viewer-stage img", V.el).naturalWidth) { return; } // not loaded yet
    if (isPhone() && !Z) { zoomFill(V.el); }
    var native = Z && !Z.fill;
    if (native && !isPhone()) { zoomOut(); return; }
    var p = zoomPoint(cx, cy);
    zoomTo(V.el, native, p.u, p.v, cx, cy);
  }
  function zoomFill(v) { // phones: called until the photo's size is known
    var stage = $(".viewer-stage", v), img = stage && $("img", stage);
    if (!img || Z || v !== V.el) { return; }
    zoomBind(stage);
    if (!img.naturalWidth) { return; }
    var r = stage.getBoundingClientRect();
    zoomTo(v, true, 0.5, 0.5, r.left + r.width / 2, r.top + r.height / 2);
  }
  function zoomBind(stage) {
    if (stage.zoomBound) { return; }
    stage.zoomBound = true;
    stage.addEventListener("touchstart", zoomTouchStart, false);
    stage.addEventListener("touchmove", zoomTouchMove, passiveOff);
    stage.addEventListener("touchend", zoomDragEnd, false);
    stage.addEventListener("touchcancel", zoomDragEnd, false);
    stage.addEventListener("dragstart", function (e) { if (Z) { e.preventDefault(); } }, false);
  }
  function zoomOut() {
    if (!Z) { return; }
    var st = Z.img.style;
    st.width = st.height = st.webkitTransform = st.transform = "";
    removeClass(V.el, "zoomed"); removeClass(V.el, "can-pan");
    zoomDragEnd();
    Z = null; zKeys = {};
  }
  function zoomDragStart(x, y) { zMoved = false; zDrag = { x: x, y: y, zx: Z.x, zy: Z.y }; }
  function zoomDragMove(x, y) {
    var dx = x - zDrag.x, dy = y - zDrag.y;
    if (!zMoved && Math.abs(dx) < 5 && Math.abs(dy) < 5) { return; } // still a click
    zMoved = true;
    addClass(V.el, "panning");
    Z.x = zDrag.zx + dx; Z.y = zDrag.zy + dy;
    zoomApply();
  }
  function zoomDragEnd() { zDrag = null; if (V.el) { removeClass(V.el, "panning"); } }
  function zoomTouchStart(e) {
    if (!Z && isPhone()) { zoomFill(V.el); }
    if (!Z) { return; }
    if (e.touches.length === 1) { zoomDragStart(e.touches[0].clientX, e.touches[0].clientY); } else { zoomDragEnd(); }
  }
  function zoomTouchMove(e) {
    if (!Z || !zDrag || e.touches.length !== 1) { return; } // two fingers: the browser's own pinch
    e.preventDefault();
    zoomDragMove(e.touches[0].clientX, e.touches[0].clientY);
  }
  function zoomKeyLoop() {
    var now = +new Date(), dt = Math.min(now - zTimer, 50), dx = 0, dy = 0, k;
    for (k in zKeys) { if (zKeys.hasOwnProperty(k)) { dx += PAN[k][0]; dy += PAN[k][1]; } }
    if (!Z || (!dx && !dy && !hasKeys())) { zTimer = null; return; }
    Z.x += dx * dt * 1.2; Z.y += dy * dt * 1.2; // 1200px a second
    zoomApply();
    zTimer = now;
    raf(zoomKeyLoop);
  }
  function hasKeys() { for (var k in zKeys) { if (zKeys.hasOwnProperty(k)) { return true; } } return false; }
  function zoomKey(k) {
    if (zKeys[k]) { return; } // key repeat
    zKeys[k] = true;
    Z.x += PAN[k][0] * 40; Z.y += PAN[k][1] * 40; // a tap moves at least this far
    zoomApply();
    if (zTimer === null) { zTimer = +new Date(); raf(zoomKeyLoop); }
  }
  var passiveOff = false;
  try { // a page-scroll listener must say so to be allowed to cancel scrolling
    window.addEventListener("reirista-test", null, Object.defineProperty({}, "passive", { get: function () { passiveOff = { passive: false }; return false; } }));
  } catch (e) { /* old browsers */ }

  // ---------------------------------------------------------------- slideshow
  // irista: a title slide on #0A0A0A, then crossfading photos, with a control pill top right.
  var S = null;
  function icon(id, cls) {
    return '<svg class="icon ' + (cls || "") + '" aria-hidden="true"><use xlink:href="#i-' + id + '"></use></svg>';
  }
  function startShow(data) {
    if (S || !data || !data.photos || !data.photos.length) { return; }
    var el = document.createElement("div");
    el.className = "show";
    el.innerHTML =
      '<div class="show-slide on show-t"><div class="show-title"><h2></h2><p></p></div></div>' +
      '<div class="show-slide show-a"><img alt=""></div><div class="show-slide show-b"><img alt=""></div>' +
      '<div class="show-ctl"><div class="grp main">' +
      '<button type="button" data-k="prev" title="Previous">' + icon("prev") + '</button>' +
      '<button type="button" data-k="play" title="Pause">' + icon("pause") + '</button>' +
      '<button type="button" data-k="next" title="Next">' + icon("next") + '</button></div>' +
      '<div class="grp side">' +
      (fsSupported() ? '<button type="button" data-k="fs" title="Full screen">' + icon("fullscreen") + '</button>' : "") +
      '<button type="button" data-k="close" title="Close">' + icon("close") + '</button></div></div>';
    $("h2", el).appendChild(document.createTextNode(data.title || ""));
    $("p", el).appendChild(document.createTextNode(data.date || ""));
    document.body.appendChild(el);
    addClass(docEl, "lock");
    S = { el: el, data: data, i: -1, playing: true, timer: null, idle: null, layer: "a" };
    S.timer = setTimeout(function () { showGo(0); }, 3000);
    el.addEventListener("click", onShowClick, false);
    el.addEventListener("mousemove", showWake, false);
    el.addEventListener("touchstart", showWake, false);
    showWake();
  }
  function showGo(i) {
    if (!S) { return; }
    var n = S.data.photos.length;
    S.i = (i + n) % n;
    clearTimeout(S.timer);
    var next = S.layer === "a" ? "b" : "a", nextEl = $(".show-" + next, S.el), img = $("img", nextEl);
    var cur = S.i;
    img.onload = function () {
      if (!S || cur !== S.i) { return; }
      removeClass($(".show-t", S.el), "on");
      removeClass($(".show-" + S.layer, S.el), "on");
      addClass(nextEl, "on");
      S.layer = next;
      if (S.playing) { S.timer = setTimeout(function () { showGo(S.i + 1); }, 5000); }
      (new Image()).src = S.data.photos[(S.i + 1) % n].src;
    };
    img.src = S.data.photos[S.i].src;
  }
  function setPlaying(on) {
    S.playing = on;
    var b = $('[data-k="play"]', S.el);
    b.innerHTML = icon(on ? "pause" : "play");
    b.title = on ? "Pause" : "Play";
    clearTimeout(S.timer);
    if (on) { S.timer = setTimeout(function () { showGo(S.i + 1); }, 5000); }
  }
  function onShowClick(e) {
    var b = e.target;
    while (b && b !== S.el && !b.getAttribute("data-k")) { b = b.parentNode; }
    var k = b && b.getAttribute && b.getAttribute("data-k");
    if (k === "next") { showGo(S.i + 1); }
    else if (k === "prev") { showGo(S.i < 0 ? 0 : S.i - 1); }
    else if (k === "play") { setPlaying(!S.playing); }
    else if (k === "fs") { toggleFs(S.el); }
    else if (k === "close") { stopShow(); }
  }
  function showWake() {
    if (!S) { return; }
    var c = $(".show-ctl", S.el);
    removeClass(c, "idle");
    clearTimeout(S.idle);
    S.idle = setTimeout(function () { if (S) { addClass(c, "idle"); } }, 2500);
  }
  function stopShow() {
    if (!S) { return; }
    clearTimeout(S.timer); clearTimeout(S.idle);
    if (fsElement()) { exitFs(); }
    S.el.parentNode.removeChild(S.el);
    S = null;
    if (!V.el) { removeClass(docEl, "lock"); }
  }
  function fsSupported() {
    var d = docEl;
    return !!(d.requestFullscreen || d.webkitRequestFullscreen || d.msRequestFullscreen);
  }
  function fsElement() {
    return document.fullscreenElement || document.webkitFullscreenElement || document.msFullscreenElement;
  }
  function exitFs() {
    var f = document.exitFullscreen || document.webkitExitFullscreen || document.msExitFullscreen;
    if (f) { f.call(document); }
  }
  function toggleFs(el) {
    if (fsElement()) { exitFs(); return; }
    var f = el.requestFullscreen || el.webkitRequestFullscreen || el.msRequestFullscreen;
    if (f) { f.call(el); }
  }

  // ---------------------------------------------------------------- library (owner)
  // Selection uses real checkboxes inside each tile's .pick label, so the library
  // works without JS too; this only mirrors the state into classes and the bar.
  function setPicked(tile, on) {
    var box = $(".pick input", tile);
    if (box) { box.checked = on; }
    toggleClass(tile, "sel", on);
  }
  function updateSelection() {
    var boxes = $$(".pick input"), n = 0;
    for (var i = 0; i < boxes.length; i++) {
      var tile = closest(boxes[i], "jtile");
      toggleClass(tile, "sel", boxes[i].checked);
      if (boxes[i].checked) { n++; }
    }
    toggleClass(document.body, "selecting", n > 0);
    var c = $(".selbar .n");
    if (c) { c.innerHTML = n + " selected"; }
  }

  // Links and embed codes: focusing a field selects it; the button copies where the
  // browser can (Chrome 43+, IE11, iOS 10+) and otherwise leaves the text selected.
  function copyCode(btn) {
    var input = $("input", btn.parentNode), done = false;
    input.focus();
    input.setSelectionRange(0, input.value.length);
    try { done = document.execCommand("copy"); } catch (e) { done = false; }
    toggleClass(btn, "copied", done);
    btn.title = done ? "Copied" : "Selected: copy it from here";
    setTimeout(function () { removeClass(btn, "copied"); btn.title = "Copy"; }, 2000);
  }
  // Search: leave empty fields out of the address.
  function tidyFind(form) {
    $$("input, select", form).forEach(function (el) {
      if (el.name && !el.value) { el.disabled = true; }
    });
  }

  // Uploads: one XHR per file, so each shows its own progress (XHR2: iOS 7+, Android 4.4+).
  function initUpload() {
    var form = $("form.drop"), input = $("#files"), queue = $(".queue");
    if (!form || !input || !window.FormData) { return; } // no FormData: the plain form post still works
    var tokenEl = $('input[name="csrf"]', form), csrf = tokenEl ? tokenEl.value : "";
    var pending = [], busy = false, done = 0, failed = 0;
    function albumSlug() { var sel = $('select[name="album"]', form); return sel ? sel.value : ""; }
    function list(files) {
      for (var i = 0; i < files.length; i++) {
        var li = document.createElement("li");
        li.innerHTML = '<span class="nm"></span> <span class="st">Waiting</span><div class="bar"><i style="width:0"></i></div>';
        $(".nm", li).appendChild(document.createTextNode(files[i].name + " (" + Math.round(files[i].size / 1024) + " KB)"));
        queue.appendChild(li);
        pending.push({ file: files[i], li: li });
      }
      next();
    }
    function status(li, text, cls) {
      var st = $(".st", li);
      st.innerHTML = "";
      st.appendChild(document.createTextNode(text));
      if (cls) { addClass(li, cls); }
    }
    // RAW options on the upload page (remembered in this browser)
    function rawOpts() {
      var o = { interpolation: "ahd", exposure: 0, useEmbedded: false }, el;
      if ((el = $('select[name="rawmode"]', form))) { o.useEmbedded = el.value === "camera"; }
      if ((el = $('select[name="rawexposure"]', form))) { o.exposure = parseFloat(el.value) || 0; }
      if ((el = $('select[name="rawdemosaic"]', form))) { o.interpolation = el.value === "ppg" ? "ppg" : "ahd"; }
      return o;
    }
    $$("select.rawpref", form).forEach(function (el) {
      var saved = store("reirista.raw." + el.name);
      if (saved !== null && saved !== undefined) { el.value = saved; }
      el.addEventListener("change", function () { store("reirista.raw." + el.name, el.value); }, false);
    });
    function next() {
      if (busy) { return; }
      var job = pending.shift();
      if (!job) { finished(); return; }
      busy = true;
      var bar = $(".bar i", job.li), R = window.ReiristaRawUpload;
      if (R && R.isRaw(job.file.name)) {
        // RAW: develop on this device, then upload only the JPEG.
        R.prepare(job.file, rawOpts(), function (stage, p) {
          status(job.li, stage + (p > 0 && p < 1 ? " " + Math.round(p * 100) + "%" : ""));
          bar.style.width = Math.round((p || 0) * 50) + "%";
        }, function (err, out) {
          if (err) {
            busy = false;
            status(job.li, "Could not develop: " + err.message, "fail");
            failed++;
            next();
            return;
          }
          var note = $(".note", job.li) || document.createElement("span");
          note.className = "note";
          note.innerHTML = "";
          note.appendChild(document.createTextNode(" \u2192 " + out.name + ", " + out.note));
          $(".nm", job.li).appendChild(note);
          send(job, out.blob, out.name, 50);
        });
        return;
      }
      send(job, job.file, job.file.name, 0);
    }
    function send(job, blob, name, startPct) {
      var fd = new FormData();
      fd.append("csrf", csrf);
      fd.append("album", albumSlug());
      fd.append("files", blob, name);
      var x = new XMLHttpRequest(), bar = $(".bar i", job.li), span = 95 - startPct;
      x.open("POST", form.getAttribute("action"), true);
      x.setRequestHeader("X-Requested-With", "XMLHttpRequest");
      x.setRequestHeader("X-CSRF-Token", csrf);
      if (x.upload) {
        x.upload.onprogress = function (e) {
          if (e.lengthComputable) { bar.style.width = Math.round(startPct + e.loaded / e.total * span) + "%"; }
          if (e.loaded === e.total) { status(job.li, "Processing"); }
        };
      }
      status(job.li, "Uploading");
      x.onreadystatechange = function () {
        if (x.readyState !== 4) { return; }
        busy = false;
        var res = null;
        try { res = JSON.parse(x.responseText)[0]; } catch (err) { res = null; }
        if (x.status === 200 && res && !res.error) {
          bar.style.width = "100%";
          status(job.li, res.duplicate ? "Already in your library" : "Done", "ok");
          done++;
        } else {
          status(job.li, res && res.error ? res.error : "Failed (" + x.status + ")", "fail");
          failed++;
        }
        next();
      };
      x.send(fd);
    }
    function finished() {
      var dest = albumSlug() ? "/admin/albums/" + albumSlug() : "/admin/";
      var msg = $(".queue-done") || document.createElement("p");
      msg.className = "queue-done";
      msg.innerHTML = done + " uploaded" + (failed ? ", " + failed + " failed" : "") +
        ' &middot; <a href="' + dest + '">View photos</a>';
      queue.parentNode.appendChild(msg);
    }
    input.addEventListener("change", function () { list(input.files || []); input.value = ""; }, false);
    form.addEventListener("submit", function (e) { e.preventDefault(); }, false);
    if ("ondrop" in form) {
      form.addEventListener("dragover", function (e) { e.preventDefault(); addClass(form, "over"); }, false);
      form.addEventListener("dragleave", function () { removeClass(form, "over"); }, false);
      form.addEventListener("drop", function (e) {
        e.preventDefault(); removeClass(form, "over");
        if (e.dataTransfer && e.dataTransfer.files) { list(e.dataTransfer.files); }
      }, false);
    }
  }

  // ---------------------------------------------------------------- album paging
  // irista appended the next page as you scrolled. Without JS the "More photos" link works.
  var paging = false;
  var wanted = null; // a place to return to that may be on a page not loaded yet
  function pageCheck() {
    var more = $(".pager .more"), seeking = wanted && wanted.top !== null && !tileFor(wanted.href);
    if (paging) { return; }
    if (!more || $("form.lib")) { settle(); return; } // library pages keep plain links
    if (!seeking && more.getBoundingClientRect().top > viewportH() + 800) { settle(); return; }
    if (!seeking) { settle(); }
    paging = true;
    get(more.href, function (html) {
      var tmp = document.createElement("div");
      tmp.innerHTML = html;
      var grid = $(".jgrid"), tiles = $$(".jgrid .jtile", tmp), row = document.createElement("div");
      row.className = "jrow";
      for (var i = 0; i < tiles.length; i++) { row.appendChild(tiles[i]); }
      grid.appendChild(row);
      var pager = more.parentNode, nextPager = $(".pager", tmp);
      if (nextPager) { pager.parentNode.replaceChild(nextPager, pager); } else { pager.parentNode.removeChild(pager); }
      layoutGrid(grid, true);
      paging = false;
      lazyCheck();
      pageCheck();
    }, function () { paging = false; settle(); });
  }
  function settle() {
    var p = wanted;
    if (p) { wanted = null; returnToPlace(p); }
  }

  // ---------------------------------------------------------------- events
  document.addEventListener("click", function (e) {
    if (e.defaultPrevented || e.button > 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) { return; }
    var t = e.target;

    if (closest(t, "pick")) { return; } // the label toggles its checkbox; "change" updates the UI
    if (closest(t, "sel-clear")) {
      e.preventDefault();
      $$(".pick input").forEach(function (b) { b.checked = false; });
      updateSelection(); return;
    }
    if (closest(t, "sel-all")) {
      e.preventDefault();
      $$(".pick input").forEach(function (b) { b.checked = true; });
      updateSelection(); return;
    }
    var copyBtn = closest(t, "copy");
    if (copyBtn) { e.preventDefault(); copyCode(copyBtn); return; }
    var findBtn = closest(t, "find-toggle");
    if (findBtn) {
      var fl = $("#filters"), open = hasClass(fl, "closed");
      toggleClass(fl, "closed", !open);
      findBtn.setAttribute("aria-expanded", open ? "true" : "false");
      return;
    }
    var confirmBtn = (t.getAttribute && t.getAttribute("data-confirm")) ? t : closest(t, "danger");
    if (confirmBtn && confirmBtn.getAttribute("data-confirm")) {
      if (!window.confirm(confirmBtn.getAttribute("data-confirm"))) { e.preventDefault(); return; }
      var f = confirmBtn.form, c = document.createElement("input");
      c.type = "hidden"; c.name = "confirm"; c.value = "1";
      if (f) { f.appendChild(c); }
      return;
    }

    var tile = closest(t, "jtile");
    if (tile && hasClass(document.body, "selecting") && $(".pick", tile)) {
      e.preventDefault(); setPicked(tile, !hasClass(tile, "sel")); updateSelection(); return;
    }
    var link = tile && (tile.href ? tile : $(".tlink", tile));
    if (tile && tile.getAttribute("data-viewer") !== null && link && link.href) { e.preventDefault(); openViewer(link.href, "push"); return; }

    if (V.el && V.el.contains(t)) {
      var nav = closest(t, "viewer-nav");
      if (nav) { e.preventDefault(); openViewer(nav.href, "replace"); return; }
      if (closest(t, "back")) { e.preventDefault(); closeViewer(false); return; }
      if (closest(t, "info-toggle")) { e.preventDefault(); toggleInfo(); return; }
      var stage = closest(t, "viewer-stage");
      if (stage) {
        if (zMoved) { zMoved = false; return; } // the end of a drag
        zoomToggle(e.clientX, e.clientY);
        return;
      }
    }
    if (closest(t, "slideshow")) { e.preventDefault(); startShow(readJSON("album-data")); return; }
  }, false);

  document.addEventListener("mousedown", function (e) {
    zMoved = false;
    if (Z && e.button === 0 && closest(e.target, "viewer-stage")) { zoomDragStart(e.clientX, e.clientY); }
  }, false);
  document.addEventListener("mousemove", function (e) {
    if (!Z || !zDrag) { return; }
    if (e.buttons === 0) { zoomDragEnd(); return; } // released outside the window
    zoomDragMove(e.clientX, e.clientY);
  }, false);
  document.addEventListener("mouseup", zoomDragEnd, false);
  document.addEventListener("keyup", function (e) { delete zKeys[e.keyCode]; }, false);
  window.addEventListener("blur", function () { zKeys = {}; zoomDragEnd(); }, false);

  document.addEventListener("submit", function (e) {
    if (hasClass(e.target, "find")) { tidyFind(e.target); }
  }, false);
  window.addEventListener("pageshow", function () { // Back may restore the disabled state
    $$(".find input, .find select").forEach(function (el) { el.disabled = false; });
  }, false);
  document.addEventListener("focusin", function (e) {
    if (closest(e.target, "code") && e.target.setSelectionRange) {
      var el = e.target;
      setTimeout(function () { el.setSelectionRange(0, el.value.length); }, 0);
    }
  }, false);
  document.addEventListener("keydown", function (e) {
    var k = e.keyCode;
    // Typing in a form: arrows and "i" belong to the field; Esc just leaves it.
    if (/^(INPUT|TEXTAREA|SELECT)$/.test(e.target.nodeName) && e.target.type !== "checkbox") {
      if (k === 27) { e.target.blur(); }
      return;
    }
    if (S) {
      if (k === 27) { stopShow(); } else if (k === 39) { showGo(S.i + 1); } else if (k === 37) { showGo(Math.max(S.i - 1, 0)); }
      else if (k === 32) { e.preventDefault(); setPlaying(!S.playing); }
      return;
    }
    if (V.el) {
      if (Z && !Z.fill) {
        if (k === 27 && isPhone()) { zoomToggle(docEl.clientWidth / 2, viewportH() / 2); return; }
        if (k === 27) { zoomOut(); return; }
        if (PAN[k] && Z.canPan && !e.altKey && !e.ctrlKey && !e.metaKey) { e.preventDefault(); zoomKey(k); return; }
      }
      if (k === 37) { navViewer("prev"); } else if (k === 39) { navViewer("next"); }
      else if (k === 27) { closeViewer(false); } else if (k === 73) { toggleInfo(); }
    }
  }, false);

  window.addEventListener("popstate", function (e) {
    var st = e.state;
    if (st && st.viewer) { openViewer(st.viewer, "none", st); }
    else if (V.el && V.listUrl) { closeViewer(true); }
    else if (V.el && V.url && window.location.href !== V.url) { window.location.reload(); } // the list was dropped: load it
    else { V.seq++; V.busy = false; }
  }, false);

  window.addEventListener("resize", debounce(function () { layoutAll(false); sizeViewer(); zoomApply(); }, 150), false);
  window.addEventListener("scroll", throttle(function () { lazyCheck(); pageCheck(); }, 100), false);
  document.addEventListener("change", function (e) {
    if (closest(e.target, "pick")) { updateSelection(); }
  }, false);
  window.addEventListener("orientationchange", function () { setTimeout(function () { layoutAll(false); sizeViewer(); zoomApply(); }, 300); }, false);

  function boot() {
    layoutAll(false);
    var v = $("#viewer");
    if (v) { // standalone photo page
      V.el = v; applyInfoPref(v); addClass(docEl, "lock"); sizeViewer(v);
      if (canPush) {
        var st = window.history.state;
        if (st && st.list) { V.pushed = true; V.place = st.place; V.from = st.list; } // reloaded: its list is one step back
        window.history.replaceState({ viewer: window.location.href, list: V.from, place: V.place }, "", window.location.href);
      }
      V.url = window.location.href;
      preloadNeighbours(v);
    } else if (canPush && window.history.state && window.history.state.place) { // back in a list that was dropped
      wanted = window.history.state.place;
      window.history.replaceState(null, "", window.location.href);
      ownScroll(false);
    }
    initUpload();
    updateSelection(); // checkboxes may be restored by the browser after Back
    pageCheck();
  }
  if (document.readyState !== "loading") { boot(); } else { document.addEventListener("DOMContentLoaded", boot, false); }
  window.addEventListener("load", function () { lazyCheck(); }, false);
})(window, document);
