package look

import (
	"bytes"
	"context"
	"image"
	"net/url"
	"os"
	"reflect"
	"strings"
	"testing"

	"hellobro/web"
)

func open(t *testing.T, src string, o Options) (*web.Page, *Look) {
	t.Helper()
	u, _ := url.Parse("https://x.org/a")
	p, err := web.Parse(u, strings.NewReader(src))
	if err != nil {
		t.Fatal(err)
	}
	if o.W == 0 {
		o.W, o.H = 400, 300
	}
	if o.Zoom == 0 {
		o.Zoom = 1
	}
	o.Base = u.String()
	l, err := New(context.Background(), p.Markup(), o)
	if err != nil {
		t.Fatal(err)
	}
	return p, l
}

// Columns side by side, a sheet got by its whole address, and a tap on a
// link in one of them found in the page's own tree.
func TestLook(t *testing.T) {
	p, l := open(t, `<link rel=stylesheet href=s.css><div id=c><nav><a href=/one>one</a></nav><main><a href="/two">two</a></main></div>`, Options{
		Bytes: func(addr string) ([]byte, bool) {
			if addr != "https://x.org/s.css" {
				t.Errorf("asked for %s", addr)
			}
			return []byte("body{margin:0} #c{display:flex} nav{width:100px;background:#000} main{flex:1} a{display:block;height:50px}"), true
		},
	})
	g, err := l.Draw(context.Background(), 0)
	if err != nil {
		t.Fatal(err)
	}
	if g.GrayAt(90, 40).Y != 0 || g.GrayAt(200, 40).Y != 255 {
		t.Errorf("the columns: %d, %d", g.GrayAt(90, 40).Y, g.GrayAt(200, 40).Y)
	}
	if got := p.Click(l.Hit(0, image.Pt(300, 20))).URL; got != "https://x.org/two" {
		t.Errorf("tapped two: %q", got)
	}
	sp := l.Spots(0)
	if len(sp) != 2 || sp[0].At[0] != image.Rect(0, 0, 100, 50) || p.Click(sp[0].ID).URL != "https://x.org/one" {
		t.Errorf("what can be tapped: %+v", sp)
	}
}

func TestTurning(t *testing.T) {
	var b strings.Builder
	b.WriteString(`<style>body{margin:0} header{position:sticky;top:0;height:40px;background:#ccc} p{margin:0;height:30px;line-height:30px}</style><header>Site</header>`)
	for i := range 40 {
		b.WriteString("<p id=p" + string(rune('a'+i%26)) + ">line " + strings.Repeat("x", i) + "</p>")
	}
	_, l := open(t, b.String(), Options{})
	if l.Height() != 1240 {
		t.Fatalf("height %d", l.Height())
	}
	if n := l.Bar(0); n != 0 {
		t.Errorf("a bar of %d at the top, where nothing goes under it", n)
	}
	if n := l.Bar(300); n != 40 {
		t.Errorf("the site's bar: %d", n)
	}
	// The window ends at 300: the line from 280 is cut, and is first next.
	y := l.Next(0)
	if y > 240 || y < 220 {
		t.Errorf("next: %d", y)
	}
	seen := 0
	for y := 0; seen < 40; seen++ {
		n := l.Next(y)
		if n == y {
			break
		}
		y = n
	}
	if seen < 4 || seen > 8 {
		t.Errorf("%d turns to the end", seen)
	}
	if y := l.Prev(l.Height()); y <= 0 {
		t.Errorf("before the end: %d", y)
	}
	if y, ok := l.Find(0, "LINE  xxxxxxxxxxxxxxxxxxxxxxxxxxxxxx"); !ok || y < 800 {
		t.Errorf("found at %d, %v", y, ok)
	}
	if _, ok := l.Find(0, "nowhere"); ok {
		t.Error("found nowhere")
	}
}

// The place is an element, which is still the one when the page is laid out
// for another width, or shown as a book.
func TestPlace(t *testing.T) {
	src := "<style>body{margin:0}</style>" + strings.Repeat("<p>some words that take more lines in a narrow window than in one that's wide</p>", 40)
	p, l := open(t, src, Options{})
	at := l.At(900)
	if len(at) == 0 {
		t.Fatal("no place")
	}
	id := at[0]
	m, err := New(context.Background(), p.Markup(), Options{W: 200, H: 300, Zoom: 1, Base: "https://x.org/a"})
	if err != nil {
		t.Fatal(err)
	}
	y, ok := m.Where(id)
	if was, _ := l.Where(id); !ok || y <= was {
		t.Errorf("at %d, was %d, %v", y, was, ok)
	}
	if f := p.Flow(true); !strings.Contains(strings.Join(strings.Fields(f.Blocks[0].Spans[0].Text), " "), "some words") {
		t.Error("the book's")
	} else {
		in := false
		for _, n := range f.Nodes {
			in = in || n == id
		}
		if !in {
			t.Error("the place isn't in the book's way")
		}
	}
}

func TestPicture(t *testing.T) {
	img := image.NewNRGBA(image.Rect(0, 0, 10, 5))
	for i := 3; i < len(img.Pix); i += 4 {
		img.Pix[i] = 255
	}
	_, l := open(t, `<style>body{margin:0}img{display:block}</style><img src="/p.png">`, Options{
		Picture: func(addr string) (Picture, bool) { return Picture{100, 50, img}, addr == "https://x.org/p.png" },
	})
	g, err := l.Draw(context.Background(), 0)
	if err != nil {
		t.Fatal(err)
	}
	if g.GrayAt(95, 45).Y > 40 || g.GrayAt(105, 45).Y != 255 {
		t.Errorf("its size isn't the one it says: %d %d", g.GrayAt(95, 45).Y, g.GrayAt(105, 45).Y)
	}
}

