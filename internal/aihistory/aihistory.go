// Package aihistory reads the global history that AI coding tools keep in the user's
// home folder (Claude Code, Codex, Antigravity) to learn which folders they were used in.
// It is strictly read-only (enforced by readonly_test.go): it opens files for reading
// and never creates, changes, moves or deletes anything.
package aihistory

import (
	"crypto/sha256"
	"encoding/hex"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"shelf/internal/config"
	"shelf/internal/fsinfo"
)

// Tool ids, matching config.ToolMarker.Tool.
const (
	Claude      = "claude"
	Codex       = "codex"
	Antigravity = "antigravity"
)

// Reads are capped so a huge or unexpected file can never stall a scan.
const (
	maxStateFile = 64 << 20
	maxHeadBytes = 64 << 10
	maxSessions  = 4000
)

// ref is one folder (or file) path a tool recorded.
type ref struct {
	path string
	key  string
	tool string
	// root is true when the tool recorded this as a workspace/project folder (as opposed
	// to a path it touched, which may be a file deep inside a project).
	root bool
	// weight is how much activity this record stands for: sessions, threads or
	// conversations. Zero means "known, but no measurable activity".
	weight int
	bytes  int64 // size of the tool's history for this folder, when known (tie-break)
}

// ToolUsage is how much one AI tool was used in a project.
type ToolUsage struct {
	Tool     string `json:"tool"`
	Sessions int    `json:"sessions"`        // sessions, threads or conversations
	Bytes    int64  `json:"bytes,omitempty"` // history size, when the tool keeps one per folder
	// Direct is true when the tool worked in this project (it was the workspace). False
	// means the tool only read or edited files here while working in another folder.
	Direct bool `json:"direct"`
}

// Index is everything learned from one read of the tools' history.
type Index struct {
	refs     []ref
	Warnings []string // unreadable sources, for the log
}

// Load reads every history source. Missing tools are skipped silently; unreadable or
// changed formats are recorded in Warnings and skipped, never fatal.
func Load(p config.HistoryPaths) *Index {
	ix := &Index{}
	ix.loadClaude(p.ClaudeProjects)
	ix.loadCodex(p.CodexDir)
	ix.loadAntigravity(p.AntigravityDir)
	return ix
}

func (ix *Index) add(tool, path string, root bool) {
	ix.addWeighted(tool, path, root, 0, 0)
}

func (ix *Index) addWeighted(tool, path string, root bool, weight int, bytes int64) {
	path = plainPath(path)
	if path == "" || !filepath.IsAbs(path) || filepath.VolumeName(path) == "" {
		return
	}
	path = filepath.Clean(path)
	ix.refs = append(ix.refs, ref{path: path, key: fsinfo.Key(path), tool: tool, root: root, weight: weight, bytes: bytes})
}

func (ix *Index) warn(format string, err error) {
	ix.Warnings = append(ix.Warnings, strings.Replace(format, "%v", err.Error(), 1))
}

// Tools returns the tools that worked in project (see Usage: Direct only).
// A history entry for a parent folder (such as C:\Projects) does not count.
func (ix *Index) Tools(project string) []string {
	if ix == nil {
		return nil
	}
	out := []string{}
	for _, u := range ix.Usage(project) {
		if u.Direct {
			out = append(out, u.Tool)
		}
	}
	return out
}

// Usage measures each tool's activity in project, in tool order.
//
// A tool worked in the project (Direct) when it recorded the project, or a folder inside
// it, as its workspace; or when a path-only record names the project folder exactly.
// A path-only record for something deeper inside (typically a file Antigravity opened
// while its workspace was another folder) is only a touch: Direct is false and it never
// makes the tool count as one that built the project.
//
// A direct tool always reports at least one session.
func (ix *Index) Usage(project string) []ToolUsage {
	if ix == nil {
		return nil
	}
	base := strings.TrimRight(fsinfo.Key(project), `\/`)
	prefix := base + string(filepath.Separator)
	type agg struct {
		direct        bool
		sessions      int
		bytes         int64
		touched       bool
		touchSessions int
	}
	by := map[string]*agg{}
	for _, r := range ix.refs {
		if r.key != base && !strings.HasPrefix(r.key, prefix) {
			continue
		}
		a := by[r.tool]
		if a == nil {
			a = &agg{}
			by[r.tool] = a
		}
		if r.root || r.key == base {
			a.direct = true
			a.sessions += r.weight
			a.bytes += r.bytes
		} else {
			a.touched = true
			a.touchSessions += r.weight
		}
	}
	out := []ToolUsage{}
	for _, t := range []string{Claude, Codex, Antigravity} {
		a := by[t]
		switch {
		case a == nil:
		case a.direct:
			out = append(out, ToolUsage{Tool: t, Sessions: max(1, a.sessions), Bytes: a.bytes, Direct: true})
		case a.touched:
			out = append(out, ToolUsage{Tool: t, Sessions: a.touchSessions})
		}
	}
	return out
}

