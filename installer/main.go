// FastGrab-Setup: a friendly GUI installer (no console window).
//
// It serves a small setup wizard from a local HTTP server and shows it in a
// native WebView2 window (browser fallback): welcome -> choose install
// folder (any drive) -> progress -> browser-extension step -> finish, with
// the app launched at the end if the user leaves the checkbox ticked.
//
// The chosen install folder is remembered in HKCU\Software\FastGrab so
// later updates find the app on any drive. Updates close the running app
// politely and rename still-locked exes aside, so they never fail with
// "file in use".
//
// Browser extension: the setup registers the bundled extension.crx as an
// external extension for Chrome and Edge (HKCU registry), so the browser
// offers a one-click "Enable extension" prompt. Browsers do not allow
// fully silent installs; the wizard explains the manual fallback too.
package main

import (
	"archive/zip"
	"bytes"
	"embed"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

//go:embed payload.zip
var payload []byte

//go:embed web/wizard.html
var wizardHTML []byte

//go:embed web/icon.png
var iconPNG []byte

//go:embed icon.ico
var iconICO []byte

//go:embed web/fonts
var fontsFS embed.FS

// setupVersion can be overridden at build time: -ldflags "-X main.setupVersion=1.0.0"
var setupVersion = "1.0.0"

type installState struct {
	mu      sync.Mutex
	running bool
	done    bool
	err     string
	pct     int
	file    string
	log     []string
	dir     string
}

var st installState

func (s *installState) addLog(line string) {
	s.mu.Lock()
	s.log = append(s.log, line)
	s.mu.Unlock()
}

func main() {
	serveOnly := flag.Bool("serve-only", false, "serve the wizard without opening a window (testing)")
	flag.Parse()

	ln, err := listenFree(8790)
	if err != nil {
		// No console in GUI builds; write the failure beside the exe.
		_ = os.WriteFile("fastgrab-setup-error.txt", []byte(err.Error()), 0o644)
		os.Exit(1)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/", handleWizard)
	mux.HandleFunc("/icon.png", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(iconPNG)
	})
	if sub, err := fs.Sub(fontsFS, "web/fonts"); err == nil {
		mux.Handle("/fonts/", http.StripPrefix("/fonts/", http.FileServer(http.FS(sub))))
	}
	mux.HandleFunc("/api/state", handleState)
	mux.HandleFunc("/api/browse", handleBrowse)
	mux.HandleFunc("/api/checkdir", handleCheckDir)
	mux.HandleFunc("/api/install", handleInstall)
	mux.HandleFunc("/api/progress", handleProgress)
	mux.HandleFunc("/api/extension", handleExtension)
	mux.HandleFunc("/api/finish", handleFinish)
	mux.HandleFunc("/api/quit", handleQuit)
	go func() { _ = http.Serve(ln, mux) }()

	url := fmt.Sprintf("http://%s/", ln.Addr().String())
	if *serveOnly {
		fmt.Println("FastGrab setup wizard at", url)
		select {}
	}
	runWindow(url)
}

func listenFree(start int) (net.Listener, error) {
	for p := start; p < start+50; p++ {
		ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", p))
		if err == nil {
			return ln, nil
		}
	}
	return nil, fmt.Errorf("no free port near %d", start)
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

func readJSON(r *http.Request, v any) {
	_ = json.NewDecoder(r.Body).Decode(v)
}

func handleWizard(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write(wizardHTML)
}

func handleState(w http.ResponseWriter, r *http.Request) {
	existing := previousInstallDir()
	cur := ""
	if existing != "" {
		cur = strings.TrimSpace(readFileString(filepath.Join(existing, "version.txt")))
		if cur == "" {
			cur = "আগের সংস্করণ"
		}
	}
	hasD := false
	if runtime.GOOS == "windows" {
		if _, err := os.Stat(`D:\`); err == nil {
			hasD = true
		}
	}
	writeJSON(w, map[string]any{
		"ok": true, "version": setupVersion,
		"defaultDir": defaultInstallDir(),
		"hasD":       hasD,
		"isUpdate":   existing != "",
		"existingDir": existing, "currentVersion": cur,
	})
}

func handleBrowse(w http.ResponseWriter, r *http.Request) {
	path := browseForFolder()
	writeJSON(w, map[string]any{"ok": path != "", "path": path})
}

func normalizeDir(p string) string {
	p = filepath.Clean(strings.Trim(strings.TrimSpace(p), `"'`))
	if !strings.EqualFold(filepath.Base(p), "FastGrab") {
		p = filepath.Join(p, "FastGrab")
	}
	return p
}

func handleCheckDir(w http.ResponseWriter, r *http.Request) {
	var req struct{ Dir string `json:"dir"` }
	readJSON(r, &req)
	dir := normalizeDir(req.Dir)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		writeJSON(w, map[string]any{"ok": false, "error": "ওই ফোল্ডারে লেখা যাচ্ছে না: " + err.Error()})
		return
	}
	probe := filepath.Join(dir, ".fg-write-test")
	if err := os.WriteFile(probe, []byte("ok"), 0o644); err != nil {
		writeJSON(w, map[string]any{"ok": false, "error": "ওই ফোল্ডারে লেখা যাচ্ছে না: " + err.Error()})
		return
	}
	_ = os.Remove(probe)
	writeJSON(w, map[string]any{"ok": true, "dir": dir})
}

func handleInstall(w http.ResponseWriter, r *http.Request) {
	var req struct{ Dir string `json:"dir"` }
	readJSON(r, &req)
	dir := normalizeDir(req.Dir)
	st.mu.Lock()
	if st.running {
		st.mu.Unlock()
		writeJSON(w, map[string]any{"ok": false, "error": "ইনস্টল ইতিমধ্যে চলছে"})
		return
	}
	st.running = true
	st.done = false
	st.err = ""
	st.pct = 0
	st.log = nil
	st.dir = dir
	st.mu.Unlock()
	go runInstall(dir)
	writeJSON(w, map[string]any{"ok": true})
}

func handleProgress(w http.ResponseWriter, r *http.Request) {
	st.mu.Lock()
	defer st.mu.Unlock()
	writeJSON(w, map[string]any{
		"ok": true, "pct": st.pct, "file": st.file,
		"done": st.done, "err": st.err, "log": st.log,
	})
}

func handleExtension(w http.ResponseWriter, r *http.Request) {
	st.mu.Lock()
	dir := st.dir
	st.mu.Unlock()
	if dir == "" {
		dir = previousInstallDir()
	}
	browsers, extDir := registerExtension(dir)
	writeJSON(w, map[string]any{"ok": len(browsers) > 0, "browsers": browsers, "extDir": extDir})
}

func handleFinish(w http.ResponseWriter, r *http.Request) {
	var req struct{ Launch bool `json:"launch"` }
	readJSON(r, &req)
	writeJSON(w, map[string]any{"ok": true})
	st.mu.Lock()
	dir := st.dir
	st.mu.Unlock()
	go func() {
		time.Sleep(350 * time.Millisecond)
		if req.Launch && dir != "" {
			launch(dir)
		}
		os.Exit(0)
	}()
}

func handleQuit(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, map[string]any{"ok": true})
	go func() {
		time.Sleep(250 * time.Millisecond)
		os.Exit(0)
	}()
}

func runInstall(dir string) {
	fail := func(err error) {
		st.mu.Lock()
		st.err = err.Error()
		st.running = false
		st.mu.Unlock()
	}
	isUpdate := hasFastGrab(dir)
	if isUpdate {
		st.addLog("আগের সংস্করণ পাওয়া গেছে — আপডেট হচ্ছে...")
		closeRunning(&st)
	}
	st.addLog("ইনস্টল ফোল্ডার: " + dir)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		fail(err)
		return
	}
	cleanupOld(dir)
	if err := extract(dir, &st); err != nil {
		fail(err)
		return
	}
	_ = os.WriteFile(filepath.Join(dir, "version.txt"), []byte(setupVersion), 0o644)
	if runtime.GOOS == "windows" {
		registerNativeHost(dir, &st)
	}
	writeUninstaller(dir)
	if runtime.GOOS == "windows" {
		createShortcuts(dir, &st)
		registerUninstall(dir)
		rememberInstallDir(dir)
	}
	st.mu.Lock()
	st.pct = 100
	st.done = true
	st.running = false
	st.mu.Unlock()
	st.addLog("✓ ইনস্টল সম্পন্ন!")
}

// --- install location -------------------------------------------------------

func defaultInstallDir() string {
	if runtime.GOOS == "windows" {
		base := os.Getenv("LOCALAPPDATA")
		if base == "" {
			home, _ := os.UserHomeDir()
			base = filepath.Join(home, "AppData", "Local")
		}
		return filepath.Join(base, "FastGrab")
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".local", "share", "FastGrab")
}

func hasFastGrab(dir string) bool {
	if dir == "" {
		return false
	}
	if _, err := os.Stat(filepath.Join(dir, "FastGrab.exe")); err == nil {
		return true
	}
	_, err := os.Stat(filepath.Join(dir, "FastGrab"))
	return err == nil
}

func previousInstallDir() string {
	if runtime.GOOS == "windows" {
		if d := regQueryString(`HKCU\Software\FastGrab`, "InstallDir"); hasFastGrab(d) {
			return d
		}
		if d := regQueryString(`HKCU\Software\Microsoft\Windows\CurrentVersion\Uninstall\FastGrab`, "InstallLocation"); hasFastGrab(d) {
			return d
		}
	}
	if d := defaultInstallDir(); hasFastGrab(d) {
		return d
	}
	return ""
}

func rememberInstallDir(dir string) {
	_ = exec.Command("reg", "add", `HKCU\Software\FastGrab`, "/v", "InstallDir", "/t", "REG_SZ", "/d", dir, "/f").Run()
	_ = exec.Command("reg", "add", `HKCU\Software\FastGrab`, "/v", "Version", "/t", "REG_SZ", "/d", setupVersion, "/f").Run()
}

func regQueryString(key, name string) string {
	out, err := exec.Command("reg", "query", key, "/v", name).Output()
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(out), "\n") {
		if strings.Contains(line, name) && strings.Contains(line, "REG_SZ") {
			parts := strings.SplitN(line, "REG_SZ", 2)
			if len(parts) == 2 {
				return strings.TrimSpace(parts[1])
			}
		}
	}
	return ""
}

