// Package config holds Shelf's defaults and where its own files live.
package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// ToolMarker describes the files or folders that show an AI tool was used in a project.
type ToolMarker struct {
	Tool  string   // stable id used by the UI, e.g. "claude"
	Files []string // file names checked at the project root
	Dirs  []string // folder names checked at the project root
}

// Bloat kinds.
const (
	KindCache = "cache" // always safe to delete; tools recreate it
	KindBuild = "build" // compiled output; rebuildable, but may be something you ship
)

// BloatRule says when a folder name counts as rebuildable bloat.
type BloatRule struct {
	Name string // folder name, lowercase
	Kind string // KindCache or KindBuild
	// NeedsSibling lists files of which at least one must sit next to the folder
	// (in its parent). Empty means the name alone is enough.
	NeedsSibling []string
}

// HistoryPaths are where AI tools keep their own global history. Shelf only reads them.
type HistoryPaths struct {
	ClaudeProjects string // ~/.claude/projects
	CodexDir       string // ~/.codex
	AntigravityDir string // ~/.gemini/antigravity
}

// Config is everything the app needs to know at startup.
type Config struct {
	Roots         []string // folders whose direct subfolders are projects
	ExtraProjects []string // single project folders tracked outside the roots
	Downloads     string   // folder the Downloads organizer sorts
	Markers       []ToolMarker
	BloatRules    []BloatRule
	History       HistoryPaths
	Home          string

	ConfigPath  string // optional user config (roots, extras, downloads)
	StatePath   string // tags and pins
	JournalPath string // last Downloads sort, for undo
	CachePath   string // last scan results
	LogPath     string // diagnostics log
	BrowserDir  string // dedicated Edge/Chrome profile for the app window
	IconPath    string // copy of the app icon, for the taskbar's relaunch icon
}

// DefaultRoot is used when the user config names no roots.
const DefaultRoot = `C:\Projects`

// DefaultMarkers are the AI tool detection rules.
func DefaultMarkers() []ToolMarker {
	return []ToolMarker{
		{Tool: "claude", Files: []string{"CLAUDE.md"}, Dirs: []string{".claude"}},
		{Tool: "codex", Files: []string{"AGENTS.md"}, Dirs: []string{".codex"}},
		{Tool: "antigravity", Dirs: []string{".antigravity", ".agent", ".agents", ".gemini"}},
		{Tool: "cursor", Files: []string{".cursorrules"}, Dirs: []string{".cursor"}},
	}
}

var (
	jsBuildManifests = []string{
		"package.json", "build.gradle", "build.gradle.kts", "settings.gradle", "settings.gradle.kts",
	}
	targetManifests = []string{"Cargo.toml", "pom.xml"}
)

// DefaultBloatRules separates guaranteed caches from build output. dist/build only
// count next to a JS or Gradle build file, so a Go or hand-made release folder
// (for example dist\app.exe next to go.mod) is never treated as junk.
func DefaultBloatRules() []BloatRule {
	rules := []BloatRule{}
	for _, n := range []string{"node_modules", ".next", ".turbo", ".parcel-cache", ".cache", "__pycache__", ".venv", ".gradle"} {
		rules = append(rules, BloatRule{Name: n, Kind: KindCache})
	}
	rules = append(rules,
		BloatRule{Name: "target", Kind: KindCache, NeedsSibling: targetManifests},
		BloatRule{Name: "dist", Kind: KindBuild, NeedsSibling: jsBuildManifests},
		BloatRule{Name: "build", Kind: KindBuild, NeedsSibling: jsBuildManifests},
	)
	return rules
}

// Load builds the config from defaults plus the user config file. configPath may be
// empty to use %APPDATA%\Shelf\config.json.
func Load(configPath string) (Config, error) {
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
	if configPath == "" {
		configPath = filepath.Join(appRoaming, "config.json")
	}
	cfg := Config{
		Markers:    DefaultMarkers(),
		BloatRules: DefaultBloatRules(),
		Home:       home,
		History: HistoryPaths{
			ClaudeProjects: filepath.Join(home, ".claude", "projects"),
			CodexDir:       filepath.Join(home, ".codex"),
			AntigravityDir: filepath.Join(home, ".gemini", "antigravity"),
		},
		ConfigPath:  configPath,
		StatePath:   filepath.Join(appRoaming, "state.json"),
		JournalPath: filepath.Join(appRoaming, "last-sort.json"),
		CachePath:   filepath.Join(appLocal, "cache.json"),
		LogPath:     filepath.Join(appLocal, "shelf.log"),
		BrowserDir:  filepath.Join(appLocal, "browser"),
		IconPath:    filepath.Join(appLocal, "shelf.ico"),
	}

	u, err := ReadUser(configPath)
	if err != nil {
		return Config{}, err
	}
	cfg.Roots, cfg.ExtraProjects, cfg.Downloads = u.Roots, u.ExtraProjects, u.Downloads
	if cfg.Downloads == "" {
		cfg.Downloads = DefaultDownloads(home)
	}
	// A config next to the user's own (the -config dev flag) keeps its own state
	// and journal, so sandbox testing never touches the real ones.
	if filepath.Dir(configPath) != appRoaming {
		dir := filepath.Dir(configPath)
		cfg.StatePath = filepath.Join(dir, "state.json")
		cfg.JournalPath = filepath.Join(dir, "last-sort.json")
		cfg.CachePath = filepath.Join(dir, "cache.json")
	}
	return cfg, nil
}

// DefaultDownloads is the Windows Downloads known folder (it follows a moved
// Downloads folder), falling back to ~/Downloads.
func DefaultDownloads(home string) string {
	if p, ok := knownDownloads(); ok {
		return p
	}
	return filepath.Join(home, "Downloads")
}

// ErrBadFolder is returned by ValidateFolder.
var ErrBadFolder = errors.New("not a usable folder")
