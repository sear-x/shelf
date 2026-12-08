package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"shelf/internal/config"
	"shelf/internal/scan"
	"shelf/internal/store"
)

const token = "test-token"

type fakeOpener struct{ explorer, terminal []string }

func (f *fakeOpener) Explorer(p string) error { f.explorer = append(f.explorer, p); return nil }
func (f *fakeOpener) Terminal(p string) error { f.terminal = append(f.terminal, p); return nil }

type fakeBin struct{ paths []string }

// Recycle records the path and "removes" it by renaming it aside, so tests never touch
// the real Recycle Bin but still see the folder disappear.
func (f *fakeBin) Recycle(p string) error {
	f.paths = append(f.paths, p)
	return os.Rename(p, p+".recycled")
}

type fixture struct {
	srv       *Server
	h         http.Handler
	opener    *fakeOpener
	bin       *fakeBin
	root      string
	downloads string
	appDir    string
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	root := t.TempDir()
	for _, name := range []string{"Fable website (Own design)", "Shelf"} {
		if err := os.MkdirAll(filepath.Join(root, name), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	sc := scan.New(scan.Options{
		Roots: []string{root}, Markers: config.DefaultMarkers(), BloatRules: config.DefaultBloatRules(),
		Git: func(context.Context, string, ...string) (string, error) { return "", nil },
	})
	if err := sc.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	st, err := store.OpenState(filepath.Join(t.TempDir(), "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	op := &fakeOpener{}
	bin := &fakeBin{}
	downloads := t.TempDir()
	appDir := t.TempDir()
	srv := New(Options{
		Token: token, Scanner: sc, State: st, Opener: op,
		Static: fstest.MapFS{
			"index.html":           {Data: []byte("<!doctype html>shelf")},
			"app.js":               {Data: []byte("export {}")},
			"favicon.svg":          {Data: []byte("<svg/>")},
			"icon-128.png":         {Data: []byte("\x89PNG\r\n\x1a\n")},
			"icon-256.png":         {Data: []byte("\x89PNG\r\n\x1a\nbig")},
			"manifest.webmanifest": {Data: []byte("{}")},
		},
		ConfigPath: filepath.Join(appDir, "config.json"), Home: t.TempDir(),
		Downloads: downloads, JournalPath: filepath.Join(appDir, "last-sort.json"),
		Recycler: bin,
	})
	return &fixture{srv: srv, h: srv.Handler(), opener: op, bin: bin, root: root, downloads: downloads, appDir: appDir}
}

func (f *fixture) do(method, target, body string, hdr map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, "http://127.0.0.1:5000"+target, strings.NewReader(body))
	req.Header.Set(TokenHeader, token)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range hdr {
		if v == "" {
			req.Header.Del(k)
		} else {
			req.Header.Set(k, v)
		}
	}
	if h, ok := hdr["Host"]; ok {
		req.Host = h
	}
	rec := httptest.NewRecorder()
	f.h.ServeHTTP(rec, req)
	return rec
}

func (f *fixture) projects(t *testing.T) listResponse {
	t.Helper()
	rec := f.do("GET", "/api/projects", "", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("list: %d %s", rec.Code, rec.Body)
	}
	var lr listResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &lr); err != nil {
		t.Fatal(err)
	}
	return lr
}

func TestTokenRequired(t *testing.T) {
	f := newFixture(t)
	for _, tok := range []string{"", "wrong"} {
		rec := f.do("GET", "/api/projects", "", map[string]string{TokenHeader: tok})
		if rec.Code != http.StatusForbidden {
			t.Errorf("token %q: got %d, want 403", tok, rec.Code)
		}
	}
}

func TestForeignHostRejected(t *testing.T) {
	f := newFixture(t)
	for _, host := range []string{"evil.example.com", "evil.example.com:5000", "192.168.1.5:5000"} {
		rec := f.do("GET", "/api/projects", "", map[string]string{"Host": host})
		if rec.Code != http.StatusForbidden {
			t.Errorf("host %q: got %d, want 403", host, rec.Code)
		}
		if rec := f.do("GET", "/", "", map[string]string{"Host": host}); rec.Code != http.StatusForbidden {
			t.Errorf("static, host %q: got %d, want 403", host, rec.Code)
		}
	}
	for _, host := range []string{"localhost:5000", "[::1]:5000", "127.0.0.1:5000"} {
		if rec := f.do("GET", "/api/projects", "", map[string]string{"Host": host}); rec.Code != http.StatusOK {
			t.Errorf("host %q: got %d, want 200", host, rec.Code)
		}
	}
}

func TestStaticServedWithoutTokenAndWithCSP(t *testing.T) {
	f := newFixture(t)
	rec := f.do("GET", "/", "", map[string]string{TokenHeader: ""})
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "shelf") {
		t.Fatalf("index: %d %s", rec.Code, rec.Body)
	}
	if !strings.Contains(rec.Header().Get("Content-Security-Policy"), "default-src 'self'") {
		t.Error("missing CSP")
	}
	js := f.do("GET", "/app.js", "", nil)
	if ct := js.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/javascript") {
		t.Errorf("app.js content type = %q", ct)
	}
}

