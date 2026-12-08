package config

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
)

func TestReadUserMissingFileUsesDefaultRoot(t *testing.T) {
	u, err := ReadUser(filepath.Join(t.TempDir(), "nope.json"))
	if err != nil || !slices.Equal(u.Roots, []string{DefaultRoot}) || len(u.ExtraProjects) != 0 {
		t.Fatalf("got %+v, %v", u, err)
	}
}

func TestReadUserCleansAndKeepsExplicitEmptyRoots(t *testing.T) {
	p := filepath.Join(t.TempDir(), "config.json")
	write := func(s string) {
		if err := os.WriteFile(p, []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(`{"roots":["C:\\Projects\\","","D:\\Code","c:\\projects"],"extraProjects":["C:\\AI\\"],"downloads":"E:\\DL\\"}`)
	u, err := ReadUser(p)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(u.Roots, []string{filepath.Clean(`C:\Projects`), filepath.Clean(`D:\Code`)}) ||
		!slices.Equal(u.ExtraProjects, []string{filepath.Clean(`C:\AI`)}) || u.Downloads != filepath.Clean(`E:\DL`) {
		t.Fatalf("got %+v", u)
	}

	write(`{"roots":[],"extraProjects":["C:\\AI"]}`)
	u, _ = ReadUser(p)
	if len(u.Roots) != 0 {
		t.Fatalf("explicit empty roots must stay empty, got %v", u.Roots)
	}

	write(`{not json`)
	if _, err := ReadUser(p); err == nil {
		t.Fatal("want parse error")
	}
}

func TestSaveUserKeepsUnknownKeys(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "config.json")
	if err := os.WriteFile(p, []byte(`{"roots":["C:\\Old"],"theme":"dark","nested":{"a":1}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	in := UserSettings{Roots: []string{`C:\Projects`}, ExtraProjects: []string{`C:\AI`, `c:\ai`}, Downloads: `D:\Downloads`}
	if err := SaveUser(p, in); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(p)
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	if doc["theme"] != "dark" || doc["nested"] == nil {
		t.Errorf("unknown keys lost: %s", raw)
	}
	u, err := ReadUser(p)
	if err != nil || !slices.Equal(u.ExtraProjects, []string{filepath.Clean(`C:\AI`)}) || u.Downloads != filepath.Clean(`D:\Downloads`) {
		t.Fatalf("round trip %+v %v", u, err)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 1 {
		t.Error("temp files left behind")
	}

	// A broken file is never overwritten.
	if err := os.WriteFile(p, []byte(`{broken`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := SaveUser(p, in); err == nil {
		t.Fatal("must refuse to overwrite a broken config")
	}
}

func TestValidateFolder(t *testing.T) {
	home := t.TempDir()
	dir := t.TempDir()
	file := filepath.Join(dir, "f.txt")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	bad := []string{"", "relative", file, filepath.Join(dir, "missing"), home, filepath.VolumeName(dir) + `\`, `\\?\C:\x`}
	if w := os.Getenv("WINDIR"); w != "" {
		bad = append(bad, filepath.Join(w, "System32"))
	}
	if runtime.GOOS == "windows" {
		link := filepath.Join(dir, "link")
		if exec.Command("cmd", "/c", "mklink", "/J", link, home).Run() == nil {
			bad = append(bad, link)
		}
	}
	for _, p := range bad {
		if _, err := ValidateFolder(p, home); err == nil {
			t.Errorf("ValidateFolder(%q) accepted", p)
		}
	}
	got, err := ValidateFolder(dir+`\`, home)
	if err != nil || got != filepath.Clean(dir) {
		t.Errorf("valid folder: %q %v", got, err)
	}
}

func TestDefaultBloatRules(t *testing.T) {
	kinds := map[string]BloatRule{}
	for _, r := range DefaultBloatRules() {
		kinds[r.Name] = r
	}
	if kinds["node_modules"].Kind != KindCache || len(kinds["node_modules"].NeedsSibling) != 0 {
		t.Error("node_modules is an unconditional cache")
	}
	for _, n := range []string{"dist", "build"} {
		if kinds[n].Kind != KindBuild || !slices.Contains(kinds[n].NeedsSibling, "package.json") || slices.Contains(kinds[n].NeedsSibling, "go.mod") {
			t.Errorf("%s rule: %+v", n, kinds[n])
		}
	}
	if !slices.Contains(kinds["target"].NeedsSibling, "Cargo.toml") {
		t.Error("target needs Cargo.toml or pom.xml")
	}
}

func TestDefaultDownloads(t *testing.T) {
	if d := DefaultDownloads(`C:\Users\x`); d == "" {
		t.Fatal("empty downloads folder")
	}
}
