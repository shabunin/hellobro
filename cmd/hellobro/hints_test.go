package main

import (
	"image"
	"slices"
	"strings"
	"testing"

	"hellobro/book"
	"hellobro/kobo"
	"hellobro/pdf"
	"hellobro/wm"
)

func TestHintLabels(t *testing.T) {
	for _, n := range []int{0, 1, 2, 13, 14, 15, 27, 28, 60, 196, 197, 400} {
		ls := hintLabels(n)
		if len(ls) != n {
			t.Fatalf("%d labels: %d", n, len(ls))
		}
		for i, a := range ls {
			if a == "" || len(a) > 3 || i > 0 && len(a) < len(ls[i-1]) {
				t.Errorf("of %d, label %d is %q", n, i, a)
			}
			for j, b := range ls {
				if i != j && strings.HasPrefix(b, a) {
					t.Errorf("of %d, %q starts %q", n, a, b)
				}
			}
		}
	}
	if n := len(hintLabels(14)[13]); n != 1 {
		t.Errorf("14 labels take %d letters", n)
	}
}

func TestHintBoxes(t *testing.T) {
	clip := image.Rect(0, 100, 600, 800)
	links := []image.Rectangle{
		image.Rect(0, 100, 50, 130),    // the corner
		image.Rect(300, 300, 310, 320), // two notes' numbers, one at the other
		image.Rect(312, 300, 320, 320),
		image.Rect(590, 790, 640, 830), // half out of it
	}
	sizes := slices.Repeat([]image.Point{{30, 30}}, len(links))
	boxes := hintBoxes(links, sizes, clip)
	for i, b := range boxes {
		if !b.In(clip) || b.Size() != sizes[i] {
			t.Errorf("label %d at %v", i, b)
		}
		for j, o := range boxes[:i] {
			if b.Overlaps(o) {
				t.Errorf("labels %d and %d overlap: %v, %v", j, i, o, b)
			}
		}
	}
	rows := []image.Rectangle{image.Rect(100, 300, 200, 320), image.Rect(100, 326, 200, 346)} // a list's, close
	if b := hintBoxes(rows, sizes[:2], clip); b[0].Min.X != b[1].Min.X {
		t.Errorf("a list's labels: %v", b)
	}
}

// The labels typed on a page: they come off it as they're ruled out, and
// the page is as it was when they're gone.
func TestHintKey(t *testing.T) {
	a := &bro{App: &kobo.App{}}
	a.C = kobo.Canvas{Gray: image.NewGray(image.Rect(0, 0, 900, 900))}
	a.F = kobo.LoadFonts()
	for i := range a.C.Pix {
		a.C.Pix[i] = uint8(i * 7)
	}
	page := slices.Clone(a.C.Pix)
	went := -1
	put := func() *hints {
		var hs []*hint
		for i := range 20 {
			at := image.Pt(40+(i%4)*200, 40+(i/4)*150)
			hs = append(hs, &hint{link: image.Rectangle{Max: image.Pt(80, 30)}.Add(at), do: func() { went = i }})
		}
		return a.newHints(hs, a.C.Rect)
	}
	type k struct {
		code  uint16
		ch    string
		value int32
	}
	esc, bs, shift := k{kobo.KeyEsc, "", 1}, k{kobo.KeyBackspace, "", 1}, k{42, "", 1}
	let := func(s string) (ks []k) {
		for _, c := range s {
			ks = append(ks, k{30, string(c), 1})
		}
		return ks
	}
	ls := hintLabels(20)
	one, two := ls[0], ls[19]
	if len(one) != 1 || len(two) != 2 {
		t.Fatalf("labels %v", ls)
	}
	for _, c := range []struct {
		name string
		keys []k
		went int
		left bool // the labels still on
		took bool // the last key was theirs
	}{
		{"one letter", let(one), 0, false, true},
		{"two", let(two), 19, false, true},
		{"in capitals, Shift down", append([]k{shift}, let(strings.ToUpper(two))...), 19, false, true},
		{"half of one", let(two[:1]), -1, true, true},
		{"and taken back", append(let(two[:1]), bs), -1, true, true},
		{"and taken back, another", append(append(let(two[:1]), bs), let(one)...), 0, false, true},
		{"none's letter", let("z"), -1, true, true},
		{"none's letter, then one's", let("z" + one), 0, false, true},
		{"f held", []k{{33, "f", 2}}, -1, true, true},
		{"Esc", []k{esc}, -1, false, true},
		{"Backspace on nothing", []k{bs}, -1, false, true},
		{"Shift", []k{shift}, -1, true, false},
		{"a turn", []k{{kobo.KeySpace, " ", 1}}, -1, false, false},
	} {
		went = -1
		h := put()
		if slices.Equal(a.C.Pix, page) {
			t.Fatal("no labels on the page")
		}
		took := false
		for _, k := range c.keys {
			took = a.hintKey(&h, k.code, k.ch, k.value)
		}
		if went != c.went || (h != nil) != c.left || took != c.took {
			t.Errorf("%s: went to %d, left %v, took %v", c.name, went, h != nil, took)
		}
		a.dropHints(&h, true)
		if !slices.Equal(a.C.Pix, page) {
			t.Fatalf("%s: the page isn't as it was", c.name)
		}
	}
}

