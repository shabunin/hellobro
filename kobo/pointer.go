package kobo

// A mouse or a trackpad (a Bluetooth one, once paired): a pointer on the
// screen, and its button a finger where the pointer is. So whatever a
// finger does, it does: a click is a tap, the button held is a finger
// held, held and moved a swipe or a stroke.
//
// Like the focus ring and the touch marks, the pointer is never drawn
// into C: flush stamps it on what goes to the panel. It moves by the
// fast waveform, which rounds what's under it to black and white, so
// where it's been over grays is cleaned up once it rests. The panel
// takes a quarter of a second to draw it: it follows the hand in steps.

import (
	"image"
	"log"
	"math"
	"time"
)

const (
	ptrScale = 3                      // the arrow's dots, in pixels
	ptrRest  = 400 * time.Millisecond // still this long: where it's been is cleaned up
	ptrHide  = 20 * time.Second       // and this long: it goes, till it's moved again

	mouseSlot = int32(1) << 20 // the button's contact, among the fingers' slots
	rollSlot  = mouseSlot + 1  // a trackpad's two fingers scrolling: a finger dragged

	// How far that finger goes for the trackpad's: a quarter of a pixel
	// a unit, a little further on the screen than on the trackpad.
	rollScale = 0.25
)

// A trackpad's scroll (mouseEv.roll): it starts, goes on by dx and dy
// of its units, ends.
const (
	rollStart = iota + 1
	rollMove
	rollEnd
)

// ptrShape is the arrow, its tip at the top left: # black, . the white
// around it, which keeps it apart from black under it.
var ptrShape = []string{
	".",
	"..",
	".#.",
	".##.",
	".###.",
	".####.",
	".#####.",
	".######.",
	".#######.",
	".########.",
	".#########.",
	".##########.",
	".######.....",
	".###.##.",
	".##..##.",
	".#. .###.",
	"..   .##.",
	".    .###.",
	"      .##.",
	"      ....",
}

// mouseEv is one report of a mouse: how far it moved, the buttons that
// changed; or a mouse come or gone; or a trackpad's fingers swiped
// together (trackpad.go).
type mouseEv struct {
	dx, dy          int32
	buttons         []mouseButton
	connected, gone string
	fingers         int         // a swipe: how many,
	dir             image.Point // and which way: one of -1, 1 across or down
	roll            int         // a scroll: rollStart, rollMove (dx, dy of it), rollEnd
	at              time.Time
}

type mouseButton struct {
	n    int // 0 left, 1 right, 2 middle
	down bool
}

type pointer struct {
	mice    map[string]int    // the ones connected, by name
	at      image.Point       // its tip
	fx, fy  float64           // what of a move was less than a pixel
	placed  bool              // at is somewhere: it starts mid-screen
	shown   bool              // it's to show
	onPanel bool              // the panel has it (or will, with what's marked), at panelAt
	panelAt image.Point       //
	moved   time.Time         // when it last moved, or its button did
	down    bool              // the button's held: a finger there
	rolling bool              // a trackpad's scrolling,
	rollX   float64           // this far, in pixels,
	rollY   float64           // across and down;
	rollGo  bool              // far enough: a finger's down for it,
	rollAt  image.Point       // here
	speed   float64           // pixels a count; 0: ptrSpeed
	trail   []image.Rectangle // where it's been over grays, to clean up
}

const ptrSpeed = 2.0

// SetPointerSpeed is how far the pointer goes for the mouse's move: 1 as
// it comes, 2 twice as far.
func (a *App) SetPointerSpeed(s float64) { a.ptr.speed = s * ptrSpeed }

// Mouse is the mouse connected, or "".
func (a *App) Mouse() string {
	for name := range a.ptr.mice {
		return name
	}
	return ""
}

func ptrBox(at image.Point) image.Rectangle {
	w := 0
	for _, row := range ptrShape {
		w = max(w, len(row))
	}
	return image.Rect(at.X, at.Y, at.X+w*ptrScale, at.Y+len(ptrShape)*ptrScale)
}

