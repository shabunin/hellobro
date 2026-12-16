package main

import (
	"fmt"
	"image"
	"net/url"
	"slices"
	"strings"
	"testing"

	"hellobro/book"
	"hellobro/kobo"
	"hellobro/web"
	"hellobro/web/host"
)

func TestPicSize(t *testing.T) {
	for _, c := range []struct{ said, is, want image.Point }{
		{image.Pt(300, 200), image.Pt(600, 600), image.Pt(300, 200)}, // as the page says, even before it's here
		{image.Pt(300, 200), image.Point{}, image.Pt(300, 200)},
		{image.Pt(300, 0), image.Pt(600, 400), image.Pt(300, 200)},
		{image.Pt(0, 200), image.Pt(600, 400), image.Pt(300, 200)},
		{image.Pt(300, 0), image.Point{}, image.Point{}},
		{image.Point{}, image.Pt(600, 400), image.Pt(600, 400)},
		{image.Pt(10, 0), image.Pt(9000, 1), image.Pt(10, 1)},
	} {
		if got := picSize(c.said, c.is); got != c.want {
			t.Errorf("says %v, is %v: %v, want %v", c.said, c.is, got, c.want)
		}
	}
}

// The place stays at its element when the page changes over it.
func TestWebPlace(t *testing.T) {
	u, _ := url.Parse("https://x.org/")
	pg, err := web.Parse(u, strings.NewReader("<details><summary>S</summary><p>in</p><p>side</p></details><p>a</p><p id=b>b</p>"))
	if err != nil {
		t.Fatal(err)
	}
	s := &webStop{page: 1, frag: "b"}
	w := &webWin{stops: []*webStop{s}}
	lay := func() {
		w.flow = pg.Flow(false)
		w.pages = nil
		for i := range w.flow.Blocks { // a page each
			w.pages = append(w.pages, book.Page{Start: book.Pos{Block: i}})
		}
		w.findPlace()
	}
	lay()
	if w.page != 2 {
		t.Fatalf("at the anchor: page %d", w.page)
	}
	if a := pg.Click(w.flow.Targets[0]); !a.Changed {
		t.Fatal("the summary did nothing")
	}
	lay()
	if w.page != 4 || s.pos.Block != 4 {
		t.Errorf("with two blocks more before it: page %d, block %d, want 4", w.page, s.pos.Block)
	}
}

func TestWebHome(t *testing.T) {
	a := &bro{}
	a.mem.WebSeen = []webSeenPage{{URL: "https://x.org/?a=1&b=2", Title: `<script>"x"`}}
	u, _ := url.Parse(webHome)
	pg, err := web.Parse(u, strings.NewReader(a.webHomeHTML()))
	if err != nil {
		t.Fatal(err)
	}
	f := pg.Flow(false)
	if len(f.Targets) != 2 {
		t.Fatalf("%d links", len(f.Targets))
	}
	if got := pg.Click(f.Targets[0]).URL; !strings.HasPrefix(got, "file:///") {
		t.Errorf("the files: %q", got)
	}
	if got := pg.Click(f.Targets[1]).URL; got != a.mem.WebSeen[0].URL {
		t.Errorf("a page seen: %q", got)
	}
}

func TestWebRemember(t *testing.T) {
	a := &bro{}
	a.mem.dir = t.TempDir()
	for i := range webSeenMax + 10 {
		a.webRemember(&webStop{addr: fmt.Sprint("https://x.org/", i)})
	}
	a.mem.WebSeen[5].Block = 7
	again := a.mem.WebSeen[5].URL
	a.webRemember(&webStop{addr: again})
	a.webRemember(&webStop{addr: webHome})
	if n := len(a.mem.WebSeen); n != webSeenMax || a.mem.WebSeen[0].URL != again || leftAt(a, again) != 7 {
		t.Errorf("%d seen, first %+v", n, a.mem.WebSeen[0])
	}
}

