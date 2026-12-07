#!/usr/bin/env bash
# FastGrab build script — used by CI and for local builds.
# Usage: bash scripts/build.sh [version]   e.g. bash scripts/build.sh v1.0.0
set -euo pipefail
cd "$(dirname "$0")/.."

VERSION="${1:-v1.0.0}"
VERSION_NUM="${VERSION#v}"
echo "Building FastGrab $VERSION"

mkdir -p dist

# --- Third-party binaries (official upstream builds) ---
# yt-dlp is pinned to a stable release and verified against the official
# SHA2-256SUMS; the weekly yt-dlp watch bumps this pin.
YTDLP_VERSION="2026.12.06"
echo "Fetching yt-dlp $YTDLP_VERSION..."
curl -fsSL -o dist/yt-dlp.exe.tmp "https://github.com/yt-dlp/yt-dlp/releases/download/$YTDLP_VERSION/yt-dlp.exe"
curl -fsSL -o /tmp/yt-dlp-SHA2-256SUMS "https://github.com/yt-dlp/yt-dlp/releases/download/$YTDLP_VERSION/SHA2-256SUMS"
EXPECTED=$(awk '$2=="yt-dlp.exe"{print $1}' /tmp/yt-dlp-SHA2-256SUMS)
echo "$EXPECTED  dist/yt-dlp.exe.tmp" | sha256sum -c -
mv dist/yt-dlp.exe.tmp dist/yt-dlp.exe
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
  GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -H windowsgui -X main.version=$VERSION_NUM" -o dist/FastGrab.exe .
  go vet ./... || true
  go test ./... || true
else
  echo "Phase 'installer': keeping existing dist/FastGrab.exe (signed build)."
fi

if [ "${FG_PHASE:-full}" = "app" ]; then
  echo "Phase 'app' complete (installer skipped)."
  exit 0
fi

# --- Browser extension package (CRX for one-click enable) ---
echo "Packing browser extension (CRX)..."
CRX_KEY="${FG_CRX_KEY:-dist/crx_key.pem}"
go run ./tools/packcrx extension dist/extension.crx dist/extension-id.txt "$CRX_KEY"

