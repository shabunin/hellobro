package kobo

import (
	"image"
	"slices"
	"strconv"
	"testing"
	"time"
)

// mouseProg is a Program that only hears touches.
type mouseProg struct {
	Program
	got  []int // the kinds, as they came
	at   []image.Point
	taps []image.Point
}

func (p *mouseProg) Touch(ev TouchEv, at image.Point, g *Gesture) {
	p.got, p.at = append(p.got, ev.Kind), append(p.at, at)
}
func (p *mouseProg) Tap(at image.Point) { p.taps = append(p.taps, at) }
func (p *mouseProg) Lift(g *Gesture)    { p.got = append(p.got, TouchUp) }

func mouseApp(p Program) *App {
	scr := image.Rect(0, 0, 400, 600)
	a := &App{prog: p, C: Canvas{image.NewGray(scr)}, jobs: make(chan blitJob, 8), gestures: map[int32]*Gesture{}}
	for i := range a.C.Pix {
		a.C.Pix[i] = White
	}
	return a
}

// A mouse is a device that moves and has the button; a keyboard isn't.
func TestIsMouse(t *testing.T) {
	btn := []string{"70000", "0", "0", "0", "0"} // BTN_LEFT, RIGHT, MIDDLE, in words as the test's machine has them
	if strconv.IntSize == 32 {
		btn = append(btn, "0", "0", "0", "0")
	}
	for _, c := range []struct {
		d    inputDev
		want string
	}{
		{inputDev{keyBits: btn, relBits: []string{"143"}}, "mouse"},
		{inputDev{keyBits: btn}, ""}, // buttons, nothing to move
		{inputDev{keyBits: []string{"1000000000007", "ff9f207ac14057ff", "febeffdfffefffff", "fffffffffffffffe"}}, "keyboard"},
	} {
		if got := c.d.role(); got != c.want {
			t.Errorf("KEY=%v REL=%v is %q, want %q", c.d.keyBits, c.d.relBits, got, c.want)
		}
	}
}

// The pointer starts mid-screen, goes as the mouse does, and stops at
// the screen's edges.
func TestPointerMoves(t *testing.T) {
	a := mouseApp(&mouseProg{})
	a.SetPointerSpeed(0.5) // a pixel a count
	a.onMouse(mouseEv{dx: 10, dy: -20, at: time.Now()})
	if want := image.Pt(210, 280); a.ptr.at != want || !a.ptr.shown {
		t.Errorf("at %v shown %v, want %v shown", a.ptr.at, a.ptr.shown, want)
	}
	a.onMouse(mouseEv{dx: 5000, dy: 5000, at: time.Now()})
	if want := image.Pt(399, 599); a.ptr.at != want {
		t.Errorf("at %v, want the corner %v", a.ptr.at, want)
	}
	a.onMouse(mouseEv{dx: -5000, dy: -5000, at: time.Now()})
	if want := image.Pt(0, 0); a.ptr.at != want {
		t.Errorf("at %v, want %v", a.ptr.at, want)
	}
}

// Slow moves add up: less than a pixel now is a pixel later.
func TestPointerFractions(t *testing.T) {
	a := mouseApp(&mouseProg{})
	a.SetPointerSpeed(0.125) // a quarter of a pixel a count
	for i := 0; i < 8; i++ {
		a.onMouse(mouseEv{dx: 1, at: time.Now()})
	}
	if want := image.Pt(202, 300); a.ptr.at != want {
		t.Errorf("at %v, want %v", a.ptr.at, want)
	}
}

