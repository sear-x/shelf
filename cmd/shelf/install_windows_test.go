//go:build windows

package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestInstallThenUninstall(t *testing.T) {
	root := t.TempDir()
	p := installPaths{
		Dir:      filepath.Join(root, "Programs", "Shelf"),
		Exe:      filepath.Join(root, "Programs", "Shelf", "shelf.exe"),
		Icon:     filepath.Join(root, "Programs", "Shelf", "shelf.ico"),
		Shortcut: filepath.Join(root, "Start Menu", "Programs", "Shelf.lnk"),
	}
	keep := filepath.Join(root, "Programs", "unrelated.txt")
	if err := os.MkdirAll(filepath.Dir(keep), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(keep, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}

	for i := 0; i < 2; i++ { // installing twice updates in place
		if err := install(p); err != nil {
			t.Fatalf("install #%d: %v", i+1, err)
		}
	}
	self, _ := os.Executable()
	want, _ := os.Stat(self)
	for _, f := range []string{p.Exe, p.Icon, p.Shortcut} {
		fi, err := os.Stat(f)
		if err != nil {
			t.Fatalf("missing after install: %v", err)
		}
		if f == p.Exe && fi.Size() != want.Size() {
			t.Errorf("installed exe is %d bytes, want %d", fi.Size(), want.Size())
		}
	}

	if err := uninstall(p); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{p.Exe, p.Icon, p.Shortcut, p.Dir} {
		if _, err := os.Stat(f); !os.IsNotExist(err) {
			t.Errorf("%s still exists after uninstall", f)
		}
	}
	if _, err := os.Stat(keep); err != nil {
		t.Errorf("uninstall touched an unrelated file: %v", err)
	}
	if err := uninstall(p); err != nil { // nothing left: still fine
		t.Errorf("second uninstall: %v", err)
	}
}
