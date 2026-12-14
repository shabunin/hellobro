package main

import (
	"image"
	"image/draw"
	"image/png"
	"math/rand/v2"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/vt"

	"hellobro/kobo"
	"hellobro/wm"
)

// HELLOBRO_TERM_RAW=in.raw HELLOBRO_TERM_PNG=out.png go test -run TestRenderRecording
// draws a recorded terminal stream (harness/record.py makes one) the way
// the SSH tab would.
func TestRenderRecording(t *testing.T) {
	in, out := os.Getenv("HELLOBRO_TERM_RAW"), os.Getenv("HELLOBRO_TERM_PNG")
	if in == "" || out == "" {
		t.Skip("set HELLOBRO_TERM_RAW and HELLOBRO_TERM_PNG")
	}
	raw, err := os.ReadFile(in)
	if err != nil {
		t.Fatal(err)
	}
	a := &bro{App: &kobo.App{F: kobo.LoadFonts()}}
	a.tv.fontPx = termFontDefault
	a.C = kobo.Canvas{Gray: image.NewGray(image.Rect(0, 0, 1872, 1404))}
	a.C.Fill(a.C.Bounds(), kobo.White)
	tr := testTerm(a)
	tr.pane.p = kobo.NewPanel(a.F, "Terminal", image.Rect(16, 160, 1856, 1342), "") // where landscape puts it
	a.paneGeometry(tr)
	v := &tr.pane
	tr.emu = vt.NewSafeEmulator(v.cols, v.rows)
	tr.size = image.Pt(v.cols, v.rows)
	tr.emu.SetDefaultForegroundColor(image.Black.C)
	tr.emu.SetDefaultBackgroundColor(image.White.C)
	tr.state = termConnected
	go func() { // answers to the stream's queries
		buf := make([]byte, 4096)
		for {
			if _, err := tr.emu.Read(buf); err != nil {
				return
			}
		}
	}()
	// Like the network: random chunks, a redraw after each (HELLOBRO_TERM_CHUNK=max size).
	chunk, _ := strconv.Atoi(os.Getenv("HELLOBRO_TERM_CHUNK"))
	rng := rand.New(rand.NewPCG(1, 2))
	for len(raw) > 0 {
		n := len(raw)
		if chunk > 0 {
			n = min(n, 1+rng.IntN(chunk))
		}
		tr.emu.Write(raw[:n])
		raw = raw[n:]
		a.renderTerm(tr)
	}
	// What a full redraw would show, to compare with the incremental one.
	if p := os.Getenv("HELLOBRO_TERM_FULL_PNG"); p != "" {
		inc := image.NewGray(v.grid)
		draw.Draw(inc, v.grid, a.C.Gray, v.grid.Min, draw.Src)
		v.shown = nil
		a.renderTerm(tr)
		diff := 0
		for y := v.grid.Min.Y; y < v.grid.Max.Y; y++ {
			for x := v.grid.Min.X; x < v.grid.Max.X; x++ {
				if inc.GrayAt(x, y) != a.C.GrayAt(x, y) {
					diff++
				}
			}
		}
		t.Logf("incremental vs full redraw: %d pixels differ", diff)
		f, _ := os.Create(p)
		png.Encode(f, a.C.SubImage(v.grid))
		f.Close()
		draw.Draw(a.C.Gray, v.grid, inc, v.grid.Min, draw.Src)
	}
	t.Logf("%d×%d", v.cols, v.rows)
	for _, p := range []image.Point{{10, 5}, {20, 5}, {30, 6}} {
		if c := tr.emu.CellAt(p.X, p.Y); c != nil {
			t.Logf("cell %v %q fg %v bg %v → %+v", p, c.Content, c.Style.Fg, c.Style.Bg, func() (k cellKey) { k.set(c, false); return k }())
		}
	}
	f, err := os.Create(out)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	png.Encode(f, a.C.SubImage(v.grid))
}

// TestTermKeys: what a key sends, held down too (a held arrow once went
// out as a private-use rune).
func TestTermKeys(t *testing.T) {
	for _, c := range []struct {
		code uint16
		m    termMods
		want string
	}{
		{keyUp, termMods{}, "\x1b[A"},
		{keyDown, termMods{}, "\x1b[B"},
		{keyLeft, termMods{}, "\x1b[D"},
		{keyRight, termMods{}, "\x1b[C"},
		{keyPgUp, termMods{}, "\x1b[5~"},
		{kobo.KeyA, termMods{}, "a"},
		{kobo.KeyA, termMods{shift: true}, "A"},
		{kobo.KeyA, termMods{ctrl: true}, "\x01"},
		{kobo.KeyBackspace, termMods{}, "\x7f"},
	} {
		k, ok := termKeyEvent(c.code, c.m)
		if !ok {
			t.Errorf("%d: no key", c.code)
			continue
		}
		emu := vt.NewEmulator(80, 24)
		got := make(chan string)
		go func() {
			buf := make([]byte, 64)
			n, _ := emu.Read(buf)
			got <- string(buf[:n])
		}()
		emu.SendKey(k)
		if s := <-got; s != c.want {
			t.Errorf("%d %+v: %q, want %q", c.code, c.m, s, c.want)
		}
		emu.Close()
	}
}