func TestFaviconICOServesLargePNG(t *testing.T) {
	f := newFixture(t)
	rec := f.do("GET", "/favicon.ico", "", map[string]string{TokenHeader: ""})
	if rec.Code != http.StatusOK || rec.Body.String() != "\x89PNG\r\n\x1a\nbig" {
		t.Fatalf("favicon.ico: %d %q", rec.Code, rec.Body)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "image/png" {
		t.Errorf("favicon.ico content type = %q", ct)
	}
}

func TestListAndMeta(t *testing.T) {
	f := newFixture(t)
	lr := f.projects(t)
	if len(lr.Projects) != 2 || lr.Projects[0].Name != "Fable website (Own design)" {
		t.Fatalf("projects: %+v", lr.Projects)
	}
	id := lr.Projects[0].ID

	rec := f.do("PUT", "/api/projects/"+id+"/meta", `{"tags":["web"," web ","design"],"pinned":true}`, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("meta: %d %s", rec.Code, rec.Body)
	}
	lr = f.projects(t)
	p := lr.Projects[0]
	if !p.Pinned || len(p.Tags) != 2 || p.Tags[0] != "web" || p.Tags[1] != "design" {
		t.Errorf("after meta: %+v", p)
	}

	if rec := f.do("PUT", "/api/projects/"+id+"/meta", `{"tags":[],"path":"C:\\Windows"}`, nil); rec.Code != http.StatusBadRequest {
		t.Errorf("unknown field: got %d, want 400", rec.Code)
	}
	if rec := f.do("PUT", "/api/projects/nope/meta", `{}`, nil); rec.Code != http.StatusNotFound {
		t.Errorf("unknown id: got %d, want 404", rec.Code)
	}
}

func TestOpenUsesIndexedPathOnly(t *testing.T) {
	f := newFixture(t)
	id := f.projects(t).Projects[1].ID // Shelf

	if rec := f.do("POST", "/api/projects/"+id+"/open?with=explorer&path=C:\\Windows", "", nil); rec.Code != http.StatusNoContent {
		t.Fatalf("open explorer: %d %s", rec.Code, rec.Body)
	}
	if rec := f.do("POST", "/api/projects/"+id+"/open?with=terminal", "", nil); rec.Code != http.StatusNoContent {
		t.Fatalf("open terminal: %d %s", rec.Code, rec.Body)
	}
	want := filepath.Join(f.root, "Shelf")
	if len(f.opener.explorer) != 1 || f.opener.explorer[0] != want {
		t.Errorf("explorer opened %v, want %s", f.opener.explorer, want)
	}
	if len(f.opener.terminal) != 1 || f.opener.terminal[0] != want {
		t.Errorf("terminal opened %v, want %s", f.opener.terminal, want)
	}

	if rec := f.do("POST", "/api/projects/"+id+"/open?with=cmd", "", nil); rec.Code != http.StatusBadRequest {
		t.Errorf("bad 'with': got %d, want 400", rec.Code)
	}
	if rec := f.do("POST", "/api/projects/..%2F..%2FWindows/open?with=explorer", "", nil); rec.Code != http.StatusNotFound {
		t.Errorf("traversal id: got %d, want 404", rec.Code)
	}
	if rec := f.do("GET", "/api/projects/"+id+"/open?with=explorer", "", nil); rec.Code == http.StatusNoContent || len(f.opener.explorer) != 1 {
		t.Errorf("GET must never open anything: got %d, opened %v", rec.Code, f.opener.explorer)
	}
}

func TestHeartbeat(t *testing.T) {
	f := newFixture(t)
	if !f.srv.LastHeartbeat().IsZero() {
		t.Fatal("want zero before first beat")
	}
	if rec := f.do("POST", "/api/heartbeat", "", nil); rec.Code != http.StatusNoContent {
		t.Fatalf("heartbeat: %d", rec.Code)
	}
	if f.srv.LastHeartbeat().IsZero() {
		t.Fatal("heartbeat not recorded")
	}
}

func TestRescan(t *testing.T) {
	f := newFixture(t)
	if rec := f.do("POST", "/api/rescan", "", nil); rec.Code != http.StatusAccepted {
		t.Fatalf("rescan: %d", rec.Code)
	}
	f.srv.opts.Scanner.Wait() // let the scan finish before the temp folder is removed
}
