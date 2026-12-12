// Package appicon draws the Shelf icon in code, so every size (16 px tab icon to the
// 256 px taskbar and Start menu tile) is rendered for its own pixel grid instead of
// being scaled from one bitmap. It also writes and reads multi-size .ico files.
package appicon

import (
	"image"
	"math"
)

// The design follows Windows 11 (Fluent) app icons: no background plate, one glyph
// that fills the frame, a single colour family with one accent, and soft top-down
// lighting. Three blue books and a leaning orange one stand on a light shelf with a
// soft shadow. Geometry is on a 32-unit grid. At 24 px and below the fourth book
// stands upright and the lighting details drop out, so tiny sizes stay pixel-sharp.
const grid = 32.0

type rgb struct{ r, g, b float64 }

func hex(v uint32) rgb {
	return rgb{float64(v>>16&0xff) / 255, float64(v>>8&0xff) / 255, float64(v&0xff) / 255}
}

func (c rgb) scale(f float64) rgb {
	return rgb{math.Min(1, c.r*f), math.Min(1, c.g*f), math.Min(1, c.b*f)}
}

func (c rgb) mix(o rgb, t float64) rgb {
	return rgb{c.r + (o.r-c.r)*t, c.g + (o.g-c.g)*t, c.b + (o.b-c.b)*t}
}

var (
	shelfLight = hex(0xf1f3f7) // top face
	shelfDark  = hex(0xb9c0cc) // front edge
)

type book struct {
	x0, x1, top float64
	color       rgb
}

const (
	shelfTop, shelfBottom, shelfX0, shelfX1 = 26.0, 28.5, 1.5, 30.5
	bandDark                                = 0.72 // spine bands are the book colour at this brightness
	bookRadius                              = 0.4  // just softens the corners; more reads as tubes
)

var upright = []book{
	{3, 9, 4, hex(0x4f7fe8)},   // mid blue
	{10, 14, 8, hex(0x9cc0ff)}, // light blue
	{15, 21, 2, hex(0x2f5bd0)}, // deep blue
}

// The fourth book is the accent: upright when tiny, leaning on the deep blue one otherwise.
var (
	accent    = hex(0xf08a5d)
	smallLast = book{22, 27, 7, accent}
)

const (
	leanPivotX, leanPivotY = 30.5, shelfTop // bottom-right corner, resting on the shelf
	leanW, leanH           = 5.0, 19.0
	leanAngle              = -16 * math.Pi / 180 // negative: the top tips left onto the deep blue book
)

// Sizes are the square sizes written to shelf.ico: every Windows small/large icon size
// from 100% to 200% display scaling, plus the 256 px Start menu and Explorer size.
var Sizes = []int{16, 20, 24, 32, 40, 48, 64, 96, 128, 256}

// Render draws the icon at size x size pixels.
func Render(size int) *image.NRGBA {
	c := newCanvas(size)
	s := float64(size) / grid
	tiny := size <= 24
	// Up to 64 px every straight edge snaps to whole pixels so it stays sharp.
	snap := func(u float64) float64 { return u * s }
	if size <= 64 {
		snap = func(u float64) float64 { return math.Round(u * s) }
	}

	if !tiny { // soft contact shadow under the shelf
		c.softEllipse(16*s, 29.2*s, 14.5*s, 1.8*s, 0.38)
	}

	books := upright
	if tiny {
		books = append(append([]book{}, upright...), smallLast)
	} else {
		c.leaningBook(s)
	}
	for _, b := range books {
		x0, x1, top, bottom := snap(b.x0), snap(b.x1), snap(b.top), snap(shelfTop)
		body := solid(b.color)
		if !tiny {
			body = vertical(b.color.scale(1.1), b.color.scale(0.9), top, bottom)
		}
		c.roundRect(x0, top, x1, bottom+1, bookRadius*s, body)
		band := solid(b.color.scale(bandDark))
		if y0, y1 := snap(b.top+2), snap(b.top+3); y1 > y0 {
			c.roundRect(x0, y0, x1, y1, 0, band)
		}
		if !tiny {
			if y0, y1 := snap(shelfTop-3), snap(shelfTop-2); y1 > y0 && y0 > snap(b.top+4) {
				c.roundRect(x0, y0, x1, y1, 0, band)
			}
		}
	}

	sx0, sx1, sy0, sy1 := snap(shelfX0), snap(shelfX1), snap(shelfTop), snap(shelfBottom)
	shelf := solid(shelfLight)
	if !tiny {
		shelf = vertical(shelfLight, shelfDark, sy0, sy1)
	}
	c.roundRect(sx0, sy0, sx1, sy1, 1.1*s, shelf)
	return c.image()
}

