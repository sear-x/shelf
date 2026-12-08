package server

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"shelf/internal/aihistory"
	"shelf/internal/config"
	"shelf/internal/organize"
	"shelf/internal/readonlycheck"
	"shelf/internal/scan"
	"shelf/internal/store"
)

func write(t *testing.T, path string, n int) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(strings.Repeat("x", n)), 0o644); err != nil {
		t.Fatal(err)
	}
}

func junction(t *testing.T, link, target string) {
	t.Helper()
	if runtime.GOOS != "windows" {
		if err := os.Symlink(target, link); err != nil {
			t.Skip("symlinks unsupported")
		}
		return
	}
	if out, err := exec.Command("cmd", "/c", "mklink", "/J", link, target).CombinedOutput(); err != nil {
		t.Skipf("mklink failed: %v %s", err, out)
	}
}

func rescan(t *testing.T, f *fixture) {
	t.Helper()
	if err := f.srv.opts.Scanner.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func projectByName(t *testing.T, f *fixture, name string) projectView {
	t.Helper()
	for _, p := range f.projects(t).Projects {
		if p.Name == name {
			return p
		}
	}
	t.Fatalf("project %s not found", name)
	return projectView{}
}

func TestServerNeverDeletesDirectly(t *testing.T) {
	readonlycheck.Forbid(t, ".", []string{"Remove", "RemoveAll"})
}

func TestOriginChecks(t *testing.T) {
	f := newFixture(t)
	cases := []struct {
		hdr  map[string]string
		want int
	}{
		{map[string]string{"Origin": "http://evil.example"}, http.StatusForbidden},
		{map[string]string{"Origin": "http://127.0.0.1:5001"}, http.StatusForbidden},
		{map[string]string{"Sec-Fetch-Site": "cross-site"}, http.StatusForbidden},
		{map[string]string{"Sec-Fetch-Site": "same-site"}, http.StatusForbidden},
		{map[string]string{"Origin": "http://127.0.0.1:5000", "Sec-Fetch-Site": "same-origin"}, http.StatusAccepted},
	}
	for _, c := range cases {
		rec := f.do("POST", "/api/rescan", "", c.hdr)
		if rec.Code != c.want {
			t.Errorf("%v: got %d, want %d", c.hdr, rec.Code, c.want)
		}
		f.srv.opts.Scanner.Wait()
	}
	// Reads stay possible (they change nothing), but still need the token.
	if rec := f.do("GET", "/api/projects", "", map[string]string{"Origin": "http://evil.example"}); rec.Code != http.StatusOK {
		t.Errorf("GET with foreign origin: %d", rec.Code)
	}
}

func TestBodiesMustBeJSON(t *testing.T) {
	f := newFixture(t)
	id := f.projects(t).Projects[0].ID
	rec := f.do("PUT", "/api/projects/"+id+"/meta", `{"tags":[]}`, map[string]string{"Content-Type": "text/plain"})
	if rec.Code != http.StatusUnsupportedMediaType {
		t.Errorf("text/plain body: got %d, want 415", rec.Code)
	}
}

func TestFaviconServedAsSVG(t *testing.T) {
	f := newFixture(t)
	rec := f.do("GET", "/favicon.svg", "", nil)
	if ct := rec.Header().Get("Content-Type"); ct != "image/svg+xml" {
		t.Errorf("favicon content type = %q", ct)
	}
}

// The window icon and manifest need pinned types too: Windows' MIME registry often has
// no entry for .webmanifest, and Edge ignores a manifest served as anything else.
func TestIconAndManifestTypes(t *testing.T) {
	f := newFixture(t)
	for path, want := range map[string]string{
		"/icon-128.png":         "image/png",
		"/manifest.webmanifest": "application/manifest+json",
	} {
		rec := f.do("GET", path, "", nil)
		if rec.Code != 200 {
			t.Errorf("%s: status %d", path, rec.Code)
		}
		if ct := rec.Header().Get("Content-Type"); ct != want {
			t.Errorf("%s: content type = %q, want %q", path, ct, want)
		}
	}
}

func TestCleanRecyclesOnlyScannedBloat(t *testing.T) {
	f := newFixture(t)
	shelf := filepath.Join(f.root, "Shelf")
	write(t, filepath.Join(shelf, "go.mod"), 10)
	write(t, filepath.Join(shelf, "dist", "shelf.exe"), 500) // Go release: not bloat
	write(t, filepath.Join(shelf, "node_modules", "a.js"), 300)
	write(t, filepath.Join(shelf, ".cache", "b"), 100)
	rescan(t, f)
	p := projectByName(t, f, "Shelf")
	if p.Size.Bloat != 400 {
		t.Fatalf("bloat = %d, want 400 (dist next to go.mod must not count): %+v", p.Size.Bloat, p.Size.BloatDirs)
	}

	bad := []string{`dist`, `..\Fable website (Own design)`, `node_modules\..\..`, shelf, `C:\Windows`, ``}
	for _, rel := range bad {
		body, _ := json.Marshal(map[string][]string{"rels": {rel}})
		rec := f.do("POST", "/api/projects/"+p.ID+"/clean", string(body), nil)
		if rec.Code != http.StatusConflict {
			t.Errorf("rel %q: got %d, want 409", rel, rec.Code)
		}
	}
	if len(f.bin.paths) != 0 {
		t.Fatalf("nothing should have been recycled, got %v", f.bin.paths)
	}

	rec := f.do("POST", "/api/projects/"+p.ID+"/clean", `{"rels":["node_modules"]}`, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("clean: %d %s", rec.Code, rec.Body)
	}
	want := filepath.Join(shelf, "node_modules")
	if !slices.Equal(f.bin.paths, []string{want}) {
		t.Fatalf("recycled %v, want only %s", f.bin.paths, want)
	}
	var res cleanResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &res); err != nil {
		t.Fatal(err)
	}
	if res.Project == nil || res.Project.Size.Bloat != 100 {
		t.Errorf("project should be re-measured with only .cache left: %+v", res.Project)
	}
	if _, err := os.Stat(filepath.Join(shelf, "dist", "shelf.exe")); err != nil {
		t.Error("dist must be untouched")
	}

	if rec := f.do("POST", "/api/projects/nope/clean", `{"rels":["node_modules"]}`, nil); rec.Code != http.StatusNotFound {
		t.Errorf("unknown project: %d", rec.Code)
	}
	if rec := f.do("POST", "/api/projects/"+p.ID+"/clean", `{"rels":[".cache"],"path":"C:\\"}`, nil); rec.Code != http.StatusBadRequest {
		t.Errorf("unknown field: %d", rec.Code)
	}
}

