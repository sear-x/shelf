package scan

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"shelf/internal/config"
)

func noGit(context.Context, string, ...string) (string, error) { return "", nil }

func TestBloatRulesNeedManifests(t *testing.T) {
	rules := NewBloatRules(config.DefaultBloatRules())
	cases := []struct {
		name     string
		files    map[string]int
		wantRels []string
		wantKind []string
	}{
		{"go release dist", map[string]int{"go.mod": 1, `dist\quickdrop.exe`: 100}, nil, nil},
		{"js dist", map[string]int{"package.json": 1, `dist\app.js`: 100}, []string{"dist"}, []string{config.KindBuild}},
		{"gradle build", map[string]int{"build.gradle.kts": 1, `build\x.class`: 100}, []string{"build"}, []string{config.KindBuild}},
		{"plain build folder", map[string]int{`build\notes.txt`: 100}, nil, nil},
		{"rust target", map[string]int{"Cargo.toml": 1, `target\debug\x`: 100}, []string{"target"}, []string{config.KindCache}},
		{"target without Cargo", map[string]int{`target\plan.md`: 100}, nil, nil},
		{"nested js dist", map[string]int{`web\package.json`: 1, `web\dist\a.js`: 100, "go.mod": 1, `dist\x.exe`: 50},
			[]string{filepath.Join("web", "dist")}, []string{config.KindBuild}},
		{"pycache anywhere", map[string]int{`pkg\__pycache__\a.pyc`: 100}, []string{filepath.Join("pkg", "__pycache__")}, []string{config.KindCache}},
	}
	for _, c := range cases {
		dir := t.TempDir()
		for f, n := range c.files {
			writeFile(t, filepath.Join(dir, f), n)
		}
		info, _ := MeasureSize(context.Background(), dir, rules)
		var rels, kinds []string
		for _, d := range info.BloatDirs {
			rels, kinds = append(rels, d.Rel), append(kinds, d.Kind)
		}
		if !slices.Equal(rels, c.wantRels) || !slices.Equal(kinds, c.wantKind) {
			t.Errorf("%s: bloat %v %v, want %v %v", c.name, rels, kinds, c.wantRels, c.wantKind)
		}
	}
}

func TestDiscoverExtras(t *testing.T) {
	root := t.TempDir()
	mkdir(t, filepath.Join(root, "inRoot"))
	extra := filepath.Join(t.TempDir(), "AI")
	mkdir(t, extra)
	file := filepath.Join(t.TempDir(), "file.txt")
	writeFile(t, file, 1)
	linkTarget := t.TempDir()
	link := filepath.Join(t.TempDir(), "link")
	junction := mkJunction(t, link, linkTarget)

	extras := []string{extra, filepath.Join(root, "inRoot"), file, filepath.Join(root, "missing")}
	if junction {
		extras = append(extras, link)
	}
	entries, errs := Discover([]string{root}, extras)
	wantErrs := 2
	if junction {
		wantErrs = 3
	}
	if len(errs) != wantErrs {
		t.Errorf("errors %v, want %d", errs, wantErrs)
	}
	if len(entries) != 2 {
		t.Fatalf("entries %+v", entries)
	}
	for _, e := range entries {
		switch e.Name {
		case "AI":
			if !e.Extra || e.Root != filepath.Dir(extra) {
				t.Errorf("extra entry %+v", e)
			}
		case "inRoot":
			if e.Extra {
				t.Error("a folder already under a root must not be duplicated as an extra")
			}
		default:
			t.Errorf("unexpected entry %+v", e)
		}
	}
}

func TestSetTargetsAndRescanOne(t *testing.T) {
	rootA, rootB := t.TempDir(), t.TempDir()
	mkdir(t, filepath.Join(rootA, "a"))
	writeFile(t, filepath.Join(rootB, "b", "node_modules", "x.js"), 50)
	s := New(Options{
		Roots: []string{rootA}, Markers: config.DefaultMarkers(), BloatRules: config.DefaultBloatRules(), Git: noGit,
	})
	if err := s.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	if ps, _ := s.Projects(); len(ps) != 1 || ps[0].Name != "a" {
		t.Fatalf("before: %+v", ps)
	}
	s.SetTargets([]string{rootB}, nil)
	if err := s.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	ps, _ := s.Projects()
	if len(ps) != 1 || ps[0].Name != "b" || ps[0].Size.Bloat != 50 {
		t.Fatalf("after SetTargets: %+v", ps)
	}

	if err := os.RemoveAll(filepath.Join(rootB, "b", "node_modules")); err != nil { // test fixture cleanup only
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(rootB, "b", "CLAUDE.md"), 5)
	p, err := s.RescanOne(context.Background(), ps[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	if p.Size.Bloat != 0 || p.Size.Total != 5 || !slices.Equal(p.Tools, []string{"claude"}) {
		t.Errorf("RescanOne: %+v", p)
	}
	if got, _ := s.Lookup(ps[0].ID); got.Size.Total != 5 {
		t.Error("RescanOne must update the index")
	}
	if _, err := s.RescanOne(context.Background(), "nope"); err != ErrUnknown {
		t.Errorf("unknown id: %v", err)
	}
	if !s.IsBloatName("Node_Modules") || s.IsBloatName("src") {
		t.Error("IsBloatName")
	}
}

func TestDetectToolsGeminiMarker(t *testing.T) {
	dir := t.TempDir()
	mkdir(t, filepath.Join(dir, ".gemini"))
	if got := DetectTools(dir, config.DefaultMarkers(), "", nil); !slices.Equal(got, []string{"antigravity"}) {
		t.Errorf("got %v", got)
	}
}
