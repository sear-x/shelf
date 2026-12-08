// Package web embeds the Shelf UI (plain HTML, CSS and JS; no build step).
package web

import "embed"

// FS holds the UI files served at /.
//
//go:embed index.html app.css *.js
var FS embed.FS