// onMouse takes a report: the pointer moved, the button a finger.
func (a *App) onMouse(m mouseEv) {
	p := &a.ptr
	switch {
	case m.connected != "":
		log.Printf("mouse connected: %s", m.connected)
		if p.mice == nil {
			p.mice = map[string]int{}
		}
		p.mice[m.connected]++
		return
	case m.gone != "":
		log.Printf("mouse gone: %s", m.gone)
		if p.mice[m.gone]--; p.mice[m.gone] <= 0 {
			delete(p.mice, m.gone)
		}
		if len(p.mice) == 0 { // its button can't come up any more
			a.ptrRoll(mouseEv{roll: rollEnd, at: time.Now()})
			a.ptrButton(false, time.Now())
			p.shown = false
		}
		return
	}
	if a.locked || a.calib != nil { // touch does nothing, nor this; the targets want the panel's own
		if p.down {
			p.down = false
			delete(a.gestures, mouseSlot)
		}
		if p.rolling {
			p.rolling, p.rollGo = false, false
			delete(a.gestures, rollSlot)
		}
		return
	}
	if m.fingers > 0 {
		if s, ok := a.prog.(Swiper); ok {
			s.Swipe(m.fingers, m.dir)
		}
		return
	}
	b := a.C.Bounds()
	if !p.placed {
		p.at, p.placed = b.Min.Add(b.Size().Div(2)), true
	}
	if m.roll != 0 {
		a.ptrRoll(m)
		return
	}
	if m.dx != 0 || m.dy != 0 {
		speed := p.speed
		if speed == 0 {
			speed = ptrSpeed
		}
		p.fx += float64(m.dx) * speed
		p.fy += float64(m.dy) * speed
		dx, dy := math.Trunc(p.fx), math.Trunc(p.fy)
		p.fx, p.fy = p.fx-dx, p.fy-dy
		at := image.Pt(min(max(p.at.X+int(dx), b.Min.X), b.Max.X-1), min(max(p.at.Y+int(dy), b.Min.Y), b.Max.Y-1))
		if at != p.at && p.down {
			a.touchAt(TouchEv{Kind: TouchMove, slot: mouseSlot, At: m.at}, at)
		}
		p.at = at
	}
	p.shown, p.moved = true, time.Now()
	for _, btn := range m.buttons {
		if btn.n == 0 {
			a.ptrButton(btn.down, m.at)
		}
	}
}

// ptrButton is the button going down or up: a finger at the pointer.
func (a *App) ptrButton(down bool, at time.Time) {
	p := &a.ptr
	if down == p.down {
		return
	}
	p.down = down
	kind := TouchUp
	if down {
		kind = TouchDown
	}
	a.touchAt(TouchEv{Kind: kind, slot: mouseSlot, At: at}, p.at)
}

// ptrRoll is a trackpad's two fingers scrolling: a finger down where the
// pointer is, dragged as they go, lifted when they lift. So
// what a finger's swipe scrolls, they do, the way it does. The finger
// comes down once they've gone further than a tap may: lifted before,
// they're nothing.
func (a *App) ptrRoll(m mouseEv) {
	p := &a.ptr
	switch {
	case m.roll == rollStart && !p.rolling && !p.down:
		p.rolling, p.rollGo, p.rollX, p.rollY = true, false, 0, 0
	case m.roll == rollMove && p.rolling:
		p.rollX += float64(m.dx) * rollScale
		p.rollY += float64(m.dy) * rollScale
		if !p.rollGo {
			if math.Hypot(p.rollX, p.rollY) <= tapSlop {
				return
			}
			p.rollGo, p.rollAt = true, p.at
			a.touchAt(TouchEv{Kind: TouchDown, slot: rollSlot, At: m.at}, p.at)
		}
		b := a.C.Bounds()
		at := image.Pt(min(max(p.at.X+int(p.rollX), b.Min.X), b.Max.X-1), min(max(p.at.Y+int(p.rollY), b.Min.Y), b.Max.Y-1))
		if at != p.rollAt {
			p.rollAt = at
			a.touchAt(TouchEv{Kind: TouchMove, slot: rollSlot, At: m.at}, at)
		}
	case m.roll == rollEnd && p.rolling:
		p.rolling = false
		if p.rollGo {
			p.rollGo = false
			a.touchAt(TouchEv{Kind: TouchUp, slot: rollSlot, At: m.at}, p.rollAt)
		}
	}
}

