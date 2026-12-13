// Package web holds the web UI, embedded in the binary so it always matches
// the code that serves it and needs no files beside it.
package web

import "embed"

//go:embed index.html login.html manifest.json app.css icons vendor
var FS embed.FS
