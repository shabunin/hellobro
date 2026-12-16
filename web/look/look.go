// Package look shows a web page as its site means it to look: its style
// sheets read, its columns, colours and fonts (in grays, here). The layout
// is onerender's (third_party/one), a tree of its own made of the page
// written out (web.Page.Markup); its elements carry the page's numbers, so
// what's tapped here is found there.
//
// It's slower than the book's way (web.Page.Flow) by far, and takes a lot
// of memory for a heavy site: package host runs it in a process of its own.
package look

import (
	"context"
	"encoding/binary"
	"errors"
	"image"
	"math"
	"strconv"
	"strings"

	"recursiveai.org/go/onehtml"
	"recursiveai.org/go/onerender"
	"recursiveai.org/go/onerender/defaultfonts"
	"recursiveai.org/go/onerender/raster"

	"hellobro/third_party/fonts/symbols"
	"hellobro/web"
)

// Options are what a page is laid out for, and where its sheets, fonts and
// pictures come from: addresses in full, asked for one at a time.
type Options struct {
	W, H   int     // the window, pixels
	Zoom   float64 // the screen's pixels for one of CSS's
	Base   string  // the page's address
	Script bool    // its scripts run

	Bytes   func(addr string) ([]byte, bool) // a style sheet, a font
	Picture func(addr string) (Picture, bool)
}

// Picture is one that came: how big it says it is, and its pixels, which
// may be fewer.
type Picture struct {
	W, H int
	Img  image.Image
}

// Look is a page laid out. One goroutine at a time.
type Look struct {
	o    Options
	ctx  context.Context // of the laying out
	pg   *onerender.Page
	root onerender.NodeID
	byID map[int]onerender.NodeID
	h    int // the page's height, pixels
	list onerender.DisplayList
	buf  *image.NRGBA

	at     func(x, y float64) onerender.NodeID // what's at a place in the window, scrolled to atY
	atY    float64
	atDone func()
}

func fonts() *onerender.Fonts {
	return onerender.NewFonts(defaultfonts.Package(), onerender.FontPackage{
		Name: "symbols", Kind: onerender.PackageFallback,
		Files: []onerender.FontPackageFile{{Name: "NotoSansSymbols2-Regular.ttf", Data: symbols.TTF}},
	})
}

// userSheet is what's ours to say of any site: on paper nothing moves.
const userSheet = `*, *::before, *::after { animation: none !important; transition: none !important; caret-color: transparent !important; }`

// New lays markup, a page written out, out.
func New(ctx context.Context, markup []byte, o Options) (look *Look, err error) {
	defer func() {
		if x := recover(); x == onerender.ErrStopped {
			look, err = nil, ctx.Err()
		} else if x != nil {
			panic(x)
		}
	}()
	if o.W <= 0 || o.H <= 0 {
		return nil, errors.New("no room to show the page in")
	}
	if o.Zoom <= 0 {
		o.Zoom = 1
	}
	doc, err := onehtml.ParseBytes(markup, onehtml.WithEncoding("utf-8")) // whatever the site wrote it in
	if err != nil {
		return nil, err
	}
	l := &Look{o: o, ctx: ctx}
	opts := onerender.Options{
		Width: float64(o.W) / o.Zoom, Height: float64(o.H) / o.Zoom, DevicePixelRatio: o.Zoom,
		BaseURL: o.Base, Fonts: fonts(), ReducedMotion: true, Scripting: o.Script,
		Stopped: func() bool { return l.ctx.Err() != nil },
		Resources: func(addr string) ([]byte, bool) {
			if l.ctx.Err() != nil || o.Bytes == nil {
				return nil, false
			}
			return o.Bytes(addr)
		},
	}
	if o.Picture != nil {
		opts.ImageSource = func(addr string) (onerender.ImageInfo, bool) {
			if l.ctx.Err() != nil {
				return onerender.ImageInfo{}, false
			}
			p, ok := o.Picture(addr)
			return onerender.ImageInfo{Width: float64(p.W), Height: float64(p.H), Pixels: p.Img}, ok
		}
	}
	l.pg = onerender.NewPage(opts)
	if err := l.pg.LoadDocument(doc, onehtml.WithUserStylesheet(userSheet)); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := l.pg.LayoutContext(ctx); err != nil {
		return nil, err
	}
	l.index()
	return l, nil
}

// keepTall is how many windowfuls a page has at least to be kept when the
// window's height changes.
const keepTall = 3

