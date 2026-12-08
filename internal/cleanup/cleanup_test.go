package cleanup

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"shelf/internal/readonlycheck"
	"shelf/internal/scan"
)

func TestPackageIsReadOnly(t *testing.T) {
	readonlycheck.Forbid(t, ".", readonlycheck.WriteCalls)
}

var now = time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)

const day = 24 * time.Hour

// proj builds a measured project. Options adjust it.
func proj(path string, opts ...func(*scan.Project)) scan.Project {
	p := scan.Project{
		ID: scan.ProjectID(path), Name: filepath.Base(path), Path: path,
		Modified: now.Add(-60 * day),
		Size:     scan.SizeInfo{Done: true, Total: 3 << 20, Files: 40},
	}
	for _, o := range opts {
		o(&p)
	}
	return p
}

func idle(d time.Duration) func(*scan.Project) {
	return func(p *scan.Project) { p.Modified = now.Add(-d) }
}
func size(n int64) func(*scan.Project) {
	return func(p *scan.Project) { p.Size.Total = n }
}
func empty(p *scan.Project) { p.Size.Total, p.Size.Files = 0, 0 }
func pushed(p *scan.Project) {
	p.Git = scan.GitInfo{Repo: true, Branch: "main", Upstream: "origin/main", LastCommit: now.Add(-90 * day)}
}
func localRepo(p *scan.Project) {
	p.Git = scan.GitInfo{Repo: true, Branch: "main", LastCommit: now.Add(-90 * day)}
}
func dirty(p *scan.Project) { pushed(p); p.Git.Changed = 2 }
func ahead(p *scan.Project) { pushed(p); p.Git.Ahead = 1 }
func gitErr(p *scan.Project) {
	p.Git = scan.GitInfo{Repo: true, Error: "fatal: bad object"}
}
func caches(n int64) func(*scan.Project) {
	return func(p *scan.Project) {
		p.Size.BloatDirs = append(p.Size.BloatDirs,
			scan.BloatDir{Rel: "node_modules", Bytes: n, Kind: "cache"},
			scan.BloatDir{Rel: "dist", Bytes: 900 << 20, Kind: "build"})
	}
}

func classifyOne(t *testing.T, in Input, others ...Input) (Suggestion, bool) {
	t.Helper()
	r := Classify(append([]Input{in}, others...), nil, now)
	return r.Find(SuggestionID(KindFolder, in.Project.Path))
}

