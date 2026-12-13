package kobo

import (
	"image"
	"testing"
	"time"
)

// padBytes is a report of fingers down, each {id, x, y} (y downwards),
// as the trackpad sends them.
func padBytes(click bool, fs ...[3]int) []byte {
	b := []byte{padReportID, 0, 0, 0}
	if click {
		b[1] = 1
	}
	for _, f := range fs {
		x, y := uint16(f[1])&0x1fff, uint16(-f[2])&0x1fff
		b = append(b, byte(x), byte(x>>8)|byte(y&7)<<5, byte(y>>3), byte(y>>11)|0x80, 0x20, 0x20, 8, 0, byte(f[0])|0x80)
	}
	return b
}

func TestPadReport(t *testing.T) {
	for _, c := range []struct {
		line string
		n    int
	}{
		{"report (size 22) (numbered) =  31 b0 fa 36 21 a3 8b 6f 20 2c 08 00 82 3e 45 ef 53 1c 22 04 00 86", 22},
		{"report (size 8) (numbered) =  02 00 fb 00 00 00 00 01", 8},
		{"report (size 13) (numbered) =  31 20 03 37 05 e3 8c 13 00 00 00 00", 0}, // one short: written over
		{"report (size 4) (numbered) =  31 20 3 37 05", 0},
		{"report (size 2) (numbered) =  31 zz", 0},
		{"Button.0001 = 0", 0},
		{"", 0},
		{"fa 36 21 a3 8b report (size", 0},
	} {
		if b := padReport(c.line); len(b) != c.n {
			t.Errorf("padReport(%q) is %d bytes, want %d", c.line, len(b), c.n)
		}
	}
}

// The trackpad's own: two reports of one finger down, as it sent them.
func TestPadFingersDecoded(t *testing.T) {
	var s padState
	b := padReport("report (size 22) (numbered) =  31 08 fb 36 22 c3 8b 8f 22 2f 08 00 82 46 25 ef 53 1d 2b 05 00 86")
	s.report(b, time.Now())
	// The second finger there is a palm's (0x40): not down.
	if got, want := s.fingers, map[int]image.Point{2: {802, 930}}; len(got) != 1 || got[2] != want[2] {
		t.Errorf("fingers %v, want %v", got, want)
	}
	// A report made here reads back the same.
	s = padState{}
	s.report(padBytes(false, [3]int{3, -1200, 931}, [3]int{7, 3934, -2478}), time.Now())
	if s.fingers[3] != image.Pt(-1200, 931) || s.fingers[7] != image.Pt(3934, -2478) {
		t.Errorf("fingers %v", s.fingers)
	}
}

// padClock is when the next report comes: 11 ms after the last, as the
// trackpad's do.
var padClock = time.Now()

func padTick() time.Time {
	padClock = padClock.Add(11 * time.Millisecond)
	return padClock
}

// feed moves fingers by step for n reports, from where at says, and
// gives what came of it: how far the pointer went, and all of it.
func feed(s *padState, click bool, n int, step image.Point, at ...[3]int) (dx, dy int, evs []mouseEv) {
	for i := 0; i <= n; i++ {
		var fs [][3]int
		for _, f := range at {
			fs = append(fs, [3]int{f[0], f[1] + i*step.X, f[2] + i*step.Y})
		}
		for _, m := range s.report(padBytes(click, fs...), padTick()) {
			if m.roll == 0 {
				dx, dy = dx+int(m.dx), dy+int(m.dy)
			}
			evs = append(evs, m)
		}
	}
	return
}

// rolls is the scroll in evs: how many starts and ends, and how far.
func rolls(evs []mouseEv) (starts, ends int, far image.Point) {
	for _, m := range evs {
		switch m.roll {
		case rollStart:
			starts++
		case rollMove:
			far = far.Add(image.Pt(int(m.dx), int(m.dy)))
		case rollEnd:
			ends++
		}
	}
	return
}

func swipes(evs []mouseEv) (out []mouseEv) {
	for _, m := range evs {
		if m.fingers > 0 {
			out = append(out, m)
		}
	}
	return
}