func TestWebBarFits(t *testing.T) {
	a := &bro{App: &kobo.App{F: kobo.LoadFonts()}}
	defer kobo.SetBig(false)
	for _, big := range []bool{false, true} {
		kobo.SetBig(big)
		for wd := 200; wd <= 1860; wd += 20 {
			w := &webWin{}
			bar := image.Rect(8, 8, 8+wd, 8+barHeight())
			tools, drops := w.barTools()
			w.bar, w.btns = bar, layTop(a, bar, tools, drops, kobo.TextWidth(a.F.Small, "999 / 999"))
			items := w.barItems(a)
			for i, it := range items {
				if it.r.Empty() {
					continue
				}
				if !it.r.In(bar) {
					t.Errorf("%d wide (big %v): %q past it", wd, big, it.id)
				}
				for _, o := range items[i+1:] {
					if it.r.Overlaps(o.r) {
						t.Errorf("%d wide (big %v): %q and %q overlap", wd, big, it.id, o.id)
					}
				}
			}
		}
	}
}

func TestWebWord(t *testing.T) {
	const addr = "https://x.org/20px/a:b#c"
	if got := winWord(&webWin{later: addr}); got != "web:"+addr {
		t.Errorf("%q", got)
	}
}

func leftAt(a *bro, addr string) int { b, _ := a.webLeftAt(addr); return b }

// What's tapped is the link the finger's on, before one nearer by its
// middle; a small one has some room round it.
func TestSpotNear(t *testing.T) {
	v := &host.View{Spots: []host.Spot{
		{ID: 1, At: []image.Rectangle{image.Rect(0, 0, 400, 60)}},
		{ID: 2, At: []image.Rectangle{image.Rect(100, 64, 110, 80)}},
	}}
	for _, c := range []struct {
		p    image.Point
		want int
	}{
		{image.Pt(105, 57), 1}, {image.Pt(105, 70), 2}, {image.Pt(118, 72), 2}, {image.Pt(130, 72), 0}, {image.Pt(390, 5), 1},
	} {
		if got := spotNear(v, c.p); got != c.want {
			t.Errorf("at %v: %d, want %d", c.p, got, c.want)
		}
	}
}

// Taps while a windowful is drawn don't pile up.
func TestTurnsWaiting(t *testing.T) {
	for _, c := range []struct {
		keys []int
		want int
	}{
		{[]int{1}, 1}, {[]int{1, 1, 1, 1}, 1}, {[]int{1, -1}, 0}, {[]int{1, 1, 1, -1}, 0}, {[]int{1, -1, -1}, -1},
		{[]int{5, 1}, 5}, {[]int{5, -1}, 0}, {[]int{1, 999}, 999}, {[]int{1, -999}, -999}, {[]int{999, 1}, 999},
	} {
		n := 0
		for _, d := range c.keys {
			n = turnsWaiting(n, d)
		}
		if n != c.want {
			t.Errorf("%v: %d waiting, not %d", c.keys, n, c.want)
		}
	}
}

// Full screen, a page is as wide as in a frame: it needn't be laid out again.
func TestSiteArea(t *testing.T) {
	in := &webWin{p: kobo.NewPanel(kobo.LoadFonts(), "x", image.Rect(0, 48, 1404, 1872).Inset(wmGap/2).Inset(wmGap/2), "")} // as Layout and panelFor have it
	full := &webWin{p: kobo.Panel{Outer: image.Rect(0, 0, 1404, 1872), Body: image.Rect(0, 0, 1404, 1872)}}
	a, b := in.siteArea(), full.siteArea()
	if a.Min.X != b.Min.X || a.Max.X != b.Max.X {
		t.Errorf("in a frame %v, full screen %v", a, b)
	}
	g := image.NewGray(image.Rect(0, 0, 10, 2))
	g.Pix[2], g.Pix[7], g.Pix[12], g.Pix[17] = 1, 2, 3, 4
	siteSides(g, image.Rect(2, 0, 8, 2), g.Rect)
	if want := []uint8{1, 1, 1, 0, 0, 0, 0, 2, 2, 2, 3, 3, 3, 0, 0, 0, 0, 4, 4, 4}; !slices.Equal(g.Pix, want) {
		t.Errorf("the sides: %v", g.Pix)
	}
}