func TestClassifyFolders(t *testing.T) {
	cases := []struct {
		name string
		in   Input
		want Confidence // "" = no suggestion at all
	}{
		{"empty folder", Input{Project: proj(`C:\x\Empty`, empty)}, Safe},
		{"kr run, no git, stale", Input{Project: proj(`C:\kr-c3t6`)}, Safe},
		{"eval-harness run, pushed", Input{Project: proj(`C:\eval-harness\runs\big-v4`, pushed)}, Safe},
		{"jd folder", Input{Project: proj(`C:\jd-p1-q8`)}, Safe},
		{"kr run, local-only git", Input{Project: proj(`C:\kr-e9r2`, localRepo)}, Review},
		{"kr run, too big", Input{Project: proj(`C:\kr-h5w1`, size(500<<20))}, Review},
		{"archive name", Input{Project: proj(`C:\Projects\shop-archive-2025`, pushed)}, Review},
		{"export copy, 10 days", Input{Project: proj(`C:\Projects\site-export`, idle(10*day))}, Review},
		{"export copy, 3 days", Input{Project: proj(`C:\Projects\site-export-v2`, idle(3*day))}, Protected},
		{"stale no git", Input{Project: proj(`C:\Projects\notes`, idle(20*day))}, Review},
		{"active pushed repo", Input{Project: proj(`C:\Projects\app`, pushed)}, ""},
		{"no git, but recent enough", Input{Project: proj(`C:\Projects\fresh`, idle(10*day))}, ""},

		// Protection always wins.
		{"kr run, dirty", Input{Project: proj(`C:\kr-n7d3`, dirty)}, Protected},
		{"kr run, unpushed", Input{Project: proj(`C:\kr-p8d2`, ahead)}, Protected},
		{"kr run, git error", Input{Project: proj(`C:\kr-q2v8`, gitErr)}, Protected},
		{"kr run, pinned", Input{Project: proj(`C:\kr-r4g9`), Pinned: true}, Protected},
		{"kr run, recent", Input{Project: proj(`C:\kr-s1h7`, idle(2*day))}, Protected},
		{"empty but recent", Input{Project: proj(`C:\x\New`, empty, idle(time.Hour))}, Protected},
		{"archive, dirty", Input{Project: proj(`C:\Projects\site-export`, dirty)}, Protected},
		{"big utility folder", Input{Project: proj(`C:\AI`, size(5<<30))}, Protected},
		{"local-only repo, archive name", Input{Project: proj(`C:\Projects\old-copy`, localRepo)}, Protected},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s, ok := classifyOne(t, c.in)
			if c.want == "" {
				if ok {
					t.Fatalf("got %+v; want no suggestion", s)
				}
				return
			}
			if !ok || s.Confidence != c.want {
				t.Fatalf("got %+v (found=%v); want %s", s, ok, c.want)
			}
			if s.Reason == "" || s.Git == "" {
				t.Fatalf("every suggestion needs a reason and git state: %+v", s)
			}
		})
	}
}

// Dirty, unpushed, pinned or recent folders must never land in Safe or Review, whatever
// their name or size says.
func TestProtectedNeverOffered(t *testing.T) {
	risky := []func(*scan.Project){dirty, ahead, gitErr, idle(time.Hour)}
	paths := []string{`C:\kr-aaaa`, `C:\eval-harness\runs\x`, `C:\Projects\a-archive`, `C:\Projects\loose`, `C:\x\Empty`}
	var items []Input
	for _, path := range paths {
		for i, r := range risky {
			items = append(items, Input{Project: proj(path+string(rune('0'+i)), r)})
		}
		items = append(items, Input{Project: proj(path + "-pinned"), Pinned: true})
	}
	rep := Classify(items, nil, now)
	if len(rep.Safe)+len(rep.Review) != 0 {
		t.Fatalf("offered protected folders: safe=%+v review=%+v", rep.Safe, rep.Review)
	}
}

func TestVersionSnapshots(t *testing.T) {
	items := []Input{
		{Project: proj(`C:\Projects\app-v2`, pushed)},
		{Project: proj(`C:\Projects\app-v3`, pushed)},
		{Project: proj(`C:\Projects\tool-v2`, pushed)}, // the only version: not a duplicate
	}
	rep := Classify(items, nil, now)
	if len(rep.Review) != 1 || rep.Review[0].Name != "app-v2" {
		t.Fatalf("review = %+v; only the older app-v2 should be offered", rep.Review)
	}
}

func TestCaches(t *testing.T) {
	idleRepo := Input{Project: proj(`C:\Projects\web`, pushed, caches(300<<20))}
	rep := Classify([]Input{idleRepo}, nil, now)
	s, ok := rep.Find(SuggestionID(KindCaches, idleRepo.Project.Path))
	if !ok || s.Confidence != Safe || len(s.Rels) != 1 || s.Rels[0] != "node_modules" || s.Bytes != 300<<20 {
		t.Fatalf("caches = %+v; want only node_modules (never build output)", s)
	}

	for name, in := range map[string]Input{
		"dirty":  {Project: proj(`C:\Projects\a`, dirty, caches(300<<20))},
		"pinned": {Project: proj(`C:\Projects\b`, pushed, caches(300<<20)), Pinned: true},
	} {
		s, _ := Classify([]Input{in}, nil, now).Find(SuggestionID(KindCaches, in.Project.Path))
		if s.Confidence != Protected {
			t.Errorf("%s: %+v", name, s)
		}
	}
	// Too small, or the project is in use: nothing to say.
	for _, in := range []Input{
		{Project: proj(`C:\Projects\c`, pushed, caches(10<<20))},
		{Project: proj(`C:\Projects\d`, pushed, caches(300<<20), idle(10*day))},
	} {
		if r := Classify([]Input{in}, nil, now); len(r.Safe)+len(r.Review)+len(r.Protected) != 0 {
			t.Errorf("%s: %+v", in.Project.Name, r)
		}
	}
}

