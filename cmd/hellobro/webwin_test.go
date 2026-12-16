package main

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"net/url"
	"strings"
	"testing"

	"hellobro/book"
	"hellobro/kobo"
	"hellobro/web"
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

// What's see-through in a picture is the paper, not black; a big one is
// kept no bigger than the screen; a huge one isn't read.
func TestWebDecode(t *testing.T) {
	enc := func(w, h int) []byte {
		m := image.NewNRGBA(image.Rect(0, 0, w, h))
		for x := range w / 2 {
			for y := range h {
				m.Set(x, y, color.Black)
			}
		}
		var b bytes.Buffer
		png.Encode(&b, m)
		return b.Bytes()
	}
	g, size, err := webDecode(enc(40, 20))
	if err != nil || size != image.Pt(40, 20) || g.GrayAt(5, 10).Y != 0 || g.GrayAt(35, 10).Y != 255 {
		t.Errorf("see-through: %v %v", size, err)
	}
	g, size, err = webDecode(enc(3744, 100))
	if err != nil || size != image.Pt(3744, 100) || g.Rect.Size() != image.Pt(1872, 50) {
		t.Errorf("big: %v, %v", size, err)
	}
	huge := enc(8, 8)
	copy(huge[16:], []byte{0, 1, 0, 0, 0, 1, 0, 0}) // it says 65536×65536
	if _, _, err := webDecode(huge); err == nil {
		t.Error("a huge one read")
	}
}

// The place stays at its element when the page changes over it.
func TestWebPlace(t *testing.T) {
	u, _ := url.Parse("https://x.org/")
	pg, err := web.Parse(u, strings.NewReader("<details><summary>S</summary><p>in</p><p>side</p></details><p>a</p><p id=b>b</p>"))
	if err != nil {
		t.Fatal(err)
	}
	s := &webStop{page: pg, frag: "b"}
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
	if n := len(a.mem.WebSeen); n != webSeenMax || a.mem.WebSeen[0].URL != again || a.webLeftAt(again) != 7 {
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
