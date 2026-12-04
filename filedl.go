package main

// General-purpose file downloads ("যেকোনো ফাইল"): fast segmented HTTP
// downloads with Range requests, pause/resume, live speed and ETA —
// for any direct file link (zip, pdf, exe, mp4, ...), not just videos.

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type filePart struct {
	start, end int64 // inclusive end; end<0 means "to EOF"
	done       int64 // bytes written so far (atomic access via mu below)
}

type fileState struct {
	probed    bool
	filename  string
	total     int64 // -1 when unknown
	ranges    bool
	partPath  string
	parts     []*filePart
	downloaded int64 // atomic
	noRange   atomic.Bool
}

type fileProbe struct {
	Filename    string
	Size        int64
	ContentType string
	Resumable   bool
	Attachment  bool
	Status      int
}

var fileClient = &http.Client{}

const defaultFileUA = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) FastGrab/1.0.0"

// sanitizeHeaders keeps only the headers a browser download may need
// (session cookie, referer, user agent) and caps their sizes.
func sanitizeHeaders(in map[string]string) map[string]string {
	if len(in) == 0 {
		return nil
	}
	allowed := map[string]int{"Cookie": 16384, "Referer": 2048, "User-Agent": 512, "Accept-Language": 256}
	out := map[string]string{}
	for k, v := range in {
		ck := http.CanonicalHeaderKey(strings.TrimSpace(k))
		max, ok := allowed[ck]
		if !ok {
			continue
		}
		v = strings.TrimSpace(strings.NewReplacer("\r", "", "\n", "").Replace(v))
		if v == "" {
			continue
		}
		if len(v) > max {
			v = v[:max]
		}
		out[ck] = v
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func applyHeaders(req *http.Request, headers map[string]string) {
	req.Header.Set("User-Agent", defaultFileUA)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
}

func probeFile(rawurl string, headers map[string]string) (*fileProbe, error) {
	p := &fileProbe{Size: -1}
	req, err := http.NewRequest(http.MethodHead, rawurl, nil)
	if err != nil {
		return nil, err
	}
	applyHeaders(req, headers)
	resp, err := fileClient.Do(req)
	if err != nil {
		return nil, err
	}
	resp.Body.Close()
	p.Status = resp.StatusCode
	if resp.StatusCode == http.StatusMethodNotAllowed || resp.StatusCode == http.StatusNotImplemented {
		// Fall back to a 1-byte range GET.
		req2, _ := http.NewRequest(http.MethodGet, rawurl, nil)
		req2.Header.Set("Range", "bytes=0-0")
		applyHeaders(req2, headers)
		resp2, err := fileClient.Do(req2)
		if err != nil {
			return nil, err
		}
		io.Copy(io.Discard, io.LimitReader(resp2.Body, 4096))
		resp2.Body.Close()
		resp = resp2
		p.Status = resp.StatusCode
		if resp.StatusCode == http.StatusPartialContent {
			p.Resumable = true
			if cr := resp.Header.Get("Content-Range"); cr != "" {
				if i := strings.LastIndex(cr, "/"); i >= 0 {
					if n, err := strconv.ParseInt(strings.TrimSpace(cr[i+1:]), 10, 64); err == nil {
						p.Size = n
					}
				}
			}
		}
	}
	if p.Status >= 400 {
		return p, fmt.Errorf("সার্ভার %d দিয়েছে — লিংকটা ঠিক আছে কিনা দেখুন", p.Status)
	}
	if resp.ContentLength >= 0 && p.Size < 0 {
		p.Size = resp.ContentLength
	}
	p.ContentType = resp.Header.Get("Content-Type")
	if strings.Contains(strings.ToLower(resp.Header.Get("Accept-Ranges")), "bytes") {
		p.Resumable = true
	}
	if cd := resp.Header.Get("Content-Disposition"); cd != "" {
		if _, params, err := mime.ParseMediaType(cd); err == nil {
			if fn := params["filename"]; fn != "" {
				p.Filename = fn
			}
			if strings.Contains(strings.ToLower(cd), "attachment") {
				p.Attachment = true
			}
		}
	}
	if p.Filename == "" {
		if u, err := url.Parse(rawurl); err == nil {
			base := path.Base(u.Path)
			if base != "/" && base != "." {
				if dec, err := url.PathUnescape(base); err == nil {
					base = dec
				}
				p.Filename = base
			}
		}
	}
	if p.Filename == "" {
		p.Filename = "download"
	}
	p.Filename = sanitizeFilename(p.Filename)
	// Confirm range support when the size is known but Accept-Ranges absent.
	if !p.Resumable && p.Size > 0 {
		req3, _ := http.NewRequest(http.MethodGet, rawurl, nil)
		req3.Header.Set("Range", "bytes=0-0")
		applyHeaders(req3, headers)
		if resp3, err := fileClient.Do(req3); err == nil {
			io.Copy(io.Discard, io.LimitReader(resp3.Body, 4096))
			resp3.Body.Close()
			if resp3.StatusCode == http.StatusPartialContent {
				p.Resumable = true
			}
		}
	}
	return p, nil
}

func sanitizeFilename(name string) string {
	name = strings.TrimSpace(name)
	repl := strings.NewReplacer("/", "_", "\\", "_", "<", "_", ">", "_", ":", "_", "\"", "_", "|", "_", "?", "_", "*", "_")
	name = repl.Replace(name)
	var b strings.Builder
	for _, r := range name {
		if r < 32 {
			continue
		}
		b.WriteRune(r)
	}
	name = strings.Trim(b.String(), " .")
	if name == "" {
		name = "download"
	}
	if len([]rune(name)) > 180 {
		ext := filepath.Ext(name)
		base := []rune(strings.TrimSuffix(name, ext))
		if len(base) > 160 {
			base = base[:160]
		}
		name = string(base) + ext
	}
	return name
}

func humanSize(n int64) string {
	if n < 0 {
		return "জানা নেই"
	}
	units := []string{"B", "KB", "MB", "GB", "TB"}
	f := float64(n)
	i := 0
	for f >= 1024 && i < len(units)-1 {
		f /= 1024
		i++
	}
	if i == 0 {
		return fmt.Sprintf("%d B", n)
	}
	return fmt.Sprintf("%.1f %s", f, units[i])
}

func uniquePath(dir, name string) string {
	p := filepath.Join(dir, name)
	if _, err := os.Stat(p); os.IsNotExist(err) {
		return p
	}
	ext := filepath.Ext(name)
	base := strings.TrimSuffix(name, ext)
	for i := 1; ; i++ {
		p = filepath.Join(dir, fmt.Sprintf("%s (%d)%s", base, i, ext))
		if _, err := os.Stat(p); os.IsNotExist(err) {
			return p
		}
	}
}

var directFileExts = map[string]bool{
	".exe": true, ".apk": true, ".msi": true, ".dmg": true, ".iso": true, ".bin": true,
	".zip": true, ".rar": true, ".7z": true, ".tar": true, ".gz": true, ".xz": true, ".bz2": true,
	".pdf": true, ".epub": true, ".doc": true, ".docx": true, ".xls": true, ".xlsx": true, ".ppt": true, ".pptx": true,
	".mp4": true, ".mkv": true, ".webm": true, ".mov": true, ".m4v": true, ".avi": true,
	".mp3": true, ".m4a": true, ".wav": true, ".flac": true, ".ogg": true,
	".jpg": true, ".jpeg": true, ".png": true, ".gif": true, ".webp": true,
	".txt": true, ".csv": true,
}

// isDirectFileURL reports whether the URL path ends in a known file
// extension, so the download can skip video extraction entirely.
// Streaming manifests (.m3u8/.mpd) are excluded: yt-dlp handles those.
func isDirectFileURL(rawurl string) bool {
	u, err := url.Parse(rawurl)
	if err != nil {
		return false
	}
	return directFileExts[strings.ToLower(path.Ext(u.Path))]
}

// looksLikeFile decides whether a URL points at a downloadable file
// (used as the fallback when video extraction fails).
func looksLikeFile(rawurl string) bool {
	p, err := probeFile(rawurl, nil)
	if err != nil || p == nil {
		return false
	}
	if p.Attachment {
		return true
	}
	ct := strings.ToLower(p.ContentType)
	if ct != "" && !strings.Contains(ct, "text/html") && !strings.Contains(ct, "application/xhtml") {
		return true
	}
	ext := strings.ToLower(filepath.Ext(p.Filename))
	return directFileExts[ext]
}

func (s *Server) handleFileInfo(w http.ResponseWriter, r *http.Request) {
	var req struct {
		URL string `json:"url"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	u := strings.TrimSpace(req.URL)
	if !isHTTPURL(u) {
		writeJSON(w, map[string]any{"ok": false, "error": "সঠিক লিংক দিন — লিংকটা https:// দিয়ে শুরু হতে হবে।"})
		return
	}
	p, err := probeFile(u, nil)
	if err != nil {
		writeJSON(w, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	writeJSON(w, map[string]any{
		"ok": true, "filename": p.Filename, "size": p.Size, "sizeText": humanSize(p.Size),
		"contentType": p.ContentType, "resumable": p.Resumable,
	})
}

func (s *Server) runFileJob(job *Job) {
	s.mu.Lock()
	dir := s.downloadDir
	job.Status = "downloading"
	job.Error = ""
	s.mu.Unlock()

	ctx, cancel := context.WithCancel(context.Background())
	s.mu.Lock()
	job.cancel = cancel
	s.mu.Unlock()
	defer cancel()

	st := job.fstate
	if st == nil {
		st = &fileState{total: -1}
		job.fstate = st
	}
	if !st.probed {
		probe, err := probeFile(job.URL, job.Headers)
		if err != nil {
			s.finish(job, "error", "ফাইলের তথ্য পাওয়া যায়নি: "+err.Error())
			return
		}
		st.filename = probe.Filename
		if job.FileName != "" {
			fn := sanitizeFilename(job.FileName)
			// An extensionless requested name loses to the probed name
			// when the probe knows a real extension.
			if filepath.Ext(fn) == "" && filepath.Ext(probe.Filename) != "" {
				fn = probe.Filename
			}
			st.filename = fn
		}
		st.total = probe.Size
		st.ranges = probe.Resumable
		st.partPath = filepath.Join(dir, st.filename+".fgpart")
		st.probed = true
		s.mu.Lock()
		job.Title = st.filename
		job.Size = humanSize(st.total)
		s.mu.Unlock()
	}
	if _, err := os.Stat(st.partPath); os.IsNotExist(err) {
		// Part file gone (deleted): restart from scratch.
		st.parts = nil
		atomic.StoreInt64(&st.downloaded, 0)
	}
	if st.parts == nil {
		st.parts = splitParts(st.total, st.ranges)
	}

	f, err := os.OpenFile(st.partPath, os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		s.finish(job, "error", "ফাইল তৈরি করা যায়নি: "+err.Error())
		return
	}
	if st.total > 0 {
		_ = f.Truncate(st.total)
	}

	stopMon := make(chan struct{})
	go s.fileMonitor(job, st, stopMon)

	var wg sync.WaitGroup
	var firstErr atomic.Value
	for _, part := range st.parts {
		wg.Add(1)
		go func(part *filePart) {
			defer wg.Done()
			if err := s.downloadPart(ctx, job, st, f, part); err != nil {
				if ctx.Err() == nil {
					firstErr.Store(err)
				}
			}
		}(part)
	}
	wg.Wait()
	close(stopMon)
	_ = f.Close()

	if ctx.Err() != nil {
		s.mu.Lock()
		paused := job.PauseReq
		s.mu.Unlock()
		if paused {
			s.finish(job, "paused", "")
		} else {
			s.finish(job, "cancelled", "")
		}
		return
	}
	if st.noRange.Load() && len(st.parts) > 1 {
		// Server ignored Range requests: restart as a single stream.
		st.parts = []*filePart{{start: 0, end: -1}}
		st.ranges = false
		atomic.StoreInt64(&st.downloaded, 0)
		st.noRange.Store(false)
		s.runFileJob(job)
		return
	}
	if e := firstErr.Load(); e != nil {
		s.finish(job, "error", "ডাউনলোডে সমস্যা হয়েছে: "+e.(error).Error()+" — \"আবার শুরু করো\" চাপলে যেখান থেকে থেমেছে সেখান থেকে চলবে।")
		return
	}
	finalPath := uniquePath(dir, st.filename)
	if err := os.Rename(st.partPath, finalPath); err != nil {
		s.finish(job, "error", "ফাইল সেভ করা যায়নি: "+err.Error())
		return
	}
	s.mu.Lock()
	job.File = finalPath
	job.Size = humanSize(st.total)
	s.mu.Unlock()
	s.finish(job, "done", "")
}

func splitParts(total int64, ranges bool) []*filePart {
	if !ranges || total <= 0 {
		return []*filePart{{start: 0, end: -1}}
	}
	const minPart = 1 << 20 // 1 MB
	n := int(total / minPart)
	if n > 8 {
		n = 8
	}
	if n < 1 {
		n = 1
	}
	parts := make([]*filePart, 0, n)
	chunk := total / int64(n)
	for i := 0; i < n; i++ {
		start := int64(i) * chunk
		end := start + chunk - 1
		if i == n-1 {
			end = total - 1
		}
		parts = append(parts, &filePart{start: start, end: end})
	}
	return parts
}

func (s *Server) downloadPart(ctx context.Context, job *Job, st *fileState, f *os.File, part *filePart) error {
	var lastErr error
	for attempt := 0; attempt < 4; attempt++ {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(time.Duration(attempt) * time.Second):
			}
		}
		err := s.downloadPartOnce(ctx, job, st, f, part)
		if err == nil {
			return nil
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		lastErr = err
	}
	return lastErr
}

func (s *Server) downloadPartOnce(ctx context.Context, job *Job, st *fileState, f *os.File, part *filePart) error {
	partLen := int64(-1)
	if part.end >= 0 {
		partLen = part.end - part.start + 1
		if part.done >= partLen {
			return nil
		}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, job.URL, nil)
	if err != nil {
		return err
	}
	applyHeaders(req, job.Headers)
	ranged := st.ranges && st.total > 0
	if ranged {
		from := part.start + part.done
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", from, part.end))
	} else if part.done > 0 && st.ranges {
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-", part.done))
	}
	resp, err := fileClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if ranged && resp.StatusCode == http.StatusOK {
		// Server ignored the Range header.
		st.noRange.Store(true)
		return fmt.Errorf("range not supported")
	}
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusPartialContent {
		return fmt.Errorf("সার্ভার %d দিয়েছে", resp.StatusCode)
	}
	buf := make([]byte, 64<<10)
	for {
		n, rerr := resp.Body.Read(buf)
		if n > 0 {
			off := part.start + part.done
			if _, werr := f.WriteAt(buf[:n], off); werr != nil {
				return werr
			}
			part.done += int64(n)
			atomic.AddInt64(&st.downloaded, int64(n))
			if partLen >= 0 && part.done >= partLen {
				return nil
			}
		}
		if rerr == io.EOF {
			if partLen >= 0 && part.done < partLen {
				return fmt.Errorf("সংযোগ মাঝপথে বন্ধ হয়ে গেছে")
			}
			return nil
		}
		if rerr != nil {
			return rerr
		}
	}
}

func (s *Server) fileMonitor(job *Job, st *fileState, stop chan struct{}) {
	var lastBytes int64
	lastTime := time.Now()
	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-stop:
			return
		case now := <-ticker.C:
			done := atomic.LoadInt64(&st.downloaded)
			elapsed := now.Sub(lastTime).Seconds()
			speed := 0.0
			if elapsed > 0 {
				speed = float64(done-lastBytes) / elapsed
			}
			lastBytes, lastTime = done, now
			s.mu.Lock()
			if st.total > 0 {
				job.Percent = float64(done) * 100 / float64(st.total)
				job.Size = humanSize(st.total)
				if speed > 0 {
					remain := float64(st.total-done) / speed
					job.ETA = fmtETA(remain)
				}
			} else {
				job.Size = humanSize(done) + " নামানো হয়েছে"
			}
			job.Speed = fmtSpeedText(speed)
			s.mu.Unlock()
		}
	}
}

func fmtSpeedText(bps float64) string {
	if bps >= 1e9 {
		return fmt.Sprintf("%.2f GB/s", bps/1e9)
	}
	if bps >= 1e6 {
		return fmt.Sprintf("%.2f MB/s", bps/1e6)
	}
	if bps >= 1e3 {
		return fmt.Sprintf("%.1f KB/s", bps/1e3)
	}
	return fmt.Sprintf("%.0f B/s", bps)
}

func fmtETA(sec float64) string {
	s := int(sec)
	if s < 60 {
		return fmt.Sprintf("%ds", s)
	}
	if s < 3600 {
		return fmt.Sprintf("%dm %02ds", s/60, s%60)
	}
	return fmt.Sprintf("%dh %02dm", s/3600, (s%3600)/60)
}
