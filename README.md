# FastGrab — ফ্রি ডাউনলোড ম্যানেজার

![FastGrab icon](icon-master.png)

**FastGrab** is a free, open-source video download manager for Windows with a
simple Bengali interface. It is built on the open-source
[yt-dlp](https://github.com/yt-dlp/yt-dlp) engine and
[ffmpeg](https://ffmpeg.org/), and downloads publicly accessible media that
you have the right to download, respecting each site's terms of service.
FastGrab does not bypass DRM or paywalls.

## Features

- Native Windows desktop app (WebView2) with a clean Bengali UI (Hind Siliguri font, works offline)
- 1000+ sites via yt-dlp: YouTube, Facebook, TikTok, Instagram, Vimeo and more
- Quality choices: Best, 1080p, 720p, 480p, 360p, or MP3 audio only
- Playlist downloads, pause/resume, cancel, up to 3 concurrent downloads with 8 parallel fragments each
- Smart fallback chain for tricky pages: page-URL retry, media links scraped from the page, and an optional retry using your own browser's cookies for pages you are logged into
- Chrome/Edge extension: right-click a video or use the toolbar popup; the extension detects the real media stream (including inside iframe players) instead of browser-internal `blob:` URLs
- One-click in-app yt-dlp engine update
- Installer with in-place **Update** support — no uninstall needed; the running app is closed politely and files are replaced safely
- No ads, no telemetry, no account. Downloads go to `Downloads\FastGrab` by default

## Download

Get `FastGrab-Setup.exe` from the [Releases](../../releases) page, run it, and
follow the installer. If Windows SmartScreen shows an "unrecognized app"
warning for an unsigned build, click **More info → Run anyway**.

## Browser extension

After installing, open FastGrab and click **"ব্রাউজার এক্সটেনশন যোগ করো"** for
step-by-step instructions (Chrome/Edge → `chrome://extensions` → Developer
mode → Load unpacked → select the `extension` folder inside the FastGrab
install directory). The extension talks only to the FastGrab app running on
your own computer (`127.0.0.1`).

## Building from source

Requirements: Go 1.23+.

```bash
bash scripts/build.sh v2.1.0
# produces dist/FastGrab-Setup.exe and dist/FastGrab-Extension.zip
```

The build script downloads the official `yt-dlp.exe` and `ffmpeg.exe`
binaries, cross-compiles the app and installer for Windows, embeds the icon
and version information, and packages everything. CI does the same on every
push (`.github/workflows/build.yml`); tagged releases are code-signed (see
below).

## Code signing policy

Free code signing provided by SignPath.io, certificate by SignPath Foundation.

- Signed artifacts: `FastGrab.exe` and `FastGrab-Setup.exe`, built by GitHub
  Actions from this repository (`.github/workflows/release.yml`) and signed
  through SignPath.io. Each signing request is approved by the project
  maintainer.
- Bundled third-party binaries (`yt-dlp.exe`, `ffmpeg.exe`) are the official
  unmodified upstream builds; they are included in the installer but are not
  signed with the project certificate.
- Team roles: the maintainer (repository owner) acts as author, reviewer and
  approver. Contributions from non-committers are reviewed by the maintainer
  before merging. All team members use multi-factor authentication on GitHub
  and SignPath.

See [docs/SIGNING.md](docs/SIGNING.md) for the full signing setup.

## Privacy

FastGrab runs entirely on your computer. It stores only your download list
and chosen folder locally, sends no telemetry, and connects only to the sites
you ask it to download from (and to GitHub when you press the engine-update
button). The optional cookies retry reads your own browser's cookies locally
through yt-dlp, only for the download you requested.

## License

MIT — see [LICENSE](LICENSE). yt-dlp is licensed under the Unlicense;
ffmpeg is licensed under the LGPL/GPL. The Hind Siliguri font is licensed
under the SIL Open Font License.
