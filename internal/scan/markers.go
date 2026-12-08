package scan

import (
	"os"
	"path/filepath"
	"strings"

	"shelf/internal/aihistory"
	"shelf/internal/config"
)

// EncodeClaudePath converts a project path to the folder name Claude Code uses under
// ~/.claude/projects: every character that is not an ASCII letter or digit becomes "-".
// Claude Code does this per UTF-16 unit, so characters outside the BMP become "--".
func EncodeClaudePath(path string) string {
	var b strings.Builder
	for _, r := range path {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
			b.WriteRune(r)
		case r > 0xFFFF:
			b.WriteString("--")
		default:
			b.WriteByte('-')
		}
	}
	return b.String()
}

// AIUse is one AI tool's footprint in a project.
type AIUse struct {
	Tool     string `json:"tool"`
	Sessions int    `json:"sessions,omitempty"` // sessions, threads or conversations in its history
	Bytes    int64  `json:"bytes,omitempty"`    // history size, when known
	Marker   bool   `json:"marker,omitempty"`   // the project has the tool's own files (.claude, AGENTS.md, ...)
	// TouchedOnly means the tool only opened files here while working in another folder.
	// Such a tool is not in Tools and gets no badge.
	TouchedOnly bool `json:"touchedOnly,omitempty"`
}

// AIInfo says which AI tools built a project and which one did most of the work.
type AIInfo struct {
	Tools   []string // every tool that worked here, in marker order
	Primary string   // the tool with the most activity ("" if none)
	Other   []string // Tools without Primary
	Usage   []AIUse  // per tool, in marker order, including touched-only tools
}

// DetectAI finds the AI tools used in dir. A tool counts if its marker files exist in dir
// or its global history (hist, may be nil) shows it working in dir or a folder inside it.
// claudeProjectsDir may be empty to skip the quick Claude lookup.
//
// The primary tool has the most sessions. Ties go to a tool with its own marker files
// in the project, then to the larger history, then to marker order.
func DetectAI(dir string, markers []config.ToolMarker, claudeProjectsDir string, hist *aihistory.Index) AIInfo {
	hu := map[string]aihistory.ToolUsage{}
	for _, u := range hist.Usage(dir) {
		hu[u.Tool] = u
	}
	info := AIInfo{Tools: []string{}, Other: []string{}, Usage: []AIUse{}}
	rank := map[string]int{}
	for i, m := range markers {
		rank[m.Tool] = i
		h, inHist := hu[m.Tool]
		use := AIUse{Tool: m.Tool, Marker: hasMarker(dir, m)}
		switch {
		case inHist && h.Direct:
			use.Sessions, use.Bytes = h.Sessions, h.Bytes
		case m.Tool == aihistory.Claude && hasClaudeHistory(dir, claudeProjectsDir):
			use.Sessions = 1 // history folder exists but its logs could not be read
		case inHist && !use.Marker:
			use.Sessions, use.TouchedOnly = h.Sessions, true
		case !use.Marker:
			continue
		}
		info.Usage = append(info.Usage, use)
		if !use.TouchedOnly {
			info.Tools = append(info.Tools, m.Tool)
		}
	}
	info.Primary = pickPrimary(info.Usage, rank)
	for _, t := range info.Tools {
		if t != info.Primary {
			info.Other = append(info.Other, t)
		}
	}
	return info
}

func pickPrimary(usage []AIUse, rank map[string]int) string {
	var best *AIUse
	better := func(a, b *AIUse) bool {
		if a.Sessions != b.Sessions {
			return a.Sessions > b.Sessions
		}
		if a.Marker != b.Marker {
			return a.Marker
		}
		if a.Bytes != b.Bytes {
			return a.Bytes > b.Bytes
		}
		return rank[a.Tool] < rank[b.Tool]
	}
	for i := range usage {
		u := &usage[i]
		if !u.TouchedOnly && (best == nil || better(u, best)) {
			best = u
		}
	}
	if best == nil {
		return ""
	}
	return best.Tool
}

// DetectTools returns the ids of AI tools used in dir, in marker order (see DetectAI).
func DetectTools(dir string, markers []config.ToolMarker, claudeProjectsDir string, hist *aihistory.Index) []string {
	return DetectAI(dir, markers, claudeProjectsDir, hist).Tools
}

func hasMarker(dir string, m config.ToolMarker) bool {
	for _, f := range m.Files {
		if fi, err := os.Stat(filepath.Join(dir, f)); err == nil && !fi.IsDir() {
			return true
		}
	}
	for _, d := range m.Dirs {
		if fi, err := os.Stat(filepath.Join(dir, d)); err == nil && fi.IsDir() {
			return true
		}
	}
	return false
}

func hasClaudeHistory(dir, claudeProjectsDir string) bool {
	if claudeProjectsDir == "" {
		return false
	}
	fi, err := os.Stat(filepath.Join(claudeProjectsDir, EncodeClaudePath(dir)))
	return err == nil && fi.IsDir()
}
