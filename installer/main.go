// FastGrab-Setup: installs or updates FastGrab, creates Desktop + Start Menu
// shortcuts, registers an uninstaller, offers to add the browser extension,
// then launches FastGrab.
//
// Install location: a fresh install asks where to install (default
// %LOCALAPPDATA%\FastGrab, another drive, or a custom folder) and remembers
// the choice in HKCU\Software\FastGrab so later updates find it anywhere.
// If an older FastGrab is already installed it offers an in-place update:
// the running app is asked to close politely, and a still-locked exe is
// renamed aside so the update never fails with "file in use".
//
// Browser extension: after installing, the setup registers the bundled
// extension.crx as an external extension for Chrome and Edge (HKCU registry),
// so the browser offers a one-click "Enable extension" prompt. Browsers do
// not allow fully silent installs; if the prompt does not appear, the setup
// opens the extensions page and prints the manual Load-unpacked steps.
package main

import (
	"archive/zip"
	"bufio"
	"bytes"
	_ "embed"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

//go:embed payload.zip
var payload []byte

// setupVersion can be overridden at build time: -ldflags "-X main.setupVersion=1.0.0"
var setupVersion = "1.0.0"

var stdinReader = bufio.NewReader(os.Stdin)

func promptLine() string {
	s, _ := stdinReader.ReadString('\n')
	return strings.TrimSpace(s)
}

func main() {
	fmt.Println("==========================================")
	fmt.Println(" FastGrab — ফ্রি ডাউনলোড ম্যানেজার সেটআপ")
	fmt.Println("==========================================")

	dir, isUpdate := chooseInstallDir()
	fmt.Println("ইনস্টল ফোল্ডার / Installing to:", dir)

	if isUpdate {
		cur := strings.TrimSpace(readFileString(filepath.Join(dir, "version.txt")))
		if cur == "" {
			cur = "আগের সংস্করণ"
		}
		fmt.Println()
		fmt.Printf("আগের সংস্করণ পাওয়া গেছে (%s)। আনইনস্টল করার দরকার নেই —\n", cur)
		fmt.Printf("সরাসরি আপডেট করা হবে v%s-এ। আপনার ডাউনলোড করা ফাইল ঠিক থাকবে।\n", setupVersion)
		fmt.Print("আপডেট শুরু করব? [Enter = হ্যাঁ / n = না]: ")
		ans := strings.ToLower(promptLine())
		if ans == "n" || ans == "no" {
			fmt.Println("আপডেট বাতিল করা হয়েছে।")
			fmt.Print("বন্ধ করতে Enter চাপুন... ")
			_ = promptLine()
			return
		}
		fmt.Println("আপডেট হচ্ছে...")
		closeRunning()
	}

	if err := os.MkdirAll(dir, 0o755); err != nil {
		fail(err)
	}
	cleanupOld(dir)
	if err := extract(dir); err != nil {
		fail(err)
	}
	_ = os.WriteFile(filepath.Join(dir, "version.txt"), []byte(setupVersion), 0o644)
	writeUninstaller(dir)
	if runtime.GOOS == "windows" {
		createShortcuts(dir)
		registerUninstall(dir)
		rememberInstallDir(dir)
	}
	fmt.Println()
	if isUpdate {
		fmt.Printf("✓ আপডেট সম্পন্ন! এখন v%s চলবে।\n", setupVersion)
	} else {
		fmt.Println("✓ ইনস্টল সম্পন্ন! / Install complete!")
	}

	if runtime.GOOS == "windows" {
		offerExtension(dir)
	}

	fmt.Println("FastGrab ডেস্কটপ অ্যাপ চালু হচ্ছে...")
	fmt.Println("পরের বার ডেস্কটপের FastGrab আইকন থেকে চালান।")
	launch(dir)
	fmt.Println()
	fmt.Print("বন্ধ করতে Enter চাপুন... ")
	_ = promptLine()
}

func fail(err error) {
	fmt.Println("✗ সমস্যা হয়েছে / Error:", err)
	fmt.Print("বন্ধ করতে Enter চাপুন... ")
	_ = promptLine()
	os.Exit(1)
}

func readFileString(path string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return string(b)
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
	_, err := os.Stat(filepath.Join(dir, "FastGrab.exe"))
	if err == nil {
		return true
	}
	_, err = os.Stat(filepath.Join(dir, "FastGrab"))
	return err == nil
}

// previousInstallDir returns where FastGrab was installed before, if anywhere.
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

// chooseInstallDir returns the target folder and whether it is an update.
func chooseInstallDir() (string, bool) {
	if prev := previousInstallDir(); prev != "" {
		return prev, true
	}
	def := defaultInstallDir()
	fmt.Println()
	fmt.Println("কোথায় ইনস্টল করবেন? / Choose install location:")
	fmt.Printf("  [1] %s (সুপারিশকৃত)\n", def)
	opt2 := ""
	if runtime.GOOS == "windows" {
		if _, err := os.Stat(`D:\`); err == nil {
			opt2 = `D:\FastGrab`
			fmt.Printf("  [2] %s\n", opt2)
		}
	}
	fmt.Println("  [3] নিজে ফোল্ডারের পথ লিখব (যেমন: E:\\Apps\\FastGrab)")
	fmt.Print("পছন্দ লিখুন [Enter = 1]: ")
	choice := promptLine()
	switch choice {
	case "", "1":
		return def, false
	case "2":
		if opt2 != "" {
			return opt2, false
		}
		return def, false
	case "3":
		for tries := 0; tries < 3; tries++ {
			fmt.Print("ফোল্ডারের পথ লিখুন: ")
			p := strings.Trim(promptLine(), `"'`)
			if p == "" {
				continue
			}
			p = filepath.Clean(p)
			if !strings.EqualFold(filepath.Base(p), "FastGrab") {
				p = filepath.Join(p, "FastGrab")
			}
			if err := os.MkdirAll(p, 0o755); err != nil {
				fmt.Println("  ওই ফোল্ডারে লেখা যাচ্ছে না, আবার চেষ্টা করুন:", err)
				continue
			}
			// Writability probe.
			probe := filepath.Join(p, ".fg-write-test")
			if err := os.WriteFile(probe, []byte("ok"), 0o644); err != nil {
				fmt.Println("  ওই ফোল্ডারে লেখা যাচ্ছে না, আবার চেষ্টা করুন:", err)
				continue
			}
			_ = os.Remove(probe)
			return p, hasFastGrab(p)
		}
		fmt.Println("  ঠিকঠাক পথ পাওয়া যায়নি, সুপারিশকৃত ফোল্ডারেই ইনস্টল হবে।")
		return def, false
	default:
		// Treat anything else as a typed path.
		p := filepath.Clean(strings.Trim(choice, `"'`))
		if !strings.EqualFold(filepath.Base(p), "FastGrab") {
			p = filepath.Join(p, "FastGrab")
		}
		if err := os.MkdirAll(p, 0o755); err == nil {
			return p, hasFastGrab(p)
		}
		return def, false
	}
}

// --- browser extension ------------------------------------------------------

// offerExtension registers the bundled CRX as an external extension for
// Chrome and Edge, then opens their extensions pages so the user can click
// the one-time "Enable" prompt. Browsers never allow a fully silent install.
func offerExtension(dir string) {
	extID := strings.TrimSpace(readFileString(filepath.Join(dir, "extension-id.txt")))
	crx := filepath.Join(dir, "extension.crx")
	if extID == "" {
		return
	}
	if _, err := os.Stat(crx); err != nil {
		return
	}
	fmt.Println()
	fmt.Println("🧩 ব্রাউজার এক্সটেনশন: যোগ করলে যেকোনো ভিডিও পেজ থেকে এক ক্লিকে ডাউনলোড করা যাবে।")
	fmt.Print("Chrome/Edge-এ এক্সটেনশন যোগ করব? [Enter = হ্যাঁ / n = না]: ")
	ans := strings.ToLower(promptLine())
	if ans == "n" || ans == "no" {
		fmt.Println("  ঠিক আছে — পরে অ্যাপের ভেতরের 'ব্রাউজার এক্সটেনশন যোগ করো' বোতাম থেকেও যোগ করা যাবে।")
		return
	}
	browsers := []struct{ name, key, exe, page string }{
		{"Chrome", `HKCU\Software\Google\Chrome\Extensions\` + extID, findBrowserExe("chrome"), "chrome://extensions"},
		{"Edge", `HKCU\Software\Microsoft\Edge\Extensions\` + extID, findBrowserExe("edge"), "edge://extensions"},
	}
	added := 0
	for _, b := range browsers {
		if b.exe == "" {
			continue
		}
		_ = exec.Command("reg", "add", b.key, "/v", "path", "/t", "REG_SZ", "/d", crx, "/f").Run()
		_ = exec.Command("reg", "add", b.key, "/v", "version", "/t", "REG_SZ", "/d", setupVersion, "/f").Run()
		fmt.Printf("  • %s-এ এক্সটেনশন নিবন্ধন করা হয়েছে\n", b.name)
		added++
		_ = exec.Command(b.exe, b.page).Start()
	}
	if added == 0 {
		fmt.Println("  Chrome/Edge পাওয়া যায়নি। এক্সটেনশন ফোল্ডার:", filepath.Join(dir, "extension"))
		return
	}
	fmt.Println()
	fmt.Println("  ব্রাউজার খুলেছে — সেখানে 'Enable extension' / 'চালু করুন' চাপলেই যোগ হয়ে যাবে।")
	fmt.Println("  (ব্রাউজার আগে থেকে চালু থাকলে একবার বন্ধ করে আবার খুলুন।)")
	fmt.Println("  যদি কোনো বার্তা না আসে: ব্রাউজারের Extensions পেজে Developer mode চালু করে")
	fmt.Println("  'Load unpacked' দিয়ে এই ফোল্ডারটা বেছে নিন:", filepath.Join(dir, "extension"))
	copyToClipboard(filepath.Join(dir, "extension"))
	fmt.Println("  (ফোল্ডারের পথ কপি করে রাখা হয়েছে — পেস্ট করলেই হবে।)")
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
	cmd := exec.Command("cmd", "/c", "echo "+text+"| clip")
	_ = cmd.Run()
}

// --- install mechanics ------------------------------------------------------

// closeRunning politely asks a running FastGrab to quit via its local API,
// so its files are free to replace. If it does not answer, extract() falls
// back to renaming the locked exe aside.
func closeRunning() {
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
		fmt.Println("  • চালু থাকা FastGrab বন্ধ করা হয়েছে")
		time.Sleep(1500 * time.Millisecond)
	}
}

// cleanupOld removes leftovers from earlier updates (renamed locked exes).
func cleanupOld(dir string) {
	matches, _ := filepath.Glob(filepath.Join(dir, "*.old"))
	for _, m := range matches {
		_ = os.Remove(m)
	}
}

func extract(dir string) error {
	r, err := zip.NewReader(bytes.NewReader(payload), int64(len(payload)))
	if err != nil {
		return err
	}
	for _, f := range r.File {
		target := filepath.Join(dir, f.Name)
		if !strings.HasPrefix(target, filepath.Clean(dir)+string(os.PathSeparator)) {
			continue
		}
		fmt.Printf("  • %s\n", f.Name)
		if f.FileInfo().IsDir() {
			_ = os.MkdirAll(target, 0o755)
			continue
		}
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
	}
	return nil
}

// writeFileSmart writes rc to target. If the file is locked by a running
// process (Windows refuses to overwrite a running exe), the old file is
// renamed to "<name>.old" — allowed even while it runs — and the write is
// retried, so updates succeed without manual uninstall/close steps.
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
			"reg delete \"HKCU\\Software\\Microsoft\\Edge\\Extensions\\" + extID + "\" /f >nul 2>&1\r\n"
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

func createShortcuts(dir string) {
	target := filepath.Join(dir, "FastGrab.exe")
	desktop, _ := os.UserHomeDir()
	desktop = filepath.Join(desktop, "Desktop")
	startMenu := filepath.Join(os.Getenv("APPDATA"), "Microsoft", "Windows", "Start Menu", "Programs")
	for _, loc := range []string{desktop, startMenu} {
		lnk := filepath.Join(loc, "FastGrab.lnk")
		ps := fmt.Sprintf("$ws=New-Object -ComObject WScript.Shell; $s=$ws.CreateShortcut('%s'); $s.TargetPath='%s'; $s.WorkingDirectory='%s'; $s.Description='FastGrab - Free Download Manager'; $s.Save()",
			strings.ReplaceAll(lnk, "'", "''"), strings.ReplaceAll(target, "'", "''"), strings.ReplaceAll(dir, "'", "''"))
		cmd := exec.Command("powershell", "-NoProfile", "-ExecutionPolicy", "Bypass", "-Command", ps)
		if err := cmd.Run(); err != nil {
			fmt.Println("  (শর্টকাট তৈরি হয়নি / shortcut skipped:", loc, ")")
		}
	}
	fmt.Println("  • ডেস্কটপ ও Start Menu শর্টকাট তৈরি হয়েছে")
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
