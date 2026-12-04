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
<meta name="twitter:player:stream" content="https://cdn.example.com/tw.mp4">
<script type="application/ld+json">{"@type":"VideoObject","contentUrl":"media/movie.mpd"}</script>
</head><body>
<script>var cfg={"file":"http:\/\/cdn.example.com\/v\/lesson.m3u8?tok=abc&amp;x=1"};</script>
<iframe src="https://www.youtube.com/embed/abcDEF12345"></iframe>
<iframe src="https://player.example.net/embed/xyz99"></iframe>
<iframe src="https://www.facebook.com/plugins/video.php?href=https%3A%2F%2Fwww.facebook.com%2Fwatch%2F%3Fv%3D123456"></iframe>
<video><source src="rel/clip.webm"></video>
</body></html>`))
	}))
	defer srv.Close()
	got := scrapeMedia(srv.URL + "/lesson")
	joined := strings.Join(got, " ")
	for _, want := range []string{"lesson.m3u8", "og.mp4", "youtube.com/watch?v=abcDEF12345", "rel/clip.webm", "tw.mp4", "media/movie.mpd", "player.example.net/embed/xyz99", "facebook.com/watch"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("missing %q in %v", want, got)
		}
	}
	if !strings.Contains(got[0], ".m3u8") {
		t.Fatalf("m3u8 should rank first, got %v", got)
	}
}

func TestIsDirectFileURL(t *testing.T) {
	yes := []string{
		"https://example.com/app.exe", "https://example.com/app.APK?dl=1",
		"https://cdn.example.com/files/movie.mp4", "https://example.com/a/b.zip",
		"https://example.com/doc.pdf", "https://example.com/song.mp3",
	}
	no := []string{
		"https://www.youtube.com/watch?v=abc", "https://example.com/video",
		"https://cdn.example.com/stream.m3u8", "https://cdn.example.com/manifest.mpd",
		"https://example.com/page?file=a.exe",
	}
	for _, u := range yes {
		if !isDirectFileURL(u) {
			t.Fatalf("expected direct file: %s", u)
		}
	}
	for _, u := range no {
		if isDirectFileURL(u) {
			t.Fatalf("expected not direct file: %s", u)
		}
	}
}
