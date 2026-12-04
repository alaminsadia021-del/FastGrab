// FastGrab extension background worker.
// Collects detected streams per tab, shows a badge count, and sends
// downloads to the FastGrab desktop app on 127.0.0.1.
importScripts("lib.js");

const PORTS = [8765, 8766, 8767, 8768, 8769, 8770, 8771, 8772, 8773, 8774];
const HOST_NAME = "com.fastgrab.host";
const tabStreams = new Map(); // tabId -> Map(url -> stream)

async function findFastGrab() {
  for (const p of PORTS) {
    try {
      const r = await fetch(`http://127.0.0.1:${p}/api/jobs`, { signal: AbortSignal.timeout(800) });
      if (!r.ok) continue;
      const d = await r.json().catch(() => null);
      if (d && d.ok && (d.app === "FastGrab" || Array.isArray(d.jobs))) return p;
    } catch (e) { /* try next port */ }
  }
  return null;
}

// Ask the native messaging host (FastGrab.exe) to start the app.
// Resolves to the app port, or null when the host is unavailable
// (old install) or the app did not come up.
function launchApp() {
  return new Promise((resolve) => {
    let done = false;
    const finish = (port) => { if (!done) { done = true; resolve(port); } };
    let port;
    try {
      port = chrome.runtime.connectNative(HOST_NAME);
    } catch (e) {
      finish(null);
      return;
    }
    const timer = setTimeout(() => { try { port.disconnect(); } catch (e) {} finish(null); }, 15000);
    port.onMessage.addListener((m) => {
      clearTimeout(timer);
      try { port.disconnect(); } catch (e) {}
      finish(m && m.running ? m.port : null);
    });
    port.onDisconnect.addListener(() => {
      clearTimeout(timer);
      finish(null);
    });
    try {
      port.postMessage({ cmd: "launch" });
    } catch (e) {
      clearTimeout(timer);
      finish(null);
    }
  });
}

// Return the app port, launching the app first when it is not running.
async function ensureApp() {
  let port = await findFastGrab();
  if (port) return port;
  port = await launchApp();
  if (port) return port;
  for (let i = 0; i < 3 && !port; i++) {
    await new Promise((r) => setTimeout(r, 1000));
    port = await findFastGrab();
  }
  return port;
}

