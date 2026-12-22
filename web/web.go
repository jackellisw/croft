// Package web holds Croft's page, built from the TypeScript beside it.
package web

import (
	"embed"
	"io/fs"
)

// Vite writes the page to dist. The folder is in the repository with only a
// .gitkeep, so that Go can build Croft before anyone has built the page.
//
//go:embed all:dist
var dist embed.FS

// Page returns the built page. It reports false if this copy of Croft was built without one.
func Page() (fs.FS, bool) {
	page, err := fs.Sub(dist, "dist")
	if err != nil {
		return nil, false
	}
	_, err = fs.Stat(page, "index.html")
	return page, err == nil
}