func TestCleanRefusesJunctionSwappedInAfterScan(t *testing.T) {
	f := newFixture(t)
	shelf := filepath.Join(f.root, "Shelf")
	write(t, filepath.Join(shelf, "node_modules", "a.js"), 300)
	rescan(t, f)
	p := projectByName(t, f, "Shelf")

	// After the scan, node_modules is replaced by a junction to precious data.
	precious := t.TempDir()
	write(t, filepath.Join(precious, "keep.txt"), 5)
	if err := os.Rename(filepath.Join(shelf, "node_modules"), filepath.Join(shelf, "nm-old")); err != nil {
		t.Fatal(err)
	}
	junction(t, filepath.Join(shelf, "node_modules"), precious)

	rec := f.do("POST", "/api/projects/"+p.ID+"/clean", `{"rels":["node_modules"]}`, nil)
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "junction") {
		t.Fatalf("junction: got %d %s", rec.Code, rec.Body)
	}
	if len(f.bin.paths) != 0 {
		t.Fatalf("recycled %v through a junction", f.bin.paths)
	}
	if _, err := os.Stat(filepath.Join(precious, "keep.txt")); err != nil {
		t.Fatal("junction target was touched")
	}
}

func TestDownloadsPreviewSortUndo(t *testing.T) {
	f := newFixture(t)
	old := time.Now().Add(-72 * time.Hour)
	for _, n := range []string{"report.pdf", "photo.jpg", "setup.exe", "new.zip", "half.crdownload"} {
		p := filepath.Join(f.downloads, n)
		write(t, p, 10)
		if n != "new.zip" {
			if err := os.Chtimes(p, old, old); err != nil {
				t.Fatal(err)
			}
		}
	}
	write(t, filepath.Join(f.downloads, "Documents", "report.pdf"), 3) // name clash

	rec := f.do("POST", "/api/downloads/preview", `{"includeRecent":false}`, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("preview: %d %s", rec.Code, rec.Body)
	}
	var plan organize.Plan
	if err := json.Unmarshal(rec.Body.Bytes(), &plan); err != nil {
		t.Fatal(err)
	}
	if len(plan.Items) != 3 || len(plan.Skipped) != 2 {
		t.Fatalf("plan items %+v skipped %+v", plan.Items, plan.Skipped)
	}
	// Preview changes nothing.
	if _, err := os.Stat(filepath.Join(f.downloads, "Images")); err == nil {
		t.Fatal("preview created a folder")
	}

	// A stale plan id and names outside the plan are refused.
	if rec := f.do("POST", "/api/downloads/sort", `{"planId":"nope","names":["report.pdf"]}`, nil); rec.Code != http.StatusConflict {
		t.Errorf("stale plan: %d", rec.Code)
	}
	body, _ := json.Marshal(map[string]any{"planId": plan.ID, "names": []string{"report.pdf", "photo.jpg", `..\outside.txt`, "new.zip"}})
	rec = f.do("POST", "/api/downloads/sort", string(body), nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("sort: %d %s", rec.Code, rec.Body)
	}
	var res organize.Result
	_ = json.Unmarshal(rec.Body.Bytes(), &res)
	if len(res.Moved) != 2 || len(res.Skipped) != 2 {
		t.Fatalf("sort result %+v", res)
	}
	if _, err := os.Stat(filepath.Join(f.downloads, "Documents", "report (1).pdf")); err != nil {
		t.Error("clash should be renamed, not overwritten")
	}
	if b, _ := os.ReadFile(filepath.Join(f.downloads, "Documents", "report.pdf")); len(b) != 3 {
		t.Error("existing Documents\\report.pdf was overwritten")
	}
	if _, err := os.Stat(filepath.Join(f.downloads, "setup.exe")); err != nil {
		t.Error("unselected file moved")
	}
	// A plan is used once.
	if rec := f.do("POST", "/api/downloads/sort", string(body), nil); rec.Code != http.StatusConflict {
		t.Errorf("reused plan: %d", rec.Code)
	}

	rec = f.do("GET", "/api/downloads", "", nil)
	var st downloadsView
	_ = json.Unmarshal(rec.Body.Bytes(), &st)
	if !st.Undo.CanUndo || st.Undo.Files != 2 {
		t.Fatalf("status %+v", st)
	}

	if rec := f.do("POST", "/api/downloads/undo", "", nil); rec.Code != http.StatusOK {
		t.Fatalf("undo: %d %s", rec.Code, rec.Body)
	}
	for _, n := range []string{"report.pdf", "photo.jpg"} {
		if _, err := os.Stat(filepath.Join(f.downloads, n)); err != nil {
			t.Errorf("%s not moved back", n)
		}
	}
	if _, err := os.Stat(filepath.Join(f.downloads, "Images")); err == nil {
		t.Error("empty Images folder created by the sort should be gone")
	}
	if _, err := os.Stat(filepath.Join(f.downloads, "Documents", "report.pdf")); err != nil {
		t.Error("pre-existing Documents folder and file must stay")
	}
	if rec := f.do("POST", "/api/downloads/undo", "", nil); rec.Code != http.StatusConflict {
		t.Errorf("second undo: %d", rec.Code)
	}
}

