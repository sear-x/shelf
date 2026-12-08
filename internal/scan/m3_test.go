package scan

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"shelf/internal/aihistory"
	"shelf/internal/config"
)

// aiHome writes Claude and Codex history: claudeSessions session logs for claudeDir,
// and codexThreads threads in a Codex project rooted at codexDir.
func aiHome(t *testing.T, claudeDir string, claudeSessions int, codexDir string, codexThreads int) config.HistoryPaths {
	t.Helper()
	home := t.TempDir()
	hp := config.HistoryPaths{
		ClaudeProjects: filepath.Join(home, ".claude", "projects"),
		CodexDir:       filepath.Join(home, ".codex"),
	}
	cwd, _ := json.Marshal(claudeDir)
	for i := range claudeSessions {
		writeText(t, filepath.Join(hp.ClaudeProjects, EncodeClaudePath(claudeDir), fmt.Sprintf("s%d.jsonl", i)),
			`{"cwd":`+string(cwd)+`}`+"\n")
	}
	root, _ := json.Marshal(codexDir)
	var assign []string
	for i := range codexThreads {
		assign = append(assign, fmt.Sprintf(`"t%d": {"projectId": "p"}`, i))
	}
	writeText(t, filepath.Join(hp.CodexDir, ".codex-global-state.json"),
		`{"local-projects": {"p": {"rootPaths": [`+string(root)+`]}}, "thread-project-assignments": {`+strings.Join(assign, ",")+`}}`)
	return hp
}

func writeText(t *testing.T, path, body string) {
	t.Helper()
	mkdir(t, filepath.Dir(path))
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestPrimaryAIBySessions(t *testing.T) {
	dir := t.TempDir()
	hp := aiHome(t, dir, 2, dir, 9)
	ai := DetectAI(dir, config.DefaultMarkers(), "", aihistory.Load(hp))
	if ai.Primary != "codex" || !slices.Equal(ai.Tools, []string{"claude", "codex"}) || !slices.Equal(ai.Other, []string{"claude"}) {
		t.Fatalf("got %+v; want codex primary (9 threads beat 2 sessions)", ai)
	}
	if ai.Usage[0].Sessions != 2 || ai.Usage[1].Sessions != 9 {
		t.Fatalf("usage %+v", ai.Usage)
	}
}

func TestPrimaryAIMarkerTieBreak(t *testing.T) {
	dir := t.TempDir()
	writeText(t, filepath.Join(dir, "AGENTS.md"), "x")
	hp := aiHome(t, dir, 1, dir, 1)
	ai := DetectAI(dir, config.DefaultMarkers(), "", aihistory.Load(hp))
	if ai.Primary != "codex" {
		t.Fatalf("got %+v; equal sessions should go to the tool with its own marker", ai)
	}
}

func TestPrimaryAIMarkersOnly(t *testing.T) {
	dir := t.TempDir()
	mkdir(t, filepath.Join(dir, ".cursor"))
	ai := DetectAI(dir, config.DefaultMarkers(), "", nil)
	if ai.Primary != "cursor" || len(ai.Other) != 0 {
		t.Fatalf("got %+v", ai)
	}
	if ai := DetectAI(t.TempDir(), config.DefaultMarkers(), "", nil); ai.Primary != "" || len(ai.Tools) != 0 {
		t.Fatalf("empty folder: %+v", ai)
	}
}

// A tool that only opened files inside a project from another workspace is listed as a
// touch, never as a tool of the project, and never as its primary.
func TestTouchedOnlyNeverPrimary(t *testing.T) {
	base := t.TempDir()
	a, b := filepath.Join(base, "A"), filepath.Join(base, "B")
	mkdir(t, a)
	mkdir(t, b)
	mkdir(t, filepath.Join(b, ".claude"))
	agDir := filepath.Join(base, ".gemini", "antigravity")
	uri := func(p string) string {
		return "file:///" + strings.ReplaceAll(filepath.ToSlash(p), " ", "%20")
	}
	var raw strings.Builder
	raw.WriteString(uri(a) + "\x00")
	for range 20 { // many reads of a file in B, all from workspace A
		raw.WriteString(uri(filepath.Join(b, "main.go")) + "\x00")
	}
	writeText(t, filepath.Join(agDir, "conversation_summaries.db"), raw.String())
	hist := aihistory.Load(config.HistoryPaths{AntigravityDir: agDir})

	ai := DetectAI(b, config.DefaultMarkers(), "", hist)
	if ai.Primary != "claude" || !slices.Equal(ai.Tools, []string{"claude"}) {
		t.Fatalf("B: %+v; Antigravity only read a file here", ai)
	}
	var touched bool
	for _, u := range ai.Usage {
		if u.Tool == "antigravity" {
			touched = u.TouchedOnly && u.Sessions == 20
		}
	}
	if !touched {
		t.Fatalf("B usage %+v; want antigravity as touched-only", ai.Usage)
	}
	if got := DetectAI(a, config.DefaultMarkers(), "", hist); got.Primary != "antigravity" {
		t.Fatalf("A: %+v", got)
	}
}
