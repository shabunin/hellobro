package oneimage

import (
	"encoding/binary"
	"image/color"
	"math"

	"recursiveai.org/go/oneimage/internal/shape"
)

// FillRect paints the rectangle from x0, y0 to x1, y1 (in pixels from the
// pixmap's corner) in one colour, as FillPath does its path, its edges
// anti-aliased; without a path, a rasteriser or a coverage for each pixel,
// which are most of the time a page takes to draw. It reports false, having
// drawn nothing, for a pixmap that isn't NRGBA8.
func (p *Pixmap) FillRect(x0, y0, x1, y1 float64, c color.NRGBA) bool {
	if p.Format != NRGBA8 || p.Pix8 == nil {
		return false
	}
	if !(x0 <= x1 && y0 <= y1) { // NaN too
		return false
	}
	w, h := p.drawSize()
	x0, x1 = math.Max(x0, 0), math.Min(x1, float64(w))
	y0, y1 = math.Max(y0, 0), math.Min(y1, float64(h))
	if c.A == 0 || x0 >= x1 || y0 >= y1 {
		return true
	}
	cs := [4]float32{float32(c.R) / 255, float32(c.G) / 255, float32(c.B) / 255, float32(c.A) / 255}
	px0, px1 := int(x0), int(math.Ceil(x1))
	py0, py1 := int(y0), int(math.Ceil(y1))
	// How much of a column or a row the rectangle covers.
	cover := func(i int, a, b float64) float32 {
		return float32(math.Min(float64(i+1), b) - math.Max(float64(i), a))
	}
	left, right := cover(px0, x0, x1), cover(px1-1, x0, x1)
	solid := uint32(c.R) | uint32(c.G)<<8 | uint32(c.B)<<16 | 255<<24
	n := px1 - px0
	var full []uint8 // a row all covered, copied to the others
	for y := py0; y < py1; y++ {
		row := p.Pix8[y*p.Stride+px0*4:][:n*4]
		cy := cover(y, y0, y1)
		if c.A == 255 && cy >= 1 && n > 2 {
			shape.BlendPixel8(row[:4], &cs, cs[3], left)
			in := row[4 : 4*(n-1)]
			if full == nil {
				for i := 0; i+4 <= len(in); i += 4 {
					binary.LittleEndian.PutUint32(in[i:], solid)
				}
				full = in
			} else {
				copy(in, full)
			}
			shape.BlendPixel8(row[4*(n-1):], &cs, cs[3], right)
			continue
		}
		// The same pixel under the same coverage comes out the same.
		var was, now uint32
		known := false
		for i := 0; i < n; i++ {
			d := row[4*i : 4*i+4]
			switch {
			case i == 0:
				shape.BlendPixel8(d, &cs, cs[3], cy*left)
				continue
			case i == n-1:
				shape.BlendPixel8(d, &cs, cs[3], cy*right)
				continue
			}
			in := binary.LittleEndian.Uint32(d)
			if !known || in != was {
				shape.BlendPixel8(d, &cs, cs[3], cy)
				was, now, known = in, binary.LittleEndian.Uint32(d), true
				continue
			}
			binary.LittleEndian.PutUint32(d, now)
		}
	}
	return true
}