// The button is a finger where the pointer is: a click is a tap, held
// and moved it's a stroke.
func TestPointerButton(t *testing.T) {
	p := &mouseProg{}
	a := mouseApp(p)
	a.SetPointerSpeed(0.5)
	now := time.Now()
	a.onMouse(mouseEv{dx: 1, at: now}) // 201, 300
	a.onMouse(mouseEv{buttons: []mouseButton{{0, true}}, at: now})
	a.onMouse(mouseEv{buttons: []mouseButton{{0, false}}, at: now.Add(50 * time.Millisecond)})
	if len(p.taps) != 1 || p.taps[0] != image.Pt(201, 300) {
		t.Errorf("taps %v, want one at 201,300", p.taps)
	}
	p.got, p.at, p.taps = nil, nil, nil
	a.onMouse(mouseEv{buttons: []mouseButton{{0, true}}, at: now})
	a.onMouse(mouseEv{dx: 100, at: now})
	a.onMouse(mouseEv{buttons: []mouseButton{{1, true}, {1, false}}, at: now}) // the right one: nothing
	a.onMouse(mouseEv{dy: 50, buttons: []mouseButton{{0, false}}, at: now.Add(time.Second)})
	if want := []int{TouchDown, TouchMove, TouchMove, TouchUp}; !equalInts(p.got, want) {
		t.Errorf("the Program got %v, want %v", p.got, want)
	}
	if len(p.taps) != 0 {
		t.Errorf("a drag tapped at %v", p.taps)
	}
	if want := image.Pt(301, 350); len(p.at) != 3 || p.at[2] != want {
		t.Errorf("moved through %v, want it to end at %v", p.at, want)
	}
	if len(a.gestures) != 0 {
		t.Errorf("%d contacts left down", len(a.gestures))
	}
}

func equalInts(a, b []int) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// The mouse gone with its button held: the finger lifts, the pointer goes.
func TestPointerGone(t *testing.T) {
	p := &mouseProg{}
	a := mouseApp(p)
	a.onMouse(mouseEv{connected: "m"})
	a.onMouse(mouseEv{buttons: []mouseButton{{0, true}}, at: time.Now()})
	a.onMouse(mouseEv{gone: "m"})
	if a.ptr.down || a.ptr.shown || len(a.gestures) != 0 || a.Mouse() != "" {
		t.Errorf("down %v shown %v, %d contacts, mouse %q: want none", a.ptr.down, a.ptr.shown, len(a.gestures), a.Mouse())
	}
}

// Locked, the mouse does nothing, as touch doesn't.
func TestPointerLocked(t *testing.T) {
	p := &mouseProg{}
	a := mouseApp(p)
	a.locked = true
	a.onMouse(mouseEv{dx: 10, buttons: []mouseButton{{0, true}}, at: time.Now()})
	if a.ptr.shown || len(p.got) != 0 {
		t.Errorf("shown %v, the Program got %v: want nothing", a.ptr.shown, p.got)
	}
}

