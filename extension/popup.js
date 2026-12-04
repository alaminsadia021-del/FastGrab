// FastGrab popup: lists detected streams (with HLS quality variants),
// sends downloads to the desktop app through the background worker.
let tabUrl = "", tabTitle = "", tabId = null, fgPort = null;
let streams = [];

const $ = (id) => document.getElementById(id);

function setStatus(html) { $("status").innerHTML = html; }

async function refreshPort() {
  const r = await chrome.runtime.sendMessage({ kind: "fg-app-port" }).catch(() => null);
  fgPort = r ? r.port : null;
  if (fgPort) {
    setStatus("<span class='appdot' style='background:#22c55e'></span><span class='ok'>FastGrab অ্যাপ চালু আছে</span>");
  } else {
    setStatus("<span class='appdot' style='background:#dc2626'></span><span class='bad'>FastGrab অ্যাপ চালু নেই। নিচের \"FastGrab অ্যাপ খোলো\" বোতাম চাপুন — অ্যাপ নিজে চালু হয়ে যাবে।</span>");
  }
  return fgPort;
}

// Launch the app through the background worker when it is not running.
async function launchIfNeeded() {
  if (fgPort) return fgPort;
  setStatus("<span class='appdot' style='background:#f59e0b'></span><span class='muted'>FastGrab অ্যাপ চালু হচ্ছে...</span>");
  const r = await chrome.runtime.sendMessage({ kind: "fg-launch-app" }).catch(() => null);
  if (r && r.ok) {
    fgPort = r.port;
    setStatus("<span class='appdot' style='background:#22c55e'></span><span class='ok'>FastGrab অ্যাপ চালু হয়েছে ✓</span>");
  } else {
    setStatus("<span class='appdot' style='background:#dc2626'></span><span class='bad'>অ্যাপ নিজে থেকে চালু করা যায়নি। ডেস্কটপের FastGrab আইকন থেকে চালু করুন, অথবা সর্বশেষ Setup দিয়ে আপডেট করুন।</span>");
  }
  return fgPort;
}

async function send(url, quality) {
  setStatus("<span class='muted'>পাঠানো হচ্ছে...</span>");
  const r = await chrome.runtime.sendMessage({
    kind: "fg-send-download", url, pageUrl: tabUrl, title: tabTitle,
    quality: quality || $("quality").value
  }).catch(() => null);
  if (r && r.ok) {
    setStatus("<span class='ok'>✓ ডাউনলোড শুরু হয়েছে! FastGrab অ্যাপে দেখুন।</span>");
    refreshPort();
  } else {
    setStatus("<span class='bad'>পাঠানো যায়নি। FastGrab অ্যাপ চালু আছে কিনা দেখুন।</span>");
    refreshPort();
  }
}

function streamCard(s) {
  const card = document.createElement("div");
  card.className = "stream";
  const meta = document.createElement("div");
  meta.className = "meta";
  const kind = document.createElement("div");
  kind.className = "kind";
  kind.textContent = FGLib.labelFor(s);
  const file = document.createElement("div");
  file.className = "file";
  file.textContent = FGLib.fileNameFromUrl(s.url) || s.url;
  file.title = s.url;
  meta.append(kind, file);
  const btn = document.createElement("button");
  btn.textContent = "ডাউনলোড";
  btn.addEventListener("click", () => send(s.url));
  card.append(meta, btn);
  return card;
}

async function addVariants(card, s) {
  if (s.type !== "hls" || tabId == null) return;
  let variants = [];
  try {
    const r = await chrome.tabs.sendMessage(tabId, { kind: "fg-fetch-playlist", url: s.url }, { frameId: 0 });
    variants = (r && r.variants) || [];
  } catch (e) { /* playlist not fetchable from page */ }
  if (!variants.length) return;
  const meta = card.querySelector(".meta");
  for (const v of variants.slice(0, 6)) {
    const row = document.createElement("div");
    row.className = "variant";
    const label = document.createElement("span");
    label.textContent = (v.height ? v.height + "p" : "স্ট্রিম") + (v.bandwidth ? " • " + (v.bandwidth / 1000000).toFixed(1) + " Mbps" : "");
    const b = document.createElement("button");
    b.textContent = "নামাও";
    b.addEventListener("click", () => send(v.url, v.height ? String(v.height) : undefined));
    row.append(label, b);
    meta.appendChild(row);
  }
}

