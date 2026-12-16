package deskflow

// A key comes as what it means there (an X keysym's number, or the
// letter itself) and as the key it is on that computer. What it means is
// best for the keys that always mean the same (Enter, the arrows, the
// modifiers: a Caps Lock made Escape there is one here). A letter is the
// key's own business: hellobro has its own layouts, so the key is wanted,
// and that's numbered as the computer's system does. It doesn't say which
// system that is, but the keys we know both ways of tell.

const (
	keyTab   = 15
	keyShift = 42
)

// named are the keys known by what they mean, less 0xEF00.
var named = map[uint16]uint16{
	0x08: 14, 0x09: 15, 0x0d: 28, 0x1b: 1, 0x20: 127, 0xff: 111, // Backspace, Tab, Enter, Esc, Compose, Delete
	0x13: 119, 0x14: 70, 0x7f: 69, 0xe5: 58, // Pause, Scroll Lock, Num Lock, Caps Lock
	0x50: 102, 0x51: 105, 0x52: 103, 0x53: 106, 0x54: 108, 0x55: 104, 0x56: 109, 0x57: 107, // Home, the arrows, PgUp, PgDn, End
	0x61: 99, 0x63: 110, 0x67: 127, // Print, Insert, Menu
	0xe1: keyShift, 0xe2: 54, 0xe3: 29, 0xe4: 97, 0xe9: 56, 0xea: 100, 0x7e: 100, // Shift, Ctrl, Alt, AltGr
	0xe7: 125, 0xe8: 126, 0xeb: 125, 0xec: 126, // Meta and Super, one key here
	// The keypad's: hellobro has no such keys, so the ones that say the same.
	0x80: 57, 0x89: 15, 0x8d: 28, 0x95: 102, 0x96: 105, 0x97: 103, 0x98: 106, 0x99: 108, 0x9a: 104, 0x9b: 109, 0x9c: 107, 0x9e: 110, 0x9f: 111,
	0xb0: 11, 0xb1: 2, 0xb2: 3, 0xb3: 4, 0xb4: 5, 0xb5: 6, 0xb6: 7, 0xb7: 8, 0xb8: 9, 0xb9: 10,
	0xac: 51, 0xad: 12, 0xae: 52, 0xaf: 53, 0xbd: 13,
}

// letters are the keys of a US keyboard, by what's on them.
var letters = map[uint16]uint16{' ': 57}

func init() {
	for i := range uint16(10) { // F1 to F10, then F11 and F12 apart
		named[0xbe+i] = 59 + i
	}
	named[0xc8], named[0xc9] = 87, 88
	for _, r := range []struct {
		first          uint16
		plain, shifted string
	}{
		{2, "1234567890-=", "!@#$%^&*()_+"},
		{16, "qwertyuiop[]", "QWERTYUIOP{}"},
		{30, "asdfghjkl;'`", `ASDFGHJKL:"~`},
		{43, `\zxcvbnm,./`, "|ZXCVBNM<>?"},
	} {
		for i := range r.plain {
			letters[uint16(r.plain[i])] = r.first + uint16(i)
			letters[uint16(r.shifted[i])] = r.first + uint16(i)
		}
	}
}

func modifier(k uint16) bool {
	switch k {
	case keyShift, 54, 29, 97, 56, 100, 125, 126, 58:
		return true
	}
	return false
}

// keyMap makes a server's keys evdev's codes.
type keyMap struct {
	x11, scan int // the keys seen that were numbered as X does (evdev's and 8), or as a PC's scan codes (evdev's, mostly: Windows)
}

// code is the key that means id there, numbered button; 0 if there's
// none here.
func (m *keyMap) code(id, button uint16) uint16 {
	if id == 0xEE20 { // Shift+Tab has a meaning of its own
		return keyTab
	}
	known := uint16(0)
	if id>>8 == 0xEF {
		known = named[id&0xff]
	} else {
		known = letters[id]
	}
	if known != 0 {
		switch button {
		case known + 8:
			m.x11++
		case known:
			m.scan++
		}
		if id>>8 == 0xEF {
			return known
		}
	}
	switch {
	case m.scan > m.x11:
		return button & 0x7f
	case known != 0 && m.x11 == 0: // neither's numbers: a Mac's
		return known
	case button > 8:
		return button - 8
	}
	return known
}
