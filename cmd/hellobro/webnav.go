package main

// The browser's going about: pages got, the way back and forward, the
// start page, the pictures.

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"html"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"log"
	"net/url"
	"slices"
	"strings"
	"time"

	xdraw "golang.org/x/image/draw"
	_ "golang.org/x/image/webp"
	xhtml "golang.org/x/net/html"

	"hellobro/book"
	"hellobro/web"
)

const (
	webHome     = "about:home"
	webPush     = -1 // get's: a new stop after the one shown
	webHopsMax  = 5  // a page that sends you on, how often
	webKeepOpen = 4  // the pages this many stops away stay open, to go back to at once
	webPicsMax  = 60 // a page's pictures of unknown size, got at once; the others when they're near
	webPicSide  = 1872
	webPicArea  = 16 << 20                // a picture's pixels, at most
	webPicMem   = 32 << 20                // a page's pictures', together
	webSettle   = 1200 * time.Millisecond // pictures that come are shown this often
	webSeenMax  = 60                      // the pages remembered for the start page
)

// webState is what the browsers share.
type webState struct {
	client *web.Client
	pics   chan struct{} // a place for each picture being got
	decode chan struct{} // and one, for one being read: a big one takes a lot of memory
}

func (a *bro) webClient() *web.Client {
	if a.web.client == nil {
		a.web = webState{web.NewClient(), make(chan struct{}, 3), make(chan struct{}, 1)}
	}
	return a.web.client
}

// webSeenPage is a page that was seen, for the start page, in
// hellobro.json.
type webSeenPage struct {
	URL   string `json:"url"`
	Title string `json:"title,omitempty"`
	At    int64  `json:"at"`              // when, Unix seconds
	Block int    `json:"block,omitempty"` // where it was left
}

// webStop is a page on the way back or forward.
type webStop struct {
	addr, title string
	page        *web.Page // nil: to be got again
	whole       bool
	changes     int         // how often its tree changed
	pos         book.Pos    // the place in it,
	node        *xhtml.Node // and the element there, which a change leaves where it is
	frag        string      // an anchor to go to, once it's laid out
	pics        map[string]*webPic
	ctx         context.Context // its pictures': done when it's left
	cancel      func()
}

// webPic is a page's picture.
type webPic struct {
	size    image.Point // its own, once it's known
	img, at *image.Gray // as it came, and as it's shown last
	getting bool
	bad     bool
}

type webLoad struct {
	addr   string
	cancel func()
}

// stop is the one shown; nil before the first page.
func (w *webWin) stop() *webStop {
	if w.at >= len(w.stops) {
		return nil
	}
	return w.stops[w.at]
}

// addr is the address shown, or on its way if none is.
func (w *webWin) addr() string {
	switch s := w.stop(); {
	case s != nil:
		return s.addr
	case w.load != nil:
		return w.load.addr
	case w.failed != "":
		return w.failed
	}
	return w.later
}

func (s *webStop) sizes() map[string]image.Point {
	m := map[string]image.Point{}
	for src, p := range s.pics {
		if p.size.X > 0 {
			m[src] = p.size
		}
	}
	return m
}

// leave stops getting the stop's pictures.
func (s *webStop) leave() {
	if s.cancel != nil {
		s.cancel()
		s.cancel = nil
	}
	for _, p := range s.pics {
		p.getting = false
	}
}

// --- getting a page ---

// get gets addr for stop at (webPush: a new one after that shown).
func (w *webWin) get(a *bro, addr string, at int) { w.getFrom(a, addr, at, 0) }