func TestPadPointer(t *testing.T) {
	var s padState
	dx, dy, evs := feed(&s, false, 30, image.Pt(10, 0), [3]int{1, 0, 0})
	// 300 units less the slack, 400 counts an inch.
	units := 300.0 - padSlack
	if want := int(units * padCounts); dx < want-1 || dx > want || dy != 0 || len(swipes(evs)) != 0 {
		t.Errorf("one finger 300 units right: moved %d,%d (want %d,0), swipes %v", dx, dy, want, swipes(evs))
	}
	// Resting, it trembles: nothing.
	s = padState{}
	for i := 0; i < 50; i++ {
		if evs := s.report(padBytes(false, [3]int{1, 100 + i%3*3, 100 - i%2*5}), time.Now()); len(evs) != 0 {
			t.Fatalf("a resting finger moved it: %v", evs)
		}
	}
	// Lifted and down elsewhere, it doesn't jump.
	s.report(padBytes(false), time.Now())
	if evs := s.report(padBytes(false, [3]int{1, 3000, -2000}), time.Now()); len(evs) != 0 {
		t.Errorf("a finger down elsewhere moved it: %v", evs)
	}
}

func TestPadClick(t *testing.T) {
	var s padState
	s.report(padBytes(false, [3]int{1, 0, 0}), time.Now())
	evs := s.report(padBytes(true, [3]int{1, 0, 0}), time.Now())
	if len(evs) != 1 || len(evs[0].buttons) != 1 || evs[0].buttons[0] != (mouseButton{0, true}) || evs[0].dx != 0 {
		t.Fatalf("click: %v", evs)
	}
	if evs := s.report(padBytes(true, [3]int{1, 0, 0}), time.Now()); len(evs) != 0 {
		t.Errorf("held: %v", evs)
	}
	// Held by a thumb, another finger drags.
	dx, dy, evs := feed(&s, true, 20, image.Pt(0, 15), [3]int{1, 0, 0}, [3]int{2, 500, 500})
	if dx != 0 || dy < 80 || len(swipes(evs)) != 0 {
		t.Errorf("a drag down: moved %d,%d, swipes %v", dx, dy, swipes(evs))
	}
	evs = s.report(padBytes(false, [3]int{2, 500, 800}), time.Now())
	if len(evs) != 1 || len(evs[0].buttons) != 1 || evs[0].buttons[0] != (mouseButton{0, false}) {
		t.Errorf("let go: %v", evs)
	}
}

func TestPadSwipes(t *testing.T) {
	for _, c := range []struct {
		name    string
		step    image.Point
		fingers [][3]int
		want    []mouseEv
	}{
		{"three left", image.Pt(-40, 3), [][3]int{{1, 0, 0}, {2, 600, 100}, {5, 1200, 0}}, []mouseEv{{fingers: 3, dir: image.Pt(-1, 0)}}},
		{"three right", image.Pt(40, -3), [][3]int{{1, 0, 0}, {2, 600, 100}, {5, 1200, 0}}, []mouseEv{{fingers: 3, dir: image.Pt(1, 0)}}},
		{"three up", image.Pt(2, -40), [][3]int{{1, 0, 900}, {2, 600, 800}, {5, 1200, 900}}, []mouseEv{{fingers: 3, dir: image.Pt(0, -1)}}},
		{"three down", image.Pt(0, 40), [][3]int{{1, 0, 0}, {2, 600, 0}, {5, 1200, 0}}, []mouseEv{{fingers: 3, dir: image.Pt(0, 1)}}},
		{"two up: a scroll", image.Pt(0, -40), [][3]int{{1, 1000, 0}, {2, 1600, 100}}, nil},
		{"two left: a scroll too", image.Pt(-40, 3), [][3]int{{1, 1000, 0}, {2, 1600, 100}}, nil},
		{"three, not far", image.Pt(-10, 0), [][3]int{{1, 0, 0}, {2, 600, 100}, {5, 1200, 0}}, nil},
		{"three, askew", image.Pt(-30, 30), [][3]int{{1, 0, 0}, {2, 600, 100}, {5, 1200, 0}}, nil},
	} {
		var s padState
		dx, dy, evs := feed(&s, false, 30, c.step, c.fingers...)
		got := swipes(evs)
		if dx != 0 || dy != 0 {
			t.Errorf("%s: the pointer moved %d,%d", c.name, dx, dy)
		}
		if len(got) != len(c.want) || len(got) == 1 && (got[0].fingers != c.want[0].fingers || got[0].dir != c.want[0].dir) {
			t.Errorf("%s: swipes %v, want %v", c.name, got, c.want)
		}
	}
}