func TestKeptAndMeasuring(t *testing.T) {
	a := Input{Project: proj(`C:\kr-aaaa`)}
	b := Input{Project: proj(`C:\kr-bbbb`)}
	c := Input{Project: proj(`C:\kr-cccc`)}
	c.Project.Size.Done = false
	kept := map[string]time.Time{SuggestionID(KindFolder, a.Project.Path): now}
	rep := Classify([]Input{a, b, c}, kept, now)
	if len(rep.Safe) != 1 || rep.Safe[0].Name != "kr-bbbb" || len(rep.Kept) != 1 || rep.Kept[0].Name != "kr-aaaa" {
		t.Fatalf("report %+v", rep)
	}
	if rep.Measuring != 1 {
		t.Fatalf("measuring = %d", rep.Measuring)
	}
}

func TestContainsOtherProject(t *testing.T) {
	outer := Input{Project: proj(`C:\eval-harness\runs`)}
	inner := Input{Project: proj(`C:\eval-harness\runs\big`)}
	s, _ := classifyOne(t, outer, inner)
	if s.Confidence != Protected || !strings.Contains(s.Reason, "another tracked project") {
		t.Fatalf("outer = %+v", s)
	}
}

func TestCheckFolder(t *testing.T) {
	base := t.TempDir()
	home := filepath.Join(base, "home")
	root := filepath.Join(base, "Projects")
	proj := filepath.Join(root, "app")
	extra := filepath.Join(base, "kr-abcd")
	holder := filepath.Join(base, "holder")
	sys := filepath.Join(base, "sys")
	for _, d := range []string{filepath.Join(home, "Desktop"), filepath.Join(home, "Downloads", "x"), proj, extra,
		filepath.Join(holder, "inner"), filepath.Join(sys, "app")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	file := filepath.Join(base, "file.txt")
	if err := os.WriteFile(file, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	g := Guard{Roots: []string{root}, Projects: []string{proj, extra, filepath.Join(holder, "inner")}, Home: home, Skip: []string{sys}}

	for _, ok := range []string{proj, extra, filepath.Join(home, "Downloads", "x")} {
		if err := g.CheckFolder(ok); err != nil {
			t.Errorf("%s: %v", ok, err)
		}
	}
	bad := []string{
		"", "relative", filepath.VolumeName(base) + `\`, home, filepath.Join(home, "Desktop"), filepath.Join(home, "Downloads"),
		root, base, holder, filepath.Join(sys, "app"), file, filepath.Join(base, "missing"),
	}
	for _, b := range bad {
		if err := g.CheckFolder(b); err == nil {
			t.Errorf("%q should be refused", b)
		}
	}

	link := filepath.Join(base, "kr-link")
	if mkJunction(t, link, extra) {
		if err := g.CheckFolder(link); !errors.Is(err, ErrRefused) {
			t.Errorf("junction: %v", err)
		}
		if err := g.CheckFolder(filepath.Join(link, "nested")); err == nil {
			t.Error("path through a junction should be refused")
		}
	}
}

func mkJunction(t *testing.T, link, target string) bool {
	t.Helper()
	if runtime.GOOS != "windows" {
		return os.Symlink(target, link) == nil
	}
	return exec.Command("cmd", "/c", "mklink", "/J", link, target).Run() == nil
}
