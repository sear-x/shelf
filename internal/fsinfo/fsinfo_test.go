package fsinfo

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
)

func TestInside(t *testing.T) {
	cases := []struct {
		base, p    string
		in, strict bool
	}{
		{`C:\Projects`, `C:\Projects`, true, false},
		{`C:\Projects`, `c:\projects\shelf`, true, true},
		{`C:\Projects\`, `C:\Projects\Shelf\x`, true, true},
		{`C:\Projects`, `C:\ProjectsOld`, false, false},
		{`C:\Projects\Shelf`, `C:\Projects`, false, false},
	}
	for _, c := range cases {
		if Inside(c.base, c.p) != c.in || StrictlyInside(c.base, c.p) != c.strict {
			t.Errorf("Inside(%s, %s) = %v/%v, want %v/%v", c.base, c.p, Inside(c.base, c.p), StrictlyInside(c.base, c.p), c.in, c.strict)
		}
	}
}

func TestIsPlainName(t *testing.T) {
	for _, n := range []string{"a.txt", "report (1).pdf", ".env"} {
		if !IsPlainName(n) {
			t.Errorf("%q should be plain", n)
		}
	}
	for _, n := range []string{"", ".", "..", `..\x`, "a/b", `a\b`, "file.txt:stream", "C:x"} {
		if IsPlainName(n) {
			t.Errorf("%q should be rejected", n)
		}
	}
}

func TestCheckNoLinks(t *testing.T) {
	base := t.TempDir()
	deep := filepath.Join(base, "a", "node_modules")
	if err := os.MkdirAll(deep, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := CheckNoLinks(base, deep); err != nil {
		t.Fatalf("plain path: %v", err)
	}
	if err := CheckNoLinks(base, filepath.Join(base, "..", "x")); !errors.Is(err, ErrOutside) {
		t.Errorf("outside: %v", err)
	}
	if err := CheckNoLinks(base, filepath.Join(base, "missing")); err == nil {
		t.Error("missing path accepted")
	}

	other := t.TempDir()
	link := filepath.Join(base, "a", "linked")
	var err error
	if runtime.GOOS == "windows" {
		err = exec.Command("cmd", "/c", "mklink", "/J", link, other).Run()
	} else {
		err = os.Symlink(other, link)
	}
	if err != nil {
		t.Skipf("cannot create link: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(other, "node_modules"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := CheckNoLinks(base, filepath.Join(link, "node_modules")); !errors.Is(err, ErrLinked) {
		t.Errorf("path through a junction: %v", err)
	}
	if err := CheckNoLinks(base, link); !errors.Is(err, ErrLinked) {
		t.Errorf("junction itself: %v", err)
	}
}
