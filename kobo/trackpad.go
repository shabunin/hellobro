package kobo

// An Apple Magic Trackpad's fingers. Paired, it's a plain mouse: its
// own driver (hid-magicmouse) asks it for its fingers instead, a feature
// report, and it then sends another report, each finger in it. The
// Kobo's kernel (4.9) has that driver from before this trackpad, and
// drops a report it doesn't know of: nothing comes by the input device,
// nor by hidraw. But it writes every report, known or not, into its HID
// debug file first (/sys/kernel/debug/hid/DEVICE/events), as text. So
// we ask as the driver does, and read that.
//
// Its fingers then are ours to make sense of: one moves the pointer, its
// click is the button, two going together are a finger dragged where
// the pointer is (so what a finger scrolls, they scroll), three or more
// swiped together are a swipe the Program gets (Swiper). Off
// (SetTrackpadSwipes), it's the plain mouse again.

import (
	"errors"
	"image"
	"io"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"
)

const (
	padReportID = 0x31 // the report with the fingers in it, by Bluetooth
	padMouseID  = 0x02 // and the plain mouse's

	// The fingers' places are in units of about 1/48 mm (a trackpad
	// 160 mm wide is 7612 of them); a mouse's counts, as this one sends
	// them, are 400 an inch.
	padCounts = 400 / (47.6 * 25.4)
	padSlack  = 8   // units a finger moves before it counts: resting, it trembles
	padSwipe  = 600 // units three fingers go together for a swipe: 13 mm
	padRoll   = 100 // units two go together before they scroll: 2 mm,

	// and this long together: a third coming down a moment after them is
	// three swiping.
	padRollWait = 50 * time.Millisecond
)

// Swiper is a Program that takes a trackpad's swipes: fingers (three or
// more) gone together to dir, (-1, 0) left, (0, -1) up. One comes for
// each time they come down.
type Swiper interface {
	Swipe(fingers int, dir image.Point)
}

var hidDebugDir = EnvOr("HELLOBRO_HID_DEBUG", "/sys/kernel/debug/hid") // overridable for testing

// magicPads are the trackpads here, and whether their fingers are
// wanted.
var magicPads struct {
	sync.Mutex
	off  bool
	pads []*magicPad
}

// SetTrackpadSwipes has a Magic Trackpad send its fingers (as it does at
// first), or be a plain mouse.
func (a *App) SetTrackpadSwipes(on bool) {
	magicPads.Lock()
	defer magicPads.Unlock()
	if magicPads.off == !on {
		return
	}
	magicPads.off = !on
	for _, t := range magicPads.pads {
		if on {
			t.start()
		} else {
			go t.mode(false) // its reader ends at the mouse's first report
		}
	}
}

type magicPad struct {
	name    string
	events  string // the kernel's debug file of its reports
	hidraw  string // where it's asked; "": a stand-in, which isn't
	mice    chan<- mouseEv
	reading bool // under magicPads' lock
}

// magicPad is d as a Magic Trackpad whose fingers can be had: the one
// charged by Lightning or by USB-C, over Bluetooth. nil if it isn't one,
// or the kernel's files for it aren't there.
func (d inputDev) magicPad(mice chan<- mouseEv) *magicPad {
	if d.id != "0005:004c:0265" && d.id != "0005:004c:0324" {
		return nil
	}
	// The HID device is the one the input device is under:
	// …/hci0:1/0005:004C:0324.0005/input/input8.
	dir, _, ok := strings.Cut(d.sysfs, "/input/")
	if !ok {
		return nil
	}
	hid := filepath.Base(dir)
	t := &magicPad{name: d.name, events: filepath.Join(hidDebugDir, hid, "events"), mice: mice}
	if _, err := os.Stat(t.events); err != nil {
		log.Printf("trackpad %s: a plain mouse: %v", d.name, err)
		return nil
	}
	if raws, _ := filepath.Glob("/sys/bus/hid/devices/" + hid + "/hidraw/hidraw*"); len(raws) > 0 {
		t.hidraw = "/dev/" + filepath.Base(raws[0])
	} else if os.Getenv("HELLOBRO_HID_DEBUG") == "" {
		log.Printf("trackpad %s: a plain mouse: no hidraw device for %s", d.name, hid)
		return nil
	}
	return t
}

// come is the trackpad connected: its fingers asked for, if they're
// wanted.
func (t *magicPad) come() {
	magicPads.Lock()
	defer magicPads.Unlock()
	magicPads.pads = append(magicPads.pads, t)
	if !magicPads.off {
		t.start()
	}
}

// gone is the trackpad gone: the reader has found out by itself.
func (t *magicPad) gone() {
	magicPads.Lock()
	defer magicPads.Unlock()
	for i, o := range magicPads.pads {
		if o == t {
			magicPads.pads = append(magicPads.pads[:i], magicPads.pads[i+1:]...)
			break
		}
	}
}

// start asks for the fingers and has them read, if they aren't yet.
// With magicPads locked.
func (t *magicPad) start() {
	if t.reading { // it hasn't seen yet that they weren't wanted: only ask again
		go t.mode(true)
		return
	}
	t.reading = true
	go t.read()
}

