package scan

import (
	"os"
	"path/filepath"
	"strings"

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

// DetectTools returns the ids of AI tools whose markers exist in dir, in marker order.
// claudeProjectsDir may be empty to skip the Claude Code history lookup.
func DetectTools(dir string, markers []config.ToolMarker, claudeProjectsDir string) []string {
	tools := []string{}
	for _, m := range markers {
		if hasMarker(dir, m) || (m.Tool == "claude" && hasClaudeHistory(dir, claudeProjectsDir)) {
			tools = append(tools, m.Tool)
		}
	}
	return tools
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