// A swipe is one till the fingers lift, the last of them moving
// nothing; then there's another.
func TestPadSwipeOnce(t *testing.T) {
	var s padState
	three := [][3]int{{1, 1000, 0}, {2, 1600, 100}, {5, 2200, 0}}
	if _, _, evs := feed(&s, false, 30, image.Pt(-40, 0), three...); len(swipes(evs)) != 1 {
		t.Fatalf("swipes %v", swipes(evs))
	}
	if _, _, evs := feed(&s, false, 30, image.Pt(-40, 0), [3]int{1, -200, 0}, [3]int{2, 400, 100}, [3]int{5, 1000, 0}); len(evs) != 0 {
		t.Errorf("going on: %v", evs)
	}
	// Two of them left, then one: no scroll, and the pointer stays.
	if _, _, evs := feed(&s, false, 10, image.Pt(-40, 0), [3]int{1, -1400, 0}, [3]int{2, -800, 100}); len(evs) != 0 {
		t.Errorf("two still down: %v", evs)
	}
	if dx, dy, evs := feed(&s, false, 10, image.Pt(-40, 0), [3]int{2, -1200, 100}); dx != 0 || dy != 0 || len(evs) != 0 {
		t.Errorf("the last finger: %v", evs)
	}
	s.report(padBytes(false), time.Now())
	if _, _, evs := feed(&s, false, 30, image.Pt(40, 0), three...); len(swipes(evs)) != 1 {
		t.Errorf("again: swipes %v", swipes(evs))
	}
	// Three land one after another: the two first don't make a swipe of
	// their own.
	s = padState{}
	feed(&s, false, 3, image.Pt(0, -40), [3]int{1, 0, 900}, [3]int{2, 600, 800})
	_, _, evs := feed(&s, false, 30, image.Pt(0, -40), [3]int{1, 0, 780}, [3]int{2, 600, 680}, [3]int{5, 1200, 900})
	if got := swipes(evs); len(got) != 1 || got[0].fingers != 3 {
		t.Errorf("three, one late: swipes %v", got)
	}
}

func TestMagicPad(t *testing.T) {
	dir := t.TempDir()
	old := hidDebugDir
	hidDebugDir = dir
	defer func() { hidDebugDir = old }()
	d := inputDev{name: "Magic Trackpad", id: "0005:004c:0324", sysfs: "/devices/platform/soc/uart1/tty/ttyS1/hci0/hci0:1/0005:004C:0324.0005/input/input8"}
	if d.magicPad(nil) != nil {
		t.Error("a trackpad without its debug file")
	}
	if (inputDev{name: "A mouse", id: "0005:046d:b01a", sysfs: d.sysfs}).magicPad(nil) != nil {
		t.Error("a mouse is a trackpad")
	}
}

// Two fingers going together scroll, from 2 mm on, whichever way, till
// they lift; they never swipe, and a click ends it first.
func TestPadRoll(t *testing.T) {
	var s padState
	two := [][3]int{{1, 1000, 0}, {2, 1600, 100}}
	dx, dy, evs := feed(&s, false, 30, image.Pt(2, -20), two...)
	starts, ends, far := rolls(evs)
	if want := image.Pt(60-padSlack, -(600 - padSlack)); dx != 0 || dy != 0 || starts != 1 || ends != 0 || far != want || len(swipes(evs)) != 0 || evs[0].roll != rollStart {
		t.Errorf("two up 600: pointer %d,%d, %d starts %d ends, %v far (want %v), swipes %v", dx, dy, starts, ends, far, want, swipes(evs))
	}
	_, _, evs = feed(&s, false, 30, image.Pt(-40, 0), [3]int{1, 1060, -600}, [3]int{2, 1660, -500})
	if _, _, far := rolls(evs); far != image.Pt(-(1200-2*padSlack), 0) || len(swipes(evs)) != 0 { // the tremble taken off, turning back
		t.Errorf("then across: %v far, swipes %v", far, swipes(evs))
	}
	evs = s.report(padBytes(false), padTick())
	if len(evs) != 1 || evs[0].roll != rollEnd {
		t.Errorf("lifted: %v", evs)
	}
	// Down a little and lifted: nothing.
	if _, _, evs := feed(&s, false, 8, image.Pt(0, 10), two...); len(evs) != 0 {
		t.Errorf("two down 80: %v", evs)
	}
	s.report(padBytes(false), padTick())
	// A click while they scroll: the scroll ends, then the button.
	feed(&s, false, 30, image.Pt(0, 20), two...)
	evs = s.report(padBytes(true, [3]int{1, 1000, 600}, [3]int{2, 1600, 700}), padTick())
	if len(evs) != 2 || evs[0].roll != rollEnd || len(evs[1].buttons) != 1 || !evs[1].buttons[0].down {
		t.Errorf("clicked: %v", evs)
	}
}