// mode asks the trackpad for its fingers, as hid-magicmouse does, or to
// be a mouse again. Just connected it may not take it yet: a few times.
func (t *magicPad) mode(fingers bool) error {
	if t.hidraw == "" {
		return nil
	}
	b := []byte{0xF1, 0x02, 0x00}
	if fingers {
		b[2] = 0x01
	}
	var err error
	for try := 0; try < 4; try++ {
		if try > 0 {
			time.Sleep(500 * time.Millisecond)
		}
		if err = hidFeature(t.hidraw, b); err == nil || errors.Is(err, os.ErrNotExist) {
			break
		}
	}
	if err != nil {
		log.Printf("trackpad %s: asking for its fingers (%v): %v", t.name, fingers, err)
	}
	return err
}

// hidFeature sends a feature report by a hidraw device.
func hidFeature(path string, b []byte) error {
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		return err
	}
	defer f.Close()
	req := uintptr(0xC0000000) | uintptr(len(b))<<16 | 'H'<<8 | 0x06 // HIDIOCSFEATURE(len)
	if _, _, e := syscall.Syscall(syscall.SYS_IOCTL, f.Fd(), req, uintptr(unsafe.Pointer(&b[0]))); e != 0 {
		return e
	}
	return nil
}

// read asks for the fingers and makes the mouse's reports of them, till
// the trackpad goes or they aren't wanted.
func (t *magicPad) read() {
	var s padState
	done := func() bool { // they aren't wanted any more
		magicPads.Lock()
		defer magicPads.Unlock()
		if magicPads.off {
			t.reading = false
		}
		return magicPads.off
	}
	defer func() {
		magicPads.Lock()
		t.reading = false
		magicPads.Unlock()
		if s.rolling {
			t.mice <- mouseEv{roll: rollEnd, at: time.Now()}
		}
		if s.click { // it won't come up now
			t.mice <- mouseEv{buttons: []mouseButton{{0, false}}, at: time.Now()}
		}
	}()
	f, err := os.Open(t.events) // before asking: what it sends then is all there
	if err != nil {
		log.Printf("trackpad %s: a plain mouse: %v", t.name, err)
		return
	}
	defer f.Close()
	if t.mode(true) != nil {
		return
	}
	log.Printf("trackpad %s: its fingers asked for", t.name)
	asked, asks := time.Now(), 0
	// The kernel copies all it has, whatever we ask for: its buffer is
	// 512 bytes.
	buf := make([]byte, 4096)
	var line []byte
	for {
		n, err := f.Read(buf)
		if done() {
			return
		}
		for _, c := range buf[:n] {
			if c != '\n' {
				if len(line) < 1024 {
					line = append(line, c)
				}
				continue
			}
			b := padReport(string(line))
			line = line[:0]
			switch {
			case len(b) == 0:
			case b[0] == padMouseID && time.Since(asked) > 2*time.Second:
				// A mouse still, or again: asked once more, a few times.
				if asks++; asks > 5 {
					log.Printf("trackpad %s: a plain mouse: it doesn't send its fingers", t.name)
					return
				}
				asked = time.Now()
				go t.mode(true)
			case b[0] == padReportID:
				asks = 0
				for _, m := range s.report(b, time.Now()) {
					t.mice <- m
				}
			}
		}
		if err != nil {
			if err != io.EOF {
				log.Printf("trackpad %s: %v", t.name, err) // gone: its mouse says so
			}
			return
		}
		// The kernel wakes us for each byte it writes: a moment, and a
		// report is all there. Its buffer holds four of them.
		time.Sleep(4 * time.Millisecond)
	}
}

// padReport is the report in a line of the debug file, "report (size 22)
// (numbered) =  31 b0 fa …"; nil if it's another line (the kernel's
// reading of a report it knows), or not all of one: what we were late
// for is written over.
func padReport(line string) []byte {
	rest, ok := strings.CutPrefix(line, "report (size ")
	if !ok {
		return nil
	}
	num, rest, ok := strings.Cut(rest, ")")
	size, err := strconv.Atoi(num)
	_, hex, ok2 := strings.Cut(rest, "= ")
	if !ok || !ok2 || err != nil {
		return nil
	}
	fs := strings.Fields(hex)
	if len(fs) != size {
		return nil
	}
	b := make([]byte, size)
	for i, f := range fs {
		v, err := strconv.ParseUint(f, 16, 8)
		if err != nil || len(f) != 2 {
			return nil
		}
		b[i] = byte(v)
	}
	return b
}

// padState is the fingers on the trackpad, and what they're doing.
type padState struct {
	fingers map[int]image.Point // those down, by the trackpad's number: where each is, the tremble taken off
	click   bool                // it's pressed down
	fx, fy  float64             // what of a move was less than a count
	n       int                 // two or more together, not clicked: how many,
	since   time.Time           // and since when
	sx, sy  float64             // how far they've gone
	swiped  bool                // they've swiped, or scrolled: nothing more till all lift
	rolling bool                // two are scrolling
	rx, ry  float64             // what of that was less than a unit
}