// The panel gets the pointer where it is, by the fast waveform, at once
// where it isn't busy; the arrows from before stay while it's on its
// way, and go once it pauses. The places between two updates want
// nothing.
func TestPointerOnPanel(t *testing.T) {
	a := mouseApp(&mouseProg{})
	a.SetPointerSpeed(0.5)
	next := func() []blitJob {
		var js []blitJob
		for {
			a.flush()
			a.blitting = false
			a.ptrSent()
			select {
			case j := <-a.jobs:
				js = append(js, j)
			default:
				return js
			}
		}
	}
	black := func(js []blitJob, p image.Point) bool {
		for i := len(js) - 1; i >= 0; i-- {
			if p.In(js[i].img.Rect) {
				return js[i].img.GrayAt(p.X, p.Y).Y == Black
			}
		}
		return false
	}
	covers := func(js []blitJob, p image.Point) bool {
		return slices.ContainsFunc(js, func(j blitJob) bool { return p.In(j.img.Rect) })
	}
	later := func(d time.Duration) { ptrLater(a, d) }
	in := image.Pt(ptrScale, 3*ptrScale) // a black dot of the arrow, from its tip
	a.onMouse(mouseEv{dx: 1, at: time.Now()})
	first := a.ptr.at
	js := next()
	if len(js) != 1 || js[0].wf != "DU" || !black(js, first.Add(in)) {
		t.Fatalf("%d updates, want the arrow at %v in one DU", len(js), first)
	}
	a.onMouse(mouseEv{dx: 50, at: time.Now()}) // on the way: never shown
	a.onMouse(mouseEv{dx: 100, dy: 100, at: time.Now()})
	if js = next(); len(js) != 0 {
		t.Errorf("%d updates right after the last arrow, want none yet", len(js))
	}
	// A moment on, the new arrow, away from the one being drawn: at
	// once, that one left alone.
	later(ptrStep())
	second := a.ptr.at
	js = next()
	if len(js) != 1 || !black(js, second.Add(in)) || covers(js, first.Add(in)) || len(a.ptr.stale) != 1 {
		t.Errorf("%d updates, %d old arrows: want the arrow at %v and the one at %v left for now", len(js), len(a.ptr.stale), second, first)
	}
	for _, j := range js {
		if mid := first.Add(image.Pt(50, 0)).Add(in); mid.In(j.img.Rect) {
			t.Errorf("an update at %v, where it only passed", j.img.Rect)
		}
	}
	// On its way still, the first stays, though the panel's done with
	// it.
	later(settleTime())
	a.onMouse(mouseEv{dx: -100, dy: 100, at: time.Now()})
	third := a.ptr.at
	js = next()
	if len(js) != 1 || !black(js, third.Add(in)) || len(a.ptr.stale) != 2 {
		t.Errorf("%d updates, %d old arrows: want the arrow at %v, and two left behind", len(js), len(a.ptr.stale), third)
	}
	// It pauses: they go, the pointer stays.
	later(max(settleTime(), ptrPause))
	js = next()
	if len(js) != 2 || black(js, first.Add(in)) || black(js, second.Add(in)) || covers(js, third.Add(in)) || len(a.ptr.stale) != 0 {
		t.Errorf("%d updates, %d old arrows: want those at %v and %v gone", len(js), len(a.ptr.stale), first, second)
	}
	// Moved a little, over itself, long drawn: at once, and once it
	// pauses the old one's gone in an update that keeps the new.
	later(time.Second)
	a.onMouse(mouseEv{dx: 20, at: time.Now()})
	js = next()
	if len(js) != 1 || !black(js, a.ptr.at.Add(in)) || covers(js, third.Add(in)) || len(a.ptr.stale) != 1 {
		t.Errorf("%d updates, %d old arrows: want one with the arrow at %v beside the one at %v", len(js), len(a.ptr.stale), a.ptr.at, third)
	}
	// And again, over the one being drawn now: once the panel's done
	// with it.
	fourth := a.ptr.at
	a.onMouse(mouseEv{dx: 20, at: time.Now()})
	later(ptrStep())
	if js = next(); len(js) != 0 || a.ptr.panelAt != fourth {
		t.Errorf("%d updates over an arrow still being drawn", len(js))
	}
	later(settleTime())
	js = next()
	if len(js) != 1 || !black(js, a.ptr.at.Add(in)) || a.ptr.panelAt == fourth {
		t.Errorf("%d updates, want one with the arrow at %v", len(js), a.ptr.at)
	}
	later(time.Second)
	js = next()
	if len(a.ptr.stale) != 0 || !black(js, a.ptr.at.Add(in)) || black(js, third.Add(image.Pt(0, 3*ptrScale))) {
		t.Errorf("paused: %d old arrows, %d updates: want the pointer alone", len(a.ptr.stale), len(js))
	}
	// Still a while, it goes.
	later(settleTime())
	a.ptr.moved = time.Now().Add(-ptrHide - time.Second)
	a.ptrTick()
	if js = next(); a.ptr.shown || black(js, a.ptr.at.Add(in)) || len(js) == 0 {
		t.Errorf("shown %v after %v still, %d updates", a.ptr.shown, ptrHide, len(js))
	}
}

// ptrLater is as if d had passed for the pointer's arrows.
func ptrLater(a *App, d time.Duration) {
	p := &a.ptr
	p.markAt = p.markAt.Add(-d)
	if !p.sentAt.IsZero() {
		p.sentAt = p.sentAt.Add(-d)
	}
	for i := range p.stale {
		if !p.stale[i].sent.IsZero() {
			p.stale[i].sent = p.stale[i].sent.Add(-d)
		}
	}
	for i := range p.flying {
		p.flying[i] = p.flying[i].Add(-d)
	}
}

