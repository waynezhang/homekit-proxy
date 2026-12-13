package web

import (
	"io/fs"
	"regexp"
	"strings"
	"testing"
)

// Every local file a page loads must be embedded, or the UI breaks only once
// deployed.
func TestPagesReferenceOnlyEmbeddedFiles(t *testing.T) {
	ref := regexp.MustCompile(`(?:src|href)="(/[^"]*)"`)
	for _, page := range []string{"index.html", "login.html"} {
		data, err := FS.ReadFile(page)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range ref.FindAllStringSubmatch(string(data), -1) {
			p := strings.TrimPrefix(m[1], "/")
			if p == "" || p == "login" {
				continue // routes, not files
			}
			if _, err := fs.Stat(FS, p); err != nil {
				t.Errorf("%s loads %s, which is not embedded", page, m[1])
			}
		}
		if strings.Contains(string(data), "cdn.") || strings.Contains(string(data), "unpkg.com") {
			t.Errorf("%s still loads something from a CDN", page)
		}
	}
}
