package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestScrapeMedia(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(`<html><head>
<meta property="og:video" content="/og.mp4">
</head><body>
<script>var cfg={"file":"http:\/\/cdn.example.com\/v\/lesson.m3u8?tok=abc&amp;x=1"};</script>
<iframe src="https://www.youtube.com/embed/abcDEF12345"></iframe>
<video><source src="rel/clip.webm"></video>
</body></html>`))
	}))
	defer srv.Close()
	got := scrapeMedia(srv.URL + "/lesson")
	joined := strings.Join(got, " ")
	for _, want := range []string{"lesson.m3u8", "og.mp4", "youtube.com/watch?v=abcDEF12345", "rel/clip.webm"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("missing %q in %v", want, got)
		}
	}
	if !strings.Contains(got[0], ".m3u8") {
		t.Fatalf("m3u8 should rank first, got %v", got)
	}
}