// ptrSync marks the pointer where the panel has it and where it's to be,
// if they differ. flush calls it: the places it passed between two
// updates were never on the panel, and want nothing.
func (a *App) ptrSync() {
	p := &a.ptr
	if b := a.C.Bounds(); p.placed && !p.at.In(b) { // the screen turned
		p.at = image.Pt(min(max(p.at.X, b.Min.X), b.Max.X-1), min(max(p.at.Y, b.Min.Y), b.Max.Y-1))
	}
	want := p.shown && !a.locked && !a.ink // ink is its own pointer, and the pen mode's updates aren't to be gone over
	if want == p.onPanel && (!want || p.at == p.panelAt) {
		return
	}
	if p.onPanel {
		a.ptrMark(ptrBox(p.panelAt))
	}
	if want {
		a.ptrMark(ptrBox(p.at))
	}
	p.onPanel, p.panelAt = want, p.at
}

// ptrMark sends r by the fast waveform; with grays in it, it's cleaned
// up after.
func (a *App) ptrMark(r image.Rectangle) {
	r = r.Intersect(a.C.Bounds())
	if r.Empty() || a.locked {
		return
	}
	a.Mark(r, false)
	if !hasGray(a.C.Gray, r) {
		return
	}
	for i, t := range a.ptr.trail {
		if compact(t, r) {
			a.ptr.trail[i] = t.Union(r)
			return
		}
	}
	a.ptr.trail = append(a.ptr.trail, r)
	if len(a.ptr.trail) > 32 { // a long way without a rest: one area of it all
		for _, t := range a.ptr.trail[1:] {
			a.ptr.trail[0] = a.ptr.trail[0].Union(t)
		}
		a.ptr.trail = a.ptr.trail[:1]
	}
}

// hasGray says whether img has anything but black and white in r.
func hasGray(img *image.Gray, r image.Rectangle) bool {
	r = r.Intersect(img.Rect)
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for _, v := range img.Pix[img.PixOffset(r.Min.X, y):][:r.Dx()] {
			if v != Black && v != White {
				return true
			}
		}
	}
	return false
}

// ptrTick cleans up after the pointer once it rests, and takes it off
// when it's been still a while.
func (a *App) ptrTick() {
	p := &a.ptr
	if !p.shown && len(p.trail) == 0 {
		return
	}
	still := time.Since(p.moved)
	if p.shown && !p.down && still > ptrHide {
		p.shown = false
	}
	if len(p.trail) > 0 && still > ptrRest && !a.ink {
		a.ptrSync() // first: what it marks may add to the trail
		for _, r := range p.trail {
			a.Mark(r, true)
		}
		p.trail = nil
	}
}

// stampPointer draws the pointer, its tip at at, into img, as far as img
// goes.
func stampPointer(img *image.Gray, at image.Point) {
	if !ptrBox(at).Overlaps(img.Rect) {
		return
	}
	for j, row := range ptrShape {
		for i, c := range row {
			v := uint8(Black)
			switch c {
			case ' ':
				continue
			case '.':
				v = White
			}
			dot := image.Rect(0, 0, ptrScale, ptrScale).Add(at).Add(image.Pt(i*ptrScale, j*ptrScale)).Intersect(img.Rect)
			for y := dot.Min.Y; y < dot.Max.Y; y++ {
				row := img.Pix[img.PixOffset(dot.Min.X, y):][:dot.Dx()]
				for x := range row {
					row[x] = v
				}
			}
		}
	}
}
