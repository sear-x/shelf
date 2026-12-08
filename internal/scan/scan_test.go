package scan

import (
	"context"
	"path/filepath"
	"slices"
	"testing"

	"shelf/internal/config"
)

func TestEncodeClaudePath(t *testing.T) {
	cases := map[string]string{
		`C:\Projects\Shelf`:                      "C--Projects-Shelf",
		`C:\Projects\Fable website (Own design)`: "C--Projects-Fable-website--Own-design-",
		`C:\Projects\Jap test opus 5.5 medium`:   "C--Projects-Jap-test-opus-5-5-medium",
		`C:\Projects\Leveling (neon-xhigh)`:      "C--Projects-Leveling--neon-xhigh-",
		`C:\Projects\café`:                       "C--Projects-caf-",
		`C:\Projects\a😀b`:                        "C--Projects-a--b",
	}
	for in, want := range cases {
		if got := EncodeClaudePath(in); got != want {
			t.Errorf("EncodeClaudePath(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestDiscover(t *testing.T) {
	root := t.TempDir()
	mkdir(t, filepath.Join(root, "Fable website (Own design)"))
	mkdir(t, filepath.Join(root, "Leveling (neon-xhigh)"))
	mkdir(t, filepath.Join(root, ".hidden"))
	writeFile(t, filepath.Join(root, "notes.txt"), 3)
	junction := mkJunction(t, filepath.Join(root, "linked"), filepath.Join(root, "Leveling (neon-xhigh)"))

	entries, errs := Discover([]string{root, filepath.Join(root, "missing-root")}, nil)
	if len(errs) != 1 {
		t.Fatalf("want 1 error for the missing root, got %v", errs)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name)
		if e.Root != root {
			t.Errorf("entry %s has root %s", e.Name, e.Root)
		}
	}
	want := []string{"Fable website (Own design)", "Leveling (neon-xhigh)"}
	if !slices.Equal(names, want) {
		t.Fatalf("got %v, want %v (junction created: %v)", names, want, junction)
	}
}

func TestDetectTools(t *testing.T) {
	root := t.TempDir()
	claudeDir := filepath.Join(root, "claude-projects")
	projects := filepath.Join(root, "Projects")

	cases := []struct {
		name  string
		setup func(dir string)
		want  []string
	}{
		{"none", func(string) {}, []string{}},
		{"claude-md", func(d string) { writeFile(t, filepath.Join(d, "CLAUDE.md"), 1) }, []string{"claude"}},
		{"claude-dir", func(d string) { mkdir(t, filepath.Join(d, ".claude")) }, []string{"claude"}},
		{"claude history (only)", func(d string) { mkdir(t, filepath.Join(claudeDir, EncodeClaudePath(d))) }, []string{"claude"}},
		{"codex", func(d string) { writeFile(t, filepath.Join(d, "AGENTS.md"), 1) }, []string{"codex"}},
		{"codex-dir", func(d string) { mkdir(t, filepath.Join(d, ".codex")) }, []string{"codex"}},
		{"antigravity", func(d string) { mkdir(t, filepath.Join(d, ".agent")) }, []string{"antigravity"}},
		{"cursor", func(d string) { writeFile(t, filepath.Join(d, ".cursorrules"), 1) }, []string{"cursor"}},
		{"file named like a dir marker", func(d string) { writeFile(t, filepath.Join(d, ".claude"), 1) }, []string{}},
		{"all", func(d string) {
			writeFile(t, filepath.Join(d, "CLAUDE.md"), 1)
			writeFile(t, filepath.Join(d, "AGENTS.md"), 1)
			mkdir(t, filepath.Join(d, ".antigravity"))
			mkdir(t, filepath.Join(d, ".cursor"))
		}, []string{"claude", "codex", "antigravity", "cursor"}},
	}
	for _, c := range cases {
		dir := filepath.Join(projects, c.name)
		mkdir(t, dir)
		c.setup(dir)
		got := DetectTools(dir, config.DefaultMarkers(), claudeDir, nil)
		if !slices.Equal(got, c.want) {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}

func TestMeasureSize(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "main.go"), 100)
	writeFile(t, filepath.Join(dir, "src", "a.js"), 50)
	writeFile(t, filepath.Join(dir, "node_modules", "pkg", "index.js"), 1000)
	writeFile(t, filepath.Join(dir, "node_modules", "pkg", "node_modules", "dep", "x.js"), 500) // nested: counted once
	writeFile(t, filepath.Join(dir, "web", "dist", "bundle.js"), 300)
	writeFile(t, filepath.Join(dir, ".git", "objects", "ab"), 40) // counted in total, never as bloat
	writeFile(t, filepath.Join(dir, ".git", "build", "x"), 10)    // "build" inside .git is not bloat
	loop := mkJunction(t, filepath.Join(dir, "src", "loop"), dir)

	writeFile(t, filepath.Join(dir, "web", "package.json"), 0) // makes web/dist JS build output
	info, newest := MeasureSize(context.Background(), dir, NewBloatRules(config.DefaultBloatRules()))

	if !info.Done {
		t.Error("want Done")
	}
	if info.Total != 2000 {
		t.Errorf("Total = %d, want 2000 (junction loop created: %v)", info.Total, loop)
	}
	if info.Bloat != 1800 {
		t.Errorf("Bloat = %d, want 1800", info.Bloat)
	}
	if info.Files != 8 {
		t.Errorf("Files = %d, want 8", info.Files)
	}
	if info.Cache != 1500 || info.Build != 300 {
		t.Errorf("Cache = %d, Build = %d; want 1500 and 300", info.Cache, info.Build)
	}
	if len(info.BloatDirs) != 2 || info.BloatDirs[0].Rel != "node_modules" || info.BloatDirs[0].Bytes != 1500 ||
		info.BloatDirs[0].Kind != config.KindCache ||
		info.BloatDirs[1].Rel != filepath.Join("web", "dist") || info.BloatDirs[1].Kind != config.KindBuild {
		t.Errorf("BloatDirs = %+v", info.BloatDirs)
	}
	if newest.IsZero() {
		t.Error("want a newest file time")
	}
}

func TestMeasureSizeCancelled(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "a"), 10)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	info, _ := MeasureSize(ctx, dir, nil)
	if info.Done {
		t.Error("cancelled walk must not report Done")
	}
}