// Exclusions say which folders are already tracked or should never be suggested.
type Exclusions struct {
	Roots  []string
	Extras []string
	Home   string
	Skip   []string // folders whose whole subtree is never suggested (temp, AppData, ...)
}

// Candidate is a folder found in AI history that Shelf is not tracking yet.
type Candidate struct {
	ID    string   `json:"id"`
	Path  string   `json:"path"`
	Name  string   `json:"name"`
	Tools []string `json:"tools"`
}

// CandidateID is a stable id for a discovered folder.
func CandidateID(path string) string {
	sum := sha256.Sum256([]byte(fsinfo.Key(path)))
	return "d" + hex.EncodeToString(sum[:6])
}

// Discovered lists existing, real folders from history that are outside the roots and
// extras. Nested folders collapse into the outermost one. exists decides whether a path
// is a real (non-junction) folder; pass nil to use the disk.
func (ix *Index) Discovered(ex Exclusions, exists func(string) bool) []Candidate {
	if ix == nil {
		return []Candidate{}
	}
	if exists == nil {
		exists = isRealDir
	}
	tools := map[string]map[string]bool{} // key -> tools
	paths := map[string]string{}          // key -> display path
	for _, r := range ix.refs {
		if _, ok := paths[r.key]; !ok {
			// Only real folders qualify: a touched file (common in Antigravity history)
			// or a deleted folder is never suggested.
			if excluded(r.path, ex) || !exists(r.path) {
				continue
			}
			paths[r.key] = r.path
			tools[r.key] = map[string]bool{}
		}
		tools[r.key][r.tool] = true
	}

	keys := make([]string, 0, len(paths))
	for k := range paths {
		keys = append(keys, k)
	}
	// Shorter paths first, so a parent is always seen before its children. (Plain string
	// order is not enough: "c:\ai-x" sorts between "c:\ai" and "c:\ai\sub".)
	sort.Slice(keys, func(i, j int) bool {
		if len(keys[i]) != len(keys[j]) {
			return len(keys[i]) < len(keys[j])
		}
		return keys[i] < keys[j]
	})
	var kept []string
	isKept := map[string]bool{}
	for _, k := range keys {
		if parent := keptAncestor(k, isKept); parent != "" {
			for t := range tools[k] {
				tools[parent][t] = true
			}
			continue
		}
		kept = append(kept, k)
		isKept[k] = true
	}

	out := make([]Candidate, 0, len(kept))
	for _, k := range kept {
		c := Candidate{ID: CandidateID(paths[k]), Path: paths[k], Name: filepath.Base(paths[k]), Tools: []string{}}
		for _, t := range []string{Claude, Codex, Antigravity} {
			if tools[k][t] {
				c.Tools = append(c.Tools, t)
			}
		}
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool { return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name) })
	return out
}

// keptAncestor returns the nearest folder above key that is in kept, or "".
func keptAncestor(key string, kept map[string]bool) string {
	for p := filepath.Dir(key); p != key; key, p = p, filepath.Dir(p) {
		if kept[p] {
			return p
		}
	}
	return ""
}

// userFolders are home subfolders too broad to be a project on their own.
var userFolders = []string{
	"Desktop", "Documents", "Downloads", "Pictures", "Videos", "Music", "OneDrive",
	`OneDrive\Desktop`, `OneDrive\Documents`, `OneDrive\Pictures`, "source", `source\repos`,
}

// TooBroad reports whether p is a drive root, the home folder or a folder above it,
// one of the home's standard user folders (Desktop, Documents, ...), or a dot folder
// directly in home (~/.codex and similar). Such folders are never a project.
func TooBroad(p, home string) bool {
	return excluded(p, Exclusions{Home: home})
}

func excluded(p string, ex Exclusions) bool {
	if filepath.Dir(p) == p { // drive root
		return true
	}
	if ex.Home != "" {
		if fsinfo.Key(p) == fsinfo.Key(ex.Home) || fsinfo.StrictlyInside(p, ex.Home) {
			return true
		}
		for _, f := range userFolders {
			if fsinfo.Key(p) == fsinfo.Key(filepath.Join(ex.Home, f)) {
				return true
			}
		}
		if rel, err := filepath.Rel(ex.Home, p); err == nil && fsinfo.StrictlyInside(ex.Home, p) && strings.HasPrefix(rel, ".") {
			return true // ~/.codex, ~/.claude, ~/.gemini, and anything inside them (tools' own data)
		}
	}
	for _, s := range ex.Skip {
		if s != "" && fsinfo.Inside(s, p) {
			return true
		}
	}
	for _, r := range ex.Roots {
		if fsinfo.Inside(r, p) || fsinfo.Inside(p, r) {
			return true
		}
	}
	return slices.ContainsFunc(ex.Extras, func(e string) bool { return fsinfo.Inside(e, p) })
}
