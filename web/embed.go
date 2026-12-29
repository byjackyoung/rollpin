package web

import (
	"embed"
	"io/fs"
)

//go:embed all:dist
var distFS embed.FS

// DistFS returns the embedded production Vue 3 SPA rooted at dist/, or nil
// if the frontend bundle has not been compiled yet (e.g. during bare `go test`).
func DistFS() fs.FS {
	sub, err := fs.Sub(distFS, "dist")
	if err != nil {
		return nil
	}
	f, err := sub.Open("index.html")
	if err != nil {
		return nil
	}
	_ = f.Close()
	return sub
}
