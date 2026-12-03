#!/usr/bin/env bash
# FastGrab build script — used by CI and for local builds.
# Usage: bash scripts/build.sh [version]   e.g. bash scripts/build.sh v2.1.0
set -euo pipefail
cd "$(dirname "$0")/.."

VERSION="${1:-v2.1.0}"
VERSION_NUM="${VERSION#v}"
echo "Building FastGrab $VERSION"

mkdir -p dist

# --- Third-party binaries (official upstream builds) ---
if [ ! -f dist/yt-dlp.exe ]; then
  echo "Downloading yt-dlp.exe..."
  curl -fsSL -o dist/yt-dlp.exe https://github.com/yt-dlp/yt-dlp/releases/latest/download/yt-dlp.exe
fi
if [ ! -f dist/ffmpeg.exe ]; then
  echo "Downloading ffmpeg.exe..."
  curl -fsSL -o /tmp/ffmpeg.zip https://www.gyan.dev/ffmpeg/builds/ffmpeg-release-essentials.zip
  python3 - <<'PY'
import zipfile
z = zipfile.ZipFile("/tmp/ffmpeg.zip")
for n in z.namelist():
    if n.endswith("bin/ffmpeg.exe"):
        open("dist/ffmpeg.exe", "wb").write(z.read(n))
        break
PY
fi

# --- Version info + icon resources ---
go install github.com/josephspurrier/goversioninfo/cmd/goversioninfo@latest
export PATH="$PATH:$(go env GOPATH)/bin"
python3 - <<PY
import json
for path, exe in [("versioninfo.json", "FastGrab.exe"), ("installer/versioninfo.json", "FastGrab-Setup.exe")]:
    d = json.load(open(path))
    parts = [p.split("-")[0].split("+")[0] or "0" for p in "$VERSION_NUM".split(".")]
    maj, minr, pat = (parts + ["0", "0", "0"])[:3]
    fv = {"Major": int(maj), "Minor": int(minr), "Patch": int(pat), "Build": 0}
    d["FixedFileInfo"]["FileVersion"] = fv
    d["FixedFileInfo"]["ProductVersion"] = fv
    d["StringFileInfo"]["FileVersion"] = "$VERSION_NUM"
    d["StringFileInfo"]["ProductVersion"] = "$VERSION_NUM"
    json.dump(d, open(path, "w"), indent=2)
PY
goversioninfo -o rsrc_windows_amd64.syso versioninfo.json
(cd installer && goversioninfo -o rsrc_windows_amd64.syso versioninfo.json)

# --- App ---
if [ "${FG_PHASE:-full}" != "installer" ]; then
  echo "Building FastGrab.exe..."
  GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -ldflags "-s -w -H windowsgui -X main.version=$VERSION_NUM" -o dist/FastGrab.exe .
  go vet ./... || true
  go test ./... || true
else
  echo "Phase 'installer': keeping existing dist/FastGrab.exe (signed build)."
fi

if [ "${FG_PHASE:-full}" = "app" ]; then
  echo "Phase 'app' complete (installer skipped)."
  exit 0
fi

# --- Payload + installer ---
echo "Packaging installer..."
rm -rf dist/payload && mkdir -p dist/payload
cp dist/FastGrab.exe dist/yt-dlp.exe dist/ffmpeg.exe dist/payload/
cp README.txt dist/payload/ 2>/dev/null || cp README.md dist/payload/README.txt
cp -r extension dist/payload/extension
(cd dist/payload && zip -qr ../../installer/payload.zip .)
(cd installer && GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -ldflags "-s -w -X main.setupVersion=$VERSION_NUM" -o ../dist/FastGrab-Setup.exe .)

(cd extension && zip -qr ../dist/FastGrab-Extension.zip .)
ls -lh dist/FastGrab.exe dist/FastGrab-Setup.exe dist/FastGrab-Extension.zip
echo "Build complete: FastGrab $VERSION"
