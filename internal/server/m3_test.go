package server

import (
	"context"
	"encoding/json"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	"shelf/internal/cleanup"
	"shelf/internal/config"
	"shelf/internal/scan"
	"shelf/internal/store"
)

var m3Now = time.Now()

// age sets every file and folder under dir (and dir itself) to be d old.
func age(t *testing.T, dir string, d time.Duration) {
	t.Helper()
	when := m3Now.Add(-d)
	var paths []string
	_ = filepath.WalkDir(dir, func(p string, _ fs.DirEntry, err error) error {
		if err == nil {
			paths = append(paths, p)
		}
		return nil
	})
	slices.Reverse(paths) // children first, so touching them does not refresh the parent
	for _, p := range paths {
		if err := os.Chtimes(p, when, when); err != nil {
			t.Fatal(err)
		}
	}
}

type cleanupFixture struct {
	*fixture
	dirty *atomic.Bool // makes every repo report one changed file
	saved []config.UserSettings
	kr    string // a throwaway extra project: C:\...\kr-abcd
	repo  string // a throwaway extra project with a .git folder
}

// newCleanupFixture tracks two old throwaway folders as extra projects. Git is faked:
// a repo is clean (and has no commits) unless dirty is set.
func newCleanupFixture(t *testing.T) *cleanupFixture {
	t.Helper()
	base := t.TempDir()
	root := filepath.Join(base, "Projects")
	kr := filepath.Join(base, "kr-abcd")
	repo := filepath.Join(base, "kr-wxyz")
	write(t, filepath.Join(root, "app", "main.go"), 10)
	write(t, filepath.Join(kr, "out.txt"), 100)
	write(t, filepath.Join(repo, "out.txt"), 100)
	if err := os.MkdirAll(filepath.Join(repo, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{kr, repo} {
		age(t, d, 30*24*time.Hour)
	}

	dirty := &atomic.Bool{}
	git := func(_ context.Context, _ string, args ...string) (string, error) {
		if args[0] == "status" && dirty.Load() {
			return "# branch.head main\n1 .M N... 100644 100644 100644 a b file.go\n", nil
		}
		return "# branch.head main\n", nil
	}
	sc := scan.New(scan.Options{
		Roots: []string{root}, Extras: []string{kr, repo},
		Markers: config.DefaultMarkers(), BloatRules: config.DefaultBloatRules(), Git: git,
	})
	if err := sc.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	st, err := store.OpenState(filepath.Join(t.TempDir(), "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	cf := &cleanupFixture{dirty: dirty, kr: kr, repo: repo}
	bin := &fakeBin{}
	srv := New(Options{
		Token: token, Scanner: sc, State: st, Opener: &fakeOpener{},
		Static: fstest.MapFS{"index.html": {Data: []byte("x")}},
		Home:   filepath.Join(base, "home"), Downloads: t.TempDir(), JournalPath: filepath.Join(t.TempDir(), "j.json"),
		Recycler: bin, Now: func() time.Time { return m3Now },
		SaveSettings: func(u config.UserSettings) error { cf.saved = append(cf.saved, u); return nil },
	})
	cf.fixture = &fixture{srv: srv, h: srv.Handler(), bin: bin, root: root}
	return cf
}

func (f *cleanupFixture) report(t *testing.T) cleanup.Report {
	t.Helper()
	rec := f.do("GET", "/api/cleanup", "", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET cleanup: %d %s", rec.Code, rec.Body)
	}
	var r cleanup.Report
	if err := json.Unmarshal(rec.Body.Bytes(), &r); err != nil {
		t.Fatal(err)
	}
	return r
}

func find(t *testing.T, list []cleanup.Suggestion, path string) cleanup.Suggestion {
	t.Helper()
	for _, s := range list {
		if s.Path == path {
			return s
		}
	}
	t.Fatalf("%s not in %+v", path, list)
	return cleanup.Suggestion{}
}

func TestCleanupRecyclesSafeFolderAndUntracksIt(t *testing.T) {
	f := newCleanupFixture(t)
	r := f.report(t)
	s := find(t, r.Safe, f.kr)
	if s.Kind != cleanup.KindFolder || s.Reason == "" {
		t.Fatalf("suggestion %+v", s)
	}
	for _, p := range r.Safe {
		if p.Name == "app" {
			t.Fatal("the recently changed project must not be offered")
		}
	}

	rec := f.do("POST", "/api/cleanup/recycle", `{"id":"`+s.ID+`"}`, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("recycle: %d %s", rec.Code, rec.Body)
	}
	if !slices.Equal(f.bin.paths, []string{f.kr}) {
		t.Fatalf("recycled %v; want exactly %s", f.bin.paths, f.kr)
	}
	// Gone from the lists at once, without waiting for the rescan.
	if _, still := f.report(t).Find(s.ID); still {
		t.Fatal("recycled folder still listed")
	}
	f.srv.opts.Scanner.Wait()
	if len(f.saved) != 1 || slices.Contains(f.saved[0].ExtraProjects, f.kr) || !slices.Contains(f.saved[0].ExtraProjects, f.repo) {
		t.Fatalf("settings after recycle: %+v", f.saved)
	}
}

func TestCleanupRefusesProtectedAndUnknown(t *testing.T) {
	f := newCleanupFixture(t)
	f.dirty.Store(true)
	rescan(t, f.fixture)
	r := f.report(t)
	s := find(t, r.Protected, f.repo)
	if rec := f.do("POST", "/api/cleanup/recycle", `{"id":"`+s.ID+`"}`, nil); rec.Code != http.StatusConflict {
		t.Fatalf("protected: %d %s", rec.Code, rec.Body)
	}
	if rec := f.do("POST", "/api/cleanup/recycle", `{"id":"cdeadbeef"}`, nil); rec.Code != http.StatusNotFound {
		t.Fatalf("unknown id: %d", rec.Code)
	}
	if rec := f.do("POST", "/api/cleanup/recycle", `{"path":"C:\\"}`, nil); rec.Code != http.StatusBadRequest {
		t.Fatalf("a path instead of an id: %d", rec.Code)
	}
	if len(f.bin.paths) != 0 {
		t.Fatalf("recycled %v", f.bin.paths)
	}
}

// The list said "safe", but the repo got uncommitted work before the click.
func TestCleanupRechecksGitBeforeRecycling(t *testing.T) {
	f := newCleanupFixture(t)
	s := find(t, f.report(t).Safe, f.repo)
	f.dirty.Store(true)
	rec := f.do("POST", "/api/cleanup/recycle", `{"id":"`+s.ID+`"}`, nil)
	if rec.Code != http.StatusConflict || len(f.bin.paths) != 0 {
		t.Fatalf("got %d %s, recycled %v", rec.Code, rec.Body, f.bin.paths)
	}
}

// The folder was changed after the list was made: it is now "recent", so it stays.
func TestCleanupRechecksChangesBeforeRecycling(t *testing.T) {
	f := newCleanupFixture(t)
	s := find(t, f.report(t).Safe, f.kr)
	write(t, filepath.Join(f.kr, "new-work.txt"), 10)
	rec := f.do("POST", "/api/cleanup/recycle", `{"id":"`+s.ID+`"}`, nil)
	if rec.Code != http.StatusConflict || len(f.bin.paths) != 0 {
		t.Fatalf("got %d %s, recycled %v", rec.Code, rec.Body, f.bin.paths)
	}
}

func TestCleanupKeep(t *testing.T) {
	f := newCleanupFixture(t)
	s := find(t, f.report(t).Safe, f.kr)
	if rec := f.do("PUT", "/api/cleanup/keep", `{"id":"`+s.ID+`","keep":true}`, nil); rec.Code != http.StatusOK {
		t.Fatalf("keep: %d %s", rec.Code, rec.Body)
	}
	r := f.report(t)
	find(t, r.Kept, f.kr)
	for _, x := range r.Safe {
		if x.ID == s.ID {
			t.Fatal("kept folder still suggested")
		}
	}
	if rec := f.do("POST", "/api/cleanup/recycle", `{"id":"`+s.ID+`"}`, nil); rec.Code != http.StatusConflict || len(f.bin.paths) != 0 {
		t.Fatalf("recycling a kept folder: %d", rec.Code)
	}
	if rec := f.do("PUT", "/api/cleanup/keep", `{"id":"`+s.ID+`","keep":false}`, nil); rec.Code != http.StatusOK {
		t.Fatalf("unkeep: %d", rec.Code)
	}
	find(t, f.report(t).Safe, f.kr)
	if rec := f.do("PUT", "/api/cleanup/keep", `{"id":"cnope","keep":true}`, nil); rec.Code != http.StatusNotFound {
		t.Fatalf("keep unknown: %d", rec.Code)
	}
}

func TestCleanupEndpointsNeedTokenAndOrigin(t *testing.T) {
	f := newCleanupFixture(t)
	s := find(t, f.report(t).Safe, f.kr)
	body := `{"id":"` + s.ID + `"}`
	for name, hdr := range map[string]map[string]string{
		"no token":     {TokenHeader: ""},
		"wrong token":  {TokenHeader: "nope"},
		"cross origin": {"Origin": "http://evil.example"},
		"cross site":   {"Sec-Fetch-Site": "cross-site"},
		"foreign host": {"Host": "evil.example"},
	} {
		if rec := f.do("POST", "/api/cleanup/recycle", body, hdr); rec.Code != http.StatusForbidden {
			t.Errorf("%s: got %d", name, rec.Code)
		}
	}
	if rec := f.do("GET", "/api/cleanup", "", map[string]string{TokenHeader: ""}); rec.Code != http.StatusForbidden {
		t.Errorf("GET without token: %d", rec.Code)
	}
	if len(f.bin.paths) != 0 {
		t.Fatalf("recycled %v", f.bin.paths)
	}
}

func TestPrimaryOverride(t *testing.T) {
	f := newFixture(t)
	id := projectByName(t, f, "Shelf").ID
	if rec := f.do("PUT", "/api/projects/"+id+"/primary", `{"tool":"codex"}`, nil); rec.Code != http.StatusOK {
		t.Fatalf("set primary: %d %s", rec.Code, rec.Body)
	}
	p := projectByName(t, f, "Shelf")
	if p.Primary != "codex" || !p.PrimaryManual || !slices.Contains(p.Tools, "codex") {
		t.Fatalf("view %+v", p)
	}
	// Saving tags and pin keeps the choice.
	if rec := f.do("PUT", "/api/projects/"+id+"/meta", `{"tags":["x"],"pinned":true}`, nil); rec.Code != http.StatusOK {
		t.Fatalf("meta: %d", rec.Code)
	}
	if p := projectByName(t, f, "Shelf"); p.Primary != "codex" || !p.Pinned {
		t.Fatalf("after meta save: %+v", p)
	}
	if rec := f.do("PUT", "/api/projects/"+id+"/primary", `{"tool":"notepad"}`, nil); rec.Code != http.StatusBadRequest {
		t.Fatalf("unknown tool: %d", rec.Code)
	}
	if rec := f.do("PUT", "/api/projects/"+id+"/primary", `{"tool":""}`, nil); rec.Code != http.StatusOK {
		t.Fatalf("reset: %d", rec.Code)
	}
	if p := projectByName(t, f, "Shelf"); p.Primary != "" || p.PrimaryManual {
		t.Fatalf("after reset: %+v", p)
	}
}
