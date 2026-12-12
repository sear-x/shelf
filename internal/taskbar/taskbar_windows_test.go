//go:build windows

package taskbar

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
	"unicode/utf16"
)

func utf16Bytes(s string) []byte {
	var b []byte
	for _, u := range utf16.Encode([]rune(s)) {
		b = append(b, byte(u), byte(u>>8))
	}
	return b
}

func TestCreateShortcutCarriesAppIDAndIcon(t *testing.T) {
	dir := t.TempDir()
	exe, _ := os.Executable()
	lnk := filepath.Join(dir, "Shelf.lnk")
	icon := filepath.Join(dir, "shelf.ico")
	err := CreateShortcut(lnk, Identity{
		AppID: AppID, Name: "Shelf", Exe: exe, IconPath: icon, Description: "Shelf test",
	})
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(lnk)
	if err != nil {
		t.Fatal(err)
	}
	if len(b) < 4 || !bytes.Equal(b[:4], []byte{0x4C, 0, 0, 0}) {
		t.Fatalf("not a shell link: % x", b[:min(len(b), 8)])
	}
	for _, want := range []string{AppID, icon} {
		if !bytes.Contains(b, utf16Bytes(want)) {
			t.Errorf("shortcut does not contain %q", want)
		}
	}
}

func TestBrandWithNoWindowIsNoOp(t *testing.T) {
	// Our own test process has no browser windows, so nothing is found or changed.
	n, err := Brand(os.Getpid(), Identity{AppID: AppID})
	if n != 0 || err != nil {
		t.Fatalf("Brand on a windowless process = %d, %v", n, err)
	}
}
