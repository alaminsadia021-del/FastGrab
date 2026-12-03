// FastGrab extension background worker: context-menu downloads.
const PORTS = [8765, 8766, 8767, 8768, 8769, 8770, 8771, 8772, 8773, 8774];

async function findFastGrab() {
  for (const p of PORTS) {
    try {
      const r = await fetch(`http://127.0.0.1:${p}/api/jobs`, { signal: AbortSignal.timeout(800) });
      if (r.ok) return p;
    } catch (e) { /* try next port */ }
  }
  return null;
}

// Runs inside the page: finds the real media stream URL.
// Many players expose only a blob: URL on the <video> element, which exists
// solely in the browser and cannot be downloaded. The actual stream
// (.m3u8/.mp4/...) appears in the page's resource list instead.
function findMediaInPage() {
  const ok = u => !!u && /^https?:/i.test(u);
  const vids = Array.from(document.querySelectorAll("video, audio"));
  for (const v of vids) {
    if (ok(v.currentSrc)) return v.currentSrc;
    if (ok(v.src)) return v.src;
  }
  let media = [];
  try {
    media = performance.getEntriesByType("resource").map(r => r.name)
      .filter(u => ok(u) && /\.(m3u8|mpd|mp4|webm|m4a|mp3|mov)(\?|#|$)/i.test(u));
  } catch (e) { /* ignore */ }
  const m3u8 = media.filter(u => /\.m3u8(\?|#|$)/i.test(u));
  if (m3u8.length) return m3u8[m3u8.length - 1];
  if (media.length) return media[media.length - 1];
  for (const v of vids) {
    const s = v.querySelector("source");
    if (s && ok(s.src)) return s.src;
  }
  return null;
}

async function detectMedia(tabId) {
  if (!tabId) return null;
  try {
    // allFrames: many course sites play video inside an iframe player.
    const results = await chrome.scripting.executeScript({ target: { tabId, allFrames: true }, func: findMediaInPage });
    const urls = (results || []).map(r => r && r.result).filter(Boolean);
    const m3u8 = urls.find(u => /\.m3u8(\?|#|$)/i.test(u));
    return m3u8 || urls[0] || null;
  } catch (e) {
    return null; // e.g. chrome:// pages
  }
}

async function sendDownload(url, pageUrl, title) {
  const port = await findFastGrab();
  if (!port) {
    chrome.notifications.create({
      type: "basic", iconUrl: "icons/icon128.png",
      title: "FastGrab চালু নেই",
      message: "আগে ডেস্কটপের FastGrab অ্যাপ চালু করুন, তারপর আবার চেষ্টা করুন।"
    });
    return false;
  }
  const stored = await chrome.storage.local.get({ quality: "best" });
  const r = await fetch(`http://127.0.0.1:${port}/api/download`, {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ url, pageUrl: pageUrl || "", quality: stored.quality, playlist: false, title: title || "" })
  });
  const d = await r.json();
  chrome.notifications.create({
    type: "basic", iconUrl: "icons/icon128.png",
    title: d.ok ? "FastGrab: ডাউনলোড শুরু হয়েছে ✓" : "FastGrab: সমস্যা হয়েছে",
    message: d.ok ? (title || url) : (d.error || "আবার চেষ্টা করুন")
  });
  return d.ok;
}

chrome.runtime.onInstalled.addListener(() => {
  chrome.contextMenus.create({
    id: "fastgrab-download",
    title: "FastGrab দিয়ে ডাউনলোড করো",
    contexts: ["page", "video", "audio", "link", "selection"]
  });
});

chrome.contextMenus.onClicked.addListener(async (info, tab) => {
  const pageUrl = (tab && tab.url) || info.pageUrl || "";
  let url = "";
  if (info.linkUrl && /^https?:/i.test(info.linkUrl)) url = info.linkUrl;
  if (!url && info.srcUrl && /^https?:/i.test(info.srcUrl)) url = info.srcUrl;
  if (!url) url = await detectMedia(tab && tab.id); // blob: srcUrl lands here
  if (!url) url = pageUrl;
  if (url) await sendDownload(url, pageUrl, tab && tab.title);
});
