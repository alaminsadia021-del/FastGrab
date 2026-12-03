// FastGrab shared helpers: stream classification + HLS playlist parsing.
// Pure functions (no chrome APIs) so they can be unit-tested with node.
(function (root) {
  "use strict";

  var MEDIA_RE = /\.(m3u8|mpd|mp4|webm|m4a|mp3|mov|mkv|ts)(\?|#|$)/i;
  var HLS_RE = /\.m3u8(\?|#|$)/i;
  var DASH_RE = /\.mpd(\?|#|$)/i;
  var AUDIO_RE = /\.(m4a|mp3|aac|ogg|opus|wav)(\?|#|$)/i;
  // URL hints used by big CDNs that hide the file extension.
  var HINT_RE = /(videoplayback|mime=video|mime=audio|\/video\/|master\.json|playlist|manifest)/i;

  function isHttp(u) {
    return !!u && /^https?:/i.test(u);
  }

  function classify(u) {
    if (!isHttp(u)) return null;
    if (HLS_RE.test(u)) return "hls";
    if (DASH_RE.test(u)) return "dash";
    if (AUDIO_RE.test(u)) return "audio";
    if (MEDIA_RE.test(u)) return "file";
    if (HINT_RE.test(u)) return "file";
    return null;
  }

  // Score a candidate so the "best" stream wins: HLS master playlists and
  // direct video files beat segments and audio-only tracks.
  function scoreStream(s) {
    var sc = 0;
    if (s.type === "hls") sc += 50;
    else if (s.type === "dash") sc += 45;
    else if (s.type === "file") sc += 40;
    else if (s.type === "audio") sc += 10;
    if (/master|index|playlist/i.test(s.url)) sc += 8;
    if (/\.(ts|m4s)(\?|#|$)/i.test(s.url)) sc -= 30; // segment, not a full stream
    if (s.source === "video") sc += 12;
    if (s.width) sc += Math.min(20, Math.round(s.width / 96));
    if (s.fromFrame) sc += 2;
    return sc;
  }

  function dedupeSort(streams) {
    var seen = {};
    var out = [];
    (streams || []).forEach(function (s) {
      if (!s || !s.url || seen[s.url]) return;
      seen[s.url] = true;
      s.score = scoreStream(s);
      out.push(s);
    });
    out.sort(function (a, b) { return b.score - a.score; });
    return out;
  }

  // Parse an HLS master playlist into variants with resolution + bandwidth.
  function parseHlsMaster(text, baseUrl) {
    var variants = [];
    if (!text || text.indexOf("#EXTM3U") === -1) return variants;
    var lines = text.split(/\r?\n/);
    var pending = null;
    for (var i = 0; i < lines.length; i++) {
      var line = lines[i].trim();
      if (line.indexOf("#EXT-X-STREAM-INF:") === 0) {
        var attrs = line.slice("#EXT-X-STREAM-INF:".length);
        var res = /RESOLUTION=(\d+)x(\d+)/i.exec(attrs);
        var bw = /BANDWIDTH=(\d+)/i.exec(attrs);
        pending = {
          width: res ? parseInt(res[1], 10) : 0,
          height: res ? parseInt(res[2], 10) : 0,
          bandwidth: bw ? parseInt(bw[1], 10) : 0
        };
      } else if (pending && line && line[0] !== "#") {
        pending.url = resolveUrl(line, baseUrl);
        variants.push(pending);
        pending = null;
      }
    }
    variants.sort(function (a, b) { return (b.height - a.height) || (b.bandwidth - a.bandwidth); });
    return variants;
  }

  function resolveUrl(rel, base) {
    try {
      return new URL(rel, base).href;
    } catch (e) {
      return rel;
    }
  }

  function labelFor(s) {
    var kind = { hls: "HLS স্ট্রিম", dash: "DASH স্ট্রিম", file: "ভিডিও ফাইল", audio: "অডিও" }[s.type] || "মিডিয়া";
    var bits = [kind];
    if (s.height) bits.push(s.height + "p");
    else if (s.width && s.height) bits.push(s.width + "×" + s.height);
    if (s.bandwidth) bits.push((s.bandwidth / 1000000).toFixed(1) + " Mbps");
    return bits.join(" • ");
  }

  function fileNameFromUrl(u) {
    try {
      var p = new URL(u).pathname.split("/").pop() || "";
      return decodeURIComponent(p).slice(0, 60);
    } catch (e) {
      return "";
    }
  }

  var api = {
    isHttp: isHttp,
    classify: classify,
    scoreStream: scoreStream,
    dedupeSort: dedupeSort,
    parseHlsMaster: parseHlsMaster,
    resolveUrl: resolveUrl,
    labelFor: labelFor,
    fileNameFromUrl: fileNameFromUrl
  };

  if (typeof module !== "undefined" && module.exports) module.exports = api;
  root.FGLib = api;
})(typeof self !== "undefined" ? self : this);