func readFileString(path string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return string(b)
}

// --- browser extension ------------------------------------------------------

// registerExtension registers the bundled CRX as an external extension for
// Chrome and Edge and opens their extensions pages for the Enable prompt.
// Returns the browsers it registered with and the manual fallback folder.
func registerExtension(dir string) ([]string, string) {
	extDir := filepath.Join(dir, "extension")
	if runtime.GOOS != "windows" {
		return nil, extDir
	}
	extID := strings.TrimSpace(readFileString(filepath.Join(dir, "extension-id.txt")))
	crx := filepath.Join(dir, "extension.crx")
	if extID == "" {
		return nil, extDir
	}
	if _, err := os.Stat(crx); err != nil {
		return nil, extDir
	}
	browsers := []struct{ name, key, policyKey, exe, page string }{
		{"Chrome", `HKCU\Software\Google\Chrome\Extensions\` + extID, `HKCU\Software\Policies\Google\Chrome\ExtensionInstallAllowlist`, findBrowserExe("chrome"), "chrome://extensions"},
		{"Edge", `HKCU\Software\Microsoft\Edge\Extensions\` + extID, `HKCU\Software\Policies\Microsoft\Edge\ExtensionInstallAllowlist`, findBrowserExe("edge"), "edge://extensions"},
	}
	var done []string
	var policyLines []string
	for _, b := range browsers {
		if b.exe == "" {
			continue
		}
		_ = exec.Command("reg", "add", b.key, "/v", "path", "/t", "REG_SZ", "/d", crx, "/f").Run()
		_ = exec.Command("reg", "add", b.key, "/v", "version", "/t", "REG_SZ", "/d", setupVersion, "/f").Run()
		// Chrome/Edge disable off-store extensions with "not listed in the
		// Chrome Web Store" unless the ID is on the install allowlist policy.
		idx := allowlistAdd(b.policyKey, extID)
		if idx > 0 {
			policyLines = append(policyLines, fmt.Sprintf("%s|%d", b.policyKey, idx))
		}
		_ = exec.Command(b.exe, b.page).Start()
		done = append(done, b.name)
	}
	if len(policyLines) > 0 {
		_ = os.WriteFile(filepath.Join(dir, "policy-indices.txt"), []byte(strings.Join(policyLines, "\n")), 0o644)
		writeUninstaller(dir) // regenerate with policy cleanup
	}
	copyToClipboard(extDir)
	return done, extDir
}

// allowlistAdd adds extID to a browser ExtensionInstallAllowlist policy key
// at the next free numbered value, returning the index used (0 on failure).
// If the ID is already listed, its existing index is returned.
func allowlistAdd(policyKey, extID string) int {
	out, _ := exec.Command("reg", "query", policyKey).Output()
	maxIdx := 0
	for _, line := range strings.Split(string(out), "\n") {
		fields := strings.Fields(line)
		if len(fields) >= 3 && fields[1] == "REG_SZ" {
			var n int
			if _, err := fmt.Sscanf(fields[0], "%d", &n); err == nil {
				if n > maxIdx {
					maxIdx = n
				}
				if fields[2] == extID {
					return n
				}
			}
		}
	}
	idx := maxIdx + 1
	err := exec.Command("reg", "add", policyKey, "/v", fmt.Sprint(idx), "/t", "REG_SZ", "/d", extID, "/f").Run()
	if err != nil {
		return 0
	}
	return idx
}

// registerNativeHost registers FastGrab.exe as a Chrome/Edge native
// messaging host so the extension can launch the app and bring its window
// forward on demand.
func registerNativeHost(dir string, st *installState) {
	extID := strings.TrimSpace(readFileString(filepath.Join(dir, "extension-id.txt")))
	if extID == "" {
		return
	}
	manifest := map[string]any{
		"name":            "com.fastgrab.host",
		"description":     "FastGrab native host - launches the FastGrab app for the browser extension",
		"path":            filepath.Join(dir, "FastGrab.exe"),
		"type":            "stdio",
		"allowed_origins": []string{"chrome-extension://" + extID + "/"},
	}
	data, err := json.Marshal(manifest)
	if err != nil {
		return
	}
	manifestPath := filepath.Join(dir, "native-host.json")
	if err := os.WriteFile(manifestPath, data, 0o644); err != nil {
		return
	}
	for _, key := range []string{
		`HKCU\Software\Google\Chrome\NativeMessagingHosts\com.fastgrab.host`,
		`HKCU\Software\Microsoft\Edge\NativeMessagingHosts\com.fastgrab.host`,
	} {
		_ = exec.Command("reg", "add", key, "/ve", "/t", "REG_SZ", "/d", manifestPath, "/f").Run()
	}
	st.addLog("ব্রাউজার থেকে অ্যাপ চালুর ব্যবস্থা (native host) নিবন্ধন হয়েছে")
}

func findBrowserExe(kind string) string {
	var candidates []string
	if kind == "chrome" {
		candidates = []string{
			filepath.Join(os.Getenv("ProgramFiles"), `Google\Chrome\Application\chrome.exe`),
			filepath.Join(os.Getenv("ProgramFiles(x86)"), `Google\Chrome\Application\chrome.exe`),
			filepath.Join(os.Getenv("LOCALAPPDATA"), `Google\Chrome\Application\chrome.exe`),
		}
	} else {
		candidates = []string{
			filepath.Join(os.Getenv("ProgramFiles(x86)"), `Microsoft\Edge\Application\msedge.exe`),
			filepath.Join(os.Getenv("ProgramFiles"), `Microsoft\Edge\Application\msedge.exe`),
		}
	}
	for _, c := range candidates {
		if c == "" {
			continue
		}
		if _, err := os.Stat(c); err == nil {
			return c
		}
	}
	return ""
}

func copyToClipboard(text string) {
	_ = exec.Command("cmd", "/c", "echo "+text+"| clip").Run()
}

// --- install mechanics ------------------------------------------------------

func closeRunning(st *installState) {
	client := &http.Client{Timeout: 700 * time.Millisecond}
	closed := false
	for port := 8765; port <= 8774; port++ {
		resp, err := client.Post(fmt.Sprintf("http://127.0.0.1:%d/api/quit", port), "application/json", strings.NewReader("{}"))
		if err == nil {
			resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				closed = true
			}
		}
	}
	if closed {
		st.addLog("চালু থাকা FastGrab বন্ধ করা হয়েছে")
		time.Sleep(1500 * time.Millisecond)
	}
}

func cleanupOld(dir string) {
	matches, _ := filepath.Glob(filepath.Join(dir, "*.old"))
	for _, m := range matches {
		_ = os.Remove(m)
	}
}

func extract(dir string, st *installState) error {
	r, err := zip.NewReader(bytes.NewReader(payload), int64(len(payload)))
	if err != nil {
		return err
	}
	total := 0
	for _, f := range r.File {
		if !f.FileInfo().IsDir() {
			total++
		}
	}
	done := 0
	for _, f := range r.File {
		target := filepath.Join(dir, f.Name)
		if !strings.HasPrefix(target, filepath.Clean(dir)+string(os.PathSeparator)) {
			continue
		}
		if f.FileInfo().IsDir() {
			_ = os.MkdirAll(target, 0o755)
			continue
		}
		st.mu.Lock()
		st.file = f.Name
		st.mu.Unlock()
		st.addLog("• " + f.Name)
		_ = os.MkdirAll(filepath.Dir(target), 0o755)
		rc, err := f.Open()
		if err != nil {
			return err
		}
		err = writeFileSmart(target, rc)
		rc.Close()
		if err != nil {
			return err
		}
		done++
		st.mu.Lock()
		if total > 0 {
			st.pct = done * 100 / total
		}
		st.mu.Unlock()
	}
	return nil
}

func writeFileSmart(target string, rc io.Reader) error {
	data, err := io.ReadAll(rc)
	if err != nil {
		return err
	}
	if err := os.WriteFile(target, data, 0o755); err == nil {
		return nil
	}
	old := target + ".old"
	_ = os.Remove(old)
	if err := os.Rename(target, old); err != nil {
		return fmt.Errorf("%s লেখা যায়নি — FastGrab চালু থাকলে বন্ধ করে আবার চেষ্টা করুন (%v)", filepath.Base(target), err)
	}
	return os.WriteFile(target, data, 0o755)
}

func writeUninstaller(dir string) {
	extID := strings.TrimSpace(readFileString(filepath.Join(dir, "extension-id.txt")))
	extCleanup := ""
	if extID != "" {
		extCleanup = "reg delete \"HKCU\\Software\\Google\\Chrome\\Extensions\\" + extID + "\" /f >nul 2>&1\r\n" +
			"reg delete \"HKCU\\Software\\Microsoft\\Edge\\Extensions\\" + extID + "\" /f >nul 2>&1\r\n" +
			"reg delete \"HKCU\\Software\\Google\\Chrome\\NativeMessagingHosts\\com.fastgrab.host\" /f >nul 2>&1\r\n" +
			"reg delete \"HKCU\\Software\\Microsoft\\Edge\\NativeMessagingHosts\\com.fastgrab.host\" /f >nul 2>&1\r\n"
	}
	// Remove only the allowlist policy values this installer added.
	for _, line := range strings.Split(strings.TrimSpace(readFileString(filepath.Join(dir, "policy-indices.txt"))), "\n") {
		parts := strings.Split(strings.TrimSpace(line), "|")
		if len(parts) == 2 {
			extCleanup += "reg delete \"" + parts[0] + "\" /v " + parts[1] + " /f >nul 2>&1\r\n"
		}
	}
	bat := "@echo off\r\n" +
		"echo FastGrab সরানো হচ্ছে...\r\n" +
		"taskkill /IM FastGrab.exe /F >nul 2>&1\r\n" +
		"timeout /t 2 >nul\r\n" +
		"reg delete \"HKCU\\Software\\Microsoft\\Windows\\CurrentVersion\\Uninstall\\FastGrab\" /f >nul 2>&1\r\n" +
		"reg delete \"HKCU\\Software\\FastGrab\" /f >nul 2>&1\r\n" +
		extCleanup +
		"del \"%USERPROFILE%\\Desktop\\FastGrab.lnk\" >nul 2>&1\r\n" +
		"del \"%APPDATA%\\Microsoft\\Windows\\Start Menu\\Programs\\FastGrab.lnk\" >nul 2>&1\r\n" +
		"cd /d \"%TEMP%\"\r\n" +
		"rmdir /s /q \"" + dir + "\"\r\n" +
		"echo FastGrab সরানো সম্পন্ন। ব্রাউজার এক্সটেনশন থাকলে Extensions পেজ থেকে সরিয়ে নিন।\r\npause\r\n"
	_ = os.WriteFile(filepath.Join(dir, "uninstall.bat"), []byte(bat), 0o644)
}

func createShortcuts(dir string, st *installState) {
	target := filepath.Join(dir, "FastGrab.exe")
	desktop, _ := os.UserHomeDir()
	desktop = filepath.Join(desktop, "Desktop")
	startMenu := filepath.Join(os.Getenv("APPDATA"), "Microsoft", "Windows", "Start Menu", "Programs")
	for _, loc := range []string{desktop, startMenu} {
		lnk := filepath.Join(loc, "FastGrab.lnk")
		ps := fmt.Sprintf("$ws=New-Object -ComObject WScript.Shell; $s=$ws.CreateShortcut('%s'); $s.TargetPath='%s'; $s.WorkingDirectory='%s'; $s.Description='FastGrab - Free Download Manager'; $s.Save()",
			strings.ReplaceAll(lnk, "'", "''"), strings.ReplaceAll(target, "'", "''"), strings.ReplaceAll(dir, "'", "''"))
		cmd := exec.Command("powershell", "-NoProfile", "-ExecutionPolicy", "Bypass", "-Command", ps)
		hideWindow(cmd)
		if err := cmd.Run(); err != nil {
			st.addLog("(শর্টকাট তৈরি হয়নি: " + loc + ")")
		}
	}
	st.addLog("ডেস্কটপ ও Start Menu শর্টকাট তৈরি হয়েছে")
}

func registerUninstall(dir string) {
	key := `HKCU\Software\Microsoft\Windows\CurrentVersion\Uninstall\FastGrab`
	add := func(name, val string) {
		_ = exec.Command("reg", "add", key, "/v", name, "/t", "REG_SZ", "/d", val, "/f").Run()
	}
	add("DisplayName", "FastGrab - Free Download Manager")
	add("DisplayVersion", setupVersion)
	add("Publisher", "FastGrab")
	add("InstallLocation", dir)
	add("UninstallString", filepath.Join(dir, "uninstall.bat"))
	add("DisplayIcon", filepath.Join(dir, "FastGrab.exe"))
}

func launch(dir string) {
	exe := filepath.Join(dir, "FastGrab.exe")
	if runtime.GOOS != "windows" {
		exe = filepath.Join(dir, "FastGrab")
	}
	cmd := exec.Command(exe)
	cmd.Dir = dir
	_ = cmd.Start()
}