// The page written out is UTF-8, though nothing in it says so.
func TestUTF8(t *testing.T) {
	_, l := open(t, "<meta charset=windows-1251><p>Alt+← — да</p>", Options{})
	if _, ok := l.Find(0, "alt+← — да"); !ok {
		t.Error("its letters were read as something else")
	}
}

func BenchmarkDraw(b *testing.B) {
	css, err := os.ReadFile("../../harness/web/styled.css")
	if err != nil {
		b.Skip(err)
	}
	src, _ := os.ReadFile("../../harness/web/styled.html")
	u, _ := url.Parse("http://x.org/styled.html")
	p, _ := web.Parse(u, bytes.NewReader(src))
	l, err := New(context.Background(), p.Markup(), Options{W: 1368, H: 1700, Zoom: 1.5, Base: u.String(),
		Bytes: func(string) ([]byte, bool) { return css, true }})
	if err != nil {
		b.Fatal(err)
	}
	for b.Loop() {
		if _, err := l.Draw(context.Background(), 0); err != nil {
			b.Fatal(err)
		}
	}
}

// A layout that's not wanted any more stops, wherever it is.
func TestStopped(t *testing.T) {
	u, _ := url.Parse("https://x.org/a")
	p, err := web.Parse(u, strings.NewReader("<link rel=stylesheet href=s.css>"+strings.Repeat("<p>words", 1000)))
	if err != nil {
		t.Fatal(err)
	}
	ctx, stop := context.WithCancel(context.Background())
	l, err := New(ctx, p.Markup(), Options{W: 400, H: 300, Zoom: 1, Bytes: func(string) ([]byte, bool) {
		stop() // while it's at its sheets
		return nil, false
	}})
	if l != nil || err != context.Canceled {
		t.Errorf("%v, %v", l, err)
	}
}

// A long page in a window of another height is as if it had been in that one
// at first, what's fixed to the window's foot included; a short one, or one
// stopped, is to be laid out anew.
func TestSetHeight(t *testing.T) {
	src := `<style>body{margin:0} html,body{height:100%} nav{position:fixed;bottom:0;width:100%;background:#aaa} header{position:sticky;top:0;background:#ccc}
		@media (max-width:900px) { main{padding:0 2vw} }</style><header><a href=/top>top</a></header>
		<main>` + strings.Repeat("<p>Some words, and <a href=/two>a link</a>, and then some more of them.</p>", 60) + `</main><nav><a href=/one>one</a></nav>`
	ctx := context.Background()
	_, l := open(t, src, Options{W: 400, H: 300, Zoom: 1.25})
	l.Draw(ctx, 200)
	l.Spots(200)
	for _, h := range []int{360, 250, 300} {
		if ok, err := l.SetHeight(ctx, h); !ok || err != nil {
			t.Fatal(h, ok, err)
		}
		_, n := open(t, src, Options{W: 400, H: h, Zoom: 1.25})
		if l.Height() != n.Height() {
			t.Errorf("%d: %d px high, not %d", h, l.Height(), n.Height())
		}
		for _, y := range []int{0, 333, n.Height() - h} {
			a, err := l.Draw(ctx, y)
			if err != nil {
				t.Fatal(err)
			}
			b, _ := n.Draw(ctx, y)
			if !bytes.Equal(a.Pix, b.Pix) || !reflect.DeepEqual(l.Spots(y), n.Spots(y)) {
				t.Errorf("%d: not the same windowful at %d", h, y)
			}
		}
	}
	gone, stop := context.WithCancel(ctx)
	stop()
	if ok, err := l.SetHeight(gone, 350); ok || err != context.Canceled {
		t.Errorf("stopped: %v, %v", ok, err)
	}
	_, l = open(t, "<p>Short.", Options{})
	if ok, err := l.SetHeight(ctx, 200); ok || err != nil {
		t.Errorf("a short one: %v, %v", ok, err)
	}
}

// A bar that sticks a little under the window's top counts too, with the
// gap over it; one on its way there doesn't.
func TestBar(t *testing.T) {
	lines := strings.Repeat("<p>words</p>", 100)
	_, l := open(t, `<style>body{margin:0} p{margin:0;height:20px} nav{position:sticky;top:30px;height:20px;background:#ccc}</style><main><p>a</p><p>a</p><p>a</p><p>a</p><nav>bar</nav>`+lines+`</main>`, Options{W: 400, H: 400})
	for y, want := range map[int]int{0: 0, 20: 0, 60: 50, 500: 50} {
		if got := l.Bar(y); got != want {
			t.Errorf("at %d: %d, not %d", y, got, want)
		}
	}
	_, l = open(t, `<style>body{margin:0} p{margin:0;height:20px} nav{position:sticky;top:0;height:20px;background:#ccc} b{display:block;position:sticky;top:20px;height:15px;background:#aaa}</style><nav>one</nav><b>two</b>`+lines, Options{W: 400, H: 400})
	if got := l.Bar(500); got != 35 {
		t.Errorf("one under another: %d, not 35", got)
	}
}