// Modified arrows and F-keys go out as xterm says them: vt sends none.
func TestXtermKey(t *testing.T) {
	for _, c := range []struct {
		code uint16
		m    termMods
		want string
	}{
		{keyUp, termMods{ctrl: true}, "\x1b[1;5A"}, // tmux: prefix, then Ctrl+arrows resize panes
		{keyLeft, termMods{ctrl: true}, "\x1b[1;5D"},
		{keyRight, termMods{alt: true}, "\x1b[1;3C"},
		{keyDown, termMods{shift: true}, "\x1b[1;2B"},
		{keyEnd, termMods{shift: true, ctrl: true}, "\x1b[1;6F"},
		{keyPgDn, termMods{ctrl: true}, "\x1b[6;5~"},
		{111, termMods{shift: true}, "\x1b[3;2~"},
		{61, termMods{ctrl: true}, "\x1b[1;5R"},
		{63, termMods{alt: true}, "\x1b[15;3~"},
		{keyUp, termMods{}, ""}, // plain: vt's, cursor keys' mode and all
		{kobo.KeyA, termMods{ctrl: true}, ""},
	} {
		s, ok := xtermKey(c.code, c.m)
		if s != c.want || ok != (c.want != "") {
			t.Errorf("%d %+v: %q, want %q", c.code, c.m, s, c.want)
		}
	}
}

// Drawing only the touched rows ends where a full redraw would: through
// scrolls, clears, inserted and deleted lines and cells, the alternate
// screen, colors, wide characters and a cursor jumping about.
func TestRenderTouched(t *testing.T) {
	a := &bro{App: &kobo.App{F: kobo.LoadFonts()}}
	a.tv.fontPx = termFontDefault
	a.C = kobo.Canvas{Gray: image.NewGray(image.Rect(0, 0, 1000, 700))}
	a.C.Fill(a.C.Bounds(), kobo.White)
	tr := testTerm(a)
	tr.pane.p = kobo.NewPanel(a.F, "Terminal", image.Rect(10, 10, 990, 690), "")
	a.paneGeometry(tr)
	v := &tr.pane
	tr.emu = vt.NewSafeEmulator(v.cols, v.rows)
	tr.size = image.Pt(v.cols, v.rows)
	tr.state = termConnected
	go func() {
		buf := make([]byte, 4096)
		for {
			if _, err := tr.emu.Read(buf); err != nil {
				return
			}
		}
	}()
	rng := rand.New(rand.NewPCG(3, 4))
	var stream []byte
	add := func(s string) { stream = append(stream, s...) }
	for i := range 400 {
		switch rng.IntN(16) {
		case 0:
			add("\x1b[2J") // clear the screen
		case 1:
			add("\x1b[K") // the rest of the line
		case 2:
			add("\x1b[" + strconv.Itoa(1+rng.IntN(3)) + "L") // insert lines
		case 3:
			add("\x1b[" + strconv.Itoa(1+rng.IntN(3)) + "M") // delete lines
		case 4:
			add("\x1b[" + strconv.Itoa(1+rng.IntN(5)) + "P") // delete cells
		case 5:
			add("\x1b[" + strconv.Itoa(1+rng.IntN(5)) + "@") // insert cells
		case 6:
			add("\x1b[?1049h") // the alternate screen
		case 7:
			add("\x1b[?1049l")
		case 8:
			add("\x1b[" + strconv.Itoa(1+rng.IntN(v.rows)) + ";" + strconv.Itoa(1+rng.IntN(v.cols)) + "H") // the cursor, anywhere
		case 9:
			add("\x1b[7mreverse\x1b[0m \x1b[1mbold\x1b[0m \x1b[4munder\x1b[0m")
		case 10:
			add("\x1b[S\x1b[T") // scroll up, down
		case 11:
			add("\x1b[J") // to the end of the screen
		case 12:
			add("\x1b[?25l") // the cursor hidden
		case 13:
			add("\x1b[?25h")
		case 14:
			add("\x1b[" + strconv.Itoa(5+rng.IntN(5)) + ";" + strconv.Itoa(10+rng.IntN(5)) + "r\x1b[1;1H") // a scroll region
		default:
			add("line " + strconv.Itoa(i) + " 日本 ok\r\n")
		}
	}
	add("\x1b[r")
	for len(stream) > 0 {
		n := min(len(stream), 1+rng.IntN(40))
		tr.write(stream[:n])
		stream = stream[n:]
		a.renderTerm(tr)
		if tr.pane.fullAt.IsZero() {
			t.Fatal("no full compare at first")
		}
		// What a full compare would show now.
		inc := image.NewGray(v.grid)
		draw.Draw(inc, v.grid, a.C.Gray, v.grid.Min, draw.Src)
		shown := v.shown
		v.shown = nil
		a.renderTerm(tr)
		for y := v.grid.Min.Y; y < v.grid.Max.Y; y++ {
			for x := v.grid.Min.X; x < v.grid.Max.X; x++ {
				if inc.GrayAt(x, y) != a.C.GrayAt(x, y) {
					t.Fatalf("pixel %d,%d differs from a full redraw, with %d bytes to go", x, y, len(stream))
				}
			}
		}
		v.shown, v.fullAt = shown, time.Now() // as it was: the next round is incremental again
	}
}