// SetHeight fits the page to a window h high, as wide as before, if that can
// be done without going through all of it again: false if it can't. It's for
// a long page, where nobody sees that something as high as the window was is
// as high as it was still; a short one may be all made to the window's
// height, and is soon laid out anew. Of no use any more if it fails.
func (l *Look) SetHeight(ctx context.Context, h int) (ok bool, err error) {
	if h <= 0 || l.h < keepTall*max(h, l.o.H) {
		return false, nil
	}
	if l.at != nil {
		l.atDone()
		l.at = nil
	}
	l.o.H, l.buf, l.ctx = h, nil, ctx
	l.pg.SetViewportHeight(float64(h) / l.o.Zoom)
	if err := l.pg.LayoutContext(ctx); err != nil {
		return false, err
	}
	if err := ctx.Err(); err != nil {
		return false, err
	}
	l.index()
	return true, nil
}

// index finds the elements by their numbers, and the page's height.
func (l *Look) index() {
	t := l.pg.Tree()
	l.root = t.Root()
	l.byID = make(map[int]onerender.NodeID, t.Len())
	l.walk(func(n onerender.NodeID) bool {
		if id := l.number(n); id > 0 {
			l.byID[id] = n
		}
		return true
	})
	l.h = l.o.H
	if m, ok := l.pg.ScrollMetrics(l.root); ok {
		l.h = max(l.h, int(math.Ceil(float64(m.ScrollHeight)*l.o.Zoom)))
	}
}

// walk goes through the tree in order; f false: not into what n has in it.
func (l *Look) walk(f func(n onerender.NodeID) bool) {
	t := l.pg.Tree()
	for n := l.root; n != onerender.NoNode; {
		if f(n) {
			if c := t.FirstChild(n); c != onerender.NoNode {
				n = c
				continue
			}
		}
		for n != l.root && t.NextSibling(n) == onerender.NoNode {
			n = t.Parent(n)
		}
		if n == l.root {
			return
		}
		n = t.NextSibling(n)
	}
}

// number is the page's number of element n, 0 if it has none.
func (l *Look) number(n onerender.NodeID) int {
	s, _ := l.pg.Tree().Attr(n, web.NumberAttr)
	id, _ := strconv.Atoi(s)
	return id
}

// Height is the whole page's, pixels, the window's at least.
func (l *Look) Height() int { return l.h }

// clamp is the nearest place to y the page can be scrolled to.
func (l *Look) clamp(y int) int { return max(0, min(y, l.h-l.o.H)) }

// scroll puts y at the window's top; what came of it, as it's clamped.
func (l *Look) scroll(y int) int {
	y = l.clamp(y)
	l.pg.SetScroll(0, float64(y)/l.o.Zoom)
	return y
}

// hit is the element at x, y in the window, CSS's pixels. Finding what's
// where means going through the whole page: it's done once for a place
// scrolled to.
func (l *Look) hit(x, y float64) onerender.NodeID {
	_, at := l.pg.ScrollOffset(l.root)
	if l.at != nil && l.atY != at {
		l.atDone()
		l.at = nil
	}
	if l.at == nil {
		l.at, l.atDone = l.pg.HitMap()
		l.atY = at
	}
	return l.at(x, y)
}

// Draw is the windowful from y on, in grays.
func (l *Look) Draw(ctx context.Context, y int) (*image.Gray, error) {
	l.scroll(y)
	l.list.Clear()
	if err := l.pg.PaintContext(ctx, &l.list, onerender.PaintOptions{}); err != nil {
		return nil, err
	}
	if l.buf == nil {
		l.buf = image.NewNRGBA(image.Rect(0, 0, l.o.W, l.o.H))
	}
	pix := l.buf.Pix // white
	pix[0], pix[1], pix[2], pix[3] = 255, 255, 255, 255
	for n := 4; n < len(pix); n *= 2 {
		copy(pix[n:], pix[:n])
	}
	if err := raster.DrawContext(ctx, l.buf, &l.list, raster.Options{DevicePixelRatio: l.o.Zoom, Images: l.pg, FlatShadows: true}); err != nil {
		return nil, err
	}
	g := image.NewGray(l.buf.Rect)
	was, ink := ^uint32(0), uint8(255)
	for i := range g.Pix {
		if c := binary.LittleEndian.Uint32(pix[i*4:]); c != was { // most are as the one before
			was, ink = c, uint8((c&255*77+c>>8&255*150+c>>16&255*29+128)>>8)
		}
		g.Pix[i] = ink
	}
	return g, nil
}

// Hit is the element at p, in the window with y at its top; 0 if none.
func (l *Look) Hit(y int, p image.Point) int {
	l.scroll(y)
	t := l.pg.Tree()
	for n := l.hit((float64(p.X)+0.5)/l.o.Zoom, (float64(p.Y)+0.5)/l.o.Zoom); n != onerender.NoNode; n = t.Parent(n) {
		if id := l.number(n); id > 0 {
			return id
		}
	}
	return 0
}

