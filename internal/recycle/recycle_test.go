package recycle

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"shelf/internal/readonlycheck"
)

// TestNeverDeletesPermanently proves this package has no direct delete calls: the only way
// it removes anything is the Windows shell's Recycle Bin operation.
func TestNeverDeletesPermanently(t *testing.T) {
	readonlycheck.Forbid(t, ".", readonlycheck.WriteCalls)
}

func TestRejectsRelativeAndMissing(t *testing.T) {
	if runtime.GOOS != "windows" {
		if err := (System{}).Recycle(t.TempDir()); err != ErrUnsupported {
			t.Fatalf("got %v", err)
		}
		return
	}
	if err := (System{}).Recycle("relative"); err == nil {
		t.Error("relative path accepted")
	}
	if err := (System{}).Recycle(filepath.Join(t.TempDir(), "missing")); err == nil {
		t.Error("missing path accepted")
	}
}

// TestRecycleRealFolder sends a small temp folder to the real Recycle Bin. It leaves an
// item named "shelf-recycle-test-*" in the bin, so it only runs when asked:
//
//	$env:SHELF_RECYCLE_TEST = "1"; go test ./internal/recycle -run Real
func TestRecycleRealFolder(t *testing.T) {
	if runtime.GOOS != "windows" || os.Getenv("SHELF_RECYCLE_TEST") != "1" {
		t.Skip("set SHELF_RECYCLE_TEST=1 to send a temp folder to the real Recycle Bin")
	}
	dir := filepath.Join(t.TempDir(), "shelf-recycle-test-"+time.Now().Format("150405"))
	if err := os.MkdirAll(filepath.Join(dir, "node_modules", "x"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "node_modules", "x", "a.js"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := (System{}).Recycle(dir); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("folder still there: %v", err)
	}
}
