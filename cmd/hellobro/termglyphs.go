package main

// Drawing the terminal's characters: font glyphs, cached per cell size,
// and box-drawing, block and braille characters drawn to fill the cell.

import (
	"cmp"
	"image"
	"image/color"
	"image/draw"
	"unicode/utf8"

	"golang.org/x/image/font"
	"golang.org/x/image/font/gofont/gomono"
	"golang.org/x/image/font/gofont/gomonobold"
	"golang.org/x/image/font/gofont/gomonobolditalic"
	"golang.org/x/image/font/gofont/gomonoitalic"
	"golang.org/x/image/font/gofont/goregular"
	"golang.org/x/image/math/fixed"

	"hellobro/kobo"
	"hellobro/third_party/fonts/stix"
	"hellobro/third_party/fonts/symbols"
)

// termFonts are the terminal's faces, in its own size; styled by
// glyphBold|glyphItalic, styled[0] the plain one.
type termFonts struct {
	term     font.Face
	styled   [4]font.Face
	fallback font.Face
	px       int
	signs    map[signFace]font.Face // as they're first needed
}

// signFonts have the signs that Go's fonts lack: arrows, shapes,
// dingbats, the keys' marks.
var signFonts = [][]byte{symbols.TTF, stix.OTF}

// signFace is a font of signFonts, in a size.
type signFace struct{ font, px int }

// lookalikes stand in for what none of the fonts has.
var lookalikes = map[rune]rune{'‣': '▸', '✨': '✦', '🌐': '⊕', '⏺': '●'}

func (f *termFonts) sign(i, px int) font.Face {
	k := signFace{i, px}
	if f.signs[k] == nil {
		if f.signs == nil {
			f.signs = map[signFace]font.Face{}
		}
		f.signs[k] = kobo.Face(signFonts[i], float64(px))
	}
	return f.signs[k]
}

// A glyph's style: bits of termFonts.styled's index.
const (
	glyphBold = 1 << iota
	glyphItalic
)

func (f *termFonts) setSize(px int) {
	for i, ttf := range [4][]byte{gomono.TTF, gomonobold.TTF, gomonoitalic.TTF, gomonobolditalic.TTF} {
		f.styled[i] = kobo.Face(ttf, float64(px))
	}
	f.term, f.fallback = f.styled[0], kobo.Face(goregular.TTF, float64(px))
	f.px, f.signs = px, nil
}

// termFace is the terminal font in one size: its faces, its cells' size,
// and the glyphs drawn in it. Each terminal has a size of its own; those
// of a size share one.
type termFace struct {
	px     int
	fonts  termFonts
	cw, ch int
	glyphs map[glyphKey]*image.Alpha
}

func newTermFace(px int) *termFace {
	f := &termFace{px: px}
	f.fonts.setSize(px)
	f.cw = kobo.TextWidth(f.fonts.term, "M")
	m := f.fonts.term.Metrics()
	f.ch = m.Ascent.Ceil() + m.Descent.Ceil() + 2
	return f
}

func (f *termFace) cell() image.Point { return image.Pt(f.cw, f.ch) }

// face is t's font: its own size, which a new terminal takes from the
// size last set.
func (a *bro) face(t *termSession) *termFace {
	v := &a.tv
	if t.fontPx == 0 {
		t.fontPx = cmp.Or(v.fontPx, termFontDefault)
	}
	f := v.faces[t.fontPx]
	if f == nil {
		if v.faces == nil {
			v.faces = map[int]*termFace{}
		}
		f = newTermFace(t.fontPx)
		v.faces[t.fontPx] = f
	}
	return f
}

type glyphKey struct {
	s     string
	style uint8
	width int
}

