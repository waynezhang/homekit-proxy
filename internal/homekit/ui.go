package homekit

import (
	"net/http"
)

func (m *HMManager) startUIHandler() {
	m.server.ServeMux().HandleFunc("/manifest.json", allowMethod(http.MethodGet, func(res http.ResponseWriter, req *http.Request) {
		res.Header().Set("Content-Type", "application/json")
		http.ServeFile(res, req, "web/manifest.json")
	}))
	// App icons are public: the login page and the home screen need them
	// before anyone signs in.
	for _, name := range []string{"icon.svg", "icon-180.png", "icon-192.png", "icon-512.png"} {
		file := "web/icons/" + name
		m.server.ServeMux().HandleFunc("/icons/"+name, allowMethod(http.MethodGet, func(res http.ResponseWriter, req *http.Request) {
			res.Header().Set("Cache-Control", "public, max-age=86400")
			http.ServeFile(res, req, file)
		}))
	}
	m.server.ServeMux().HandleFunc("/", allowMethod(http.MethodGet, m.authManager.RequireAuth(func(res http.ResponseWriter, req *http.Request) {
		res.Header().Set("Content-Type", "text/html; charset=utf-8")
		http.ServeFile(res, req, "web/index.html")
	})))
}
