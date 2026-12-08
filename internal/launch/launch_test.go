package launch

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestAppWindowArgs(t *testing.T) {
	args := AppWindowArgs("http://127.0.0.1:1234/#t=abc", `C:\Users\x\AppData\Local\Shelf\browser`)
	if !slices.Contains(args, "--app=http://127.0.0.1:1234/#t=abc") {
		t.Errorf("missing --app: %v", args)
	}
	if !slices.Contains(args, `--user-data-dir=C:\Users\x\AppData\Local\Shelf\browser`) {
		t.Errorf("missing dedicated profile: %v", args)
	}
}

func TestCandidatePathsUseEnv(t *testing.T) {
	t.Setenv("ProgramFiles(x86)", `X:\PF86`)
	paths := candidatePaths(browserSpecs[0])
	want := filepath.Join(`X:\PF86`, "Microsoft", "Edge", "Application", "msedge.exe")
	if !slices.Contains(paths, want) {
		t.Errorf("want %s in %v", want, paths)
	}
}

func TestOpenerRejectsMissingFolder(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "nope")
	if err := (System{}).Explorer(missing); err == nil || !strings.Contains(err.Error(), "not found") {
		t.Errorf("Explorer: want not-found error, got %v", err)
	}
	if err := (System{}).Terminal(missing); err == nil {
		t.Error("Terminal: want error for missing folder")
	}
}
