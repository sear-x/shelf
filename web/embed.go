// Package web embeds the Shelf UI (plain HTML, CSS and JS; no build step).
package web

import "embed"

// The PNG icons and favicon.ico are drawn by internal/appicon; regenerate them with
// `go generate ./web` after changing the design.
//
//go:generate go run ../cmd/genicons -dir .

// FS holds the UI files served at /.
//
//go:embed index.html app.css favicon.svg favicon.ico icon-*.png manifest.webmanifest *.js
var FS embed.FS

// ICO returns the multi-size Shelf icon (16 to 256 px) used for the window, taskbar
// and Start menu shortcut.
func ICO() []byte {
	b, _ := FS.ReadFile("favicon.ico") // embedded at build time, so it cannot be missing
	return b
}
