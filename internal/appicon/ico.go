package appicon

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"image/png"
)

// ICO renders every size in Sizes and packs them into one .ico file. Each entry holds
// PNG data, which Windows reads for all icon sizes since Vista.
func ICO() ([]byte, error) {
	pngs := make([][]byte, len(Sizes))
	for i, s := range Sizes {
		var buf bytes.Buffer
		if err := png.Encode(&buf, Render(s)); err != nil {
			return nil, err
		}
		pngs[i] = buf.Bytes()
	}
	return encodeICO(Sizes, pngs), nil
}

// PNG renders one size as PNG bytes.
func PNG(size int) ([]byte, error) {
	var buf bytes.Buffer
	err := png.Encode(&buf, Render(size))
	return buf.Bytes(), err
}

func encodeICO(sizes []int, pngs [][]byte) []byte {
	var out bytes.Buffer
	le := binary.LittleEndian
	_ = binary.Write(&out, le, [3]uint16{0, 1, uint16(len(sizes))}) // reserved, type icon, count
	offset := 6 + 16*len(sizes)
	for i, s := range sizes {
		dim := uint8(s)
		if s >= 256 {
			dim = 0 // 0 means 256
		}
		out.Write([]byte{dim, dim, 0, 0})                                           // width, height, palette, reserved
		_ = binary.Write(&out, le, [2]uint16{1, 32})                                // planes, bits per pixel
		_ = binary.Write(&out, le, [2]uint32{uint32(len(pngs[i])), uint32(offset)}) // size, offset
		offset += len(pngs[i])
	}
	for _, p := range pngs {
		out.Write(p)
	}
	return out.Bytes()
}

// Entry is one image in an .ico file.
type Entry struct {
	Size int
	Data []byte // PNG or BMP data exactly as stored
}

// ParseICO lists the images in an .ico file.
func ParseICO(b []byte) ([]Entry, error) {
	le := binary.LittleEndian
	if len(b) < 6 || le.Uint16(b[0:]) != 0 || le.Uint16(b[2:]) != 1 {
		return nil, errors.New("not an .ico file")
	}
	n := int(le.Uint16(b[4:]))
	if len(b) < 6+16*n {
		return nil, errors.New("truncated .ico directory")
	}
	out := make([]Entry, 0, n)
	for i := 0; i < n; i++ {
		d := b[6+16*i:]
		size := int(d[0])
		if size == 0 {
			size = 256
		}
		length, off := int(le.Uint32(d[8:])), int(le.Uint32(d[12:]))
		if off < 0 || length < 0 || off+length > len(b) {
			return nil, fmt.Errorf("entry %d runs past the end of the file", i)
		}
		out = append(out, Entry{Size: size, Data: b[off : off+length]})
	}
	return out, nil
}

// Best picks the smallest entry at least size pixels wide, else the largest one.
func Best(entries []Entry, size int) (Entry, bool) {
	var best Entry
	found := false
	for _, e := range entries {
		switch {
		case !found:
			best, found = e, true
		case best.Size < size && e.Size > best.Size:
			best = e
		case e.Size >= size && e.Size < best.Size:
			best = e
		}
	}
	return best, found
}