// Spot is something to tap: an element, and where it shows in the window.
type Spot struct {
	ID int
	At []image.Rectangle
}

// taps says if element n is there to be tapped.
func (l *Look) taps(n onerender.NodeID) bool {
	t := l.pg.Tree()
	switch strings.ToLower(l.pg.Tag(n)) {
	case "a", "area":
		_, ok := t.Attr(n, "href")
		return ok
	case "button", "summary", "select", "textarea":
		return true
	case "input":
		typ, _ := t.Attr(n, "type")
		return !strings.EqualFold(typ, "hidden")
	}
	if _, ok := t.Attr(n, "onclick"); ok {
		return true
	}
	role, _ := t.Attr(n, "role")
	return role == "button" || role == "link" || role == "tab"
}

// Spots are what can be tapped in the window with y at its top, in the
// page's order.
func (l *Look) Spots(y int) []Spot {
	l.scroll(y)
	win := image.Rect(0, 0, l.o.W, l.o.H)
	var out []Spot
	l.walk(func(n onerender.NodeID) bool {
		if l.pg.Tree().Kind(n) != onerender.NodeElement {
			return false
		}
		if id := l.number(n); id > 0 && l.taps(n) {
			s := Spot{ID: id}
			for _, r := range l.rects(n) {
				if r = r.Intersect(win); r.Dx() >= 4 && r.Dy() >= 4 {
					s.At = append(s.At, r)
				}
			}
			if len(s.At) > 0 && l.onTop(n, s.At[0]) {
				out = append(out, s)
			}
			return len(s.At) == 0 // a button in a link is the link
		}
		return true
	})
	return out
}

// onTop says if n is what's seen at r, or in it or round it: what's shut,
// or under another thing, isn't to be tapped.
func (l *Look) onTop(n onerender.NodeID, r image.Rectangle) bool {
	c := r.Min.Add(r.Max).Div(2)
	at := l.hit(float64(c.X)/l.o.Zoom, float64(c.Y)/l.o.Zoom)
	t := l.pg.Tree()
	for m := at; m != onerender.NoNode; m = t.Parent(m) {
		if m == n {
			return true
		}
	}
	for m := n; m != onerender.NoNode; m = t.Parent(m) {
		if m == at {
			return at != l.root
		}
	}
	return false
}

// rects are where n shows, in the window as it's scrolled: its own boxes,
// or what's in it if it's bigger than they are (a link round a picture).
func (l *Look) rects(n onerender.NodeID) []image.Rectangle {
	var out []image.Rectangle
	for _, r := range l.pg.Rects(n) {
		out = append(out, l.pixels(r))
	}
	return out
}

func (l *Look) pixels(r onerender.Rect) image.Rectangle {
	z := l.o.Zoom
	return image.Rect(int(math.Floor(r.X*z)), int(math.Floor(r.Y*z)), int(math.Ceil((r.X+r.W)*z)), int(math.Ceil((r.Y+r.H)*z)))
}

// Where is the place of the element numbered id, from the page's top;
// false if it doesn't show.
func (l *Look) Where(id int) (int, bool) {
	n, ok := l.byID[id]
	if !ok {
		return 0, false
	}
	l.scroll(0)
	t := l.pg.Tree()
	for ; n != onerender.NoNode && n != l.root; n = t.Parent(n) { // an anchor may be empty: what it's in, then
		if r, ok := l.pg.BoundingClientRect(n); ok && (r.W > 0 || r.H > 0) {
			return max(0, int(r.Y*l.o.Zoom)), true
		}
	}
	return 0, false
}

// At is the first element whose own text starts in the window with y at its
// top, and what it's in, from it out: the place in the page, to find again
// when it's laid out anew, or as a book.
func (l *Look) At(y int) []int {
	y = l.scroll(y)
	top := l.Bar(y)
	t := l.pg.Tree()
	found := onerender.NoNode
	l.walk(func(n onerender.NodeID) bool {
		if found != onerender.NoNode {
			return false
		}
		if t.Kind(n) != onerender.NodeText {
			return true
		}
		if strings.TrimSpace(t.Text(n)) == "" {
			return false
		}
		if rs := l.pg.TextRects(n); len(rs) > 0 {
			if b := l.pixels(rs[0]); b.Min.Y >= top && b.Min.Y < l.o.H && !l.stuck(n) {
				found = n
			}
		}
		return false
	})
	var ids []int
	for n := found; n != onerender.NoNode && n != l.root && len(ids) < 12; n = t.Parent(n) {
		if id := l.number(n); id > 0 {
			ids = append(ids, id)
		}
	}
	return ids
}