func TestFoldersValidationAndSave(t *testing.T) {
	f := newFixture(t)
	missing := filepath.Join(f.root, "missing")
	fileNotDir := filepath.Join(f.root, "file.txt")
	write(t, fileNotDir, 1)
	bad := []string{
		`{"roots":["relative\\path"],"extraProjects":[]}`,
		`{"roots":[` + q(missing) + `],"extraProjects":[]}`,
		`{"roots":[` + q(fileNotDir) + `],"extraProjects":[]}`,
		`{"roots":["C:\\"],"extraProjects":[]}`,
		`{"roots":[` + q(f.srv.opts.Home) + `],"extraProjects":[]}`,
		`{"roots":[],"extraProjects":[]}`,
	}
	for _, b := range bad {
		if rec := f.do("PUT", "/api/folders", b, nil); rec.Code != http.StatusBadRequest {
			t.Errorf("%s: got %d, want 400 (%s)", b, rec.Code, rec.Body)
		}
	}
	if _, err := os.Stat(f.srv.opts.ConfigPath); err == nil {
		t.Fatal("invalid settings must not be saved")
	}

	extra := t.TempDir()
	write(t, filepath.Join(extra, "CLAUDE.md"), 1)
	body := `{"roots":[` + q(f.root) + `],"extraProjects":[` + q(extra) + `],"downloads":` + q(f.downloads) + `}`
	rec := f.do("PUT", "/api/folders", body, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("save: %d %s", rec.Code, rec.Body)
	}
	f.srv.opts.Scanner.Wait()
	u, err := config.ReadUser(f.srv.opts.ConfigPath)
	if err != nil || len(u.ExtraProjects) != 1 || u.ExtraProjects[0] != extra {
		t.Fatalf("saved config %+v, %v", u, err)
	}
	p := projectByName(t, f, filepath.Base(extra))
	if !p.Extra || !slices.Equal(p.Tools, []string{"claude"}) {
		t.Errorf("extra project %+v", p)
	}
	if rec := f.do("POST", "/api/folders/discovered/dnope/add", "", nil); rec.Code != http.StatusNotFound {
		t.Errorf("unknown discovered id: %d", rec.Code)
	}
}

