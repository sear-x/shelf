package store

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"shelf/internal/scan"
)

func TestStateRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sub", "state.json")
	s, err := OpenState(path)
	if err != nil {
		t.Fatal(err)
	}
	got, err := s.Set(`C:\Projects\Shelf`, Meta{Tags: []string{" go ", "tool", "Go", ""}, Pinned: true})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got.Tags, []string{"go", "tool"}) || !got.Pinned {
		t.Fatalf("normalized meta = %+v", got)
	}

	s2, err := OpenState(path)
	if err != nil {
		t.Fatal(err)
	}
	m := s2.Get(`c:\projects\shelf`) // case-insensitive key
	if !slices.Equal(m.Tags, []string{"go", "tool"}) || !m.Pinned {
		t.Fatalf("reloaded meta = %+v", m)
	}

	// Clearing everything removes the entry.
	if _, err := s2.Set(`C:\Projects\Shelf`, Meta{}); err != nil {
		t.Fatal(err)
	}
	s3, _ := OpenState(path)
	if len(s3.data.Projects) != 0 {
		t.Fatalf("want empty state, got %+v", s3.data.Projects)
	}

	// No temp files left behind.
	entries, _ := os.ReadDir(filepath.Dir(path))
	if len(entries) != 1 {
		t.Fatalf("want only state.json, got %d entries", len(entries))
	}
}

func TestOpenStateCorruptIsKeptAside(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "state.json")
	if err := os.WriteFile(path, []byte("{broken"), 0o600); err != nil {
		t.Fatal(err)
	}
	s, err := OpenState(path)
	if err == nil || s == nil {
		t.Fatalf("want usable state plus a warning, got %v, %v", s, err)
	}
	matches, _ := filepath.Glob(filepath.Join(dir, "state.json.corrupt-*"))
	if len(matches) != 1 {
		t.Fatalf("corrupt file should be kept aside, found %v", matches)
	}
}

func TestNormalizeTags(t *testing.T) {
	long := strings.Repeat("a", 50)
	var many []string
	for i := range 20 {
		many = append(many, string(rune('a'+i)))
	}
	cases := []struct {
		in, want []string
	}{
		{nil, []string{}},
		{[]string{"  two   words  "}, []string{"two words"}},
		{[]string{"AI", "ai", "Ai"}, []string{"AI"}},
		{[]string{long}, []string{strings.Repeat("a", 32)}},
		{many, many[:12]},
	}
	for _, c := range cases {
		if got := NormalizeTags(c.in); !slices.Equal(got, c.want) {
			t.Errorf("NormalizeTags(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestCacheRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cache.json")
	if LoadCache(path) != nil {
		t.Fatal("missing cache must load as nil")
	}
	in := []scan.Project{{ID: "abc", Name: "Shelf", Path: `C:\Projects\Shelf`, Tools: []string{"claude"}}}
	if err := SaveCache(path, in); err != nil {
		t.Fatal(err)
	}
	out := LoadCache(path)
	if len(out) != 1 || out[0].Name != "Shelf" || out[0].Tools[0] != "claude" {
		t.Fatalf("got %+v", out)
	}
	if err := os.WriteFile(path, []byte("garbage"), 0o600); err != nil {
		t.Fatal(err)
	}
	if LoadCache(path) != nil {
		t.Fatal("corrupt cache must load as nil")
	}
}
