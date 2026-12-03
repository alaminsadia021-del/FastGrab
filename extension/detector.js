// FastGrab detector: watches the page for downloadable media streams.
// Runs in every frame. Only reads media URLs locally; nothing leaves the
// browser except, on your click, a request to the FastGrab app on 127.0.0.1.
(function () {
  "use strict";
  var L = window.FGLib;
  if (!L) return;

  var streams = new Map(); // url -> stream info

  function add(url, source, extra) {
    var type = L.classify(url);
    if (!type) return;
    if (/\.(ts|m4s)(\?|#|$)/i.test(url)) return; // skip HLS/DASH segments
    var prev = streams.get(url) || {};
    streams.set(url, Object.assign({}, prev, extra || {}, { url: url, type: type, source: source }));
    report();
  }

  function scanDom() {
    document.querySelectorAll("video, audio").forEach(function (v) {
      var extra = {};
      if (v.videoWidth) { extra.width = v.videoWidth; extra.height = v.videoHeight; }
      if (v.duration && isFinite(v.duration)) extra.duration = Math.round(v.duration);
      if (L.isHttp(v.currentSrc)) add(v.currentSrc, "video", extra);
      if (L.isHttp(v.src)) add(v.src, "video", extra);
      v.querySelectorAll("source").forEach(function (s) {
        if (L.isHttp(s.src)) add(s.src, "video", extra);
      });
    });
    document.querySelectorAll('meta[property="og:video"], meta[property="og:video:url"], meta[name="twitter:player:stream"]').forEach(function (m) {
      if (L.isHttp(m.content)) add(m.content, "meta", {});
    });
    document.querySelectorAll("a[href]").forEach(function (a) {
      if (L.classify(a.href)) add(a.href, "link", {});
    });
  }

  function scanResources() {
    try {
      performance.getEntriesByType("resource").forEach(function (r) {
        add(r.name, "resource", {});
      });
    } catch (e) { /* older engines */ }
  }

  var reportTimer = null;
  function report() {
    if (reportTimer) return;
    reportTimer = setTimeout(function () {
      reportTimer = null;
      try {
        chrome.runtime.sendMessage({
          kind: "fg-streams",
          streams: Array.from(streams.values()),
          title: document.title || "",
          pageUrl: location.href,
          isTop: window.top === window
        });
      } catch (e) { /* extension reloaded */ }
    }, 300);
  }

  function rescan() {
    scanDom();
    scanResources();
    report();
  }

  // New resources (players load streams lazily, SPAs swap videos).
  try {
    var po = new PerformanceObserver(function (list) {
      list.getEntries().forEach(function (r) { add(r.name, "resource", {}); });
    });
    po.observe({ type: "resource", buffered: true });
  } catch (e) { /* ignore */ }

  var mutTimer = null;
  var mo = new MutationObserver(function () {
    if (mutTimer) return;
    mutTimer = setTimeout(function () { mutTimer = null; scanDom(); }, 600);
  });
  if (document.documentElement) {
    mo.observe(document.documentElement, { childList: true, subtree: true });
  }

  // SPA navigation: history changes without a page load.
  ["pushState", "replaceState"].forEach(function (fn) {
    var orig = history[fn];
    history[fn] = function () {
      var r = orig.apply(this, arguments);
      setTimeout(rescan, 800);
      return r;
    };
  });
  window.addEventListener("popstate", function () { setTimeout(rescan, 800); });
  document.addEventListener("loadedmetadata", function (e) {
    if (e.target && (e.target.tagName === "VIDEO" || e.target.tagName === "AUDIO")) scanDom();
  }, true);

  chrome.runtime.onMessage.addListener(function (msg, sender, sendResponse) {
    if (msg && msg.kind === "fg-get-streams") {
      rescan();
      sendResponse({
        streams: Array.from(streams.values()),
        title: document.title || "",
        pageUrl: location.href
      });
    }
    if (msg && msg.kind === "fg-fetch-playlist") {
      // Fetch an HLS master playlist in page context to list its variants.
      fetch(msg.url, { credentials: "include" })
        .then(function (r) { return r.text(); })
        .then(function (text) {
          sendResponse({ variants: L.parseHlsMaster(text, msg.url) });
        })
        .catch(function () { sendResponse({ variants: [] }); });
      return true; // async response
    }
  });

  rescan();
})();