// stuck says if n stays put as the page scrolls.
func (l *Look) stuck(n onerender.NodeID) bool {
	t := l.pg.Tree()
	for ; n != onerender.NoNode; n = t.Parent(n) {
		if t.Kind(n) != onerender.NodeElement {
			continue
		}
		if v, _ := l.pg.ResolvedValue(n, "", "position"); v == "fixed" || v == "sticky" {
			return true
		}
	}
	return false
}

// Bar is how much of the window's top stays as the page scrolls: a site's
// own bar, which the text goes under. It needn't start at the very top: one
// that sticks under another, which isn't there here, leaves a gap.
func (l *Look) Bar(y int) int {
	if l.scroll(y) == 0 {
		return 0
	}
	t, bar := l.pg.Tree(), 0
	step := max(1, int(8*l.o.Zoom))
	for at := 2; at < l.o.H/5; at += step {
		for n := l.hit(float64(l.o.W)/2/l.o.Zoom, float64(at)/l.o.Zoom); n != onerender.NoNode && n != l.root; n = t.Parent(n) {
			pos, _ := l.pg.ResolvedValue(n, "", "position")
			if pos != "fixed" && pos != "sticky" {
				continue
			}
			r, ok := l.pg.BoundingClientRect(n)
			if !ok {
				break
			}
			b := l.pixels(r)
			if b.Max.Y <= bar || b.Dy() >= l.o.H/3 || b.Dx() <= l.o.W/2 {
				break
			}
			if pos == "sticky" && b.Min.Y > bar+2 { // where it sticks, or still on its way there?
				v, _ := l.pg.ResolvedValue(n, "", "top")
				top, err := strconv.ParseFloat(strings.TrimSuffix(v, "px"), 64)
				if err != nil || math.Abs(top-r.Y) > 2 {
					break
				}
			}
			bar = b.Max.Y
			at = max(at, bar+2-step) // and what's right under it
			break
		}
	}
	return bar
}

// Next is where the windowful after y's starts: the line the window's end
// cuts, or the last of them, comes first, under the site's bar.
func (l *Look) Next(y int) int {
	y = l.scroll(y)
	bar := l.Bar(y)
	cut := l.o.H
	l.walk(func(n onerender.NodeID) bool {
		t := l.pg.Tree()
		if t.Kind(n) != onerender.NodeText {
			return true
		}
		for _, r := range l.pg.TextRects(n) {
			b := l.pixels(r)
			if b.Min.Y < l.o.H && b.Max.Y > l.o.H && b.Min.Y > l.o.H*3/4 && !l.stuck(n) {
				cut = min(cut, b.Min.Y)
			}
		}
		return false
	})
	if bar == 0 && y == 0 { // it may have one that only sticks further on
		bar = l.Bar(min(l.o.H/2, l.h-l.o.H))
		l.scroll(y)
	}
	return l.clamp(y + max(l.o.H/4, cut-bar-int(6*l.o.Zoom)))
}

// Prev is where the windowful before y's starts.
func (l *Look) Prev(y int) int {
	y = l.clamp(y - max(l.o.H/4, l.o.H-l.Bar(y)-int(40*l.o.Zoom)))
	if y < l.o.H/6 { // so near the start, it's the start
		return 0
	}
	return y
}

// Find is the place of the next text with words in it after the top of the
// windowful at y, round from the page's end to its start.
func (l *Look) Find(y int, words string) (int, bool) {
	q := strings.ToLower(strings.Join(strings.Fields(words), " "))
	if q == "" {
		return 0, false
	}
	l.scroll(0)
	first, next := -1, -1
	l.walk(func(n onerender.NodeID) bool {
		t := l.pg.Tree()
		if t.Kind(n) != onerender.NodeText {
			return next < 0
		}
		if s := strings.ToLower(strings.Join(strings.Fields(t.Text(n)), " ")); !strings.Contains(s, q) {
			return false
		}
		rs := l.pg.TextRects(n)
		for _, tb := range l.pg.TextBoxes(n) { // the line of it
			if strings.Contains(strings.ToLower(tb.Text), q) {
				rs = []onerender.Rect{tb.Rect}
				break
			}
		}
		if len(rs) == 0 {
			return false
		}
		at := l.pixels(rs[0]).Min.Y
		if first < 0 {
			first = at
		}
		if at > y+int(24*l.o.Zoom) && next < 0 {
			next = at
		}
		return false
	})
	if next < 0 {
		next = first
	}
	if next < 0 {
		return 0, false
	}
	return l.clamp(next - l.Bar(next) - int(12*l.o.Zoom)), true
}