// Letters typed along a line go on screen a cell each, the cursor not
// drawn till the keys rest: then nothing's drawn over a cell the panel
// is still at. An arrow's move, or one over text that's there, shows the
// cursor at once.
func TestTypedAlong(t *testing.T) {
	a := &bro{App: &kobo.App{F: kobo.LoadFonts()}}
	a.tv.fontPx = termFontDefault
	a.C = kobo.Canvas{Gray: image.NewGray(image.Rect(0, 0, 1000, 700))}
	a.C.Fill(a.C.Bounds(), kobo.White)
	tr := testTerm(a)
	tr.pane.p = kobo.NewPanel(a.F, "Terminal", image.Rect(10, 10, 990, 690), "")
	a.paneGeometry(tr)
	v := &tr.pane
	tr.emu = vt.NewSafeEmulator(v.cols, v.rows)
	tr.size = image.Pt(v.cols, v.rows)
	tr.state = termConnected
	go func() {
		buf := make([]byte, 4096)
		for {
			if _, err := tr.emu.Read(buf); err != nil {
				return
			}
		}
	}()
	f := a.face(tr)
	cell := func(x int) image.Rectangle {
		return image.Rect(v.grid.Min.X+x*f.cw, v.grid.Min.Y, v.grid.Min.X+(x+1)*f.cw, v.grid.Min.Y+f.ch)
	}
	cursor := func() int { // the column it's drawn in, -1: nowhere
		for x := range v.shown[0] {
			if v.shown[0][x].cursor {
				return x
			}
		}
		return -1
	}
	step := func(out string, typed bool) image.Rectangle {
		tr.typedAt = time.Time{}
		if typed {
			tr.typedAt = time.Now()
		}
		v.fastArea = image.Rectangle{}
		tr.write([]byte(out))
		a.renderTerm(tr)
		return v.fastArea
	}
	if step("$ ", false); cursor() != 2 {
		t.Fatalf("the prompt: the cursor at %d, want 2", cursor())
	}
	for i, c := range "ab c" {
		if got := step(string(c), true); cursor() != -1 || c != ' ' && got != cell(2+i) {
			t.Errorf("%q typed: the cursor at %d (want none yet), drawn fast %v (want its cell, %v)", c, cursor(), got, cell(2+i))
		}
	}
	// The keys at rest: the cursor, and nothing to clean up after it.
	v.curHold = time.Now().Add(-time.Millisecond)
	if got := step("", false); cursor() != 6 || !got.Empty() || !v.curHold.IsZero() {
		t.Errorf("at rest: the cursor at %d (want 6), drawn fast %v (want nothing to clean)", cursor(), got)
	}
	// Not typed along: at once.
	for _, c := range []struct {
		what, out string
		typed     bool
		at        int
	}{
		{"an arrow left", "\x1b[D", false, 5},
		{"l in vim, over a letter", "\x1b[C", true, 6},
		{"backspace", "\b \b", false, 5},
		{"a letter after a long while, an echo that's not the key's", "d", false, 6},
		{"a letter before others: the line's redrawn", "\x1b[3Gx", true, 3},
	} {
		if step(c.out, c.typed); cursor() != c.at {
			t.Errorf("%s: the cursor at %d, want %d", c.what, cursor(), c.at)
		}
	}
	// And typed along with the setting off: with each letter.
	a.set = settings{"term-cursor": 1}
	if step("\x1b[7Ge", true); cursor() != 7 {
		t.Errorf("the setting off: the cursor at %d, want 7", cursor())
	}
}

