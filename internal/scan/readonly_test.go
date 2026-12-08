package scan

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"shelf/internal/config"
)

type fileState struct {
	Mode    fs.FileMode
	Size    int64
	ModTime time.Time
	Hash    string
}

// snapshot records every file and folder under root (including .git) without following links.
// It uses Lstat on each item rather than the parent's directory listing: NTFS updates
// the timestamps cached in a listing lazily, which would show up as false changes.
func snapshot(t *testing.T, root string) map[string]fileState {
	t.Helper()
	out := map[string]fileState{}
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		fi, err := os.Lstat(p)
		if err != nil {
			return err
		}
		st := fileState{Mode: fi.Mode(), ModTime: fi.ModTime()}
		if fi.Mode().IsRegular() {
			st.Size = fi.Size()
			data, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			sum := sha256.Sum256(data)
			st.Hash = hex.EncodeToString(sum[:])
		}
		rel, _ := filepath.Rel(root, p)
		out[rel] = st
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// TestScanChangesNothing is the core safety promise: a full scan (markers, git, sizes)
// leaves every file and folder exactly as it was, including inside .git.
func TestScanChangesNothing(t *testing.T) {
	root := t.TempDir()
	claudeDir := t.TempDir()

	web := filepath.Join(root, "Fable website (Own design)")
	writeFile(t, filepath.Join(web, "CLAUDE.md"), 10)
	writeFile(t, filepath.Join(web, "index.html"), 200)
	writeFile(t, filepath.Join(web, "node_modules", "lib", "a.js"), 400)
	writeFile(t, filepath.Join(web, ".next", "cache", "b"), 100)
	mkdir(t, filepath.Join(claudeDir, EncodeClaudePath(web)))
	writeFile(t, filepath.Join(claudeDir, "other", "s.jsonl"), 0)

	// Codex and Antigravity history that mention a project.
	codexDir := t.TempDir()
	agDir := t.TempDir()
	leveling := filepath.Join(root, "Leveling (neon-xhigh)")
	stateJSON := `{"local-projects":{"a":{"rootPaths":[` + jsonString(leveling) + `]}}}`
	if err := os.WriteFile(filepath.Join(codexDir, ".codex-global-state.json"), []byte(stateJSON), 0o644); err != nil {
		t.Fatal(err)
	}
	agURI := "file:///" + filepath.ToSlash(web) + "/index.html"
	if err := os.WriteFile(filepath.Join(agDir, "agyhub_summaries_proto.pb"), []byte("\x0a\x00"+agURI+"\x12"), 0o644); err != nil {
		t.Fatal(err)
	}

	writeFile(t, filepath.Join(root, "Leveling (neon-xhigh)", "AGENTS.md"), 10)
	mkJunction(t, filepath.Join(root, "Leveling (neon-xhigh)", "loop"), root)

	if _, err := exec.LookPath("git"); err == nil {
		repo := filepath.Join(root, "repo")
		mkdir(t, repo)
		gitTest(t, repo, "init")
		writeFile(t, filepath.Join(repo, "main.go"), 50)
		gitTest(t, repo, "add", ".")
		gitTest(t, repo, "commit", "-m", "init")
		// Dirty the tree right after committing: this is the case where a plain
		// `git status` would refresh and rewrite .git/index.
		if err := os.WriteFile(filepath.Join(repo, "main.go"), []byte("package main // edited"), 0o644); err != nil {
			t.Fatal(err)
		}
		writeFile(t, filepath.Join(repo, "untracked.txt"), 5)
	}

	// Let mtimes settle so any accidental write would show up as a change.
	time.Sleep(50 * time.Millisecond)
	before := snapshot(t, root)
	beforeClaude := snapshot(t, claudeDir)
	beforeCodex := snapshot(t, codexDir)
	beforeAG := snapshot(t, agDir)

	scanStart := time.Now()
	s := New(Options{
		Roots: []string{root}, Markers: config.DefaultMarkers(), BloatRules: config.DefaultBloatRules(),
		History: config.HistoryPaths{ClaudeProjects: claudeDir, CodexDir: codexDir, AntigravityDir: agDir},
	})
	if err := s.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	ps, _ := s.Projects()
	if len(ps) < 2 {
		t.Fatalf("scan found %d projects", len(ps))
	}

	after := snapshot(t, root)
	diffSnapshots(t, "projects root", before, after)
	for p, st := range after {
		if !st.ModTime.Before(scanStart) {
			t.Errorf("%s was modified during the scan (%v)", p, st.ModTime)
		}
	}
	diffSnapshots(t, "claude history", beforeClaude, snapshot(t, claudeDir))
	diffSnapshots(t, "codex history", beforeCodex, snapshot(t, codexDir))
	diffSnapshots(t, "antigravity history", beforeAG, snapshot(t, agDir))
}

func jsonString(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

func diffSnapshots(t *testing.T, label string, before, after map[string]fileState) {
	t.Helper()
	for p, b := range before {
		a, ok := after[p]
		switch {
		case !ok:
			t.Errorf("%s: %s was removed", label, p)
		case a != b:
			t.Errorf("%s: %s changed: before %+v, after %+v", label, p, b, a)
		}
	}
	for p := range after {
		if _, ok := before[p]; !ok {
			t.Errorf("%s: %s was created", label, p)
		}
	}
}
