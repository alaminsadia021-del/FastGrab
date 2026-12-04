package main

import "testing"

func TestSanitizeHeaders(t *testing.T) {
	in := map[string]string{
		"cookie":         "session=abc; x=1",
		"Referer":        "https://example.com/page",
		"user-agent":     "TestUA/1.0",
		"X-Custom":       "nope",
		"Accept-Language": "bn,en",
		"Cookie2":        "bad",
	}
	out := sanitizeHeaders(in)
	if out["Cookie"] != "session=abc; x=1" {
		t.Fatalf("cookie lost: %v", out)
	}
	if out["Referer"] != "https://example.com/page" || out["User-Agent"] != "TestUA/1.0" || out["Accept-Language"] != "bn,en" {
		t.Fatalf("allowed headers wrong: %v", out)
	}
	if _, ok := out["X-Custom"]; ok {
		t.Fatal("custom header not filtered")
	}
	if _, ok := out["Cookie2"]; ok {
		t.Fatal("Cookie2 not filtered")
	}
	if sanitizeHeaders(nil) != nil || sanitizeHeaders(map[string]string{"X": "y"}) != nil {
		t.Fatal("empty result should be nil")
	}
	bad := sanitizeHeaders(map[string]string{"Referer": "https://a\r\nInjected: 1"})
	if bad["Referer"] != "https://aInjected: 1" {
		t.Fatalf("CRLF not stripped: %q", bad["Referer"])
	}
}