func (tf *termFace) glyph(s string, style uint8, width int) *image.Alpha {
	k := glyphKey{s, style, width}
	if g, ok := tf.glyphs[k]; ok {
		return g
	}
	if tf.glyphs == nil || len(tf.glyphs) > 4000 {
		tf.glyphs = map[glyphKey]*image.Alpha{}
	}
	m := image.NewAlpha(image.Rect(0, 0, tf.cw*width, tf.ch))
	r, _ := utf8.DecodeRuneInString(s)
	if !drawSpecial(m, r) {
		f := tf.fonts.styled[style&(glyphBold|glyphItalic)]
		if _, ok := f.GlyphAdvance(r); !ok {
			f = tf.fonts.fallback // Go Mono lacks it: try the proportional Go font, centered
		}
		x := 0
		if f == tf.fonts.fallback {
			if _, ok := f.GlyphAdvance(r); !ok {
				if !tf.drawSign(m, r) {
					drawMissing(m)
				}
				tf.glyphs[k] = m
				return m
			}
			x = (tf.cw*width - kobo.TextWidth(f, s)) / 2
		}
		d := font.Drawer{Dst: m, Src: image.Opaque, Face: f, Dot: fixed.P(x, 1+tf.fonts.term.Metrics().Ascent.Ceil())}
		d.DrawString(s)
	}
	tf.glyphs[k] = m
	return m
}

// drawSign draws r from signFonts, centered in m, and smaller if it's
// wider than that: their signs are made for wider letters than ours.
func (tf *termFace) drawSign(m *image.Alpha, r rune) bool {
	if l, ok := lookalikes[r]; ok {
		if drawSpecial(m, l) {
			return true
		}
		r = l
	}
	w := m.Bounds().Dx()
	for i := range signFonts {
		px := tf.px
		f := tf.fonts.sign(i, px)
		if _, ok := f.GlyphAdvance(r); !ok {
			continue
		}
		b, _, _ := f.GlyphBounds(r)
		if gw := (b.Max.X - b.Min.X).Ceil(); gw > w {
			px = max(1, px*w/gw)
			f = tf.fonts.sign(i, px)
			b, _, _ = f.GlyphBounds(r)
		}
		// Made smaller, it stays at the height it was at: around the
		// middle of a capital, a third of the size above the line.
		up := (tf.px - px) * 35 / 100
		dot := fixed.Point26_6{
			X: (fixed.I(w)-(b.Max.X-b.Min.X))/2 - b.Min.X,
			Y: fixed.I(1 + tf.fonts.term.Metrics().Ascent.Ceil() - up),
		}
		d := font.Drawer{Dst: m, Src: image.Opaque, Face: f, Dot: dot}
		d.DrawString(string(r))
		return true
	}
	return false
}

// box-drawing segments: up, right, down, left; 1 light, 2 heavy, 3 double.
var boxChars = map[rune][4]uint8{
	'─': {0, 1, 0, 1}, '│': {1, 0, 1, 0}, '┌': {0, 1, 1, 0}, '┐': {0, 0, 1, 1}, '└': {1, 1, 0, 0}, '┘': {1, 0, 0, 1},
	'├': {1, 1, 1, 0}, '┤': {1, 0, 1, 1}, '┬': {0, 1, 1, 1}, '┴': {1, 1, 0, 1}, '┼': {1, 1, 1, 1},
	'━': {0, 2, 0, 2}, '┃': {2, 0, 2, 0}, '┏': {0, 2, 2, 0}, '┓': {0, 0, 2, 2}, '┗': {2, 2, 0, 0}, '┛': {2, 0, 0, 2},
	'┣': {2, 2, 2, 0}, '┫': {2, 0, 2, 2}, '┳': {0, 2, 2, 2}, '┻': {2, 2, 0, 2}, '╋': {2, 2, 2, 2},
	'═': {0, 3, 0, 3}, '║': {3, 0, 3, 0}, '╔': {0, 3, 3, 0}, '╗': {0, 0, 3, 3}, '╚': {3, 3, 0, 0}, '╝': {3, 0, 0, 3},
	'╠': {3, 3, 3, 0}, '╣': {3, 0, 3, 3}, '╦': {0, 3, 3, 3}, '╩': {3, 3, 0, 3}, '╬': {3, 3, 3, 3},
	'╭': {0, 1, 1, 0}, '╮': {0, 0, 1, 1}, '╯': {1, 0, 0, 1}, '╰': {1, 1, 0, 0},
	'╴': {0, 0, 0, 1}, '╵': {1, 0, 0, 0}, '╶': {0, 1, 0, 0}, '╷': {0, 0, 1, 0},
	'┄': {0, 1, 0, 1}, '┈': {0, 1, 0, 1}, '╌': {0, 1, 0, 1}, '┅': {0, 2, 0, 2}, '┉': {0, 2, 0, 2}, '╍': {0, 2, 0, 2},
	'┆': {1, 0, 1, 0}, '┊': {1, 0, 1, 0}, '╎': {1, 0, 1, 0}, '┇': {2, 0, 2, 0}, '┋': {2, 0, 2, 0}, '╏': {2, 0, 2, 0},
}

