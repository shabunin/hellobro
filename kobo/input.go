package kobo

// evdev plumbing: device discovery, touch contacts, keyboards.

import (
	"bufio"
	"encoding/binary"
	"fmt"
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

// linux/input-event-codes.h
const (
	evSyn = 0x00
	evKey = 0x01
	evRel = 0x02
	evAbs = 0x03

	synReport  = 0x00
	synDropped = 0x03

	btnTouch      = 0x14a
	btnToolRubber = 0x141
	btnStylus     = 0x14b // the pen's buttons
	btnStylus2    = 0x14c
	keyPower      = 116
	btnMouse      = 0x110 // a mouse's buttons: left, right, middle, and five more
	btnMouseLast  = 0x117

	relX = 0x00
	relY = 0x01

	absX            = 0x00
	absY            = 0x01
	absMTSlot       = 0x2f
	absMTPositionX  = 0x35
	absMTPositionY  = 0x36
	absMTToolType   = 0x37
	absMTTrackingID = 0x39
	absMTPressure   = 0x3a

	mtToolPen = 1 // on the Elipsa's Elan panel: 0 finger, 1 pen

	eviocgrab = 0x40044590 // _IOW('E', 0x90, int)
)

var inputDir = EnvOr("HELLOBRO_INPUT_DIR", "/dev/input") // overridable for testing

type inputDev struct {
	name, handler             string
	id                        string // "0005:004c:0324": the bus, who made it, which of theirs
	sysfs                     string // where it is under /sys
	keyBits, absBits, relBits []string
}

func (d inputDev) path() string { return filepath.Join(inputDir, d.handler) }

func (d inputDev) isKeyboard() bool {
	return hasBit(d.keyBits, KeyA) && hasBit(d.keyBits, KeyZ) && hasBit(d.keyBits, KeySpace)
}

func (d inputDev) isTouch() bool { return hasBit(d.absBits, absMTPositionX) }

// isMouse: it moves a pointer (a mouse, a trackpad as a mouse) and has
// the button.
func (d inputDev) isMouse() bool {
	return hasBit(d.relBits, relX) && hasBit(d.relBits, relY) && hasBit(d.keyBits, btnMouse)
}

// hasMediaKeys: e.g. Bluetooth headphones' play/pause buttons (AVRCP).
func (d inputDev) hasMediaKeys() bool {
	return hasBit(d.keyBits, KeyPlayPause) || hasBit(d.keyBits, KeyPlayCD)
}

// role is a short label for the device list.
func (d inputDev) role() string {
	switch {
	case d.isTouch():
		return "touch + pen"
	case d.isKeyboard() && d.isMouse():
		return "keyboard + mouse"
	case d.isKeyboard():
		return "keyboard"
	case d.isMouse():
		return "mouse"
	case d.hasMediaKeys():
		return "media buttons"
	case strings.Contains(strings.ToLower(d.name), "accel"):
		return "tilt sensor"
	case hasBit(d.keyBits, keyPower):
		return "buttons"
	}
	return ""
}

// inputDevices parses /proc/bus/input/devices, keeping devices with an event handler.
func inputDevices() []inputDev {
	f, err := os.Open(EnvOr("HELLOBRO_DEVICES", "/proc/bus/input/devices"))
	if err != nil {
		log.Printf("input devices: %v", err)
		return nil
	}
	defer f.Close()

	var devs []inputDev
	var d inputDev
	flush := func() {
		if d.handler != "" {
			devs = append(devs, d)
		}
		d = inputDev{}
	}
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := sc.Text()
		switch {
		case line == "":
			flush()
		case strings.HasPrefix(line, "I: "):
			var bus, vendor, product string
			for _, f := range strings.Fields(line[3:]) {
				switch k, v, _ := strings.Cut(f, "="); k {
				case "Bus":
					bus = v
				case "Vendor":
					vendor = v
				case "Product":
					product = v
				}
			}
			d.id = strings.ToLower(bus + ":" + vendor + ":" + product)
		case strings.HasPrefix(line, "S: Sysfs="):
			d.sysfs = strings.TrimPrefix(line, "S: Sysfs=")
		case strings.HasPrefix(line, "N: Name="):
			d.name = strings.Trim(strings.TrimPrefix(line, "N: Name="), `"`)
		case strings.HasPrefix(line, "H: Handlers="):
			for _, h := range strings.Fields(strings.TrimPrefix(line, "H: Handlers=")) {
				if strings.HasPrefix(h, "event") {
					d.handler = h
				}
			}
		case strings.HasPrefix(line, "B: KEY="):
			d.keyBits = strings.Fields(strings.TrimPrefix(line, "B: KEY="))
		case strings.HasPrefix(line, "B: ABS="):
			d.absBits = strings.Fields(strings.TrimPrefix(line, "B: ABS="))
		case strings.HasPrefix(line, "B: REL="):
			d.relBits = strings.Fields(strings.TrimPrefix(line, "B: REL="))
		}
	}
	flush()
	return devs
}

