package aihistory

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"shelf/internal/config"
	"shelf/internal/readonlycheck"
)

func TestPackageIsReadOnly(t *testing.T) {
	readonlycheck.Forbid(t, ".", readonlycheck.WriteCalls)
}

func put(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func js(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

func TestExtractFileURIs(t *testing.T) {
	raw := []byte("junk\x00file:///c:/Projects/Frontend%20%28neon%20xhigh%29\x12" +
		"\"file:///C%3A/Projects/QuickDrop/dist/app.exe\"" +
		"file:///d:/Code/Trunc%2\x00" + // truncated escape
		"file:///c:/Projects/Frontend%20%28neon%20xhigh%29\x00") // duplicate
	got := ExtractFileURIs(raw, false)
	want := []string{`C:\Projects\Frontend (neon xhigh)`, `C:\Projects\QuickDrop\dist\app.exe`, `D:\Code\Trunc`}
	if !slices.Equal(got, want) {
		t.Fatalf("got %q\nwant %q", got, want)
	}
}

func TestExtractFileURIsProtobufLength(t *testing.T) {
	uri := "file:///c:/Projects/QuickDrop"
	// A protobuf string: tag 0x0a, length, bytes; followed by tag '2' (0x32), which is
	// printable and would otherwise be glued onto the path.
	raw := append([]byte{0x0a, byte(len(uri))}, []byte(uri+"2xyz")...)
	got := ExtractFileURIs(raw, true)
	if !slices.Equal(got, []string{`C:\Projects\QuickDrop`}) {
		t.Fatalf("got %q", got)
	}
}

// fakeHome builds Claude, Codex and Antigravity history pointing at real temp folders.
func fakeHome(t *testing.T) (config.HistoryPaths, map[string]string) {
	t.Helper()
	home := t.TempDir()
	projects := filepath.Join(home, "Projects")
	dirs := map[string]string{
		"claudeProj": filepath.Join(projects, "ClaudeOnly"),
		"codexProj":  filepath.Join(projects, "ImproveGit"),
		"codexSub":   filepath.Join(projects, "CodexSub"),
		"agProj":     filepath.Join(projects, "QuickDrop (neon)"),
		"outside":    filepath.Join(home, "Elsewhere", "AI"),
		"outsideSub": filepath.Join(home, "Elsewhere", "AI", "renderer"),
		"deleted":    filepath.Join(home, "Gone"),
		"projects":   projects,
		"home":       home,
	}
	for k, d := range dirs {
		if k != "deleted" {
			if err := os.MkdirAll(d, 0o755); err != nil {
				t.Fatal(err)
			}
		}
	}
	hp := config.HistoryPaths{
		ClaudeProjects: filepath.Join(home, ".claude", "projects"),
		CodexDir:       filepath.Join(home, ".codex"),
		AntigravityDir: filepath.Join(home, ".gemini", "antigravity"),
	}
	put(t, filepath.Join(hp.ClaudeProjects, "C--x-ClaudeOnly", "s1.jsonl"),
		`{"type":"summary"}`+"\n"+`{"cwd":`+js(dirs["claudeProj"])+`,"type":"user"}`+"\n")
	put(t, filepath.Join(hp.CodexDir, ".codex-global-state.json"), `{
		"local-projects": {"a": {"rootPaths": [`+js(dirs["codexProj"])+`, `+js(dirs["outside"])+`, `+js(dirs["deleted"])+`]}},
		"electron-saved-workspace-roots": `+js(dirs["projects"])+`,
		"other": 1}`)
	put(t, filepath.Join(hp.CodexDir, "sessions", "2026", "01", "rollout-1.jsonl"),
		`{"type":"session_meta","payload":{"cwd":`+js(filepath.Join(dirs["codexSub"], "src"))+`}}`+"\n")
	put(t, filepath.Join(hp.CodexDir, "sessions", "2026", "01", "rollout-2.jsonl.zst"), "\x28\xb5\x2f\xfd compressed")
	uri := "file:///" + filepath.ToSlash(dirs["agProj"])
	uri = uri[:len("file:///")] + string(uri[len("file:///")]) + "%3A" + uri[len("file:///")+2:]
	// The workspace URI itself, then a file inside it, then a folder elsewhere.
	put(t, filepath.Join(hp.AntigravityDir, "agyhub_summaries_proto.pb"), "\x0a\x00"+
		replaceSpaces(uri)+"\x12\x00"+replaceSpaces(uri)+"/main.go\x12\x00"+"file:///"+filepath.ToSlash(dirs["outsideSub"])+"\x00")
	return hp, dirs
}

func replaceSpaces(s string) string {
	out := []byte{}
	for i := 0; i < len(s); i++ {
		if s[i] == ' ' {
			out = append(out, "%20"...)
		} else {
			out = append(out, s[i])
		}
	}
	return string(out)
}

func TestToolsFromHistory(t *testing.T) {
	hp, d := fakeHome(t)
	ix := Load(hp)
	if len(ix.Warnings) != 0 {
		t.Fatalf("warnings: %v", ix.Warnings)
	}
	cases := map[string][]string{
		d["claudeProj"]: {Claude},
		d["codexProj"]:  {Codex},
		d["codexSub"]:   {Codex}, // a session inside the project counts
		d["agProj"]:     {Antigravity},
		// A parent folder in history (the saved workspace root) does not mark its children,
		// and the parent itself counts because it was recorded.
		filepath.Join(d["projects"], "Untouched"): {},
	}
	for dir, want := range cases {
		if got := ix.Tools(dir); !slices.Equal(got, want) {
			t.Errorf("Tools(%s) = %v, want %v", dir, got, want)
		}
	}
	if got := ix.Tools(d["home"]); !slices.Contains(got, Codex) {
		t.Errorf("home contains codex folders; got %v", got)
	}
	var nilIx *Index
	if nilIx.Tools(d["codexProj"]) != nil {
		t.Error("nil index must report nothing")
	}
}

// An Antigravity conversation whose workspace was project A read a file in project B.
// B must not be tagged as an Antigravity project, and A keeps its own primary tool.
func TestReadFromOtherWorkspaceIsOnlyATouch(t *testing.T) {
	a, b := `C:\Work\A`, `C:\Work\B`
	ix := &Index{}
	ix.addWeighted(Claude, a, true, 3, 100)
	ix.addWeighted(Antigravity, a, false, 1, 0)                  // workspace A, one conversation
	ix.addWeighted(Antigravity, b+`\src\x.go`, false, 5, 0)      // a file in B, opened from A
	ix.addWeighted(Antigravity, b+`\docs\notes.md`, false, 2, 0) // another one

	if got := ix.Tools(b); len(got) != 0 {
		t.Fatalf("Tools(B) = %v; a file read from another workspace must not count", got)
	}
	ub := ix.Usage(b)
	if len(ub) != 1 || ub[0].Tool != Antigravity || ub[0].Direct || ub[0].Sessions != 7 {
		t.Fatalf("Usage(B) = %+v; want one indirect Antigravity touch", ub)
	}
	ua := ix.Usage(a)
	if len(ua) != 2 || ua[0] != (ToolUsage{Tool: Claude, Sessions: 3, Bytes: 100, Direct: true}) ||
		ua[1] != (ToolUsage{Tool: Antigravity, Sessions: 1, Direct: true}) {
		t.Fatalf("Usage(A) = %+v", ua)
	}
}

func TestUsageWeights(t *testing.T) {
	hp, d := fakeHome(t)
	// Two more Claude sessions in the same project folder.
	enc := filepath.Join(hp.ClaudeProjects, "C--x-ClaudeOnly")
	for _, n := range []string{"s2.jsonl", "s3.jsonl"} {
		put(t, filepath.Join(enc, n), `{"cwd":`+js(d["claudeProj"])+`}`+"\n")
	}
	ix := Load(hp)
	u := ix.Usage(d["claudeProj"])
	if len(u) != 1 || u[0].Sessions != 3 || u[0].Bytes == 0 {
		t.Fatalf("claude usage %+v; want 3 sessions with a size", u)
	}
	// The Antigravity workspace appears once as itself; the file inside adds nothing direct.
	if u := ix.Usage(d["agProj"]); len(u) != 1 || !u[0].Direct || u[0].Sessions != 1 {
		t.Fatalf("antigravity usage %+v", u)
	}
	// A project Codex knows but with no threads still counts as one session.
	if u := ix.Usage(d["codexProj"]); len(u) != 1 || u[0].Sessions != 1 {
		t.Fatalf("codex usage %+v", u)
	}
}

func TestCodexThreadCounts(t *testing.T) {
	home := t.TempDir()
	proj := filepath.Join(home, "Big")
	solo := filepath.Join(home, "Solo")
	codex := filepath.Join(home, ".codex")
	put(t, filepath.Join(codex, ".codex-global-state.json"), `{
		"local-projects": {"p1": {"rootPaths": [`+js(proj)+`]}},
		"thread-project-assignments": {
			"t1": {"projectKind": "local", "projectId": "p1"},
			"t2": {"projectKind": "local", "projectId": "p1"},
			"t3": {"projectKind": "local", "projectId": "missing"}},
		"electron-owner-value:thread-writable-roots:abc": {
			"t1": `+js(proj)+`,
			"t4": `+js(proj)+`,
			"t5": [`+js(solo)+`]}}`)
	ix := Load(config.HistoryPaths{CodexDir: codex})
	if len(ix.Warnings) != 0 {
		t.Fatal(ix.Warnings)
	}
	// t1 is counted once even though it appears in both places.
	if u := ix.Usage(proj); len(u) != 1 || u[0].Sessions != 3 {
		t.Fatalf("Big usage %+v; want 3 threads", u)
	}
	if u := ix.Usage(solo); len(u) != 1 || u[0].Sessions != 1 {
		t.Fatalf("Solo usage %+v", u)
	}
}

func TestCountFileURIs(t *testing.T) {
	raw := []byte("file:///c:/P/A\x00file:///C%3A/P/A\x00file:///c:/P/B\x00file:///c:/P/A\x00")
	got := countFileURIs(raw, false)
	if len(got) != 2 || got[0] != (uriHit{`C:\P\A`, 3}) || got[1] != (uriHit{`C:\P\B`, 1}) {
		t.Fatalf("got %+v", got)
	}
}

func TestDiscovered(t *testing.T) {
	hp, d := fakeHome(t)
	ix := Load(hp)
	got := ix.Discovered(Exclusions{Roots: []string{d["projects"]}, Home: d["home"]}, nil)
	if len(got) != 1 {
		t.Fatalf("discovered %+v", got)
	}
	c := got[0]
	// outside and its subfolder collapse into one; the deleted folder is skipped; folders
	// inside the root and the root itself are already tracked.
	if c.Path != d["outside"] || c.Name != "AI" || !slices.Equal(c.Tools, []string{Codex, Antigravity}) {
		t.Fatalf("candidate %+v", c)
	}
	if c.ID != CandidateID(d["outside"]) {
		t.Error("id mismatch")
	}

	// Once tracked as an extra, it is no longer offered.
	if got := ix.Discovered(Exclusions{Roots: []string{d["projects"]}, Extras: []string{d["outside"]}, Home: d["home"]}, nil); len(got) != 0 {
		t.Fatalf("extra still offered: %+v", got)
	}
	// Skip folders (temp, AppData) are never offered.
	if got := ix.Discovered(Exclusions{Roots: []string{d["projects"]}, Home: d["home"], Skip: []string{filepath.Join(d["home"], "Elsewhere")}}, nil); len(got) != 0 {
		t.Fatalf("skipped folder offered: %+v", got)
	}
}

func TestExcludedBroadFolders(t *testing.T) {
	home := `C:\Users\me`
	ex := Exclusions{Home: home}
	for _, p := range []string{`C:\`, home, `C:\Users`, home + `\Desktop`, home + `\OneDrive\Documents`, home + `\.codex`,
		home + `\.codex\visualizations\2026\run-1`} {
		if !excluded(p, ex) {
			t.Errorf("%s should be excluded", p)
		}
	}
	for _, p := range []string{`C:\AI`, home + `\Desktop\Game`, home + `\Downloads\AstraP`} {
		if excluded(p, ex) {
			t.Errorf("%s should be allowed", p)
		}
	}
}

func TestLoadMissingAndBrokenSources(t *testing.T) {
	home := t.TempDir()
	if ix := Load(config.HistoryPaths{ClaudeProjects: filepath.Join(home, "none")}); len(ix.Warnings) != 0 || len(ix.refs) != 0 {
		t.Fatalf("missing sources: %+v", ix)
	}
	codex := filepath.Join(home, ".codex")
	put(t, filepath.Join(codex, ".codex-global-state.json"), "{not json")
	ix := Load(config.HistoryPaths{CodexDir: codex})
	if len(ix.Warnings) != 1 {
		t.Fatalf("want one warning for broken JSON, got %v", ix.Warnings)
	}
}

// A sibling whose name sorts between a folder and its child ("AI-x" between "AI" and
// "AI\sub") must not stop the child from folding into its parent.
func TestDiscoveredCollapsesPastSortSiblings(t *testing.T) {
	base := t.TempDir()
	ai := filepath.Join(base, "AI")
	for _, d := range []string{ai, filepath.Join(base, "AI-Playbook"), filepath.Join(ai, "sub")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	ix := &Index{}
	ix.add(Codex, ai, true)
	ix.add(Claude, filepath.Join(base, "AI-Playbook"), true)
	ix.add(Claude, filepath.Join(ai, "sub"), true)
	got := ix.Discovered(Exclusions{}, nil)
	if len(got) != 2 || got[0].Path != ai || !slices.Equal(got[0].Tools, []string{Claude, Codex}) {
		t.Fatalf("got %+v", got)
	}
}
