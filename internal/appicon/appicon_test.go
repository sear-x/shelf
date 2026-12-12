package appicon

import (
	"bytes"
	"fmt"
	"image/png"
	"os"
	"path/filepath"
	"testing"
)

func TestRenderSizesAndTransparentCorners(t *testing.T) {
	for _, s := range Sizes {
		img := Render(s)
		if b := img.Bounds(); b.Dx() != s || b.Dy() != s {
			t.Fatalf("size %d: got %v", s, b)
		}
		if a := img.NRGBAAt(0, 0).A; a != 0 {
			t.Errorf("size %d: corner alpha %d, want 0 (rounded tile)", s, a)
		}
		if a := img.NRGBAAt(s/2, s/2).A; a != 255 {
			t.Errorf("size %d: centre alpha %d, want 255", s, a)
		}
	}
}

func TestICORoundTripAndBest(t *testing.T) {
	ico, err := ICO()
	if err != nil {
		t.Fatal(err)
	}
	entries, err := ParseICO(ico)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != len(Sizes) {
		t.Fatalf("got %d entries, want %d", len(entries), len(Sizes))
	}
	for i, e := range entries {
		img, err := png.Decode(bytes.NewReader(e.Data))
		if err != nil {
			t.Fatalf("entry %d: %v", i, err)
		}
		if e.Size != Sizes[i] || img.Bounds().Dx() != Sizes[i] {
			t.Errorf("entry %d: size %d / %d, want %d", i, e.Size, img.Bounds().Dx(), Sizes[i])
		}
	}
	for _, c := range []struct{ ask, want int }{{16, 16}, {22, 24}, {32, 32}, {41, 48}, {200, 256}, {999, 256}, {1, 16}} {
		if e, ok := Best(entries, c.ask); !ok || e.Size != c.want {
			t.Errorf("Best(%d) = %d, want %d", c.ask, e.Size, c.want)
		}
	}
	if _, err := ParseICO([]byte("nope")); err == nil {
		t.Error("ParseICO accepted garbage")
	}
}

// The committed files in web/ must match the renderer, so the design has one source.
// After changing the design, run `go generate ./web`.
func TestCommittedIconsAreCurrent(t *testing.T) {
	web := filepath.Join("..", "..", "web")
	ico, _ := ICO()
	check := func(name string, want []byte) {
		got, err := os.ReadFile(filepath.Join(web, name))
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(got, want) {
			t.Errorf("web/%s is out of date: run `go generate ./web`", name)
		}
	}
	check("favicon.ico", ico)
	for _, s := range []int{32, 128, 256} {
		b, _ := PNG(s)
		check(fmt.Sprintf("icon-%d.png", s), b)
	}
}
