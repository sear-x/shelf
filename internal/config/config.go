// Package config holds Shelf's defaults and where its own files live.
package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

// ToolMarker describes the files or folders that show an AI tool was used in a project.
type ToolMarker struct {
	Tool  string   // stable id used by the UI, e.g. "claude"
	Files []string // file names checked at the project root
	Dirs  []string // folder names checked at the project root
}

// Config is everything the app needs to know at startup.
type Config struct {
	Roots     []string     // folders whose direct subfolders are projects
	Markers   []ToolMarker // AI tool detection rules
	BloatDirs []string     // folder names counted as rebuildable bloat

	ClaudeProjectsDir string // ~/.claude/projects, where Claude Code keeps per-project history

	ConfigPath string // optional user config (roots override)
	StatePath  string // tags and pins
	CachePath  string // last scan results
	LogPath    string // diagnostics log
	BrowserDir string // dedicated Edge/Chrome profile for the app window
}

// DefaultMarkers are the AI tool detection rules.
func DefaultMarkers() []ToolMarker {
	return []ToolMarker{
		{Tool: "claude", Files: []string{"CLAUDE.md"}, Dirs: []string{".claude"}},
		{Tool: "codex", Files: []string{"AGENTS.md"}, Dirs: []string{".codex"}},
		{Tool: "antigravity", Dirs: []string{".antigravity", ".agent", ".agents"}},
		{Tool: "cursor", Files: []string{".cursorrules"}, Dirs: []string{".cursor"}},
	}
}

// DefaultBloatDirs are folder names treated as rebuildable caches.
func DefaultBloatDirs() []string {
	return []string{
		"node_modules", ".next", "dist", "build", "target", ".venv",
		"__pycache__", ".turbo", ".parcel-cache", ".gradle", ".cache",
	}
}

// userFile is the optional %APPDATA%\Shelf\config.json.
type userFile struct {
	Roots []string `json:"roots"`
}

// Load builds the config from defaults plus the optional user config file.
func Load() (Config, error) {
	roaming, err := os.UserConfigDir() // %APPDATA%
	if err != nil {
		return Config{}, fmt.Errorf("find AppData: %w", err)
	}
	local, err := os.UserCacheDir() // %LOCALAPPDATA%
	if err != nil {
		return Config{}, fmt.Errorf("find LocalAppData: %w", err)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return Config{}, fmt.Errorf("find home folder: %w", err)
	}

	appRoaming := filepath.Join(roaming, "Shelf")
	appLocal := filepath.Join(local, "Shelf")
	cfg := Config{
		Roots:             []string{`C:\Projects`},
		Markers:           DefaultMarkers(),
		BloatDirs:         DefaultBloatDirs(),
		ClaudeProjectsDir: filepath.Join(home, ".claude", "projects"),
		ConfigPath:        filepath.Join(appRoaming, "config.json"),
		StatePath:         filepath.Join(appRoaming, "state.json"),
		CachePath:         filepath.Join(appLocal, "cache.json"),
		LogPath:           filepath.Join(appLocal, "shelf.log"),
		BrowserDir:        filepath.Join(appLocal, "browser"),
	}

	roots, err := readRoots(cfg.ConfigPath)
	if err != nil {
		return Config{}, err
	}
	if len(roots) > 0 {
		cfg.Roots = roots
	}
	return cfg, nil
}

// readRoots returns the roots from the user config file, or nil if there is none.
func readRoots(path string) ([]string, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	var f userFile
	if err := json.Unmarshal(data, &f); err != nil {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}
	var roots []string
	for _, r := range f.Roots {
		if r != "" {
			roots = append(roots, filepath.Clean(r))
		}
	}
	return roots, nil
}