function renderStreams() {
  const box = $("streams");
  box.innerHTML = "";
  $("streamsHead").textContent = streams.length
    ? "পাওয়া স্ট্রিমসমূহ (" + streams.length + ")"
    : "পাওয়া স্ট্রিমসমূহ";
  if (!streams.length) {
    const d = document.createElement("div");
    d.className = "empty";
    d.textContent = "এখনো কোনো স্ট্রিম পাওয়া যায়নি। ভিডিওটা চালু করে কয়েক সেকেন্ড অপেক্ষা করুন, তারপর আবার পপআপ খুলুন। তবু না পেলে উপরের বোতামে পেজের লিংক পাঠান — অ্যাপ নিজে খুঁজে নেবে।";
    box.appendChild(d);
    return;
  }
  for (const s of streams.slice(0, 8)) {
    const card = streamCard(s);
    box.appendChild(card);
    addVariants(card, s);
  }
}

(async () => {
  const [tab] = await chrome.tabs.query({ active: true, currentWindow: true });
  tabId = tab ? tab.id : null;
  tabUrl = tab ? tab.url : "";
  tabTitle = tab ? tab.title : "";
  $("tabTitle").textContent = tabTitle || tabUrl || "কোনো পেজ পাওয়া যায়নি";
  const stored = await chrome.storage.local.get({ quality: "best", intercept: true, interceptMinMB: 0 });
  $("quality").value = stored.quality;
  $("intercept").checked = !!stored.intercept;
  $("interceptMin").value = String(stored.interceptMinMB || 0);
  await refreshPort();
  if (!fgPort) launchIfNeeded(); // start the app in the background
  if (tabId != null) {
    const r = await chrome.runtime.sendMessage({ kind: "fg-popup-streams", tabId }).catch(() => null);
    streams = (r && r.streams) || [];
  }
  renderStreams();
})();

$("quality").addEventListener("change", async (e) => {
  await chrome.storage.local.set({ quality: e.target.value });
});

$("intercept").addEventListener("change", async (e) => {
  await chrome.storage.local.set({ intercept: e.target.checked });
  setStatus(e.target.checked
    ? "<span class='ok'>✓ এখন থেকে ব্রাউজারের ডাউনলোড FastGrab-এ যাবে।</span>"
    : "<span class='muted'>ব্রাউজারের ডাউনলোড আগের মতোই ব্রাউজারে নামবে।</span>");
});

$("interceptMin").addEventListener("change", async (e) => {
  await chrome.storage.local.set({ interceptMinMB: Number(e.target.value) || 0 });
});

$("dl").addEventListener("click", async () => {
  const q = $("quality").value;
  const pick = q === "audio"
    ? (streams.find((s) => s.type === "audio") || streams[0])
    : streams[0];
  await send(pick ? pick.url : tabUrl, q);
});

$("openApp").addEventListener("click", async () => {
  setStatus("<span class='muted'>FastGrab অ্যাপ খোলা হচ্ছে...</span>");
  const r = await chrome.runtime.sendMessage({ kind: "fg-show-app" }).catch(() => null);
  if (r && r.ok) {
    window.close(); // the app window is now in front
  } else {
    setStatus("<span class='bad'>অ্যাপ খোলা যায়নি। ডেস্কটপের FastGrab আইকন থেকে চালু করুন, অথবা সর্বশেষ Setup দিয়ে আপডেট করুন।</span>");
  }
});