// hasBit checks a /proc/bus/input/devices bitmask: hex words of
// unsigned-long size, most significant first.
func hasBit(words []string, bit int) bool {
	const wordBits = strconv.IntSize
	idx := len(words) - 1 - bit/wordBits
	if idx < 0 {
		return false
	}
	w, err := strconv.ParseUint(words[idx], 16, 64)
	return err == nil && w&(1<<(bit%wordBits)) != 0
}

// --- touch ---

const (
	TouchDown = iota
	TouchMove
	TouchUp
	TouchHover // pen in range but not touching
)

// TouchEv is one change of one contact (finger or pen).
type TouchEv struct {
	Kind     int
	slot     int32
	x, y     int32 // raw panel units
	Pen      bool
	Pressure int32
	Button   PenButton // a button on the pen held (or its eraser end down)
	At       time.Time
}

// PenButton is which of the pen's buttons is held: the first, the
// second (BTN_STYLUS, BTN_STYLUS2), or its eraser end (BTN_TOOL_RUBBER).
type PenButton uint8

const (
	PenNoButton PenButton = iota
	PenButton1
	PenButton2
	PenRubber
)

// penButtons are the pen's buttons held, as a bit each.
type penButtons uint8

func (b penButtons) set(code uint16, down bool) penButtons {
	bit := penButtons(0)
	switch code {
	case btnStylus:
		bit = 1 << PenButton1
	case btnStylus2:
		bit = 1 << PenButton2
	case btnToolRubber:
		bit = 1 << PenRubber
	}
	if down {
		return b | bit
	}
	return b &^ bit
}

// held is the one that counts, if more are held: the eraser end, then
// the second, then the first.
func (b penButtons) held() PenButton {
	for _, k := range []PenButton{PenRubber, PenButton2, PenButton1} {
		if b&(1<<k) != 0 {
			return k
		}
	}
	return PenNoButton
}

type absRange struct{ min, max int32 }

type touchDevice struct {
	f              *os.File
	name           string
	rx, ry, rpress absRange
}

// openTouch grabs the touch panel and asks it for its coordinate ranges.
func openTouch(d inputDev) (*touchDevice, error) {
	f, err := openGrabbed(d.path())
	if err != nil {
		return nil, err
	}
	t := &touchDevice{f: f, name: d.name}
	t.rx = absInfo(f, absMTPositionX)
	t.ry = absInfo(f, absMTPositionY)
	t.rpress = absInfo(f, absMTPressure)
	log.Printf("touch %q: x %d..%d, y %d..%d, pressure %d..%d",
		d.name, t.rx.min, t.rx.max, t.ry.min, t.ry.max, t.rpress.min, t.rpress.max)
	return t, nil
}

// absInfo wraps EVIOCGABS. A zero range means the query failed.
func absInfo(f *os.File, code int) absRange {
	info, err := absQuery(f, code)
	if err != nil {
		log.Printf("EVIOCGABS %#x: %v", code, err)
		return absRange{}
	}
	return absRange{info[1], info[2]}
}

// absQuery is EVIOCGABS: value, minimum, maximum, fuzz, flat, resolution.
func absQuery(f *os.File, code int) ([6]int32, error) {
	var info [6]int32
	req := uintptr(2<<30|'E'<<8) | unsafe.Sizeof(info)<<16 | uintptr(0x40+code) // _IOR('E', 0x40+abs, struct input_absinfo)
	if _, _, errno := syscall.Syscall(syscall.SYS_IOCTL, f.Fd(), req, uintptr(unsafe.Pointer(&info))); errno != 0 {
		return info, errno
	}
	return info, nil
}