func TestAddDiscoveredByID(t *testing.T) {
	root := t.TempDir()
	write(t, filepath.Join(root, "inside", "x"), 1)
	outside := t.TempDir()
	codex := t.TempDir()
	state := `{"local-projects":{"p":{"rootPaths":[` + q(outside) + `,` + q(filepath.Join(root, "inside")) + `]}}}`
	write(t, filepath.Join(codex, ".codex-global-state.json"), 0)
	if err := os.WriteFile(filepath.Join(codex, ".codex-global-state.json"), []byte(state), 0o644); err != nil {
		t.Fatal(err)
	}
	sc := scan.New(scan.Options{
		Roots: []string{root}, Markers: config.DefaultMarkers(), BloatRules: config.DefaultBloatRules(),
		History: config.HistoryPaths{CodexDir: codex},
		Git:     func(context.Context, string, ...string) (string, error) { return "", nil },
	})
	if err := sc.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	st, _ := store.OpenState(filepath.Join(t.TempDir(), "state.json"))
	appDir := t.TempDir()
	srv := New(Options{Token: token, Scanner: sc, State: st, ConfigPath: filepath.Join(appDir, "config.json"), Home: t.TempDir()})
	f := &fixture{srv: srv, h: srv.Handler()}

	rec := f.do("GET", "/api/folders", "", nil)
	var v foldersView
	if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil {
		t.Fatal(err)
	}
	// The folder inside the root is already tracked; only the outside one is offered.
	if len(v.Discovered) != 1 || v.Discovered[0].Path != outside || v.Discovered[0].ID != aihistory.CandidateID(outside) {
		t.Fatalf("discovered %+v", v.Discovered)
	}
	if !slices.Equal(projectTools(t, f, "inside"), []string{"codex"}) {
		t.Error("project inside the root should be detected as Codex from history")
	}

	rec = f.do("POST", "/api/folders/discovered/"+v.Discovered[0].ID+"/add", "", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("add: %d %s", rec.Code, rec.Body)
	}
	sc.Wait()
	_ = json.Unmarshal(rec.Body.Bytes(), &v)
	if len(v.Discovered) != 0 || !slices.Equal(v.ExtraProjects, []string{outside}) {
		t.Fatalf("after add: %+v", v)
	}
}

func projectTools(t *testing.T, f *fixture, name string) []string {
	return projectByName(t, f, name).Tools
}

func q(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}
