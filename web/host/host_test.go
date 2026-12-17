package host

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// serve is a process, here in the test's own.
func serve(t *testing.T) (*Host, chan Event) {
	t.Helper()
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	go func() {
		Serve(Pipe{inR, outW})
		outW.Close()
	}()
	evs := make(chan Event, 100)
	h := Dial(Pipe{outR, inW}, func(e Event) { evs <- e })
	t.Cleanup(h.Close)
	return h, evs
}

func picture(w, h int) []byte {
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

func site(t *testing.T, pages map[string]string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, ".png"):
			w.Write(picture(40, 20))
		case strings.HasPrefix(r.URL.Path, "/slow"):
			select {
			case <-r.Context().Done():
			case <-time.After(5 * time.Second):
			}
		case pages[r.URL.Path] != "":
			if strings.HasSuffix(r.URL.Path, ".css") {
				w.Header().Set("Content-Type", "text/css")
			}
			io.WriteString(w, pages[r.URL.Path])
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestHost(t *testing.T) {
	h, _ := serve(t)
	ctx := context.Background()
	srv := site(t, map[string]string{
		"/":      `<title>T</title><link rel=stylesheet href=s.css><p><a href="b#c">link</a><p><img src=p.png><details><summary>S</summary>in</details>` + strings.Repeat("<p>text text text", 60) + `<p id=end>the end`,
		"/s.css": "body{margin:0}a{display:block;height:40px;background:black}",
	})
	o, err := h.Open(ctx, OpenArgs{ID: 1, Addr: srv.URL + "/"})
	if err != nil || o.Title != "T" || o.Addr != srv.URL+"/" {
		t.Fatalf("%+v, %v", o, err)
	}
	f, err := h.Flow(ctx, 1, true)
	if err != nil || len(f.Pics) != 1 || len(f.Targets) != 2 || len(f.Nodes) != len(f.Blocks) {
		t.Fatalf("%+v, %v", f, err)
	}
	if act, err := h.Click(ctx, 1, f.Targets[0]); err != nil || act.URL != srv.URL+"/b#c" {
		t.Errorf("the link: %+v, %v", act, err)
	}
	if addr, err := h.Address(ctx, 1, f.Targets[0]); err != nil || addr != srv.URL+"/b#c" {
		t.Errorf("where it leads: %q, %v", addr, err)
	}
	if addr, err := h.Address(ctx, 1, f.Targets[1]); err != nil || addr != "" {
		t.Errorf("where the summary leads: %q, %v", addr, err)
	}
	if act, err := h.Click(ctx, 1, f.Targets[1]); err != nil || !act.Changed {
		t.Errorf("the summary: %+v, %v", act, err)
	}
	g, size, err := h.Picture(ctx, 1, f.Pics[0].Src)
	if err != nil || size != image.Pt(40, 20) || g.GrayAt(5, 5).Y != 0 || g.GrayAt(35, 5).Y != 255 {
		t.Errorf("the picture: %v, %v", size, err)
	}

	v, err := h.Look(ctx, 1, LookArgs{W: 300, H: 400, Zoom: 1})
	if err != nil || v.Y != 0 || v.W != 300 || len(v.Pix) != 300*400 || v.Pix[20*300+200] != 0 {
		t.Fatalf("its own look: %v", err)
	}
	if len(v.Spots) < 1 || !image.Pt(200, 20).In(v.Spots[0].At[0]) || v.Spots[0].ID != f.Targets[0] {
		t.Errorf("the link there: %+v", v.Spots)
	}
	if v.Next <= 0 || v.Next > 400 || v.Height <= 400 {
		t.Errorf("next at %d of %d", v.Next, v.Height)
	}
	n, err := h.Draw(ctx, 1, v.Next)
	if err != nil || n.Y != v.Next || n.Prev != 0 || len(n.At) < 2 {
		t.Errorf("the next: %+v, %v", n.Prev, err)
	}
	e, err := h.Look(ctx, 1, LookArgs{W: 300, H: 400, Zoom: 1, Frag: "end"})
	if err != nil || e.Y != e.Height-400 {
		t.Errorf("an anchor: at %d of %d, %v", e.Y, e.Height, err)
	}
	if r, err := h.Find(ctx, 1, 0, "THE END"); err != nil || !r.Found || r.Y != e.Y {
		t.Errorf("found at %d, %v", r.Y, err)
	}
	if r, err := h.Find(ctx, 1, 0, "nowhere"); err != nil || r.Found {
		t.Errorf("found nowhere: %v", err)
	}

	h.Shut(1)
	if _, err := h.Flow(ctx, 1, false); err == nil {
		t.Error("a shut page shows")
	}
}

// A page of ours needs no site; one that's stopped stops at once; a file is
// none of a web page's business.
func TestOpen(t *testing.T) {
	h, _ := serve(t)
	if o, err := h.Open(context.Background(), OpenArgs{ID: 1, Addr: "about:home", HTML: "<title>Home</title><p>x"}); err != nil || o.Title != "Home" {
		t.Errorf("ours: %+v, %v", o, err)
	}
	srv := site(t, map[string]string{"/": `<img src="file:///etc/hostname"><img src="/p.png">`})
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	at := time.Now()
	if _, err := h.Open(ctx, OpenArgs{ID: 2, Addr: srv.URL + "/slow"}); !errors.Is(err, context.DeadlineExceeded) || time.Since(at) > 2*time.Second {
		t.Errorf("stopped: %v in %v", err, time.Since(at))
	}
	if _, err := h.Open(context.Background(), OpenArgs{ID: 3, Addr: srv.URL}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := h.Picture(context.Background(), 3, "file:///etc/hostname"); err == nil || !strings.Contains(err.Error(), "can't have") {
		t.Errorf("a file: %v", err)
	}
}

// The process gone, whatever's asked says so, and doesn't wait.
func TestGone(t *testing.T) {
	h, _ := serve(t)
	srv := site(t, nil)
	got := make(chan error, 1)
	go func() {
		_, err := h.Open(context.Background(), OpenArgs{ID: 1, Addr: srv.URL + "/slow"})
		got <- err
	}()
	time.Sleep(50 * time.Millisecond)
	h.Close()
	select {
	case err := <-got:
		if !errors.Is(err, ErrGone) {
			t.Error(err)
		}
	case <-time.After(2 * time.Second):
		t.Error("still waiting")
	}
	<-h.Gone
	if _, err := h.Flow(context.Background(), 1, false); !errors.Is(err, ErrGone) {
		t.Error(err)
	}
}

// What's see-through in a picture is the paper, not black; a big one is
// kept no bigger than the screen; a huge one isn't read.
func TestDecode(t *testing.T) {
	g, size, err := decodeGray(picture(40, 20))
	if err != nil || size != image.Pt(40, 20) || g.GrayAt(5, 10).Y != 0 || g.GrayAt(35, 10).Y != 255 {
		t.Errorf("see-through: %v %v", size, err)
	}
	g, size, err = decodeGray(picture(3744, 100))
	if err != nil || size != image.Pt(3744, 100) || g.Rect.Size() != image.Pt(1872, 50) {
		t.Errorf("big: %v, %v", size, err)
	}
	huge := picture(8, 8)
	copy(huge[16:], []byte{0, 1, 0, 0, 0, 1, 0, 0}) // it says 65536×65536
	if _, _, err := decodeGray(huge); err == nil {
		t.Error("a huge one read")
	}
}

// A page its scripts make: shown once they have, tapped, typed in, and gone
// back in.
func TestScripts(t *testing.T) {
	h, evs := serve(t)
	ctx := context.Background()
	srv := site(t, map[string]string{
		"/": `<title>app</title><div id=root></div><script src=app.js></script>`,
		"/app.js": `const root = document.getElementById('root');
			const show = () => { root.innerHTML = '<h1>' + location.pathname + '</h1><button>on</button><form><input name=q></form>';
				root.querySelector('button').onclick = () => { history.pushState(null, '', '/two'); show(); };
				root.querySelector('form').onsubmit = e => { e.preventDefault(); root.querySelector('h1').textContent = new FormData(e.target).get('q') } };
			onpopstate = show; setTimeout(show, 100); setTimeout(() => { location.href = '/gone' }, 100000)`,
	})
	heard := func(kind string) Event {
		t.Helper()
		for {
			select {
			case e := <-evs:
				if e.Kind == kind {
					return e
				}
			case <-time.After(5 * time.Second):
				t.Fatalf("no %q", kind)
			}
		}
	}
	says := func(want string) (button, field int) {
		t.Helper()
		f, err := h.Flow(ctx, 1, false)
		if err != nil || len(f.Blocks) == 0 || f.Blocks[0].Spans[0].Text != want {
			t.Fatalf("%+v, %v; want %q", f, err, want)
		}
		return f.Targets[0], f.Targets[1]
	}
	o, err := h.Open(ctx, OpenArgs{ID: 1, Addr: srv.URL, Scripts: []string{"elsewhere.org"}})
	if err != nil || o.Scripts != 1 || o.Runs {
		t.Fatalf("with scripts off: %+v, %v", o, err)
	}
	if o, err = h.Open(ctx, OpenArgs{ID: 1, Addr: srv.URL, Scripts: []string{"127.0.0.1"}}); err != nil || !o.Runs {
		t.Fatalf("%+v, %v", o, err)
	}
	b, in := says("/")
	if act, err := h.Click(ctx, 1, b); err != nil || !act.Changed {
		t.Fatalf("the button: %+v, %v", act, err)
	}
	if e := heard(Went); e.Text != srv.URL+"/two" || e.N != 1 || !e.New {
		t.Errorf("went %+v", e)
	}
	if _, in = says("/two"); in == 0 {
		t.Fatal("no field")
	}
	if act, err := h.Click(ctx, 1, in); err != nil || act.Ask == nil || act.Ask.ID != in {
		t.Errorf("the field: %+v, %v", act, err)
	}
	if act, err := h.Fill(ctx, 1, in, "typed"); err != nil || !act.Changed || act.URL != "" {
		t.Errorf("filled: %+v, %v", act, err)
	}
	says("typed")
	v, err := h.Look(ctx, 1, LookArgs{W: 400, H: 300, Zoom: 1})
	if err != nil || len(v.Spots) < 2 {
		t.Fatalf("as its site has it: %+v, %v", v, err)
	}
	h.Back(1, 0)
	if e := heard(Went); e.N != 0 || e.New {
		t.Errorf("went back %+v", e)
	}
	heard(Changed)
	says("/")
	h.Shut(1)
}

// A big page's windowful comes early, the same as it is when all of the
// page is laid out; a small one's is all there is.
func TestEarly(t *testing.T) {
	menu := "<nav>" + strings.Repeat(`<a href=/x hidden>menu</a>`, 3000) + "</nav>"
	text := strings.Repeat("<p>Some words, and <a href=/two>a link</a>, and then some more of them.</p>", 4000)
	srv := site(t, map[string]string{
		"/big":   "<style>main { width: 300px }</style>" + menu + "<main><h1>Big</h1>" + text + "</main>",
		"/small": "<main><h1>Small</h1><p>A few words.</p></main>",
	})
	h, _ := serve(t)
	ctx := context.Background()
	look := func(id int, at string, first bool) *View {
		t.Helper()
		if _, err := h.Open(ctx, OpenArgs{ID: id, Addr: srv.URL + at}); err != nil {
			t.Fatal(err)
		}
		v, err := h.Look(ctx, id, LookArgs{W: 400, H: 300, Zoom: 1, First: first})
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	early, all := look(1, "/big", true), look(2, "/big", false)
	if !early.Partial || all.Partial || early.Height >= all.Height {
		t.Errorf("early: partial %v, %d high; all of it: %v, %d", early.Partial, early.Height, all.Partial, all.Height)
	}
	if !bytes.Equal(early.Pix, all.Pix) || len(early.Spots) == 0 || len(early.Spots) != len(all.Spots) {
		t.Errorf("not the same windowful: %d and %d links", len(early.Spots), len(all.Spots))
	}
	if v := look(3, "/small", true); v.Partial {
		t.Error("a small page isn't all there")
	}
}
