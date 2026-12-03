// FastGrab extension background worker.
// Collects detected streams per tab, shows a badge count, and sends
// downloads to the FastGrab desktop app on 127.0.0.1.
importScripts("lib.js");

const PORTS = [8765, 8766, 8767, 8768, 8769, 8770, 8771, 8772, 8773, 8774];
const tabStreams = new Map(); // tabId -> Map(url -> stream)

async function findFastGrab() {
  for (const p of PORTS) {
    try {
      const r = await fetch(`http://127.0.0.1:${p}/api/jobs`, { signal: AbortSignal.timeout(800) });
      if (r.ok) return p;
    } catch (e) { /* try next port */ }
  }
  return null;
}

function streamsFor(tabId) {
  const m = tabStreams.get(tabId);
  return m ? FGLib.dedupeSort(Array.from(m.values())) : [];
}

function updateBadge(tabId) {
  const n = streamsFor(tabId).length;
  chrome.action.setBadgeText({ tabId, text: n ? String(Math.min(n, 99)) : "" }).catch(() => {});
  chrome.action.setBadgeBackgroundColor({ tabId, color: "#16a34a" }).catch(() => {});
}

chrome.runtime.onMessage.addListener((msg, sender, sendResponse) => {
  if (msg && msg.kind === "fg-streams" && sender.tab && sender.tab.id != null) {
    const tabId = sender.tab.id;
    if (!tabStreams.has(tabId)) tabStreams.set(tabId, new Map());
    const m = tabStreams.get(tabId);
    for (const s of msg.streams || []) {
      if (s && s.url) m.set(s.url, Object.assign({}, s, { fromFrame: !msg.isTop }));
    }
    updateBadge(tabId);
  }
  if (msg && msg.kind === "fg-popup-streams") {
    collectStreams(msg.tabId).then((streams) => sendResponse({ streams }));
    return true; // async response
  }
  if (msg && msg.kind === "fg-send-download") {
    sendDownload(msg.url, msg.pageUrl, msg.title, msg.quality)
      .then((ok) => sendResponse({ ok }))
      .catch(() => sendResponse({ ok: false }));
    return true;
  }
  if (msg && msg.kind === "fg-app-port") {
    findFastGrab().then((port) => sendResponse({ port }));
    return true;
  }
});

chrome.tabs.onRemoved.addListener((tabId) => tabStreams.delete(tabId));
chrome.tabs.onUpdated.addListener((tabId, info) => {
  if (info.status === "loading" && info.url) {
    tabStreams.delete(tabId);
    updateBadge(tabId);
  }
});

// Ask every frame's detector for a fresh scan (popup + context menu use).
async function collectStreams(tabId) {
  const known = streamsFor(tabId);
  try {
    const frames = await chrome.webNavigation.getAllFrames({ tabId });
    const results = await Promise.all((frames || [{ frameId: 0 }]).map(async (f) => {
      try {
        return await chrome.tabs.sendMessage(tabId, { kind: "fg-get-streams" }, { frameId: f.frameId });
      } catch (e) { return null; }
    }));
    const all = [...known];
    for (const r of results) {
      if (r && r.streams) all.push(...r.streams);
    }
    const sorted = FGLib.dedupeSort(all);
    tabStreams.set(tabId, new Map(sorted.map((s) => [s.url, s])));
    updateBadge(tabId);
    return sorted;
  } catch (e) {
    return known;
  }
}

async function sendDownload(url, pageUrl, title, quality) {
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
    body: JSON.stringify({ url, pageUrl: pageUrl || "", quality: quality || stored.quality, playlist: false, title: title || "" })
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
    id: "fastgrab-best",
    title: "FastGrab দিয়ে ডাউনলোড করো (সেরা কোয়ালিটি)",
    contexts: ["page", "video", "audio", "link", "selection"]
  });
  chrome.contextMenus.create({
    id: "fastgrab-audio",
    title: "FastGrab দিয়ে MP3 অডিও নামাও",
    contexts: ["page", "video", "audio", "link"]
  });
  chrome.contextMenus.create({
    id: "fastgrab-page",
    title: "FastGrab দিয়ে এই পেজের লিংক পাঠাও",
    contexts: ["page"]
  });
});

chrome.contextMenus.onClicked.addListener(async (info, tab) => {
  const pageUrl = (tab && tab.url) || info.pageUrl || "";
  const title = (tab && tab.title) || "";
  if (info.menuItemId === "fastgrab-page") {
    if (pageUrl) await sendDownload(pageUrl, pageUrl, title);
    return;
  }
  const quality = info.menuItemId === "fastgrab-audio" ? "audio" : undefined;
  let url = "";
  if (info.linkUrl && FGLib.isHttp(info.linkUrl)) url = info.linkUrl;
  if (!url && info.srcUrl && FGLib.isHttp(info.srcUrl)) url = info.srcUrl;
  if (!url && tab && tab.id != null) {
    const streams = await collectStreams(tab.id);
    const pick = quality === "audio"
      ? (streams.find((s) => s.type === "audio") || streams[0])
      : streams[0];
    if (pick) url = pick.url;
  }
  if (!url) url = pageUrl;
  if (url) await sendDownload(url, pageUrl, title, quality);
});
