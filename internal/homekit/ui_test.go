package homekit

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestServeWebFileRevalidatesByETag(t *testing.T) {
	h := serveWebFile("app.css")

	res := httptest.NewRecorder()
	h(res, httptest.NewRequest(http.MethodGet, "/app.css", nil))
	if res.Code != http.StatusOK {
		t.Fatalf("status %d, want 200", res.Code)
	}
	if ct := res.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/css") {
		t.Errorf("Content-Type %q, want text/css", ct)
	}
	etag := res.Header().Get("ETag")
	if etag == "" || res.Header().Get("Cache-Control") != "no-cache" {
		t.Fatalf("want an ETag and Cache-Control no-cache, got %q, %q", etag, res.Header().Get("Cache-Control"))
	}

	req := httptest.NewRequest(http.MethodGet, "/app.css", nil)
	req.Header.Set("If-None-Match", etag)
	res = httptest.NewRecorder()
	h(res, req)
	if res.Code != http.StatusNotModified {
		t.Errorf("status %d for an unchanged file, want 304", res.Code)
	}
}

func TestServeWebFileServesPagesAsHTML(t *testing.T) {
	res := httptest.NewRecorder()
	serveWebFile("login.html")(res, httptest.NewRequest(http.MethodGet, "/login", nil))
	if res.Code != http.StatusOK || res.Header().Get("Content-Type") != "text/html; charset=utf-8" {
		t.Fatalf("got %d %q", res.Code, res.Header().Get("Content-Type"))
	}
	if !strings.Contains(res.Body.String(), `href="/app.css"`) {
		t.Error("login page does not load the built stylesheet")
	}
}
