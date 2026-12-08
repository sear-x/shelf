package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestReadRootsMissingFile(t *testing.T) {
	roots, err := readRoots(filepath.Join(t.TempDir(), "nope.json"))
	if err != nil || roots != nil {
		t.Fatalf("want nil, nil; got %v, %v", roots, err)
	}
}

func TestReadRootsCleansAndSkipsEmpty(t *testing.T) {
	p := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(p, []byte(`{"roots":["C:\\Projects\\","","D:\\Code"]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	roots, err := readRoots(p)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{filepath.Clean(`C:\Projects\`), filepath.Clean(`D:\Code`)}
	if len(roots) != len(want) || roots[0] != want[0] || roots[1] != want[1] {
		t.Fatalf("got %v, want %v", roots, want)
	}
}

func TestReadRootsBadJSON(t *testing.T) {
	p := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(p, []byte(`{not json`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := readRoots(p); err == nil {
		t.Fatal("want parse error")
	}
}
