// Package web embeds the Shelf UI (plain HTML, CSS and JS; no build step).
package web

import "embed"

// FS holds the UI files served at /.
//
//go:embed index.html app.css favicon.svg icon-*.png manifest.webmanifest *.js
var FS embed.FS