// drawSpecial draws box-drawing, block and braille characters to fill the
// cell exactly, so lines and blocks join up across cells (font glyphs don't).
func drawSpecial(m *image.Alpha, r rune) bool {
	b := m.Bounds()
	w, h := b.Dx(), b.Dy()
	fill := func(x0, y0, x1, y1 int, a uint8) {
		draw.Draw(m, image.Rect(x0, y0, x1, y1).Intersect(b), image.NewUniform(color.Alpha{a}), image.Point{}, draw.Src)
	}
	if seg, ok := boxChars[r]; ok {
		t := max(2, w/8)
		cx, cy := w/2, h/2
		line := func(dir int, weight uint8) {
			th := t
			if weight == 2 {
				th = 2 * t
			}
			offs := []int{0}
			if weight == 3 {
				offs = []int{-t, t}
			}
			for _, o := range offs {
				switch dir {
				case 0: // up
					fill(cx-th/2+o, 0, cx-th/2+o+th, cy+th/2, 255)
				case 1: // right
					fill(cx-th/2, cy-th/2+o, w, cy-th/2+o+th, 255)
				case 2: // down
					fill(cx-th/2+o, cy-th/2, cx-th/2+o+th, h, 255)
				case 3: // left
					fill(0, cy-th/2+o, cx+th/2, cy-th/2+o+th, 255)
				}
			}
		}
		for dir, weight := range seg {
			if weight > 0 {
				line(dir, weight)
			}
		}
		return true
	}
	tri := func(dir int) { // a filled triangle pointing right, left, up or down
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				u, v := float64(x)/float64(w), float64(y)/float64(h) // 0..1
				var in bool
				switch dir {
				case 0:
					in = u >= 0.2 && u <= 0.85 && kobo.Abs(int((v-0.5)*1000)) <= int((0.85-u)/0.65*0.3*1000)
				case 1:
					in = u >= 0.15 && u <= 0.8 && kobo.Abs(int((v-0.5)*1000)) <= int((u-0.15)/0.65*0.3*1000)
				case 2:
					in = v >= 0.3 && v <= 0.7 && kobo.Abs(int((u-0.5)*1000)) <= int((v-0.3)/0.4*0.4*1000)
				case 3:
					in = v >= 0.3 && v <= 0.7 && kobo.Abs(int((u-0.5)*1000)) <= int((0.7-v)/0.4*0.4*1000)
				}
				if in {
					m.SetAlpha(x, y, color.Alpha{255})
				}
			}
		}
	}
	stroke := func(x0, y0, x1, y1 float64) { // a thick line, in cell fractions
		steps := 2 * max(w, h)
		th := max(1, w/7)
		for i := 0; i <= steps; i++ {
			f := float64(i) / float64(steps)
			cx, cy := int((x0+(x1-x0)*f)*float64(w)), int((y0+(y1-y0)*f)*float64(h))
			fill(cx-th/2, cy-th/2, cx-th/2+th, cy-th/2+th, 255)
		}
	}
	switch {
	case r == '▶' || r == '►' || r == '▸':
		tri(0)
	case r == '◀' || r == '◄' || r == '◂':
		tri(1)
	case r == '▲' || r == '▴':
		tri(2)
	case r == '▼' || r == '▾':
		tri(3)
	case r == '✓' || r == '✔':
		stroke(0.15, 0.55, 0.4, 0.75)
		stroke(0.4, 0.75, 0.88, 0.25)
	case r == '✗' || r == '✘' || r == '✕' || r == '✖':
		stroke(0.2, 0.3, 0.8, 0.75)
		stroke(0.8, 0.3, 0.2, 0.75)
	case r == '█':
		fill(0, 0, w, h, 255)
	case r >= '⎺' && r <= '⎽': // a terminal's scan lines 1, 3, 7 and 9 (5 is ─)
		y := h * [4]int{1, 3, 7, 9}[r-'⎺'] / 10
		fill(0, y-1, w, y-1+max(2, w/8), 255)
	case r == '▀':
		fill(0, 0, w, h/2, 255)
	case r == '▔':
		fill(0, 0, w, h/8, 255)
	case r >= '▁' && r <= '▇': // lower eighths
		fill(0, h-h*int(r-'▁'+1)/8, w, h, 255)
	case r >= '▉' && r <= '▏': // left eighths, 7/8 down to 1/8
		fill(0, 0, w*int('▏'-r+1)/8, h, 255)
	case r == '▐':
		fill(w/2, 0, w, h, 255)
	case r == '▕':
		fill(w-w/8, 0, w, h, 255)
	case r >= '░' && r <= '▓':
		fill(0, 0, w, h, uint8(64*int(r-'░'+1)))
	case r >= '▖' && r <= '▟':
		// quadrants: bits UL, UR, LL, LR
		q := map[rune]int{'▖': 4, '▗': 8, '▘': 1, '▙': 1 | 4 | 8, '▚': 1 | 8, '▛': 1 | 2 | 4, '▜': 1 | 2 | 8, '▝': 2, '▞': 2 | 4, '▟': 2 | 4 | 8}[r]
		for i, rr := range []image.Rectangle{image.Rect(0, 0, w/2, h/2), image.Rect(w/2, 0, w, h/2), image.Rect(0, h/2, w/2, h), image.Rect(w/2, h/2, w, h)} {
			if q&(1<<i) != 0 {
				fill(rr.Min.X, rr.Min.Y, rr.Max.X, rr.Max.Y, 255)
			}
		}
	case r >= 0x2800 && r <= 0x28FF: // braille: 2×4 dots
		bits := int(r - 0x2800)
		dots := [8][2]int{{0, 0}, {0, 1}, {0, 2}, {1, 0}, {1, 1}, {1, 2}, {0, 3}, {1, 3}}
		dw, dh := w/2, h/4
		s := max(2, min(dw, dh)*2/3)
		for i, d := range dots {
			if bits&(1<<i) != 0 {
				x0, y0 := d[0]*dw+(dw-s)/2, d[1]*dh+(dh-s)/2
				fill(x0, y0, x0+s, y0+s, 255)
			}
		}
	default:
		return false
	}
	return true
}

// drawMissing marks a character we have no glyph for: a small hollow box.
func drawMissing(m *image.Alpha) {
	b := m.Bounds()
	r := image.Rect(b.Dx()/4, b.Dy()/4, b.Dx()*3/4, b.Dy()*3/4)
	for x := r.Min.X; x < r.Max.X; x++ {
		m.SetAlpha(x, r.Min.Y, color.Alpha{160})
		m.SetAlpha(x, r.Max.Y-1, color.Alpha{160})
	}
	for y := r.Min.Y; y < r.Max.Y; y++ {
		m.SetAlpha(r.Min.X, y, color.Alpha{160})
		m.SetAlpha(r.Max.X-1, y, color.Alpha{160})
	}
}
