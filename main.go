// FastGrab — free, fast video download manager.
// Engine: yt-dlp (+ ffmpeg for merging / MP3). UI: local web page opened in the browser.
package main

import (
	"bufio"
	"context"
	"embed"
	"encoding/json"
	"flag"
	"fmt"
	"html"
	"io"
	"io/fs"
	"log"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

//go:embed web/index.html web/guide.html web/icon.png web/fonts
var webFS embed.FS

//go:embed icon.ico
var iconICO []byte

var (
	exeDir    string
	ytdlpPath string
	ffmpegDir string
	version   = "1.0.0"
)

type Job struct {
	ID       int      `json:"id"`
	URL      string   `json:"url"`
	PageURL  string   `json:"pageUrl"`
	Title    string   `json:"title"`
	Quality  string   `json:"quality"`
	Playlist bool     `json:"playlist"`
	Kind     string   `json:"kind"` // "video" (yt-dlp) or "file" (direct download)
	FileName string   `json:"fileName"`
	Status   string   `json:"status"` // queued, downloading, done, error, cancelled
	Percent  float64  `json:"percent"`
	Speed    string   `json:"speed"`
	ETA      string   `json:"eta"`
	Size     string   `json:"size"`
	File     string   `json:"file"`
	Error    string   `json:"error"`
	Log      []string `json:"log"`
	AddedAt  string   `json:"addedAt"`

	cancel   context.CancelFunc
	PauseReq bool              `json:"-"`
	Retried  bool              `json:"-"`
	Headers  map[string]string `json:"-"` // browser headers for file jobs; never exposed via API
	fstate   *fileState        `json:"-"`
}

const blobMsg = "এটা blob লিংক — ব্রাউজারের ভেতরের অস্থায়ী লিংক, এটা দিয়ে সরাসরি ডাউনলোড হয় না। ভিডিওর পেজের লিংক (ব্রাউজারের address bar-এর লিংক) কপি করে দিন, অথবা FastGrab এক্সটেনশন থেকে পাঠান — এক্সটেনশন আসল ভিডিও স্ট্রিম খুঁজে নেবে।"

func isHTTPURL(u string) bool {
	l := strings.ToLower(u)
	return strings.HasPrefix(l, "http://") || strings.HasPrefix(l, "https://")
}

// friendlyError turns raw yt-dlp errors into clear Bengali guidance.
func friendlyError(msg string) string {
	m := msg
	switch {
	case strings.Contains(m, "[Blob]") || strings.Contains(m, "blob URL"):
		return blobMsg
	case strings.Contains(m, "Unsupported URL"):
		return "এই লিংক থেকে ভিডিও পাওয়া যায়নি। ভিডিওর পেজের লিংক (address bar-এর লিংক) দিয়ে আবার চেষ্টা করুন।"
	case strings.Contains(m, "Private video"):
		return "ভিডিওটা প্রাইভেট — ডাউনলোড করা যাবে না।"
	case strings.Contains(m, "Sign in") || strings.Contains(m, "login required") || strings.Contains(m, "requires authentication"):
		return "এই ভিডিও দেখতে লগইন লাগে, তাই FastGrab দিয়ে নামানো যাচ্ছে না।"
	case strings.Contains(m, "age-restricted") || strings.Contains(m, "Age-restricted") || strings.Contains(m, "confirm your age"):
		return "বয়স-সীমাবদ্ধ ভিডিও — লগইন ছাড়া নামানো যাবে না।"
	case strings.Contains(m, "Video unavailable") || strings.Contains(m, "This video is unavailable") || strings.Contains(m, "has been removed"):
		return "ভিডিওটা এখন পাওয়া যাচ্ছে না (মুছে ফেলা বা বন্ধ করা থাকতে পারে)।"
	case strings.Contains(m, "HTTP Error 403"):
		return "সাইট ডাউনলোড আটকে দিয়েছে (403)। 'ইঞ্জিন আপডেট' করে আবার চেষ্টা করুন।"
	case strings.Contains(m, "HTTP Error 404"):
		return "লিংকটা পাওয়া যায়নি (404)। লিংক ঠিক আছে কিনা দেখুন।"
	case strings.Contains(m, "Requested format is not available"):
		return "এই কোয়ালিটি পাওয়া যায়নি। 'সেরা কোয়ালিটি' বেছে আবার চেষ্টা করুন।"
	case strings.Contains(m, "Unable to download webpage") || strings.Contains(m, "urlopen error"):
		return "সাইটে পৌঁছানো যায়নি। ইন্টারনেট সংযোগ দেখে আবার চেষ্টা করুন।"
	}
	m = strings.TrimSpace(strings.TrimPrefix(m, "ERROR:"))
	if len(m) > 300 {
		m = m[:300]
	}
	return m
}

type Server struct {
	mu          sync.Mutex
	jobs        map[int]*Job
	order       []int
	nextID      int
	queue       chan *Job
	downloadDir string
}

func main() {
	// Chrome/Edge native-messaging host mode (extension launches the app).
	if isNativeHostInvocation() {
		runNativeHost()
		return
	}
	port := flag.Int("port", 8765, "port to listen on")
	noBrowser := flag.Bool("no-browser", false, "do not open any window on start")
	browserMode := flag.Bool("browser", false, "open in the browser instead of the desktop window")
	dirFlag := flag.String("dir", "", "download folder")
	flag.Parse()

	// Single instance: if FastGrab is already running, bring its window
	// forward instead of opening a second copy.
	if *port == 8765 && !*noBrowser && focusExistingInstance() {
		return
	}

	exe, err := os.Executable()
	if err == nil {
		exeDir = filepath.Dir(exe)
	} else {
		exeDir, _ = os.Getwd()
	}
	setupLogging()
	portableMode = detectPortable()
	ytdlpPath = findTool("yt-dlp")
	ffmpegDir = exeDir
	if p := findTool("ffmpeg"); p != "" {
		ffmpegDir = filepath.Dir(p)
	}
	log.Printf("FastGrab %s starting. exeDir=%s yt-dlp=%s ffmpegDir=%s portable=%v", version, exeDir, ytdlpPath, ffmpegDir, portableMode)

	s := &Server{jobs: map[int]*Job{}, queue: make(chan *Job, 100), nextID: 1}
	s.downloadDir = *dirFlag
	if s.downloadDir == "" {
		s.downloadDir = defaultDownloadDir()
	}
	_ = os.MkdirAll(s.downloadDir, 0o755)

	for i := 0; i < 3; i++ {
		go s.worker()
	}

	mux := http.NewServeMux()
	if fontsFS, err := fs.Sub(webFS, "web/fonts"); err == nil {
		mux.Handle("/fonts/", http.StripPrefix("/fonts/", http.FileServer(http.FS(fontsFS))))
	}
	mux.HandleFunc("/icon.png", func(w http.ResponseWriter, r *http.Request) {
		b, _ := webFS.ReadFile("web/icon.png")
		w.Header().Set("Content-Type", "image/png")
		w.Header().Set("Cache-Control", "max-age=86400")
		_, _ = w.Write(b)
	})
	mux.HandleFunc("/favicon.ico", func(w http.ResponseWriter, r *http.Request) {
		b, _ := webFS.ReadFile("web/icon.png")
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(b)
	})
	mux.HandleFunc("/", s.handleIndex)
	mux.HandleFunc("/api/info", s.handleInfo)
	mux.HandleFunc("/api/fileinfo", s.handleFileInfo)
	mux.HandleFunc("/api/download", s.handleDownload)
	mux.HandleFunc("/api/jobs", s.handleJobs)
	mux.HandleFunc("/api/cancel", s.handleCancel)
	mux.HandleFunc("/api/pause", s.handlePause)
	mux.HandleFunc("/api/resume", s.handleResume)
	mux.HandleFunc("/guide", s.handleGuide)
	mux.HandleFunc("/api/openext", s.handleOpenExt)
	mux.HandleFunc("/api/openextpage", s.handleOpenExtPage)
	mux.HandleFunc("/api/clear", s.handleClear)
	mux.HandleFunc("/api/settings", s.handleSettings)
	mux.HandleFunc("/api/openfolder", s.handleOpenFolder)
	mux.HandleFunc("/api/update", s.handleUpdate)
	mux.HandleFunc("/api/quit", s.handleQuit)
	mux.HandleFunc("/api/show", s.handleShow)

	ln, err := listenFree(*port)
	if err != nil {
		log.Fatalf("listen: %v", err)
	}
	url := fmt.Sprintf("http://127.0.0.1:%d/", ln.Addr().(*net.TCPAddr).Port)
	log.Printf("FastGrab UI at %s (downloads -> %s)", url, s.downloadDir)
	fmt.Println("FastGrab running at", url)
	go func() { log.Fatal(http.Serve(ln, cors(mux))) }()
	runUI(url, *noBrowser, *browserMode)
}

func cors(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type")
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func setupLogging() {
	f, err := os.OpenFile(filepath.Join(exeDir, "fastgrab.log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err == nil {
		log.SetOutput(io.MultiWriter(os.Stdout, f))
	}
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

func defaultDownloadDir() string {
	if portableMode {
		return filepath.Join(exeDir, "Downloads")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return filepath.Join(exeDir, "Downloads")
	}
	return filepath.Join(home, "Downloads", "FastGrab")
}

// Portable mode: a portable.txt file beside the executable (or FG_PORTABLE=1)
// keeps downloads and logs inside the app folder, so FastGrab can run from a
// USB drive or any folder without installing.
var portableMode bool

func detectPortable() bool {
	if os.Getenv("FG_PORTABLE") == "1" {
		return true
	}
	_, err := os.Stat(filepath.Join(exeDir, "portable.txt"))
	return err == nil
}

func findTool(name string) string {
	candidates := []string{filepath.Join(exeDir, name), filepath.Join(exeDir, name+".exe"), filepath.Join(exeDir, "bin", name), filepath.Join(exeDir, "bin", name+".exe")}
	for _, c := range candidates {
		if st, err := os.Stat(c); err == nil && !st.IsDir() {
			return c
		}
	}
	if p, err := exec.LookPath(name); err == nil {
		return p
	}
	if runtime.GOOS == "windows" {
		return filepath.Join(exeDir, name+".exe")
	}
	return filepath.Join(exeDir, name)
}

func openBrowser(url string) {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	case "darwin":
		cmd = exec.Command("open", url)
	default:
		cmd = exec.Command("xdg-open", url)
	}
	hideWindow(cmd)
	_ = cmd.Start()
}

func openFolderPath(dir string) {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		cmd = exec.Command("explorer", dir)
	case "darwin":
		cmd = exec.Command("open", dir)
	default:
		cmd = exec.Command("xdg-open", dir)
	}
	hideWindow(cmd)
	_ = cmd.Start()
}

// ---------- HTTP handlers ----------

func (s *Server) handleIndex(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}
	data, err := webFS.ReadFile("web/index.html")
	if err != nil {
		http.Error(w, err.Error(), 500)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write(data)
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_ = json.NewEncoder(w).Encode(v)
}

type infoReq struct {
	URL string `json:"url"`
}

func (s *Server) handleInfo(w http.ResponseWriter, r *http.Request) {
	var req infoReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || strings.TrimSpace(req.URL) == "" {
		writeJSON(w, map[string]any{"ok": false, "error": "URL দিন / Please paste a URL"})
		return
	}
	if strings.HasPrefix(strings.ToLower(strings.TrimSpace(req.URL)), "blob:") {
		writeJSON(w, map[string]any{"ok": false, "error": blobMsg})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, ytdlpPath, "--dump-single-json", "--no-playlist", "--no-warnings", "--ffmpeg-location", ffmpegDir, strings.TrimSpace(req.URL))
	hideWindow(cmd)
	out, err := cmd.Output()
	if err != nil {
		msg := err.Error()
		if ee, ok := err.(*exec.ExitError); ok {
			msg = strings.TrimSpace(string(ee.Stderr))
			if len(msg) > 600 {
				msg = msg[len(msg)-600:]
			}
		}
		writeJSON(w, map[string]any{"ok": false, "error": msg})
		return
	}
	var raw map[string]any
	if err := json.Unmarshal(out, &raw); err != nil {
		writeJSON(w, map[string]any{"ok": false, "error": "তথ্য পড়া যায়নি / Could not read info"})
		return
	}
	heights := map[int]bool{}
	if fmts, ok := raw["formats"].([]any); ok {
		for _, f := range fmts {
			if fm, ok := f.(map[string]any); ok {
				if h, ok := fm["height"].(float64); ok && h > 0 {
					heights[int(h)] = true
				}
			}
		}
	}
	hs := []int{}
	for h := range heights {
		hs = append(hs, h)
	}
	sort.Sort(sort.Reverse(sort.IntSlice(hs)))
	writeJSON(w, map[string]any{
		"ok": true, "title": raw["title"], "uploader": raw["uploader"],
		"duration": raw["duration_string"], "thumbnail": raw["thumbnail"],
		"extractor": raw["extractor_key"], "heights": hs,
	})
}

type dlReq struct {
	URL      string            `json:"url"`
	PageURL  string            `json:"pageUrl"`
	Quality  string            `json:"quality"`
	Playlist bool              `json:"playlist"`
	Title    string            `json:"title"`
	Kind     string            `json:"kind"`
	FileName string            `json:"fileName"`
	Headers  map[string]string `json:"headers"`
}

func (s *Server) handleDownload(w http.ResponseWriter, r *http.Request) {
	var req dlReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || strings.TrimSpace(req.URL) == "" {
		writeJSON(w, map[string]any{"ok": false, "error": "URL দিন / Please paste a URL"})
		return
	}
	url := strings.TrimSpace(req.URL)
	pageURL := strings.TrimSpace(req.PageURL)
	if strings.HasPrefix(strings.ToLower(url), "blob:") {
		if isHTTPURL(pageURL) {
			url = pageURL // blob links only live in the browser; use the page instead
		} else {
			writeJSON(w, map[string]any{"ok": false, "error": blobMsg})
			return
		}
	}
	if !isHTTPURL(url) {
		writeJSON(w, map[string]any{"ok": false, "error": "সঠিক লিংক দিন — লিংকটা https:// দিয়ে শুরু হতে হবে।"})
		return
	}
	if req.Quality == "" {
		req.Quality = "best"
	}
	kind := "video"
	if req.Kind == "file" {
		kind = "file"
	}
	// Direct file links (exe, apk, zip, mp4, ...) go straight to the
	// fast file engine instead of trying video extraction first.
	if kind == "video" && isDirectFileURL(url) {
		kind = "file"
	}
	s.mu.Lock()
	job := &Job{ID: s.nextID, URL: url, PageURL: pageURL, Title: req.Title, Quality: req.Quality,
		Playlist: req.Playlist, Kind: kind, FileName: strings.TrimSpace(req.FileName),
		Headers: sanitizeHeaders(req.Headers),
		Status: "queued", AddedAt: time.Now().Format("15:04:05")}
	s.nextID++
	s.jobs[job.ID] = job
	s.order = append(s.order, job.ID)
	s.mu.Unlock()
	s.queue <- job
	writeJSON(w, map[string]any{"ok": true, "id": job.ID})
}

func (s *Server) handleJobs(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	jobs := []*Job{}
	for i := len(s.order) - 1; i >= 0; i-- {
		jobs = append(jobs, s.jobs[s.order[i]])
	}
	extID := ""
	if b, err := os.ReadFile(filepath.Join(exeDir, "extension-id.txt")); err == nil {
		extID = strings.TrimSpace(string(b))
	}
	writeJSON(w, map[string]any{"ok": true, "app": "FastGrab", "jobs": jobs, "dir": s.downloadDir, "version": version, "portable": portableMode, "extDir": filepath.Join(exeDir, "extension"), "extId": extID})
}

func (s *Server) handleCancel(w http.ResponseWriter, r *http.Request) {
	var req struct{ ID int `json:"id"` }
	_ = json.NewDecoder(r.Body).Decode(&req)
	s.mu.Lock()
	job := s.jobs[req.ID]
	if job != nil && (job.Status == "paused" || job.Status == "queued") {
		job.Status = "cancelled"
		job.PauseReq = false
	}
	s.mu.Unlock()
	if job != nil && job.cancel != nil {
		job.cancel()
	}
	writeJSON(w, map[string]any{"ok": true})
}

func (s *Server) handlePause(w http.ResponseWriter, r *http.Request) {
	var req struct{ ID int `json:"id"` }
	_ = json.NewDecoder(r.Body).Decode(&req)
	s.mu.Lock()
	job := s.jobs[req.ID]
	if job != nil {
		job.PauseReq = true
	}
	s.mu.Unlock()
	if job != nil && job.cancel != nil {
		job.cancel()
	}
	writeJSON(w, map[string]any{"ok": true})
}

func (s *Server) handleResume(w http.ResponseWriter, r *http.Request) {
	var req struct{ ID int `json:"id"` }
	_ = json.NewDecoder(r.Body).Decode(&req)
	s.mu.Lock()
	job := s.jobs[req.ID]
	ok := false
	if job != nil && (job.Status == "paused" || job.Status == "error" || job.Status == "cancelled") {
		job.PauseReq = false
		job.Retried = false
		job.Status = "queued"
		job.Error = ""
		ok = true
	}
	s.mu.Unlock()
	if ok {
		s.queue <- job
	}
	writeJSON(w, map[string]any{"ok": ok})
}

func (s *Server) handleGuide(w http.ResponseWriter, r *http.Request) {
	data, err := webFS.ReadFile("web/guide.html")
	if err != nil {
		http.Error(w, err.Error(), 500)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write(data)
}

func (s *Server) handleOpenExt(w http.ResponseWriter, r *http.Request) {
	dir := filepath.Join(exeDir, "extension")
	openFolderPath(dir)
	writeJSON(w, map[string]any{"ok": true, "dir": dir})
}

// handleOpenExtPage opens the browser's extensions page (Chrome/Edge).
func (s *Server) handleOpenExtPage(w http.ResponseWriter, r *http.Request) {
	opened := openExtensionsPage()
	writeJSON(w, map[string]any{"ok": opened})
}

func openExtensionsPage() bool {
	if runtime.GOOS == "windows" {
		candidates := []struct{ exe, page string }{
			{filepath.Join(os.Getenv("ProgramFiles"), `Google\Chrome\Application\chrome.exe`), "chrome://extensions"},
			{filepath.Join(os.Getenv("ProgramFiles(x86)"), `Google\Chrome\Application\chrome.exe`), "chrome://extensions"},
			{filepath.Join(os.Getenv("LOCALAPPDATA"), `Google\Chrome\Application\chrome.exe`), "chrome://extensions"},
			{filepath.Join(os.Getenv("ProgramFiles(x86)"), `Microsoft\Edge\Application\msedge.exe`), "edge://extensions"},
			{filepath.Join(os.Getenv("ProgramFiles"), `Microsoft\Edge\Application\msedge.exe`), "edge://extensions"},
		}
		opened := false
		for _, c := range candidates {
			if _, err := os.Stat(c.exe); err == nil {
				if exec.Command(c.exe, c.page).Start() == nil {
					opened = true
				}
				break // one browser is enough
			}
		}
		return opened
	}
	for _, name := range []string{"google-chrome", "chromium", "chromium-browser", "microsoft-edge"} {
		if p, err := exec.LookPath(name); err == nil {
			return exec.Command(p, "chrome://extensions").Start() == nil
		}
	}
	return false
}

func (s *Server) handleClear(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	keep := []int{}
	for _, id := range s.order {
		j := s.jobs[id]
		if j.Status == "downloading" || j.Status == "queued" || j.Status == "paused" {
			keep = append(keep, id)
		} else {
			delete(s.jobs, id)
		}
	}
	s.order = keep
	writeJSON(w, map[string]any{"ok": true})
}

func (s *Server) handleSettings(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodPost {
		var req struct{ Dir string `json:"dir"` }
		_ = json.NewDecoder(r.Body).Decode(&req)
		if strings.TrimSpace(req.Dir) != "" {
			s.mu.Lock()
			s.downloadDir = strings.TrimSpace(req.Dir)
			s.mu.Unlock()
			_ = os.MkdirAll(s.downloadDir, 0o755)
		}
	}
	writeJSON(w, map[string]any{"ok": true, "dir": s.downloadDir})
}

func (s *Server) handleOpenFolder(w http.ResponseWriter, r *http.Request) {
	_ = os.MkdirAll(s.downloadDir, 0o755)
	openFolderPath(s.downloadDir)
	writeJSON(w, map[string]any{"ok": true})
}

func (s *Server) handleUpdate(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 120*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, ytdlpPath, "-U")
	hideWindow(cmd)
	out, err := cmd.CombinedOutput()
	msg := strings.TrimSpace(string(out))
	if err != nil {
		writeJSON(w, map[string]any{"ok": false, "error": msg + " " + err.Error()})
		return
	}
	writeJSON(w, map[string]any{"ok": true, "message": msg})
}

func (s *Server) handleQuit(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, map[string]any{"ok": true})
	go func() {
		time.Sleep(300 * time.Millisecond)
		os.Exit(0)
	}()
}

// handleShow brings the app window to the front (extension "open app").
func (s *Server) handleShow(w http.ResponseWriter, r *http.Request) {
	showWindow()
	writeJSON(w, map[string]any{"ok": true})
}

// ---------- Download worker ----------

func (s *Server) worker() {
	for job := range s.queue {
		if job.Kind == "file" {
			s.runFileJob(job)
		} else {
			s.runJob(job)
		}
	}
}

func formatSelector(quality string) (string, []string) {
	switch quality {
	case "1080":
		return "bv*[height<=1080]+ba/b[height<=1080]/b", nil
	case "720":
		return "bv*[height<=720]+ba/b[height<=720]/b", nil
	case "480":
		return "bv*[height<=480]+ba/b[height<=480]/b", nil
	case "360":
		return "bv*[height<=360]+ba/b[height<=360]/b", nil
	case "audio":
		return "ba/b", []string{"-x", "--audio-format", "mp3", "--audio-quality", "0"}
	default:
		return "bv*+ba/b", nil
	}
}

type attempt struct {
	url   string
	extra []string
	label string
}

// runJob tries a chain of strategies until one succeeds:
// direct URL → page URL → media links scraped from the page →
// the same page with the user's browser cookies (for login-walled sites
// the user already has access to in their own browser).
func (s *Server) runJob(job *Job) {
	s.mu.Lock()
	dir := s.downloadDir
	origURL := job.URL
	pageURL := job.PageURL
	s.mu.Unlock()

	attempts := []attempt{{url: origURL, label: "direct"}}
	if isHTTPURL(pageURL) && pageURL != origURL {
		attempts = append(attempts, attempt{url: pageURL, label: "page"})
	}
	scraped, cookiesTried := false, false
	for i := 0; i < len(attempts); i++ {
		att := attempts[i]
		s.mu.Lock()
		job.URL = att.url
		job.Error = ""
		job.Percent = 0
		job.Speed = ""
		job.ETA = ""
		s.mu.Unlock()
		log.Printf("job %d: attempt %s %s", job.ID, att.label, att.url)
		if status := s.runAttempt(job, dir, att); status != "error" {
			return // done, paused or cancelled: runAttempt already finished the job
		}
		if !scraped {
			scraped = true
			src := pageURL
			if !isHTTPURL(src) {
				src = origURL
			}
			for _, c := range scrapeMedia(src) {
				if c != origURL && c != pageURL {
					attempts = append(attempts, attempt{url: c, label: "scraped"})
				}
			}
			continue
		}
		if !cookiesTried {
			cookiesTried = true
			src := pageURL
			if !isHTTPURL(src) {
				src = origURL
			}
			attempts = append(attempts,
				attempt{url: src, extra: []string{"--cookies-from-browser", "chrome"}, label: "cookies-chrome"},
				attempt{url: src, extra: []string{"--cookies-from-browser", "edge"}, label: "cookies-edge"})
		}
	}
	// Last resort: if the link points at a plain file (zip, pdf, ...),
	// download it directly with the file engine.
	if looksLikeFile(origURL) {
		log.Printf("job %d: falling back to file download for %s", job.ID, origURL)
		s.mu.Lock()
		job.Kind = "file"
		job.URL = origURL
		s.mu.Unlock()
		s.runFileJob(job)
		return
	}
	s.mu.Lock()
	msg := job.Error
	s.mu.Unlock()
	if strings.Contains(msg, "Unsupported URL") || msg == "" {
		msg = "এই পেজ থেকে সরাসরি ভিডিও পাওয়া যায়নি। ব্রাউজারে পেজটা খুলে ভিডিওটা চালু করুন, তারপর FastGrab এক্সটেনশন থেকে ডাউনলোড পাঠান — এক্সটেনশন চলমান ভিডিওর আসল স্ট্রিম খুঁজে নেবে। লগইন লাগলে ব্রাউজারে লগইন করা থাকতে হবে।"
	}
	s.finish(job, "error", msg)
}

// runAttempt runs yt-dlp once. Returns "done", "paused", "cancelled" or
// "error" (the raw error text is left in job.Error for the caller).
func (s *Server) runAttempt(job *Job, dir string, att attempt) string {
	ctx, cancel := context.WithCancel(context.Background())
	s.mu.Lock()
	job.cancel = cancel
	job.Status = "downloading"
	s.mu.Unlock()
	defer cancel()

	format, extra := formatSelector(job.Quality)
	args := []string{
		"-f", format,
		"--newline", "--progress",
		"--progress-template", "FGPROG|%(progress._percent_str)s|%(progress._speed_str)s|%(progress._eta_str)s|%(progress._total_bytes_str)s",
		"--print", "after_move:FGFILE:%(filepath)s",
		"--print", "before_dl:FGTITLE:%(title)s",
		"--continue",
		"-N", "8", "--concurrent-fragments", "8",
		"--retries", "10", "--fragment-retries", "10",
		"--merge-output-format", "mp4",
		"--ffmpeg-location", ffmpegDir,
		"-o", filepath.Join(dir, "%(title)s [%(id)s].%(ext)s"),
		"--no-warnings",
	}
	if job.Playlist {
		args = append(args, "--yes-playlist")
	} else {
		args = append(args, "--no-playlist")
	}
	args = append(args, extra...)
	args = append(args, att.extra...)
	args = append(args, att.url)

	log.Printf("job %d: %s %s", job.ID, ytdlpPath, strings.Join(args, " "))
	cmd := exec.Command(ytdlpPath, args...)
	hideWindow(cmd)
	stdout, _ := cmd.StdoutPipe()
	stderr, _ := cmd.StderrPipe()
	if err := cmd.Start(); err != nil {
		s.mu.Lock()
		job.Error = err.Error()
		s.mu.Unlock()
		return "error"
	}
	go func() {
		<-ctx.Done()
		killTree(cmd)
	}()
	go s.scan(job, stderr, true)
	s.scan(job, stdout, false)
	err := cmd.Wait()
	if err == nil {
		s.finish(job, "done", "")
		return "done"
	}
	if ctx.Err() != nil {
		s.mu.Lock()
		paused := job.PauseReq
		s.mu.Unlock()
		if paused {
			s.finish(job, "paused", "")
			return "paused"
		}
		s.finish(job, "cancelled", "")
		return "cancelled"
	}
	s.mu.Lock()
	if job.Error == "" {
		job.Error = err.Error()
	}
	s.mu.Unlock()
	return "error"
}

var (
	reMediaURL = regexp.MustCompile(`https?://[^\s"'<>\\]+?\.(?:m3u8|mpd|mp4|webm|mov|mkv|m4v|m4a|mp3)(?:\?[^\s"'<>\\]*)?`)
	reSrcMedia = regexp.MustCompile(`(?i)(?:src|href)=["']([^"']+?\.(?:m3u8|mpd|mp4|webm|mov|mkv|m4v|m4a|mp3)(?:\?[^"']*)?)["']`)
	reJSONMedia = regexp.MustCompile(`"(?:contentUrl|videoUrl|streamUrl|file|source|src|url)"\s*:\s*"([^"]+?\.(?:m3u8|mpd|mp4|webm|mov|mkv|m4v|m4a|mp3)(?:\?[^"]*)?)"`)
	reYTEmbed  = regexp.MustCompile(`(?:youtube\.com/embed/|youtube-nocookie\.com/embed/|youtu\.be/)([A-Za-z0-9_-]{6,})`)
	reVMEmbed  = regexp.MustCompile(`(?:player\.vimeo\.com/video/|vimeo\.com/video/)(\d+)`)
	reDMEmbed  = regexp.MustCompile(`dailymotion\.com/embed/video/([A-Za-z0-9]+)`)
	reFBEmbed  = regexp.MustCompile(`facebook\.com/plugins/video\.php\?href=([^"'&]+)`)
	reIframeEmbed = regexp.MustCompile(`(?i)<iframe[^>]+src=["'](https?://[^"']*(?:embed|player|/e/|/v/)[^"']*)["']`)
	reOGVideo  = regexp.MustCompile(`(?i)<meta[^>]+content=["']([^"']+)["'][^>]+(?:property|name)=["'](?:og:video(?::url|:secure_url)?|twitter:player:stream)["']|<meta[^>]+(?:property|name)=["'](?:og:video(?::url|:secure_url)?|twitter:player:stream)["'][^>]+content=["']([^"']+)["']`)
)

// scrapeMedia fetches a page and extracts likely video URLs from its HTML:
// direct media links, embedded players (YouTube/Vimeo/Dailymotion) and
// og:video tags. Used when yt-dlp cannot handle the page itself.
func scrapeMedia(pageURL string) []string {
	client := &http.Client{Timeout: 20 * time.Second}
	req, err := http.NewRequest("GET", pageURL, nil)
	if err != nil {
		return nil
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/126.0 Safari/537.36")
	req.Header.Set("Accept", "text/html,application/xhtml+xml")
	resp, err := client.Do(req)
	if err != nil {
		return nil
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 3<<20))
	if err != nil {
		return nil
	}
	page := html.UnescapeString(strings.ReplaceAll(string(body), `\/`, "/"))
	base, _ := url.Parse(pageURL)

	seen := map[string]bool{}
	var found []string
	add := func(u string) {
		u = strings.Trim(u, `"'<> `)
		if u == "" {
			return
		}
		if base != nil {
			if ref, err := url.Parse(u); err == nil {
				u = base.ResolveReference(ref).String()
			}
		}
		if isHTTPURL(u) && !seen[u] {
			seen[u] = true
			found = append(found, u)
		}
	}
	for _, m := range reMediaURL.FindAllString(page, 25) {
		add(m)
	}
	for _, m := range reSrcMedia.FindAllStringSubmatch(page, 25) {
		add(m[1])
	}
	for _, m := range reJSONMedia.FindAllStringSubmatch(page, 25) {
		add(m[1])
	}
	for _, m := range reOGVideo.FindAllStringSubmatch(page, 5) {
		if m[1] != "" {
			add(m[1])
		} else {
			add(m[2])
		}
	}
	for _, m := range reYTEmbed.FindAllStringSubmatch(page, 5) {
		add("https://www.youtube.com/watch?v=" + m[1])
	}
	for _, m := range reVMEmbed.FindAllStringSubmatch(page, 5) {
		add("https://vimeo.com/" + m[1])
	}
	for _, m := range reDMEmbed.FindAllStringSubmatch(page, 5) {
		add("https://www.dailymotion.com/video/" + m[1])
	}
	for _, m := range reFBEmbed.FindAllStringSubmatch(page, 5) {
		if dec, err := url.QueryUnescape(m[1]); err == nil {
			add(dec)
		}
	}
	for _, m := range reIframeEmbed.FindAllStringSubmatch(page, 10) {
		l := strings.ToLower(m[1])
		if strings.Contains(l, "youtube") || strings.Contains(l, "vimeo") || strings.Contains(l, "dailymotion") || strings.Contains(l, "facebook") {
			continue // handled by the specific embed patterns above
		}
		add(m[1])
	}
	// Prefer streams (m3u8), then direct files, then embed pages.
	sort.SliceStable(found, func(i, j int) bool {
		rank := func(u string) int {
			l := strings.ToLower(u)
			switch {
			case strings.Contains(l, ".m3u8") || strings.Contains(l, ".mpd"):
				return 0
			case strings.Contains(l, ".mp4") || strings.Contains(l, ".webm") || strings.Contains(l, ".mov") || strings.Contains(l, ".mkv") || strings.Contains(l, ".m4v"):
				return 1
			case strings.Contains(l, ".mp3") || strings.Contains(l, ".m4a"):
				return 2
			default:
				return 3
			}
		}
		return rank(found[i]) < rank(found[j])
	})
	if len(found) > 10 {
		found = found[:10]
	}
	if len(found) > 0 {
		log.Printf("scrape %s -> %v", pageURL, found)
	}
	return found
}

func (s *Server) scan(job *Job, r io.Reader, isErr bool) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64*1024), 1024*1024)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		s.mu.Lock()
		switch {
		case strings.HasPrefix(line, "FGPROG|"):
			parts := strings.Split(line, "|")
			if len(parts) >= 5 {
				pct := strings.TrimSpace(strings.TrimSuffix(parts[1], "%"))
				if v, err := strconv.ParseFloat(pct, 64); err == nil {
					job.Percent = v
				}
				job.Speed = strings.TrimSpace(parts[2])
				job.ETA = strings.TrimSpace(parts[3])
				job.Size = strings.TrimSpace(parts[4])
			}
		case strings.HasPrefix(line, "FGFILE:"):
			job.File = strings.TrimPrefix(line, "FGFILE:")
		case strings.HasPrefix(line, "FGTITLE:"):
			if job.Title == "" {
				job.Title = strings.TrimPrefix(line, "FGTITLE:")
			}
		case strings.Contains(line, "[download] Destination:"):
			job.File = strings.TrimSpace(strings.SplitN(line, "Destination:", 2)[1])
		default:
			job.Log = append(job.Log, line)
			if len(job.Log) > 30 {
				job.Log = job.Log[len(job.Log)-30:]
			}
			if isErr && (strings.Contains(line, "ERROR") || strings.Contains(line, "error")) {
				job.Error = line
			}
		}
		s.mu.Unlock()
	}
}

func (s *Server) finish(job *Job, status, msg string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	job.Status = status
	if status == "done" {
		job.Percent = 100
	}
	if msg != "" {
		if status == "error" {
			job.Error = friendlyError(msg)
		} else {
			job.Error = msg
		}
	}
	log.Printf("job %d finished: %s %s", job.ID, status, msg)
}
