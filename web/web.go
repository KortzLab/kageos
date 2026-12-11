// Package web embeds the production build of the frontend.
//
// Run `npm run build` in this directory before compiling kaged; `make build`
// and `make check` do this for you.
package web

import (
	"embed"
	"io/fs"
)

//go:embed all:dist
var dist embed.FS

// Files returns the contents of dist/.
func Files() (fs.FS, error) {
	return fs.Sub(dist, "dist")
}
