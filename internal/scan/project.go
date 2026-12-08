// Package scan indexes project folders. It is strictly read-only: nothing in this
// package may create, change, move or delete files (enforced by readonly_guard_test.go).
package scan

import (
	"crypto/sha256"
	"encoding/hex"
	"path/filepath"
	"strings"
	"time"
)

// Project is one indexed folder.
type Project struct {
	ID       string    `json:"id"`
	Name     string    `json:"name"`
	Path     string    `json:"path"`
	Root     string    `json:"root"`
	Tools    []string  `json:"tools"`
	Git      GitInfo   `json:"git"`
	Size     SizeInfo  `json:"size"`
	Modified time.Time `json:"modified"` // newest of: folder itself, any file outside .git and bloat
}

// SizeInfo is the result of walking a project folder.
type SizeInfo struct {
	Done      bool       `json:"done"`  // a size walk finished for this project
	Stale     bool       `json:"stale"` // value comes from the cache and is being refreshed
	Total     int64      `json:"total"`
	Bloat     int64      `json:"bloat"`
	Files     int64      `json:"files"`
	BloatDirs []BloatDir `json:"bloatDirs,omitempty"`
	Errors    int        `json:"errors,omitempty"` // unreadable folders skipped
}

// BloatDir is one rebuildable cache folder inside a project.
type BloatDir struct {
	Rel   string `json:"rel"` // path relative to the project
	Bytes int64  `json:"bytes"`
}

// ProjectID is a stable, case-insensitive id for a project path.
func ProjectID(path string) string {
	sum := sha256.Sum256([]byte(PathKey(path)))
	return hex.EncodeToString(sum[:6])
}

// PathKey normalizes a path for use as a map key (Windows paths are case-insensitive).
func PathKey(path string) string {
	return strings.ToLower(filepath.Clean(path))
}