// Bring the app window forward, launching the app when needed.
async function showApp() {
  const port = await ensureApp();
  if (!port) return false;
  try {
    await fetch(`http://127.0.0.1:${port}/api/show`, { method: "POST", headers: { "Content-Type": "application/json" }, body: "{}" });
  } catch (e) { /* app just launched; its window is already up */ }
  return true;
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
  if (msg && msg.kind === "fg-launch-app") {
    ensureApp().then((port) => sendResponse({ ok: !!port, port }));
    return true;
  }
  if (msg && msg.kind === "fg-show-app") {
    showApp().then((ok) => sendResponse({ ok }));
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

async function sendDownload(url, pageUrl, title, quality, kind) {
  const port = await ensureApp();
  if (!port) {
    chrome.notifications.create({
      type: "basic", iconUrl: "icons/icon128.png",
      title: "FastGrab চালু করা যায়নি",
      message: "ডেস্কটপের FastGrab আইকন থেকে অ্যাপ চালু করুন, তারপর আবার চেষ্টা করুন। (সর্বশেষ Setup দিয়ে আপডেট করলে এক্সটেনশন নিজে অ্যাপ চালু করতে পারবে।)"
    });
    return false;
  }
  const stored = await chrome.storage.local.get({ quality: "best" });
  const r = await fetch(`http://127.0.0.1:${port}/api/download`, {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ url, pageUrl: pageUrl || "", quality: quality || stored.quality, playlist: false, title: title || "", kind: kind || "video" })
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
  chrome.contextMenus.create({
    id: "fastgrab-file",
    title: "FastGrab দিয়ে ফাইল ডাউনলোড করো",
    contexts: ["link", "page"]
  });
});

chrome.contextMenus.onClicked.addListener(async (info, tab) => {
  const pageUrl = (tab && tab.url) || info.pageUrl || "";
  const title = (tab && tab.title) || "";
  if (info.menuItemId === "fastgrab-page") {
    if (pageUrl) await sendDownload(pageUrl, pageUrl, title);
    return;
  }
  if (info.menuItemId === "fastgrab-file") {
    const fileUrl = (info.linkUrl && FGLib.isHttp(info.linkUrl)) ? info.linkUrl : pageUrl;
    if (fileUrl) await sendDownload(fileUrl, pageUrl, title, undefined, "file");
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

// ---- Browser download capture (FDM-style) ----
// When the user clicks a download on any site, take it over into
// FastGrab: pause the browser download, send the final URL +
// filename + the browser's own cookies/referer to the app, then
// cancel the browser download. If the app cannot be reached, the
// browser download resumes untouched — a download is never lost.
let interceptPrefs = { intercept: true, interceptMinMB: 0 };
chrome.storage.local.get(interceptPrefs).then((p) => { interceptPrefs = p; }).catch(() => {});
chrome.storage.onChanged.addListener((changes, area) => {
  if (area !== "local") return;
  if (changes.intercept) interceptPrefs.intercept = changes.intercept.newValue;
  if (changes.interceptMinMB) interceptPrefs.interceptMinMB = changes.interceptMinMB.newValue;
});

function interceptEligible(item) {
  if (!interceptPrefs.intercept) return false;
  const url = item.finalUrl || item.url || "";
  if (!/^https?:\/\//i.test(url)) return false;
  let host = "";
  try { host = new URL(url).hostname.toLowerCase(); } catch (e) { return false; }
  // Never capture FastGrab's own local downloads or other local apps.
  if (host === "127.0.0.1" || host === "localhost" || host === "::1") return false;
  if (item.byExtensionId && item.byExtensionId === chrome.runtime.id) return false;
  const minBytes = (Number(interceptPrefs.interceptMinMB) || 0) * 1024 * 1024;
  if (minBytes > 0 && item.fileSize > 0 && item.fileSize < minBytes) return false;
  return true;
}

const pendingDownloads = new Map(); // id -> {item, filename}

chrome.downloads.onCreated.addListener(async (item) => {
  if (!interceptEligible(item)) return;
  pendingDownloads.set(item.id, { item, filename: "" });
  try { await chrome.downloads.pause(item.id); } catch (e) { /* may already be done */ }
  setTimeout(() => takeoverDownload(item.id), 350);
});

chrome.downloads.onDeterminingFilename.addListener((item, suggest) => {
  const p = pendingDownloads.get(item.id);
  if (p) {
    p.item = item;
    p.filename = (item.filename || "").split(/[\\/]/).pop() || "";
  }
  suggest();
});

async function takeoverDownload(id) {
  const p = pendingDownloads.get(id);
  if (!p) return;
  pendingDownloads.delete(id);
  let item = p.item;
  try {
    const found = await chrome.downloads.search({ id });
    if (found && found[0]) item = found[0];
  } catch (e) { /* use the creation snapshot */ }
  const resume = async () => { try { await chrome.downloads.resume(id); } catch (e) {} };
  try {
    if (!interceptEligible(item)) return resume();
    const url = item.finalUrl || item.url || "";
    let fname = p.filename || (item.filename || "").split(/[\\/]/).pop() || "";
    // Auto-generated names (GUIDs, extensionless) are worse than what
    // the app's probe finds from Content-Disposition / the URL.
    if (/^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i.test(fname) || !fname.includes(".")) fname = "";
    const headers = { "User-Agent": navigator.userAgent };
    if (item.referrer) headers["Referer"] = item.referrer;
    try {
      const cookies = await chrome.cookies.getAll({ url });
      if (cookies && cookies.length) {
        headers["Cookie"] = cookies.map((c) => c.name + "=" + c.value).join("; ");
      }
    } catch (e) { /* cookies unavailable: app will try without */ }

    const port = await ensureApp();
    if (!port) return resume();
    const r = await fetch(`http://127.0.0.1:${port}/api/download`, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({
        url, pageUrl: item.referrer || "", kind: "file",
        fileName: fname, title: fname, headers
      })
    });
    const d = await r.json().catch(() => null);
    if (!d || !d.ok) return resume();

    // FastGrab has it: stop the browser's own download.
    try { await chrome.downloads.cancel(id); } catch (e) {}
    try { await chrome.downloads.erase({ id }); } catch (e) {}
    showApp();
    chrome.notifications.create({
      type: "basic", iconUrl: "icons/icon128.png",
      title: "FastGrab: ডাউনলোড শুরু হয়েছে ✓",
      message: fname || url
    });
  } catch (e) {
    resume();
  }
}
