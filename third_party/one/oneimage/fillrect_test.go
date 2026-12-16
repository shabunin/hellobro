package oneimage

import (
	"image"
	"image/color"
	"math/rand"
	"testing"
)

// FillRect is FillPath of a rectangle, to a step of 255 or two at its edges.
func TestFillRect(t *testing.T) {
	r := rand.New(rand.NewSource(1))
	for n := 0; n < 3000; n++ {
		a, b := NewPixmap(image.Rect(0, 0, 23, 17), NRGBA8), NewPixmap(image.Rect(0, 0, 23, 17), NRGBA8)
		if n%4 != 0 {
			for i := range a.Pix8 {
				a.Pix8[i] = uint8(r.Intn(256)) | uint8(255*(i/3%2))
			}
			for i := 3; i < len(a.Pix8); i += 4 {
				a.Pix8[i] = 255
			}
			copy(b.Pix8, a.Pix8)
		}
		c := color.NRGBA{uint8(r.Intn(256)), uint8(r.Intn(256)), uint8(r.Intn(256)), 255}
		if n%3 == 0 {
			c.A = uint8(r.Intn(256))
		}
		x, y, w, h := r.Float64()*30-5, r.Float64()*24-5, r.Float64()*25, r.Float64()*20
		if n%5 == 0 {
			w = r.Float64()
		}
		if n%7 == 0 {
			x, y, w, h = float64(int(x)), float64(int(y)), float64(int(w)), float64(int(h))
		}
		p, err := RectPath(x, y, w, h)
		if err != nil {
			t.Fatal(err)
		}
		if err := a.FillPath(SolidBrush(c), p); err != nil {
			t.Fatal(err)
		}
		if !b.FillRect(x, y, x+w, y+h, c) {
			t.Fatal("not filled")
		}
		for i := range a.Pix8 {
			if d := int(a.Pix8[i]) - int(b.Pix8[i]); d < -2 || d > 2 {
				if a.Pix8[i|3] < 8 && b.Pix8[i|3] < 8 { // hardly there at all
					continue
				}
				t.Fatalf("%d: %v,%v %vx%v %v: at %d %d, not %d", n, x, y, w, h, c, i, b.Pix8[i], a.Pix8[i])
			}
		}
	}
}