// testTerm is a terminal window, the only one, and the terminals' cells
// sized.
func testTerm(a *bro) *termSession {
	a.wm.tree = wm.New(a.C.Bounds(), kobo.FoldH)
	a.wm.wins = map[*wm.Node]window{}
	tr := &termSession{}
	a.wm.wins[a.wm.tree.Open(tr)] = tr
	a.termGeometry()
	return tr
}

// The grays worked out once are those worked out each time.
func TestGrays(t *testing.T) {
	for i := range 256 {
		if c := ansi.IndexedColor(i); gray(c) != grayOf(c) {
			t.Errorf("indexed %d: %d, want %d", i, gray(c), grayOf(c))
		}
		if c := ansi.BasicColor(i); gray(c) != grayOf(c) {
			t.Errorf("basic %d: %d, want %d", i, gray(c), grayOf(c))
		}
	}
	if c := ansi.TrueColor(0x808080); gray(c) != grayOf(c) {
		t.Errorf("true color: %d, want %d", gray(c), grayOf(c))
	}
}

// BenchmarkRenderTerm is a full-screen program redrawing: each frame
// writes the bottom rows again, colored, mostly as they were (a spinner
// changes), then draws. "full" compares all the cells, as every few
// seconds and with a selection.
func BenchmarkRenderTerm(b *testing.B) {
	for _, full := range []bool{false, true} {
		b.Run(map[bool]string{false: "touched", true: "full"}[full], func(b *testing.B) {
			a := &bro{App: &kobo.App{F: kobo.LoadFonts()}}
			a.tv.fontPx = termFontDefault
			a.C = kobo.Canvas{Gray: image.NewGray(image.Rect(0, 0, 1872, 1404))}
			tr := testTerm(a)
			tr.pane.p = kobo.NewPanel(a.F, "Terminal", image.Rect(16, 60, 1856, 1390), "")
			a.paneGeometry(tr)
			v := &tr.pane
			tr.emu = vt.NewSafeEmulator(v.cols, v.rows)
			tr.size = image.Pt(v.cols, v.rows)
			tr.state = termConnected
			go func() {
				buf := make([]byte, 4096)
				for {
					if _, err := tr.emu.Read(buf); err != nil {
						return
					}
				}
			}()
			var screen []byte
			for y := 1; y <= v.rows; y++ {
				screen = append(screen, "\x1b["+strconv.Itoa(y)+";1H\x1b[38;5;"+strconv.Itoa(y%200)+"mrow "+strconv.Itoa(y)+" \x1b[1mbold\x1b[0m some text that fills the line ok \x1b[48;2;40;40;40m\x1b[37m dark \x1b[0m"...)
			}
			tr.write(screen)
			a.renderTerm(tr)
			spin := []string{"|", "/", "-", "\\"}
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				var f []byte
				for y := v.rows - 20; y <= v.rows; y++ {
					f = append(f, "\x1b["+strconv.Itoa(y)+";1H\x1b[2K\x1b[38;5;"+strconv.Itoa(y%200)+"m"+spin[i%4]+" row "+strconv.Itoa(y)+" \x1b[1mbold\x1b[0m some text that fills the line ok \x1b[48;2;40;40;40m\x1b[37m dark \x1b[0m"...)
				}
				b.StopTimer()
				tr.write(f) // vt's work, not ours
				b.StartTimer()
				if full {
					v.fullAt = time.Time{}
				}
				a.renderTerm(tr)
			}
		})
	}
}

// TestTermCalm: a terminal not typed into a while is calm, by the
// setting; the one in focus also waits for touches (none here, as the
// App's never had input). A key just now keeps it lively.
func TestTermCalm(t *testing.T) {
	for _, c := range []struct {
		set   string
		key   time.Duration // since its last key
		focus bool
		want  time.Duration
	}{
		{"2", time.Minute, false, 2 * time.Second},
		{"10", time.Minute, true, 10 * time.Second},
		{"2", time.Second, false, 0},
		{"off", time.Minute, false, 0},
	} {
		a := &bro{App: &kobo.App{}, set: settings{"term-calm": indexOf([]string{"2", "5", "10", "off"}, c.set)}}
		ts := &termSession{keyAt: time.Now().Add(-c.key)}
		if got := a.termCalm(ts, c.focus); got != c.want {
			t.Errorf("%s, key %v ago, focus %v: %v, want %v", c.set, c.key, c.focus, got, c.want)
		}
	}
}