// mtSlots is EVIOCGMTSLOTS: code's value in each of n slots.
func mtSlots(f *os.File, code, n int) ([]int32, error) {
	buf := make([]int32, n+1)
	buf[0] = int32(code)
	req := uintptr(2<<30|'E'<<8|0x0a) | uintptr(len(buf)*4)<<16 // _IOC(_IOC_READ, 'E', 0x0a, len)
	if _, _, errno := syscall.Syscall(syscall.SYS_IOCTL, f.Fd(), req, uintptr(unsafe.Pointer(&buf[0]))); errno != 0 {
		return nil, errno
	}
	return buf[1:], nil
}

// keysDown is EVIOCGKEY: which keys (here, the pen's buttons) are held.
func keysDown(f *os.File) ([0x300 / 8]byte, error) {
	var bits [0x300 / 8]byte
	req := uintptr(2<<30|'E'<<8|0x18) | unsafe.Sizeof(bits)<<16 // _IOC(_IOC_READ, 'E', 0x18, len)
	if _, _, errno := syscall.Syscall(syscall.SYS_IOCTL, f.Fd(), req, uintptr(unsafe.Pointer(&bits))); errno != 0 {
		return bits, errno
	}
	return bits, nil
}

// resync reads the contacts as the kernel has them, after events were
// lost: a lift among them would have left a finger down for good. It
// gives the slot now current, and the pen's buttons held. If the
// panel can't say, every contact is taken as lifted.
func (t *touchDevice) resync(slots map[int32]*contact, cur int32, buttons penButtons) (int32, penButtons) {
	lift := func(err error) (int32, penButtons) {
		log.Printf("touch: resync: %v: all lifted", err)
		for _, c := range slots {
			c.id, c.pressure = -1, 0
		}
		return cur, 0
	}
	info, err := absQuery(t.f, absMTSlot)
	if err != nil {
		return lift(err)
	}
	n := int(info[2]) + 1
	if n <= 0 || n > 64 {
		return lift(fmt.Errorf("%d slots", n))
	}
	vals := map[int][]int32{}
	for _, code := range []int{absMTTrackingID, absMTPositionX, absMTPositionY, absMTToolType, absMTPressure} {
		if vals[code], err = mtSlots(t.f, code, n); err != nil {
			return lift(err)
		}
	}
	for c := range slots { // ones the panel hasn't are gone
		if c < 0 || int(c) >= n {
			slots[c].id = -1
		}
	}
	for i := range n {
		c, ok := slots[int32(i)]
		if !ok {
			if vals[absMTTrackingID][i] < 0 {
				continue
			}
			c = &contact{}
			slots[int32(i)] = c
		}
		c.id, c.x, c.y = vals[absMTTrackingID][i], vals[absMTPositionX][i], vals[absMTPositionY][i]
		c.tool, c.pressure = vals[absMTToolType][i], vals[absMTPressure][i]
	}
	if keys, err := keysDown(t.f); err == nil {
		held := func(k uint16) bool { return keys[k/8]&(1<<(k%8)) != 0 }
		buttons = 0
		for _, k := range []uint16{btnStylus, btnStylus2, btnToolRubber} {
			buttons = buttons.set(k, held(k))
		}
	}
	return info[0], buttons
}

type contact struct {
	id       int32 // tracking ID, -1 = no contact
	x, y     int32
	tool     int32
	pressure int32
}

// down reports whether the contact is really touching: a pen with zero
// pressure is only hovering (KOReader drops those too).
func (c *contact) down() bool { return c.id >= 0 && !(c.tool == mtToolPen && c.pressure == 0) }