func TestGKey(t *testing.T) {
	for _, c := range []struct{ keys, want string }{
		{"gg", "gg"}, {"gt", "gt"}, {"g^T", "gT"}, {"gx", "-"}, {"x", "-"}, {"gxg", ""}, {"g", ""}, {"ggg", ""}, {"gE", ""},
	} {
		pend, got := false, ""
		for _, ch := range c.keys {
			switch ch {
			case '^':
				gKey(&pend, 42, "") // Shift
				continue
			case 'E':
				if _, took := gKey(&pend, kobo.KeyEsc, ""); !took || pend {
					t.Error("Esc after g isn't only the g's")
				}
				continue
			}
			whole, took := gKey(&pend, 30, string(ch))
			if got = whole; !took {
				got = "-"
			}
		}
		if got != c.want {
			t.Errorf("%s: %q, want %q", c.keys, got, c.want)
		}
	}
}

func TestShownLinks(t *testing.T) {
	items := []book.Item{
		{Text: "a", Link: "x#1", X: 0, Y: 50, W: 10, Px: 30},
		{Text: "b", Link: "x#1", X: 10, Y: 50, W: 10, Px: 30}, // the same one, in italics
		{Text: "c", X: 20, Y: 50, W: 10, Px: 30},
		{Text: "d", Link: "x#1", X: 30, Y: 50, W: 10, Px: 30}, // to the same place again
		{Text: "e", Link: "y#", X: 40, Y: 50, W: 10, Px: 30},
	}
	at := image.Pt(100, 100)
	var got []int
	for _, l := range bookLinks(items, at) {
		got = append(got, l.at.Min.X)
	}
	if want := []int{100, 130, 140}; !slices.Equal(got, want) {
		t.Errorf("a book's: at %v, want %v", got, want)
	}
	if ls := webLinks([]webSeen{{items, at}}); len(ls) != 2 { // an element's, however many pieces
		t.Errorf("a web page's: %v", ls)
	}
}

func TestPDFLinks(t *testing.T) {
	box := func(x0, y0, x1, y1 float64) pdf.Rect { return pdf.Rect{X0: x0, Y0: y0, X1: x1, Y1: y1} }
	links := []pdf.Link{
		{URI: "low", Box: box(50, 200, 100, 210)},
		{URI: "right", Box: box(200, 101, 260, 111)},
		{URI: "left", Box: box(50, 100, 100, 112)},
		{URI: "long", Box: box(300, 120, 400, 130), Page: 3}, // over three lines
		{URI: "long", Box: box(50, 132, 400, 142), Page: 3},
		{URI: "long", Box: box(50, 144, 90, 154), Page: 3},
		{URI: "low", Box: box(50, 400, 100, 410)}, // the same, far under
		{URI: "cut", Box: box(50, 900, 100, 910)}, // under the screenful
	}
	v := pdfView{dst: image.Rect(10, 60, 1000, 1060), sp: image.Pt(40, 20), zoom: 2}
	var got []string
	for _, l := range pdfLinks(links, v) {
		got = append(got, l.link.URI)
		if l.link.URI == "left" && l.at != image.Rect(70, 240, 170, 264) {
			t.Errorf("left is at %v", l.at)
		}
		if l.link.URI == "long" && l.at.Min != image.Pt(570, 280) {
			t.Errorf("long starts at %v", l.at)
		}
	}
	if want := []string{"left", "right", "long", "low", "low"}; !slices.Equal(got, want) {
		t.Errorf("%v, want %v", got, want)
	}
}

func TestTileAt(t *testing.T) {
	tiles := []image.Point{{0, 0}, {500, 0}, {0, 700}, {500, 700}}
	for p, want := range map[image.Point]int{{10, 10}: 0, {600, 10}: 1, {10, 699}: 0, {10, 800}: 2, {900, 2000}: 3, {-5, -5}: 0} {
		if got := tileAt(tiles, p); got != want {
			t.Errorf("%v: %d, want %d", p, got, want)
		}
	}
}

// A tab to look something up in leaves the book where it was; once the
// window it's from is gone, it's the one read.
func TestBookAside(t *testing.T) {
	w := &bookWin{path: "a"}
	tab := &bookWin{path: "a", beside: w}
	if w.aside() || !tab.aside() {
		t.Error("the tab isn't aside, or the window is")
	}
	w.gone = true
	if tab.aside() {
		t.Error("aside, with nothing to be aside of")
	}
}

// A tab beside a window that has others next to it: they stay as they are.
func TestTabBeside(t *testing.T) {
	tr := wm.New(image.Rect(0, 0, 1000, 800), 40)
	l := tr.Open(&webWin{})
	r := tr.Open(&webWin{})
	r.Fullscreen = true
	n := tr.OpenTab(r, &webWin{})
	if n.Parent != r.Parent || n.Parent.Layout != wm.Tabbed || n.Parent == l.Parent || len(n.Parent.Nodes) != 2 || tr.Focused() != n {
		t.Errorf("the tab's in %v of %d", n.Parent.Layout, len(n.Parent.Nodes))
	}
	if !n.Fullscreen || r.Fullscreen {
		t.Error("full screen isn't the tab's")
	}
	m := tr.OpenTab(n, &webWin{})
	if m.Parent != n.Parent || len(n.Parent.Nodes) != 3 {
		t.Error("another isn't beside it")
	}
	tr.Remove(m)
	if r.Parent.Layout != wm.Tabbed {
		t.Error("tabs gone with two left")
	}
	tr.Remove(n) // the last one gone: it's as it was
	if r.Parent.Layout == wm.Tabbed || tr.Focused() != r || !r.Fullscreen {
		t.Errorf("left %v, full screen %v", r.Parent.Layout, r.Fullscreen)
	}
	tr.SetLayout(r, wm.Tabbed) // tabs asked for stay, as i3's
	tr.Remove(tr.OpenTab(r, &webWin{}))
	if r.Parent.Layout != wm.Tabbed {
		t.Error("the tabs asked for are gone")
	}
}