// An arrow marked but never sent (the panel was busy, and it moved on)
// isn't on the panel, and isn't taken off it. One left behind is in
// whatever's drawn over it till it's taken off; on its way a second,
// the oldest go though it hasn't paused, and the panel's never given
// more of them than it has places.
func TestPointerStale(t *testing.T) {
	a := mouseApp(&mouseProg{})
	sent := func() (n int) {
		for len(a.dirty) > 0 {
			a.flush()
			a.blitting = false
			a.ptrSent()
			<-a.jobs
			n++
		}
		return
	}
	a.onMouse(mouseEv{dx: 1, at: time.Now()})
	a.ptrSync() // marked: the blit's busy
	ptrLater(a, ptrStep())
	a.onMouse(mouseEv{dx: 100, at: time.Now()})
	a.ptrSync()
	if len(a.ptr.stale) != 0 {
		t.Errorf("%d old arrows, want none: the first never went", len(a.ptr.stale))
	}
	sent() // where it was marked first, then where it is
	if a.ptr.sentAt.IsZero() {
		t.Fatal("the arrow's sent, and it isn't said")
	}
	ptrLater(a, ptrStep())
	left := a.ptr.at
	a.onMouse(mouseEv{dx: -100, dy: 100, at: time.Now()})
	a.ptrSync()
	if len(a.ptr.stale) != 1 {
		t.Fatalf("%d old arrows, want the one sent", len(a.ptr.stale))
	}
	sent()
	a.Mark(a.C.Bounds(), true) // all of it drawn again: the old arrow's in it
	a.flush()
	a.blitting = false
	j := <-a.jobs
	if dot := left.Add(image.Pt(ptrScale, 3*ptrScale)); j.img.GrayAt(dot.X, dot.Y).Y != Black || len(a.ptr.stale) != 1 {
		t.Errorf("an update over the old arrow: %d old arrows, want it there still", len(a.ptr.stale))
	}
	// On its way a long while: an arrow a step, and the old ones go a
	// second old; never more than the panel has places for at once.
	a.ptr.stale, a.ptr.flying = nil, nil
	for i := range 60 {
		ptrLater(a, ptrStep())
		a.onMouse(mouseEv{dx: int32(40 * (1 - 2*(i/5%2))), dy: 30 * int32(1-2*(i/8%2)), at: time.Now()})
		a.ptrSync()
		if len(a.ptr.flying) > smallInflight {
			t.Fatalf("step %d: %d updates on the panel at once", i, len(a.ptr.flying))
		}
		sent()
	}
	if n := len(a.ptr.stale); n == 0 || n > int(ptrOld/ptrStep())+smallInflight {
		t.Errorf("%d old arrows after a long way, want about a second's", n)
	}
	for range 30 { // and paused: all gone, a few at a time
		ptrLater(a, settleTime())
		a.ptrSync()
		sent()
	}
	if len(a.ptr.stale) != 0 || !a.ptr.onPanel {
		t.Errorf("paused: %d old arrows, the pointer on the panel %v", len(a.ptr.stale), a.ptr.onPanel)
	}
}

// Over grays the fast waveform rounds what's under the pointer: once it
// rests, where it's been gets a grayscale update.
func TestPointerCleansUp(t *testing.T) {
	a := mouseApp(&mouseProg{})
	for i := range a.C.Pix {
		a.C.Pix[i] = 0x80
	}
	a.onMouse(mouseEv{dx: 1, at: time.Now()})
	a.flush()
	a.blitting = false
	<-a.jobs
	if len(a.ptr.trail) != 1 {
		t.Fatalf("%d areas to clean up, want 1", len(a.ptr.trail))
	}
	a.ptrTick() // just moved: not yet
	if len(a.dirty) != 0 {
		t.Errorf("cleaned up at once: %v", a.dirty)
	}
	a.ptr.moved = time.Now().Add(-ptrRest - time.Millisecond)
	a.ptrTick()
	a.flush()
	if j := <-a.jobs; j.wf != "GL16" || !ptrBox(a.ptr.at).In(j.img.Rect) || len(a.ptr.trail) != 0 {
		t.Errorf("%s at %v, want a grayscale update where it is", j.wf, j.img.Rect)
	}
}

