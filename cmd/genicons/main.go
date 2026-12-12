// Command genicons writes the Shelf icon files in web/ from internal/appicon.
// Run it from the repository root after changing the design:
//
//	go generate ./web
//
// With -preview <file.png> it also writes a sheet of every size on dark and light
// backgrounds, for checking the design by eye.
package main

import (
	"flag"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"os"
	"path/filepath"

	"shelf/internal/appicon"
)

// PNGSizes are the standalone PNGs the page and manifest link to.
var PNGSizes = []int{32, 128, 256}

func main() {
	dir := flag.String("dir", "web", "folder to write the icon files into")
	preview := flag.String("preview", "", "also write a preview sheet to this PNG file")
	flag.Parse()
	if err := run(*dir, *preview); err != nil {
		fmt.Fprintln(os.Stderr, "genicons:", err)
		os.Exit(1)
	}
}

func run(dir, preview string) error {
	for _, s := range PNGSizes {
		b, err := appicon.PNG(s)
		if err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("icon-%d.png", s)), b, 0o644); err != nil {
			return err
		}
	}
	ico, err := appicon.ICO()
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, "favicon.ico"), ico, 0o644); err != nil {
		return err
	}
	if preview != "" {
		return writePreview(preview)
	}
	return nil
}

func writePreview(path string) error {
	const pad = 16
	w := pad
	for _, s := range appicon.Sizes {
		w += s + pad
	}
	h := 2 * (256 + 2*pad)
	sheet := image.NewNRGBA(image.Rect(0, 0, w, h))
	bgs := []color.NRGBA{{0x1c, 0x1c, 0x1c, 0xff}, {0xf3, 0xf3, 0xf3, 0xff}} // Windows dark / light taskbar
	for row, bg := range bgs {
		y0 := row * (256 + 2*pad)
		draw.Draw(sheet, image.Rect(0, y0, w, y0+256+2*pad), &image.Uniform{bg}, image.Point{}, draw.Src)
		x := pad
		for _, s := range appicon.Sizes {
			r := image.Rect(x, y0+pad+256-s, x+s, y0+pad+256)
			draw.Draw(sheet, r, appicon.Render(s), image.Point{}, draw.Over)
			x += s + pad
		}
	}
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	return png.Encode(f, sheet)
}