// run turns the multitouch slot protocol into per-contact down/move/up
// (plus hover for the pen).
func (t *touchDevice) run(out chan<- TouchEv) {
	defer t.f.Close()
	slots := map[int32]*contact{}
	slot := func(n int32) *contact {
		c, ok := slots[n]
		if !ok {
			c = &contact{id: -1}
			slots[n] = c
		}
		return c
	}
	prev := map[int32]contact{} // slot states as of the previous frame
	cur := int32(0)
	dropping, drops := false, 0
	var buttons penButtons
	seen := map[[2]uint16]bool{} // for the log: what the panel sends, each kind once (a pen, its buttons)

	err := readEvents(t.f, func(typ, code uint16, val int32) {
		if dropping { // the kernel's buffer overflowed: skip to the next complete frame
			if typ != evSyn || code != synReport {
				return
			}
			dropping = false // and take the contacts from the kernel: the frame is as they are
			cur, buttons = t.resync(slots, cur, buttons)
		}
		if k := [2]uint16{typ, code}; typ != evSyn && !seen[k] {
			seen[k] = true
			log.Printf("touch: first type %d code %#x (%d)", typ, code, val)
		}
		switch {
		case typ == evKey:
			if code == btnStylus || code == btnStylus2 || code == btnToolRubber {
				buttons = buttons.set(code, val != 0)
				if val == 1 {
					log.Printf("touch: pen button %#x down", code) // which is which, for the settings
				}
			}
		case typ == evAbs && code == absMTSlot:
			cur = val
		case typ == evAbs && code == absMTTrackingID:
			slot(cur).id = val
		case typ == evAbs && code == absMTToolType:
			if k := [2]uint16{0xffff, uint16(val)}; !seen[k] { // each tool once
				seen[k] = true
				log.Printf("touch: tool type %d", val)
			}
			slot(cur).tool = val
		case typ == evAbs && code == absMTPressure:
			slot(cur).pressure = val
		case typ == evAbs && (code == absMTPositionX || code == absX):
			slot(cur).x = val
		case typ == evAbs && (code == absMTPositionY || code == absY):
			slot(cur).y = val
		case typ == evSyn && code == synDropped:
			dropping = true
			if drops++; drops <= 10 || drops%100 == 0 {
				log.Printf("touch: SYN_DROPPED #%d, events were lost", drops)
			}
		case typ == evSyn && code == synReport:
			now := time.Now()
			for n, c := range slots {
				p, seen := prev[n]
				if !seen {
					p = contact{id: -1}
				}
				moved := c.x != p.x || c.y != p.y
				kind := -1
				switch {
				case c.down() && !p.down():
					kind = TouchDown
				case c.down() && (moved || c.pressure != p.pressure):
					kind = TouchMove
				case !c.down() && p.down():
					kind = TouchUp
				case c.id >= 0 && c.tool == mtToolPen && moved:
					kind = TouchHover
				}
				if kind >= 0 {
					pen := c.tool == mtToolPen || (kind == TouchUp && p.tool == mtToolPen)
					b := PenNoButton
					if pen {
						b = buttons.held()
					}
					out <- TouchEv{Kind: kind, slot: n, x: c.x, y: c.y, Pen: pen, Pressure: c.pressure, Button: b, At: now}
				}
				prev[n] = *c
			}
		}
	})
	log.Printf("touch closed: %v", err)
}

// --- keyboards ---

// KeyMsg is what keyboard goroutines send to the UI loop: a key event,
// or a keyboard connecting or going away.
type KeyMsg struct {
	Code      uint16
	Value     int32 // 1 press, 0 release, 2 autorepeat
	Connected string
	Gone      string
	Dev       string // the keyboard (or headphones' buttons) it's from
	button    bool   // from the device's own buttons (power, sleep cover), not a keyboard
	ungrabbed bool   // the buttons are someone else's: we won't see the power button
	at        time.Time
}