// The arrow: black inside a white edge, its tip where the pointer is,
// on the part of it in the blit only.
func TestStampPointer(t *testing.T) {
	img := image.NewGray(image.Rect(0, 0, 60, 40))
	for i := range img.Pix {
		img.Pix[i] = 0x80
	}
	stampPointer(img, image.Pt(10, 10))
	stampPointer(img, image.Pt(55, 35)) // cut off at the corner
	for _, c := range []struct {
		x, y int
		want uint8
	}{
		{10, 10, White},                          // the tip: its white edge
		{10 + ptrScale, 10 + 3*ptrScale, Black},  // inside
		{9, 10, 0x80},                            // left of it
		{10 + 6*ptrScale, 10 + 2*ptrScale, 0x80}, // right of its slope
		{59, 39, White},                          // the other's, as far as it goes
	} {
		if got := img.GrayAt(c.x, c.y).Y; got != c.want {
			t.Errorf("(%d,%d) = %#x, want %#x", c.x, c.y, got, c.want)
		}
	}
}

// A trackpad's scroll is a finger dragged where the pointer is, once
// it's gone further than a tap may; a short one is nothing.
func TestPointerRoll(t *testing.T) {
	p := &mouseProg{}
	a := mouseApp(p)
	now := time.Now()
	a.onMouse(mouseEv{dx: 1, at: now}) // somewhere: mid-screen
	at := a.ptr.at
	a.onMouse(mouseEv{roll: rollStart, at: now})
	a.onMouse(mouseEv{roll: rollMove, dy: -100, at: now}) // 25 px: a tap's still
	if len(p.got) != 0 {
		t.Fatalf("a finger already: %v", p.got)
	}
	a.onMouse(mouseEv{roll: rollMove, dy: -300, at: now})
	a.onMouse(mouseEv{roll: rollMove, dy: -400, at: now.Add(100 * time.Millisecond)})
	a.onMouse(mouseEv{roll: rollEnd, at: now.Add(200 * time.Millisecond)})
	if want := []int{TouchDown, TouchMove, TouchMove, TouchUp}; !slices.Equal(p.got, want) {
		t.Errorf("touches %v, want %v", p.got, want)
	}
	if want := []image.Point{at, at.Sub(image.Pt(0, 100)), at.Sub(image.Pt(0, 200))}; !slices.Equal(p.at, want) {
		t.Errorf("at %v, want %v", p.at, want)
	}
	if len(p.taps) != 0 || a.ptr.at != at || len(a.gestures) != 0 {
		t.Errorf("taps %v, the pointer at %v (was %v), %d contacts left", p.taps, a.ptr.at, at, len(a.gestures))
	}
	p.got = nil
	a.onMouse(mouseEv{roll: rollStart, at: now})
	a.onMouse(mouseEv{roll: rollMove, dy: 100, at: now})
	a.onMouse(mouseEv{roll: rollEnd, at: now})
	if len(p.got) != 0 || len(p.taps) != 0 {
		t.Errorf("a short one: touches %v taps %v", p.got, p.taps)
	}
	// Across goes as up and down do.
	p.got, p.at = nil, nil
	a.onMouse(mouseEv{roll: rollStart, at: now})
	a.onMouse(mouseEv{roll: rollMove, dx: 400, dy: -40, at: now})
	a.onMouse(mouseEv{roll: rollEnd, at: now.Add(200 * time.Millisecond)})
	if want := []image.Point{at, at.Add(image.Pt(100, -10))}; !slices.Equal(p.at, want) || a.ptr.at != at {
		t.Errorf("across: at %v, want %v", p.at, want)
	}
}

// The panel's time for a small update is a mean of what's measured,
// within its usual range: one stray measure doesn't move it far.
func TestPanelTook(t *testing.T) {
	old := panelSettle.Load()
	defer panelSettle.Store(old)
	panelSettle.Store(0)
	if got := settleTime(); got != settleDefault+settleMargin {
		t.Errorf("nothing measured: %v", got)
	}
	panelTook(768 * time.Millisecond) // behind a full redraw
	if got := time.Duration(panelSettle.Load()); got < settleDefault || got > settleDefault+15*time.Millisecond {
		t.Errorf("after a stray 768 ms: %v", got)
	}
	for range 20 {
		panelTook(290 * time.Millisecond)
	}
	if got := time.Duration(panelSettle.Load()); got < 290*time.Millisecond || got > 295*time.Millisecond {
		t.Errorf("after twenty of 290 ms: %v", got)
	}
}