# --- Payload + installer ---
echo "Packaging installer..."
rm -rf dist/payload && mkdir -p dist/payload
cp dist/FastGrab.exe dist/yt-dlp.exe dist/ffmpeg.exe dist/payload/
cp dist/extension.crx dist/extension-id.txt dist/payload/
cp README.txt dist/payload/ 2>/dev/null || cp README.md dist/payload/README.txt
cp -r extension dist/payload/extension
(cd dist/payload && zip -qr ../../installer/payload.zip .)
(cd installer && GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -H windowsgui -X main.setupVersion=$VERSION_NUM" -o ../dist/FastGrab-Setup.exe .)

(cd extension && zip -qr ../dist/FastGrab-Extension.zip .)

# --- Portable package (no install: unzip and run) ---
echo "Packaging portable build..."
rm -rf dist/portable && mkdir -p dist/portable/FastGrab
cp dist/FastGrab.exe dist/yt-dlp.exe dist/ffmpeg.exe dist/portable/FastGrab/
cp dist/extension.crx dist/extension-id.txt dist/portable/FastGrab/
cp -r extension dist/portable/FastGrab/extension
cat > dist/portable/FastGrab/Add-Extension.bat <<EOF
@echo off
chcp 65001 >nul
setlocal
set "DIR=%~dp0"
set /p EXTID=<"%DIR%extension-id.txt"
echo FastGrab ব্রাউজার এক্সটেনশন যোগ করা হচ্ছে...
reg add "HKCU\Software\Google\Chrome\Extensions\%EXTID%" /v path /t REG_SZ /d "%DIR%extension.crx" /f >nul
reg add "HKCU\Software\Google\Chrome\Extensions\%EXTID%" /v version /t REG_SZ /d "$VERSION_NUM" /f >nul
reg add "HKCU\Software\Microsoft\Edge\Extensions\%EXTID%" /v path /t REG_SZ /d "%DIR%extension.crx" /f >nul
reg add "HKCU\Software\Microsoft\Edge\Extensions\%EXTID%" /v version /t REG_SZ /d "$VERSION_NUM" /f >nul
rem Allowlist policy: without it Chrome/Edge disable off-store extensions
rem ("not listed in the Chrome Web Store") and the toggle stays off.
call :allowlist "HKCU\Software\Policies\Google\Chrome\ExtensionInstallAllowlist"
call :allowlist "HKCU\Software\Policies\Microsoft\Edge\ExtensionInstallAllowlist"
rem Native messaging host: lets the extension launch FastGrab on demand.
set "ESC=%DIR:\=\\%"
> "%DIR%native-host.json" echo {"name":"com.fastgrab.host","description":"FastGrab native host","path":"%ESC%FastGrab.exe","type":"stdio","allowed_origins":["chrome-extension://%EXTID%/"]}
reg add "HKCU\Software\Google\Chrome\NativeMessagingHosts\com.fastgrab.host" /ve /t REG_SZ /d "%DIR%native-host.json" /f >nul
reg add "HKCU\Software\Microsoft\Edge\NativeMessagingHosts\com.fastgrab.host" /ve /t REG_SZ /d "%DIR%native-host.json" /f >nul
goto :open
:allowlist
reg query "%~1" 2>nul | findstr /C:"%EXTID%" >nul && goto :eof
for /L %%i in (1,1,20) do (
  reg query "%~1" /v %%i >nul 2>&1 || (
    reg add "%~1" /v %%i /t REG_SZ /d "%EXTID%" /f >nul
    goto :eof
  )
)
goto :eof
:open
if exist "%ProgramFiles%\Google\Chrome\Application\chrome.exe" start "" "%ProgramFiles%\Google\Chrome\Application\chrome.exe" chrome://extensions
if exist "%ProgramFiles(x86)%\Microsoft\Edge\Application\msedge.exe" start "" "%ProgramFiles(x86)%\Microsoft\Edge\Application\msedge.exe" edge://extensions
echo.
echo ব্রাউজার খুলেছে — FastGrab এক্সটেনশনের টগলটা চালু করুন।
echo টগল চালু না হলে ব্রাউজার একবার পুরোপুরি বন্ধ করে আবার খুলুন, তারপর টগল চালু করুন।
echo তবু না হলে: Extensions পেজে Developer mode চালু করে 'Load unpacked' দিয়ে
echo এই ফোল্ডারটা বেছে নিন: %DIR%extension
pause
EOF
cat > dist/portable/FastGrab/Remove-Extension.bat <<EOF
@echo off
chcp 65001 >nul
setlocal
set "DIR=%~dp0"
set /p EXTID=<"%DIR%extension-id.txt"
reg delete "HKCU\Software\Google\Chrome\Extensions\%EXTID%" /f >nul 2>&1
reg delete "HKCU\Software\Microsoft\Edge\Extensions\%EXTID%" /f >nul 2>&1
reg delete "HKCU\Software\Google\Chrome\NativeMessagingHosts\com.fastgrab.host" /f >nul 2>&1
reg delete "HKCU\Software\Microsoft\Edge\NativeMessagingHosts\com.fastgrab.host" /f >nul 2>&1
echo FastGrab এক্সটেনশনের নিবন্ধন সরানো হয়েছে। ব্রাউজার আবার চালু করলে এক্সটেনশন চলে যাবে।
pause
EOF
cat > dist/portable/FastGrab/portable.txt <<'EOF'
FastGrab portable mode is ON because this file sits beside FastGrab.exe.
Downloads and logs stay inside this folder (Downloads subfolder).
Delete this file if you want downloads to go to your user Downloads folder.
EOF
cat > dist/portable/FastGrab/README-PORTABLE.txt <<'EOF'
FastGrab Portable — ইনস্টল ছাড়াই চালান
======================================
1. এই ফোল্ডারটা যেকোনো জায়গায় রাখুন (পেনড্রাইভেও চলবে)।
2. FastGrab.exe ডাবল-ক্লিক করে চালান। ইনস্টল লাগবে না।
3. ডাউনলোড করা ফাইল এই ফোল্ডারের Downloads ফোল্ডারে যাবে।
4. ব্রাউজার এক্সটেনশন: Add-Extension.bat ডাবল-ক্লিক করুন, তারপর ব্রাউজারে
   'Enable extension' / 'চালু করুন' চাপুন। অথবা extension ফোল্ডারটা
   chrome://extensions থেকে "Load unpacked" দিয়ে যোগ করুন।

FastGrab Portable — run without installing
==========================================
1. Keep this folder anywhere (a USB drive works too).
2. Double-click FastGrab.exe. No installation needed.
3. Downloads go to the Downloads subfolder here.
4. Browser extension: double-click Add-Extension.bat, then click
   "Enable extension" in the browser. Or load the extension folder via
   chrome://extensions -> Load unpacked.
EOF
(cd dist/portable && zip -qr ../FastGrab-Portable.zip FastGrab)
ls -lh dist/FastGrab.exe dist/FastGrab-Setup.exe dist/FastGrab-Extension.zip dist/FastGrab-Portable.zip
echo "Build complete: FastGrab $VERSION"
