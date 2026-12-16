package main

// The browser's going about: pages got, the way back and forward, the
// start page, the pictures.

import (
	"context"
	"errors"
	"fmt"
	"html"
	"image"
	"log"
	"net/url"
	"slices"
	"strings"
	"time"

	"hellobro/book"
	"hellobro/web"
	"hellobro/web/host"
)

const (
	webHome     = "about:home"
	webPush     = -1                      // get's: a new stop after the one shown
	webHopsMax  = 5                       // a page that sends you on, how often
	webKeepOpen = 4                       // the pages this many stops away stay open, to go back to at once
	webPicsMax  = 60                      // a page's pictures of unknown size, got at once; the others when they're near
	webPicMem   = 32 << 20                // a page's pictures', together
	webSettle   = 1200 * time.Millisecond // pictures that come are shown this often
	webSeenMax  = 60                      // the pages remembered for the start page
)

// webSeenPage is a page that was seen, for the start page, in
// hellobro.json.
type webSeenPage struct {
	URL   string  `json:"url"`
	Title string  `json:"title,omitempty"`
	At    int64   `json:"at"`              // when, Unix seconds
	Block int     `json:"block,omitempty"` // where it was left,
	Part  float64 `json:"part,omitempty"`  // and as its site has it: how far in
}

// webStop is a page on the way back or forward.
type webStop struct {
	addr, title string
	page        int  // in the pages' process; 0: to be got again
	scripts     int  // how many it has,
	runs        bool // and if they run
	state       int  // which of the page's own addresses it is (host.Event.N)
	alone       int  // how often it took us on by itself, since
	tapped      bool // it was tapped
	fresh       bool // a script made it another page: from its top
	said        bool // that it has little in it
	whole       bool
	changes     int      // how often its tree changed
	pos         book.Pos // the place in it,
	node        []int    // and the element there, which a change leaves where it is, with what it's in, from it out
	part        float64  // or how far in, as its site has it
	frag        string   // an anchor to go to, once it's laid out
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
	typed  string // as it was typed, if it was
	page   int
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
func (w *webWin) get(a *bro, addr string, at int) { w.getFrom(a, addr, at, 0, nil) }

// getTyped gets what somebody typed: an address, or words to look for.
func (w *webWin) getTyped(a *bro, line string) {
	if addr := web.Address(line); addr != "" {
		w.get(a, addr, webPush)
		if w.load != nil {
			w.load.typed = line
		}
	}
}

// getFrom gets it after hops of being sent on, with what a form sends.
func (w *webWin) getFrom(a *bro, addr string, at, hops int, post *web.Post) {
	if w.load != nil {
		w.load.cancel()
		w.load = nil
	}
	w.err, w.failed = "", ""
	h := a.webHost()
	if h == nil {
		w.err, w.failed = errNoHost.Error(), addr
		if a.shows(w) {
			w.draw(a)
		}
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	load := &webLoad{addr: addr, cancel: cancel, page: w.newPage(a)}
	w.load = load
	size := w.cssSize(a)
	args := host.OpenArgs{ID: load.page, Addr: addr, Post: post, Scripts: a.mem.WebScripts, W: size.X, H: size.Y}
	if s := w.stop(); s != nil {
		args.From = s.addr
	}
	if addr == webHome {
		args.HTML = a.webHomeHTML()
	} else {
		log.Print("web: getting a page") // not which: the log's copied about
	}
	go func() {
		defer cancel()
		o, err := h.Open(ctx, args)
		if errors.Is(err, context.DeadlineExceeded) {
			err = errors.New("it doesn't answer")
		}
		a.Do(func() { w.got(a, load, o, at, hops, err) })
	}()
	if a.shows(w) { // the bar says so
		w.draw(a)
	}
}

// got takes the page that came.
func (w *webWin) got(a *bro, load *webLoad, pg host.Opened, at, hops int, err error) {
	if w.gone || w.load != load {
		return
	}
	w.load = nil
	defer w.tidy(a)
	if err != nil {
		if to := web.Plain(load.typed, load.addr, err); to != "" {
			log.Printf("web: %v: by http, then", err)
			a.Notify("no https there that works: this is http, which others can read")
			w.get(a, to, at)
			return
		}
		if !errors.Is(err, context.Canceled) {
			log.Printf("web: %v", err)
			w.failed = load.addr
			if s := w.stop(); s != nil && s.page != 0 {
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
	if to := pg.Refresh; to != "" && hops < webHopsMax {
		w.getFrom(a, to, at, hops+1, nil)
		return
	}
	s := &webStop{addr: pg.Addr, title: pg.Title, page: load.page, scripts: pg.Scripts, runs: pg.Runs, alone: hops}
	if u, err := url.Parse(pg.Addr); err == nil {
		s.frag = u.Fragment
	}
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
		s.whole, s.pos, s.part = was.whole, was.pos, was.part
		if s.pos != (book.Pos{}) || s.part > 0 {
			s.frag = ""
		}
		w.stops[at], w.at = s, at
	} else {
		if s.frag == "" && (old == nil || old.addr == webHome) { // taken up again: where it was left
			s.pos.Block, s.part = a.webLeftAt(s.addr)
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
			s.page, s.node = 0, nil
		}
	}
	s := w.stop()
	for i, o := range w.stops { // the pictures of the one before and the next stay, the others' sizes
		if (i < w.at-1 || i > w.at+1) && (o.page == 0 || o.page != s.page) {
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
	w.lookStop()
	w.shown = w.shown && !w.asSite()
	w.turns = bookFlashEvery       // a new page: the old one's ghost goes
	a.wm.changed = time.Now()      // the layout's kept with the address each browser shows (wmKeep)
	if h := a.web.host; h != nil { // what those round it were shown with
		for _, o := range w.stops {
			if o.page != 0 && o.page != s.page {
				h.Leave(o.page)
			}
		}
	}
	defer w.tidy(a)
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
	if w.stops[n].page == 0 {
		w.get(a, w.stops[n].addr, n)
		return
	}
	if w.notePlace(a) {
		a.mem.save()
	}
	was := w.stop()
	was.leave()
	w.at = n
	if s := w.stop(); s.page == was.page && s.state != was.state && s.runs { // its scripts show it
		if h := a.webHost(); h != nil {
			h.Back(s.page, s.state)
		}
	}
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
	if w.asSite() {
		w.stops = append(w.stops[:w.at+1], w.atFrag(old, frag))
		w.at++
		a.wm.changed = time.Now()
		w.turns++
		w.draw(a) // the one shown stays till it's there
		return
	}
	b, ok := w.flow.IDs[frag]
	if frag == "top" && !ok {
		b, ok = 0, true
	}
	if !ok {
		a.Notify("that place isn't in what's shown (m: the whole page)")
		w.draw(a)
		return
	}
	w.stops = append(w.stops[:w.at+1], w.atFrag(old, frag))
	w.at++
	w.stop().frag = ""
	a.wm.changed = time.Now()
	w.goTo(book.Pos{Block: b})
	w.focus = ""
	w.needPics(a)
	w.draw(a)
}

// atFrag is stop s at an anchor of its page.
func (w *webWin) atFrag(old *webStop, frag string) *webStop {
	s := *old
	if i := strings.IndexByte(s.addr, '#'); i >= 0 {
		s.addr = s.addr[:i]
	}
	s.addr += "#" + (&url.URL{Fragment: frag}).EscapedFragment()
	s.frag, s.node, s.part = frag, nil, 0
	return &s
}

// event hears what happened in s, the page shown, by itself.
func (w *webWin) event(a *bro, s *webStop, e host.Event) {
	switch e.Kind {
	case host.Changed:
		w.changed(s.page)
		w.settled(a)
	case host.More:
		if w.asSite() {
			w.look.more++
			w.settled(a)
		}
	case host.Titled:
		s.title = e.Text
		a.webTitled(s)
		a.wmBar()
		if a.shows(w) {
			w.drawTitle(a)
		}
	case host.Went:
		w.went(a, s, e)
	case host.Go:
		w.goes(a, s, e.Act)
	case host.Says:
		a.Notify(e.Text)
	case host.Scripts:
		a.Notify(e.Text)
	}
}

// --- the start page, what was seen ---

func (a *bro) webRemember(s *webStop) {
	if s.addr == webHome || strings.HasPrefix(s.addr, "data:") {
		return
	}
	block, part := a.webLeftAt(s.addr)
	seen := slices.DeleteFunc(a.mem.WebSeen, func(p webSeenPage) bool { return p.URL == s.addr })
	a.mem.WebSeen = append([]webSeenPage{{URL: s.addr, Title: s.title, At: time.Now().Unix(), Block: block, Part: part}}, seen[:min(len(seen), webSeenMax-1)]...)
	a.mem.save()
}

// webTitled keeps s's title, which its scripts changed.
func (a *bro) webTitled(s *webStop) {
	if s.title == "" {
		s.title = web.Short(s.addr)
	}
	for i := range a.mem.WebSeen {
		if p := &a.mem.WebSeen[i]; p.URL == s.addr {
			p.Title = s.title // saved with the next page
		}
	}
}

// webLeftAt is the block addr was left at, and how far in that was as its
// site has it.
func (a *bro) webLeftAt(addr string) (int, float64) {
	for _, p := range a.mem.WebSeen {
		if p.URL == addr {
			return p.Block, p.Part
		}
	}
	return 0, 0
}

// notePlace notes where the page shown is left; true if that's news, to
// be saved.
func (w *webWin) notePlace(a *bro) bool {
	s := w.stop()
	if s == nil {
		return false
	}
	for i := range a.mem.WebSeen {
		if p := &a.mem.WebSeen[i]; p.URL == s.addr && (p.Block != s.pos.Block || p.Part != s.part) {
			p.Block, p.Part = s.pos.Block, s.part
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
	h, ctx, page := a.webHost(), s.ctx, s.page
	if h == nil {
		return
	}
	slots := a.web.pics
	go func() {
		select {
		case slots <- struct{}{}:
			defer func() { <-slots }()
		case <-ctx.Done():
			return
		}
		within, cancel := context.WithTimeout(ctx, time.Minute)
		defer cancel()
		img, size, err := h.Picture(within, page, src)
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

// picsIn shows the pictures that came, in a moment, with those that come
// till then: each on its own would flash the page as many times.
func (w *webWin) picsIn(a *bro) { w.settled(a) }

// settled shows what came in a moment, with what comes till then.
func (w *webWin) settled(a *bro) {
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
