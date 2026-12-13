package homekit

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
	"net/http"
	"path"
	"sync"
	"time"

	"github.com/waynezhang/homekit-proxy/web"
)

func (m *HMManager) startUIHandler() {
	mux := m.server.ServeMux()
	// The manifest, icons, stylesheet and scripts are public: the login page
	// and the home screen need them before anyone signs in.
	mux.HandleFunc("/manifest.json", allowMethod(http.MethodGet, serveWebFile("manifest.json")))
	mux.HandleFunc("/app.css", allowMethod(http.MethodGet, serveWebFile("app.css")))
	for _, dir := range []string{"icons", "vendor"} {
		names, _ := fs.Glob(web.FS, dir+"/*")
		for _, name := range names {
			mux.HandleFunc("/"+name, allowMethod(http.MethodGet, serveWebFile(name)))
		}
	}
	mux.HandleFunc("/", allowMethod(http.MethodGet, m.authManager.RequireAuth(serveWebFile("index.html"))))
}

// serveWebFile serves one file of the embedded web UI. Browsers revalidate it
// on every use, by its ETag, so a new deploy reaches them at once and an
// unchanged file costs only a 304.
func serveWebFile(name string) http.HandlerFunc {
	return func(res http.ResponseWriter, req *http.Request) {
		f, err := loadWebFile(name)
		if err != nil {
			http.NotFound(res, req)
			return
		}
		res.Header().Set("ETag", f.etag)
		res.Header().Set("Cache-Control", "no-cache")
		if path.Ext(name) == ".html" {
			res.Header().Set("Content-Type", "text/html; charset=utf-8")
		}
		http.ServeContent(res, req, name, time.Time{}, bytes.NewReader(f.data))
	}
}

type webFile struct {
	data []byte
	etag string
}

var webFiles sync.Map // name → *webFile

func loadWebFile(name string) (*webFile, error) {
	if f, ok := webFiles.Load(name); ok {
		return f.(*webFile), nil
	}
	data, err := web.FS.ReadFile(name)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(data)
	f := &webFile{data: data, etag: `"` + hex.EncodeToString(sum[:8]) + `"`}
	webFiles.Store(name, f)
	return f, nil
}