// report takes a report of the fingers: four bytes (the click in the
// second), then nine a finger, as hid-magicmouse reads them. It gives
// the mouse's reports that makes: the pointer moved by one finger (or,
// clicked, by the one that moves: a thumb may hold it down), the
// button, two fingers' scroll, a swipe.
func (s *padState) report(b []byte, at time.Time) []mouseEv {
	if len(b) < 4 || b[0] != padReportID || (len(b)-4)%9 != 0 {
		return nil
	}
	if s.fingers == nil {
		s.fingers = map[int]image.Point{}
	}
	seen := map[int]bool{}
	var sum, most image.Point
	common := 0
	for i := 4; i < len(b); i += 9 {
		t := b[i : i+9]
		if t[3]&0xC0 != 0x80 { // coming, going, or a palm
			continue
		}
		// 13 bits each, signed; y grows upwards there.
		x := int(int16((uint16(t[1])<<8|uint16(t[0]))<<3) >> 3)
		y := -int(int16((uint16(t[1])>>5|uint16(t[2])<<3|uint16(t[3])<<11)<<3) >> 3)
		id := int(t[8] & 0xf)
		seen[id] = true
		was, ok := s.fingers[id]
		if !ok {
			s.fingers[id] = image.Pt(x, y)
			continue
		}
		d := image.Pt(slack(x-was.X), slack(y-was.Y))
		s.fingers[id] = was.Add(d)
		sum = sum.Add(d)
		common++
		if Abs(d.X)+Abs(d.Y) > Abs(most.X)+Abs(most.Y) {
			most = d
		}
	}
	for id := range s.fingers {
		if !seen[id] {
			delete(s.fingers, id)
		}
	}
	n := len(s.fingers)
	click := b[1]&1 != 0
	m := mouseEv{at: at}
	if click != s.click {
		s.click = click
		m.buttons = []mouseButton{{0, click}}
	}
	var first, out []mouseEv
	if s.rolling && (n != 2 || click) { // done: before the button, if that's what ended it
		s.rolling, s.swiped = false, true
		first = append(first, mouseEv{roll: rollEnd, at: at})
	}
	switch {
	case n == 0:
		s.n, s.swiped = 0, false
	case click || n == 1:
		s.n = 0
		if !click && s.swiped { // the last of a swipe's fingers, lifting
			break
		}
		s.fx += float64(most.X) * padCounts
		s.fy += float64(most.Y) * padCounts
		m.dx, m.dy = int32(s.fx), int32(s.fy)
		s.fx, s.fy = s.fx-float64(m.dx), s.fy-float64(m.dy)
	case s.rolling:
		if common > 0 {
			s.rx += float64(sum.X) / float64(common)
			s.ry += float64(sum.Y) / float64(common)
		}
		if dx, dy := int32(s.rx), int32(s.ry); dx != 0 || dy != 0 {
			s.rx, s.ry = s.rx-float64(dx), s.ry-float64(dy)
			out = append(out, mouseEv{roll: rollMove, dx: dx, dy: dy, at: at})
		}
	default:
		if n != s.n {
			s.n, s.sx, s.sy, s.since = n, 0, 0, at
		}
		if common > 0 {
			s.sx += float64(sum.X) / float64(common)
			s.sy += float64(sum.Y) / float64(common)
		}
		if s.swiped {
			break
		}
		ax, ay := s.sx, s.sy
		if ax < 0 {
			ax = -ax
		}
		if ay < 0 {
			ay = -ay
		}
		var dir image.Point
		switch {
		case n == 2: // they scroll, whichever way they go; never a swipe
			if max(ax, ay) >= padRoll && at.Sub(s.since) >= padRollWait {
				s.rolling, s.rx, s.ry = true, 0, 0
				out = append(out, mouseEv{roll: rollStart, at: at}, mouseEv{roll: rollMove, dx: int32(s.sx), dy: int32(s.sy), at: at})
			}
			return append(first, emit(out, m)...)
		case ax >= padSwipe && ax >= 2*ay:
			dir.X = sign(s.sx)
		case ay >= padSwipe && ay >= 2*ax:
			dir.Y = sign(s.sy)
		default:
			return append(first, emit(out, m)...)
		}
		s.swiped = true
		out = append(out, mouseEv{fingers: n, dir: dir, at: at})
	}
	return append(first, emit(out, m)...)
}

// emit adds m to out if it says anything.
func emit(out []mouseEv, m mouseEv) []mouseEv {
	if m.dx != 0 || m.dy != 0 || len(m.buttons) > 0 {
		out = append([]mouseEv{m}, out...)
	}
	return out
}

// slack is d less the tremble: a finger has to go padSlack before it
// moves anything, and what follows it stays that far behind.
func slack(d int) int {
	switch {
	case d > padSlack:
		return d - padSlack
	case d < -padSlack:
		return d + padSlack
	}
	return 0
}

func sign(v float64) int {
	if v < 0 {
		return -1
	}
	return 1
}