func (w *webWin) getFrom(a *bro, addr string, at, hops int) {
	if w.load != nil {
		w.load.cancel()
		w.load = nil
	}
	w.err, w.failed = "", ""
	if addr == webHome {
		u, _ := url.Parse(webHome)
		pg, err := web.Parse(u, strings.NewReader(a.webHomeHTML()))
		w.load = &webLoad{addr: addr, cancel: func() {}}
		w.got(a, w.load, pg, at, hops, err)
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	load := &webLoad{addr, cancel}
	w.load = load
	from := ""
	if s := w.stop(); s != nil {
		from = s.addr
	}
	client := a.webClient()
	log.Print("web: getting a page") // not which: the log's copied about
	go func() {
		defer cancel()
		t := time.Now()
		var pg *web.Page
		err := webSafe(func() error {
			u, err := url.Parse(addr)
			if err != nil {
				return err
			}
			r, err := client.Get(ctx, u, from)
			if err != nil {
				return err
			}
			log.Printf("web: %d KB in %v", len(r.Body)>>10, time.Since(t).Round(time.Millisecond))
			if r.URL.Fragment == "" { // sent on: the place asked for holds
				r.URL.Fragment = u.Fragment
			}
			pg, err = web.Open(r)
			return err
		})
		a.Do(func() { w.got(a, load, pg, at, hops, err) })
	}()
	if a.shows(w) { // the bar says so
		w.draw(a)
	}
}

// got takes the page that came.
func (w *webWin) got(a *bro, load *webLoad, pg *web.Page, at, hops int, err error) {
	if w.gone || w.load != load {
		return
	}
	w.load = nil
	if err != nil {
		if !errors.Is(err, context.Canceled) {
			log.Printf("web: %v", err)
			w.failed = load.addr
			if s := w.stop(); s != nil && s.page != nil {
				a.Notify(web.Short(load.addr) + ": " + err.Error())
			} else {
				w.err = err.Error()
			}
		}
		if a.shows(w) {
			w.shown = false // a link's still shown pressed
			w.draw(a)
		}
		return
	}
	if to := pg.Refresh(); to != "" && hops < webHopsMax {
		w.getFrom(a, to, at, hops+1)
		return
	}
	s := &webStop{addr: pg.URL.String(), title: pg.Title(), page: pg, frag: pg.URL.Fragment}
	if load.addr == webHome {
		s.title = "Browser"
	}
	old := w.stop()
	if old != nil {
		w.notePlace(a) // saved with the new page, below
		old.leave()
	}
	if at >= 0 && at < len(w.stops) { // again, or back to one let go: as it was left
		was := w.stops[at]
		s.whole, s.pos = was.whole, was.pos
		if s.pos != (book.Pos{}) {
			s.frag = ""
		}
		w.stops[at], w.at = s, at
	} else {
		if s.frag == "" && (old == nil || old.addr == webHome) { // taken up again: where it was left
			s.pos.Block = a.webLeftAt(s.addr)
		}
		if old != nil {
			w.stops = w.stops[:w.at+1]
		}
		w.stops = append(w.stops, s)
		w.at = len(w.stops) - 1
	}
	a.webRemember(s)
	w.show(a)
}

// show shows the stop it's at, a page that's open.
func (w *webWin) show(a *bro) {
	for i, s := range w.stops { // those far off are got again if need be
		if i < w.at-webKeepOpen || i > w.at+webKeepOpen || i != w.at && s.addr == webHome {
			s.page, s.node = nil, nil
		}
	}
	s := w.stop()
	for i, o := range w.stops { // the pictures of the one before and the next stay, the others' sizes
		if (i < w.at-1 || i > w.at+1) && (o.page == nil || o.page != s.page) {
			for _, p := range o.pics {
				p.img, p.at = nil, nil
			}
		}
	}
	if s.pics == nil {
		s.pics = map[string]*webPic{}
	}
	s.ctx, s.cancel = context.WithCancel(context.Background())
	w.laying, w.focus, w.found = nil, "", ""
	w.turns = bookFlashEvery                                                                              // a new page: the old one's ghost goes
	a.wm.changed = time.Now()                                                                             // the layout's kept with the address each browser shows (wmKeep)
	if w.flow != nil && w.laid.page == s.page && w.laid.changes == s.changes && w.laid.whole == s.whole { // another place in the same page
		w.findPlace()
		w.needPics(a)
		w.shown = false
	}
	a.wmBar()
	if a.shows(w) {
		w.draw(a)
	}
}

// back goes d stops back (negative) or forward.
func (w *webWin) back(a *bro, d int) {
	n := w.at + d
	if n < 0 || n >= len(w.stops) {
		return
	}
	if w.load != nil {
		w.load.cancel()
		w.load = nil
	}
	if w.stops[n].page == nil {
		w.get(a, w.stops[n].addr, n)
		return
	}
	if w.notePlace(a) {
		a.mem.save()
	}
	w.stop().leave()
	w.at = n
	w.show(a)
}

// reload gets the page again, or stops getting one.
func (w *webWin) reload(a *bro) {
	switch {
	case w.load != nil:
		w.stopLoading(a)
	case w.failed != "":
		w.get(a, w.failed, webPush)
	case w.stop() != nil:
		w.get(a, w.stop().addr, w.at)
	}
}

func (w *webWin) stopLoading(a *bro) {
	if w.load == nil {
		return
	}
	w.load.cancel()
	w.failed = w.load.addr
	w.load = nil
	if w.stop() == nil {
		w.err = "stopped"
	}
	w.shown = false
	w.draw(a)
}

// toFrag goes to an anchor in the page shown: a stop of its own, so the
// way back comes back.
func (w *webWin) toFrag(a *bro, frag string) {
	old := w.stop()
	b, ok := w.flow.IDs[frag]
	if frag == "top" && !ok {
		b, ok = 0, true
	}
	if !ok {
		a.Notify("that place isn't in what's shown (m: the whole page)")
		w.draw(a)
		return
	}
	s := *old
	if i := strings.IndexByte(s.addr, '#'); i >= 0 {
		s.addr = s.addr[:i]
	}
	s.addr += "#" + (&url.URL{Fragment: frag}).EscapedFragment()
	w.stops = append(w.stops[:w.at+1], &s)
	w.at++
	a.wm.changed = time.Now()
	w.goTo(book.Pos{Block: b})
	w.focus = ""
	w.needPics(a)
	w.draw(a)
}

// --- the start page, what was seen ---

func (a *bro) webRemember(s *webStop) {
	if s.addr == webHome || strings.HasPrefix(s.addr, "data:") {
		return
	}
	block := a.webLeftAt(s.addr)
	seen := slices.DeleteFunc(a.mem.WebSeen, func(p webSeenPage) bool { return p.URL == s.addr })
	a.mem.WebSeen = append([]webSeenPage{{URL: s.addr, Title: s.title, At: time.Now().Unix(), Block: block}}, seen[:min(len(seen), webSeenMax-1)]...)
	a.mem.save()
}

// webLeftAt is the block addr was left at.
func (a *bro) webLeftAt(addr string) int {
	for _, p := range a.mem.WebSeen {
		if p.URL == addr {
			return p.Block
		}
	}
	return 0
}

// notePlace notes where the page shown is left; true if that's news, to
// be saved.
func (w *webWin) notePlace(a *bro) bool {
	s := w.stop()
	if s == nil {
		return false
	}
	for i := range a.mem.WebSeen {
		if p := &a.mem.WebSeen[i]; p.URL == s.addr && p.Block != s.pos.Block {
			p.Block = s.pos.Block
			return true
		}
	}
	return false
}

// webExit keeps where each page is left, for quitting.
func (a *bro) webExit() {
	news := false
	for _, win := range a.windows() {
		if w, ok := win.(*webWin); ok && w.notePlace(a) {
			news = true
		}
	}
	if news {
		a.mem.save()
	}
}

// webHomeHTML is the start page: how to go on, the files, what was seen.
func (a *bro) webHomeHTML() string {
	var b strings.Builder
	link := func(addr, text string) string {
		return fmt.Sprintf(`<a href="%s">%s</a>`, html.EscapeString(addr), html.EscapeString(text))
	}
	b.WriteString("<h1>Browser</h1><p>Tap the line above, or <b>o</b>: an address, or words to look for. <b>?</b> has the keys.</p>")
	fmt.Fprintf(&b, "<p>%s: HTML, text and pictures, to read with Wi-Fi off too.</p>", link(web.FileURL(booksRoot()), "Files on this Kobo"))
	if len(a.mem.WebSeen) > 0 {
		b.WriteString("<h2>Seen last</h2><ul>")
		for _, p := range a.mem.WebSeen[:min(30, len(a.mem.WebSeen))] {
			b.WriteString("<li>" + link(p.URL, p.Title))
			host := ""
			if u, err := url.Parse(p.URL); err == nil {
				host = u.Host
			}
			if host != "" && host != p.Title {
				b.WriteString(" <small>" + html.EscapeString(host) + "</small>")
			}
		}
		b.WriteString("</ul>")
	}
	return b.String()
}

// --- pictures ---

// needPics gets the page's pictures: those whose size isn't known, as
// the layout waits for it, and those on the pages shown and the next.
func (w *webWin) needPics(a *bro) {
	s := w.stop()
	if s == nil || w.flow == nil || s.cancel == nil {
		return
	}
	near := map[string]bool{}
	for i := w.page; i < min(len(w.pages), w.page+2*w.step()); i++ {
		for _, it := range w.pages[i].Items {
			if it.Kind == book.ItemPicture {
				near[it.Text] = true
			}
		}
	}
	unknown := 0
	for _, pc := range w.flow.Pics {
		p := s.pics[pc.Src]
		if p == nil {
			p = &webPic{}
			s.pics[pc.Src] = p
		}
		blank := p.size.X == 0 && (pc.W == 0 || pc.H == 0)
		if blank {
			unknown++
		}
		if p.img != nil || p.getting || p.bad || !near[pc.Src] && !(blank && unknown <= webPicsMax) {
			continue
		}
		p.getting = true
		w.getPic(a, s, pc.Src, p)
	}
}

func (w *webWin) getPic(a *bro, s *webStop, src string, p *webPic) {
	client, ctx, from := a.webClient(), s.ctx, s.addr
	slots, decode := a.web.pics, a.web.decode
	go func() {
		select {
		case slots <- struct{}{}:
			defer func() { <-slots }()
		case <-ctx.Done():
			return
		}
		var img *image.Gray
		var size image.Point
		err := webSafe(func() error {
			ctx, cancel := context.WithTimeout(ctx, time.Minute)
			defer cancel()
			u, err := url.Parse(src)
			if err != nil {
				return err
			}
			b, err := client.Picture(ctx, u, from)
			if err != nil {
				return err
			}
			decode <- struct{}{}
			defer func() { <-decode }()
			img, size, err = webDecode(b)
			return err
		})
		if ctx.Err() != nil { // the page was left
			return
		}
		a.Do(func() {
			if w.gone || ctx.Err() != nil {
				return
			}
			p.getting = false
			if err != nil {
				log.Printf("web: a picture: %v", err)
				p.bad = true
				return
			}
			p.img, p.at, p.size = img, nil, size
			w.picsIn(a)
		})
	}()
}

// webDecode reads a picture, gray on white, no bigger than the screen;
// and its own size.
func webDecode(b []byte) (*image.Gray, image.Point, error) {
	c, _, err := image.DecodeConfig(bytes.NewReader(b))
	if err != nil {
		return nil, image.Point{}, err
	}
	if c.Width <= 0 || c.Height <= 0 || c.Width > webPicArea/c.Height {
		return nil, image.Point{}, fmt.Errorf("%d×%d is too big a picture", c.Width, c.Height)
	}
	m, _, err := image.Decode(bytes.NewReader(b))
	if err != nil {
		return nil, image.Point{}, err
	}
	size := image.Pt(c.Width, c.Height)
	to := size
	if most := max(to.X, to.Y); most > webPicSide {
		to = image.Pt(max(1, to.X*webPicSide/most), max(1, to.Y*webPicSide/most))
	}
	g := image.NewGray(image.Rectangle{Max: to})
	for i := range g.Pix { // what's see-through is the paper
		g.Pix[i] = 255
	}
	xdraw.ApproxBiLinear.Scale(g, g.Rect, m, m.Bounds(), xdraw.Over, nil)
	return g, size, nil
}

// picsIn shows the pictures that came, in a moment, with those that come
// till then: each on its own would flash the page as many times.
func (w *webWin) picsIn(a *bro) {
	if w.settle {
		return
	}
	w.settle = true
	time.AfterFunc(webSettle, func() {
		a.Do(func() {
			w.settle = false
			if w.gone || w.stop() == nil {
				return
			}
			w.trimPics()
			if a.shows(w) && w.ex == nil {
				w.draw(a) // laid out again first, if a size is new
			}
		})
	})
}

// trimPics lets the pictures not shown go, if they're too many to keep.
func (w *webWin) trimPics() {
	s, n := w.stop(), 0
	for _, p := range s.pics {
		if p.img != nil {
			n += len(p.img.Pix)
		}
	}
	if n < webPicMem {
		return
	}
	shown := map[string]bool{}
	for _, pg := range w.seen() {
		for _, it := range pg.items {
			if it.Kind == book.ItemPicture {
				shown[it.Text] = true
			}
		}
	}
	for src, p := range s.pics {
		if !shown[src] {
			p.img, p.at = nil, nil
		}
	}
}
