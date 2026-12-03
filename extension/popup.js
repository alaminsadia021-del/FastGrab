const PORTS = [8765, 8766, 8767, 8768, 8769, 8770, 8771, 8772, 8773, 8774];
let tabUrl = "", tabTitle = "", fgPort = null, tabId = null;

// Runs inside the page: finds the real media stream URL (players often
// expose only a blob: URL, which cannot be downloaded directly).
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

async function findFastGrab() {
  for (const p of PORTS) {
    try {
      const r = await fetch(`http://127.0.0.1:${p}/api/jobs`, { signal: AbortSignal.timeout(800) });
      if (r.ok) return p;
    } catch (e) { /* try next */ }
  }
  return null;
}

(async () => {
  const [tab] = await chrome.tabs.query({ active: true, currentWindow: true });
  tabId = tab ? tab.id : null;
  tabUrl = tab ? tab.url : "";
  tabTitle = tab ? tab.title : "";
  document.getElementById("tabTitle").textContent = tabTitle || tabUrl || "কোনো পেজ পাওয়া যায়নি";
  const stored = await chrome.storage.local.get({ quality: "best" });
  document.getElementById("quality").value = stored.quality;
  fgPort = await findFastGrab();
  const st = document.getElementById("status");
  if (fgPort) {
    st.innerHTML = "<span class='ok'>✓ FastGrab অ্যাপ চালু আছে</span>";
  } else {
    st.innerHTML = "<span class='bad'>✗ FastGrab অ্যাপ চালু নেই। ডেস্কটপের FastGrab আইকন থেকে অ্যাপ চালু করুন।</span>";
  }
})();

document.getElementById("quality").addEventListener("change", async (e) => {
  await chrome.storage.local.set({ quality: e.target.value });
});

document.getElementById("dl").addEventListener("click", async () => {
  const st = document.getElementById("status");
  if (!tabUrl) { st.innerHTML = "<span class='bad'>এই পেজের লিংক পাওয়া যায়নি</span>"; return; }
  if (!fgPort) fgPort = await findFastGrab();
  if (!fgPort) { st.innerHTML = "<span class='bad'>✗ FastGrab অ্যাপ চালু নেই। আগে অ্যাপ চালু করুন।</span>"; return; }
  st.textContent = "ভিডিও স্ট্রিম খুঁজছি...";
  let mediaUrl = null;
  try {
    // allFrames: many course sites play video inside an iframe player.
    const results = await chrome.scripting.executeScript({ target: { tabId, allFrames: true }, func: findMediaInPage });
    const urls = (results || []).map(r => r && r.result).filter(Boolean);
    mediaUrl = urls.find(u => /\.m3u8(\?|#|$)/i.test(u)) || urls[0] || null;
  } catch (e) { /* fall back to the page URL */ }
  st.textContent = mediaUrl ? "ভিডিও স্ট্রিম পাওয়া গেছে ✓ পাঠানো হচ্ছে..." : "পাঠানো হচ্ছে...";
  try {
    const r = await fetch(`http://127.0.0.1:${fgPort}/api/download`, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ url: mediaUrl || tabUrl, pageUrl: tabUrl, quality: document.getElementById("quality").value, playlist: false, title: tabTitle })
    });
    const d = await r.json();
    st.innerHTML = d.ok ? "<span class='ok'>✓ ডাউনলোড শুরু হয়েছে! FastGrab অ্যাপে দেখুন।</span>" : "<span class='bad'>সমস্যা: " + (d.error || "") + "</span>";
  } catch (e) {
    st.innerHTML = "<span class='bad'>FastGrab অ্যাপে পৌঁছানো যায়নি। অ্যাপ চালু আছে কিনা দেখুন।</span>";
  }
});

document.getElementById("openApp").addEventListener("click", async () => {
  if (!fgPort) fgPort = await findFastGrab();
  const port = fgPort || 8765;
  chrome.tabs.create({ url: `http://127.0.0.1:${port}/` });
});