// leaningBook draws the tilted accent book with its bands, in its own rotated frame.
func (c *canvas) leaningBook(s float64) {
	cos, sin := math.Cos(-leanAngle), math.Sin(-leanAngle)
	toLocal := func(x, y float64) (float64, float64) { // pixel -> book units, origin at the pivot
		dx, dy := x/s-leanPivotX, y/s-leanPivotY
		return dx*cos - dy*sin, dx*sin + dy*cos
	}
	in := func(x0, y0, x1, y1, r float64) func(x, y float64) bool {
		return func(x, y float64) bool {
			lx, ly := toLocal(x, y)
			return inRoundRect(lx, ly, x0, y0, x1, y1, r)
		}
	}
	lit := func(x, y float64) rgb { // same top-down lighting as the upright books
		_, ly := toLocal(x, y)
		t := math.Min(1, math.Max(0, (ly+leanH)/leanH))
		return accent.scale(1.1).mix(accent.scale(0.9), t)
	}
	box := [4]float64{12 * s, 0, 32 * s, 30 * s} // bounding box of the tilted book, in pixels
	c.fill(box, in(-leanW, -leanH, 0, 1, bookRadius), lit)
	band := solid(accent.scale(bandDark))
	c.fill(box, in(-leanW, -leanH+2, 0, -leanH+3, 0), band)
	c.fill(box, in(-leanW, -3, 0, -2, 0), band)
}

// paint returns the colour at a pixel centre.
type paint func(x, y float64) rgb

func solid(c rgb) paint { return func(_, _ float64) rgb { return c } }

func vertical(top, bottom rgb, y0, y1 float64) paint {
	return func(_, y float64) rgb {
		return top.mix(bottom, math.Min(1, math.Max(0, (y-y0)/(y1-y0))))
	}
}

// canvas holds premultiplied RGBA in floats and composites shapes with 8x8 supersampling.
type canvas struct {
	size int
	px   []float64 // r, g, b, a per pixel, premultiplied
}

const ss = 8

func newCanvas(size int) *canvas { return &canvas{size: size, px: make([]float64, size*size*4)} }

// roundRect fills [x0,x1) x [y0,y1) with corner radius r, anti-aliased.
func (c *canvas) roundRect(x0, y0, x1, y1, r float64, p paint) {
	if x1 <= x0 || y1 <= y0 {
		return
	}
	r = math.Max(0, math.Min(r, math.Min(x1-x0, y1-y0)/2))
	c.fill([4]float64{x0, y0, x1, y1}, func(x, y float64) bool { return inRoundRect(x, y, x0, y0, x1, y1, r) }, p)
}

// fill paints every pixel inside box by the share of its subsamples for which inside is true.
func (c *canvas) fill(box [4]float64, inside func(x, y float64) bool, p paint) {
	px0, py0 := max(0, int(math.Floor(box[0]))), max(0, int(math.Floor(box[1])))
	px1, py1 := min(c.size, int(math.Ceil(box[2]))), min(c.size, int(math.Ceil(box[3])))
	for py := py0; py < py1; py++ {
		for px := px0; px < px1; px++ {
			hits := 0
			for sy := 0; sy < ss; sy++ {
				y := float64(py) + (float64(sy)+0.5)/ss
				for sx := 0; sx < ss; sx++ {
					if inside(float64(px)+(float64(sx)+0.5)/ss, y) {
						hits++
					}
				}
			}
			if hits > 0 {
				c.blend(px, py, p(float64(px)+0.5, float64(py)+0.5), float64(hits)/(ss*ss))
			}
		}
	}
}

// softEllipse darkens an elliptical area with opacity fading smoothly to zero at its edge.
func (c *canvas) softEllipse(cx, cy, rx, ry, opacity float64) {
	px0, py0 := max(0, int(cx-rx)), max(0, int(cy-ry))
	px1, py1 := min(c.size, int(math.Ceil(cx+rx))), min(c.size, int(math.Ceil(cy+ry)))
	for py := py0; py < py1; py++ {
		for px := px0; px < px1; px++ {
			dx, dy := (float64(px)+0.5-cx)/rx, (float64(py)+0.5-cy)/ry
			if d := dx*dx + dy*dy; d < 1 {
				f := 1 - d
				c.blend(px, py, rgb{}, opacity*f*f)
			}
		}
	}
}

func (c *canvas) blend(px, py int, col rgb, a float64) {
	i := (py*c.size + px) * 4
	k := 1 - a
	c.px[i] = col.r*a + c.px[i]*k
	c.px[i+1] = col.g*a + c.px[i+1]*k
	c.px[i+2] = col.b*a + c.px[i+2]*k
	c.px[i+3] = a + c.px[i+3]*k
}

func inRoundRect(x, y, x0, y0, x1, y1, r float64) bool {
	if x < x0 || x >= x1 || y < y0 || y >= y1 {
		return false
	}
	cx := math.Min(math.Max(x, x0+r), x1-r)
	cy := math.Min(math.Max(y, y0+r), y1-r)
	dx, dy := x-cx, y-cy
	return dx*dx+dy*dy <= r*r
}

func (c *canvas) image() *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, c.size, c.size))
	for i := 0; i < c.size*c.size; i++ {
		a := c.px[i*4+3]
		if a <= 0 {
			continue
		}
		img.Pix[i*4] = to8(c.px[i*4] / a)
		img.Pix[i*4+1] = to8(c.px[i*4+1] / a)
		img.Pix[i*4+2] = to8(c.px[i*4+2] / a)
		img.Pix[i*4+3] = to8(a)
	}
	return img
}

func to8(v float64) uint8 { return uint8(math.Round(math.Min(1, math.Max(0, v)) * 255)) }