func TestProjectIDCaseInsensitive(t *testing.T) {
	if ProjectID(`C:\Projects\Shelf`) != ProjectID(`c:\projects\shelf\`) {
		t.Error("ids must ignore case and trailing separators")
	}
	if ProjectID(`C:\Projects\A`) == ProjectID(`C:\Projects\B`) {
		t.Error("different paths must differ")
	}
}

func TestScannerRunAndSeed(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "alpha", "CLAUDE.md"), 10)
	writeFile(t, filepath.Join(root, "beta", "node_modules", "x.js"), 90)

	var completed []Project
	s := New(Options{
		Roots: []string{root}, Markers: config.DefaultMarkers(), BloatRules: config.DefaultBloatRules(),
		Git:        func(context.Context, string, ...string) (string, error) { return "", nil },
		OnComplete: func(ps []Project) { completed = ps },
	})
	// A cached project that no longer exists must disappear after the scan.
	s.Seed([]Project{{ID: "gone", Name: "gone", Path: filepath.Join(root, "gone")}})

	if err := s.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	ps, st := s.Projects()
	if st.Scanning || st.LastScan.IsZero() {
		t.Errorf("status after run: %+v", st)
	}
	if len(ps) != 2 || ps[0].Name != "alpha" || ps[1].Name != "beta" {
		t.Fatalf("projects = %+v", ps)
	}
	if !slices.Equal(ps[0].Tools, []string{"claude"}) {
		t.Errorf("alpha tools = %v", ps[0].Tools)
	}
	if ps[1].Size.Bloat != 90 || !ps[1].Size.Done || ps[1].Size.Stale {
		t.Errorf("beta size = %+v", ps[1].Size)
	}
	if len(completed) != 2 {
		t.Errorf("OnComplete got %d projects", len(completed))
	}
	if _, ok := s.Lookup(ProjectID(filepath.Join(root, "alpha"))); !ok {
		t.Error("Lookup by id failed")
	}
}