// watchKeyboards polls for keyboards and mice and starts a reader for
// each new one. Bluetooth ones appear as ordinary input devices once
// paired. One reader a device: a keyboard with a trackpad in it is both.
func watchKeyboards(out chan<- KeyMsg, mice chan<- mouseEv) {
	var mu sync.Mutex
	open := map[string]bool{}
	for {
		for _, d := range inputDevices() {
			kbd, mouse := d.isKeyboard(), d.isMouse()
			if !kbd && !mouse && !d.hasMediaKeys() {
				continue
			}
			path := d.path()
			mu.Lock()
			isOpen := open[path]
			open[path] = true
			mu.Unlock()
			if isOpen {
				continue
			}
			go func(name string) {
				f, err := openGrabbed(path)
				defer func() {
					mu.Lock()
					delete(open, path)
					mu.Unlock()
					if err != nil { // it never came: its node isn't made yet, say
						return
					}
					if kbd {
						out <- KeyMsg{Gone: name}
					}
					if mouse {
						mice <- mouseEv{gone: name}
					}
				}()
				if err != nil {
					log.Printf("open %s %s: %v", d.role(), path, err)
					return
				}
				defer f.Close()
				if kbd {
					out <- KeyMsg{Connected: name}
				}
				if mouse {
					mice <- mouseEv{connected: name}
					if t := d.magicPad(mice); t != nil { // its fingers too, while it's here
						t.come()
						defer t.gone()
					}
				}
				if !kbd && !mouse {
					log.Printf("media buttons: %s", name)
				}
				var m mouseEv // this report's, so far
				err = readEvents(f, func(typ, code uint16, val int32) {
					switch {
					case typ == evKey && code >= btnMouse && code <= btnMouseLast:
						if mouse && val != 2 {
							m.buttons = append(m.buttons, mouseButton{int(code - btnMouse), val != 0})
						}
					case typ == evKey:
						out <- KeyMsg{Code: code, Value: val, Dev: name, at: time.Now()}
					case typ == evRel && mouse:
						switch code {
						case relX:
							m.dx += val
						case relY:
							m.dy += val
						}
					case typ == evSyn && code == synReport && mouse:
						if m.dx != 0 || m.dy != 0 || len(m.buttons) > 0 {
							m.at = time.Now()
							mice <- m
						}
						m = mouseEv{}
					}
				})
				log.Printf("%s %s: %v", d.role(), path, err)
				err = nil // it was there
			}(d.name)
		}
		time.Sleep(2 * time.Second)
	}
}

// watchButtons forwards the power button and sleep cover. Grabbing them
// also keeps Nickel from finding a queued power press when it wakes up.
func watchButtons(d inputDev, out chan<- KeyMsg) {
	f, err := os.Open(d.path())
	if err != nil {
		log.Printf("open buttons %s: %v", d.path(), err)
		if !watchPowerGPIO(out) {
			out <- KeyMsg{button: true, ungrabbed: true}
		}
		return
	}
	defer f.Close()
	if err := grab(f); err != nil {
		// Someone (Nickel) holds them, so their events never reach us.
		log.Printf("EVIOCGRAB %s: %v: the power button is Nickel's", d.path(), err)
		if !watchPowerGPIO(out) {
			out <- KeyMsg{button: true, ungrabbed: true}
		}
		return
	}
	err = readEvents(f, func(typ, code uint16, val int32) {
		if typ == evKey {
			out <- KeyMsg{Code: code, Value: val, button: true}
		}
	})
	log.Printf("buttons %s: %v", d.path(), err)
}

// --- evdev helpers ---

// openGrabbed opens an evdev device and grabs it, so Nickel doesn't react
// to our input. The grab is released when the fd closes, even if we crash.
func openGrabbed(path string) (*os.File, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	if err := grab(f); err != nil {
		log.Printf("EVIOCGRAB %s: %v (Nickel will see this input too)", path, err)
	}
	return f, nil
}

func grab(f *os.File) error {
	if _, _, errno := syscall.Syscall(syscall.SYS_IOCTL, f.Fd(), eviocgrab, 1); errno != 0 {
		return errno
	}
	return nil
}

// readEvents calls fn for every event until the device closes.
// It returns nil on a clean EOF.
func readEvents(f *os.File, fn func(typ, code uint16, val int32)) error {
	// struct input_event on 32-bit ARM: timeval (8) + type (2) + code (2) + value (4).
	var buf [16]byte
	for {
		if _, err := io.ReadFull(f, buf[:]); err != nil {
			if err == io.EOF {
				return nil
			}
			return err
		}
		fn(binary.LittleEndian.Uint16(buf[8:]),
			binary.LittleEndian.Uint16(buf[10:]),
			int32(binary.LittleEndian.Uint32(buf[12:])))
	}
}

// EnvOr is the environment variable key, or def if it's unset.
func EnvOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}
