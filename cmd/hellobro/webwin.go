package main

// The browser: web pages and HTML files in a window, a screenful at a
// time, set as books are (package book lays them out, in the reader's
// fonts). What a page is and shows is package web's; here it's drawn,
// turned and tapped. Getting pages and their pictures, and the way back,
// are webnav.go's, its ":" commands webex.go's. The page as its site means
// it to look is weblook.go's.
//
// The pages themselves live in a process of their own (webhost.go), and
// what's asked of them is asked aside: a long page takes the Kobo a while,
// and a page's scripts may take as long as they like.

import (
	"context"
	"fmt"
	"image"
	"log"
	"reflect"
	"slices"
	"strings"
	"time"

	xdraw "golang.org/x/image/draw"

	"hellobro/book"
	"hellobro/kobo"
	"hellobro/web"
	"hellobro/web/host"
)

const (
	webPxDefault = 30      // a little smaller than a book's: code's lines are long
	webFar       = 1 << 20 // turns enough for any page
)

type webWin struct {
	p    kobo.Panel
	bar  image.Rectangle
	area image.Rectangle // the text's
	btns []barBtn
	ui   *barUI

	stops  []*webStop // where it's been, the way back and forward (webnav.go)
	at     int        // the one shown
	load   *webLoad   // what's being got
	later  string     // an address to get once the window shows
	begun  bool       // it's being got
	err    string     // what went wrong, with no page to show
	failed string     // the address that did

	open map[int]bool // its pages in the process
	site bool         // pages are shown as their sites have them
	look webLook

	flow   *web.Flow // the page's, laid out in pages
	pages  []book.Page
	page   int
	laid   webLaid  // what they're laid out for
	laying *webLaid // and for what they're being, aside
	shown  bool     // the page is what the window shows: it stays while the next is laid out
	turns  int

	focus   string // the link Tab went to
	hints   *hints // the links' labels, while one's typed (webhints.go)
	g       bool   // a g was typed: gg, gt, gT
	settle  bool   // pictures came: shown in a moment, together (webPicsIn)
	ex      *exLine
	found   string // the words looked for last
	foundAt book.Pos
	gone    bool
}

// webLaid is all that a page's layout depends on.
type webLaid struct {
	page    int // its number
	changes int // its stop's count of them
	whole   bool
	sizes   int // how many pictures' sizes are known
	w, h    int
	st      bookStyle
	two     bool
}

func (w *webWin) Title() string {
	if s := w.stop(); s != nil && s.title != "" {
		return s.title
	}
	return "Browser"
}
func (w *webWin) Class() string    { return "hellobro" }
func (w *webWin) Instance() string { return "web" }

// openWeb opens the browser at addr ("": its start page) in a window.
func (a *bro) openWeb(addr string) { a.openWin(a.newWebWin(addr)) }

func (a *bro) newWebWin(addr string) *webWin {
	if addr == "" {
		addr = webHome
	}
	return &webWin{later: addr, site: a.mem.WebSite}
}

func (a *bro) webPx() int {
	if px := a.mem.WebPx; px >= bookPxMin && px <= bookPxMax {
		return px
	}
	return webPxDefault
}

// webStyle is how pages are set: as books, in their own size, and never
// justified.
func (a *bro) webStyle() bookStyle {
	st := a.bookStyle()
	return bookStyle{font: st.font, px: a.webPx(), leading: st.leading, margin: st.margin, ragged: true, noHyphs: st.noHyphs}
}

// --- the window ---

func (w *webWin) place(a *bro, p kobo.Panel) {
	p.Name = w.Title()
	a.dropHints(&w.hints, a.shows(w))
	w.p, w.btns, w.shown = p, nil, false
	if p.Outer.Empty() {
		return
	}
	body := p.Body
	in := body.Inset(kobo.Pad / 2)
	w.bar = image.Rect(in.Min.X, in.Min.Y, in.Max.X, in.Min.Y+barHeight())
	if a.barOff(w, "web") {
		w.bar = image.Rect(in.Min.X, body.Min.Y, in.Max.X, body.Min.Y)
	}
	mx, my := max(16, body.Dx()*bookMargins[a.webStyle().margin]/100), max(16, body.Dy()/60)
	w.area = image.Rect(body.Min.X+mx, w.bar.Max.Y+my, body.Max.X-mx, body.Max.Y-my)
	if w.later != "" && !w.begun { // after the windows are all placed
		w.begun = true
		go a.Do(func() {
			addr := w.later
			w.later = ""
			if !w.gone {
				w.get(a, addr, webPush)
			}
		})
	}
}

func (w *webWin) panel(a *bro) kobo.Panel {
	p := w.p
	p.Name = w.Title()
	return a.winPanel(p, a.focusedWin() == window(w))
}

func (w *webWin) drawTitle(a *bro) { a.DrawPanelTitle(w.panel(a), w.status()) }

func (w *webWin) status() string {
	if v := w.look.view; w.asSite() {
		if v == nil || v.Height <= v.H {
			return ""
		}
		return fmt.Sprintf("%d%%", min(100, (v.Y+v.H)*100/v.Height))
	}
	if len(w.pages) < 2 {
		return ""
	}
	return fmt.Sprintf("%d%%", (w.page+1)*100/len(w.pages))
}

func (w *webWin) layout(a *bro) {
	s := w.stop()
	if s == nil || s.page == 0 || w.area.Empty() {
		return
	}
	laid := webLaid{page: s.page, changes: s.changes, whole: s.whole, w: w.area.Dx(), h: w.area.Dy(), st: a.webStyle()}
	if w.area.Dx() > w.area.Dy() { // side by side, as a wide screen's lines are too long to read
		laid.two, laid.w = true, (w.area.Dx()-bookGutter)/2
	}
	sizes := s.sizes()
	laid.sizes = len(sizes)
	if w.flow != nil && laid == w.laid || w.laying != nil && *w.laying == laid {
		return
	}
	w.laying = &laid
	flow := w.flow
	if w.laid.page != laid.page || w.laid.changes != laid.changes || w.laid.whole != laid.whole {
		flow = nil
	}
	set, faces := laid.st.settings(image.Pt(laid.w, laid.h), ""), a.bookFaces().clone()
	h := a.webHost()
	go func() {
		t := time.Now()
		var pages []book.Page
		err := webSafe(func() (err error) {
			if flow == nil && h == nil {
				return errNoHost
			}
			if flow == nil {
				if flow, err = h.Flow(context.Background(), laid.page, laid.whole); err != nil {
					return err
				}
			}
			said := map[string]image.Point{}
			for _, p := range flow.Pics {
				said[p.Src] = image.Pt(p.W, p.H)
			}
			pages = book.Layout(&flow.Chapter, set, faces, func(src string) image.Point { return picSize(said[src], sizes[src]) })
			return nil
		})
		log.Printf("web: %d pages in %v", len(pages), time.Since(t).Round(time.Millisecond))
		a.Do(func() { w.laidOut(a, laid, flow, pages, err) })
	}()
}

// picSize is the size to show a picture in: as the page says, what it
// doesn't say as the picture is; 0×0 if neither's known yet.
func picSize(said, is image.Point) image.Point {
	switch {
	case said.X > 0 && said.Y > 0:
		return said
	case is.X <= 0 || is.Y <= 0:
		return image.Point{}
	case said.X > 0:
		return image.Pt(said.X, max(1, is.Y*said.X/is.X))
	case said.Y > 0:
		return image.Pt(max(1, is.X*said.Y/is.Y), said.Y)
	}
	return is
}

func (w *webWin) laidOut(a *bro, laid webLaid, flow *web.Flow, pages []book.Page, err error) {
	if w.gone || w.laying == nil || *w.laying != laid { // closed, or another page or size is wanted now
		return
	}
	w.laying = nil
	if err == host.ErrGone { // webGone says it
		return
	}
	if err != nil {
		log.Printf("web: %v", err)
		a.Notify("can't lay the page out: " + err.Error())
		flow, pages = &web.Flow{}, nil
	}
	was, frag := w.laid, w.stop().frag
	was.changes = laid.changes
	if w.shown && frag == "" && was == laid && !w.stop().fresh && w.flow != nil && reflect.DeepEqual(w.flow.Blocks, flow.Blocks) {
		w.flow, w.pages, w.laid = flow, pages, laid // a script changed nothing that shows
		w.drawBar(a)
		a.Mark(w.bar, true)
		return
	}
	if w.laid.page != laid.page || w.laid.changes != laid.changes || w.laid.whole != laid.whole {
		w.focus = "" // the links are numbered anew
	}
	w.flow, w.pages, w.laid = flow, pages, laid
	w.stop().fresh = false
	w.findPlace()
	w.needPics(a)
	w.little(a)
	if a.shows(w) {
		w.draw(a)
	}
}

// findPlace finds the page the stop's place is on: an anchor gone to, or
// else the element that was there, wherever it is now.
func (w *webWin) findPlace() {
	s := w.stop()
	if s.frag != "" {
		if b, ok := w.flow.IDs[s.frag]; ok {
			s.pos, s.node = book.Pos{Block: b}, nil
		}
		s.part = 0
		s.frag = ""
	}
	for _, n := range s.node {
		i := slices.Index(w.flow.Nodes, n)
		if i < 0 {
			continue
		}
		if s.pos.Block < len(w.flow.Nodes) && w.flow.Nodes[s.pos.Block] == n {
			i = s.pos.Block // of several blocks of it, the same one
		}
		if i != s.pos.Block {
			s.pos = book.Pos{Block: i}
		}
		break
	}
	w.goTo(s.pos)
}

// goTo shows the page pos is on, and keeps the place.
func (w *webWin) goTo(pos book.Pos) {
	w.page = book.PageAt(w.pages, pos)
	if w.laid.two {
		w.page -= w.page % 2
	}
	s := w.stop()
	s.pos, s.node = pos, nil
	if pos.Block >= 0 && pos.Block < len(w.flow.Nodes) {
		s.node = []int{w.flow.Nodes[pos.Block]}
	}
}

// webSeen is a page of the two that may show, and where.
type webSeen struct {
	items []book.Item
	at    image.Point
}

func (w *webWin) seen() []webSeen {
	if w.page >= len(w.pages) {
		return nil
	}
	ps := []webSeen{{w.pages[w.page].Items, w.area.Min}}
	if w.laid.two && w.page+1 < len(w.pages) {
		ps = append(ps, webSeen{w.pages[w.page+1].Items, w.area.Min.Add(image.Pt(w.laid.w+bookGutter, 0))})
	}
	return ps
}

func (w *webWin) draw(a *bro) {
	p := w.panel(a)
	if p.Outer.Empty() {
		return
	}
	a.dropHints(&w.hints, a.shows(w)) // what they're on may be gone
	s := w.stop()
	if s != nil && s.page != 0 && w.asSite() {
		w.drawSite(a)
		return
	}
	w.layout(a)
	if w.laying != nil && w.shown { // the page shown stays till the next is laid out
		w.drawBar(a)
		a.Mark(w.bar, true)
		if w.ex != nil {
			a.drawEx(a.exStrip(p.Body), w.ex, w.exCmds(a))
		}
		return
	}
	w.shown = false
	a.DrawPanel(p, w.status())
	body := p.Body
	a.C.Fill(body, kobo.White)
	note := func(s string, ink uint8) {
		a.C.Text(a.F.Body, image.Rect(w.area.Min.X, w.area.Min.Y, w.area.Max.X, w.area.Min.Y+40), kobo.Fit(a.F.Body, s, w.area.Dx()), ink, kobo.AlignLeft)
	}
	w.drawBar(a)
	switch {
	case s == nil || s.page == 0:
		if w.load != nil || w.later != "" {
			if w.addr() != webHome { // ours is there in no time
				note("getting "+web.Short(w.addr())+"…", kobo.Mid)
			}
		} else if w.err != "" {
			note(w.err, kobo.Dark)
			a.C.Text(a.F.Small, image.Rect(w.area.Min.X, w.area.Min.Y+48, w.area.Max.X, w.area.Min.Y+88), "r: again · o: another address", kobo.Mid, kobo.AlignLeft)
		}
	case w.laying != nil:
		note("laying out…", kobo.Mid)
	case len(w.pages) == 0 || len(w.pages) == 1 && len(w.pages[0].Items) == 0:
		switch {
		case s.scripts > 0 && !s.runs:
			note("this page is made by its scripts (s: run them)", kobo.Mid)
		case s.runs:
			note("nothing to read here yet; its scripts may be at it still", kobo.Mid)
		default:
			note("nothing to read on this page (v: as the site has it)", kobo.Mid)
		}
		w.shown = true
	default:
		for _, pg := range w.seen() {
			w.drawItems(a, pg)
		}
		w.shown = true
	}
	if w.ex != nil {
		a.drawEx(a.exStrip(body), w.ex, w.exCmds(a))
	}
	if w.turns >= bookFlashEvery && w.shown {
		w.turns = 0
		a.MarkFlash(body)
	} else {
		a.Mark(body, true)
	}
}

func (w *webWin) drawItems(a *bro, pg webSeen) {
	faces, c := a.bookFaces(), a.C
	clip := w.p.Body
	for i := range pg.items {
		it := &pg.items[i]
		box := itemBox(it).Add(pg.at)
		switch it.Kind {
		case book.ItemText:
			c.TextAt(faces.Face(it.Style, it.Px), pg.at.X+it.X, pg.at.Y+it.Y, it.Text, kobo.Black, clip)
			if it.Link != "" {
				y := pg.at.Y + it.Y + max(3, it.Px/8)
				c.Fill(image.Rect(box.Min.X, y, box.Max.X, y+max(1, it.Px/20)).Intersect(clip), kobo.Dark)
			}
		case book.ItemRule:
			c.Fill(box.Intersect(clip), kobo.Dark)
		case book.ItemPicture:
			if g := w.stop().pics[it.Text].scaled(box.Size()); g != nil {
				kobo.CopyGray(c.Gray, box.Intersect(clip), g, image.Point{})
			} else { // on its way
				c.Frame(box.Intersect(clip), 1, kobo.Mid)
			}
		}
		if it.Link != "" && it.Link == w.focus {
			c.Frame(box.Inset(-4).Intersect(clip), 3, kobo.Black)
		}
	}
}

// scaled is the picture in a size, kept; nil if it isn't here.
func (p *webPic) scaled(size image.Point) *image.Gray {
	if p == nil || p.img == nil || size.X <= 0 || size.Y <= 0 {
		return nil
	}
	if p.at == nil || p.at.Rect.Size() != size {
		p.at = image.NewGray(image.Rectangle{Max: size})
		xdraw.ApproxBiLinear.Scale(p.at, p.at.Rect, p.img, p.img.Rect, xdraw.Src, nil)
	}
	return p.at
}

// --- the bar ---

func (w *webWin) barTools() (tools []barBtn, drops []string) {
	return []barBtn{{id: "back"}, {id: "forward"}, {id: "reload"}, {id: "whole"}, {id: "site"}, {id: "scripts", label: "JS"}}, []string{"whole", "forward", "reload", "scripts", "site"}
}

func (w *webWin) counter() string {
	n := len(w.pages)
	if v := w.look.view; w.asSite() {
		switch {
		case v == nil || w.look.doing != nil:
			return "…"
		case v.Height <= v.H:
			return "all of it"
		}
		return fmt.Sprintf("%d%%", min(100, (v.Y+v.H)*100/v.Height))
	}
	switch {
	case n == 0 || w.laying != nil:
		return "…"
	case w.laid.two && w.page+1 < n:
		return fmt.Sprintf("%d–%d / %d", w.page+1, w.page+2, n)
	}
	return fmt.Sprintf("%d / %d", w.page+1, n)
}

func (w *webWin) drawBar(a *bro) {
	w.btns = nil
	if !w.bar.Empty() {
		tools, drops := w.barTools()
		sample := "999 / 999"
		if w.laid.two {
			sample = "999–999 / 999"
		}
		w.btns = layTop(a, w.bar, tools, drops, kobo.TextWidth(a.F.Small, sample))
	}
	if w.ui == nil {
		w.ui = newBarUI(a, func() []barItem { return w.barItems(a) }, func(id string) { w.barPress(a, id) })
	}
	w.ui.put(a, w.bar, true)
}

// barItems are the buttons, the counter, and between them the address,
// a button too: a tap types another.
func (w *webWin) barItems(a *bro) []barItem {
	var items []barItem
	s := w.stop()
	for _, b := range w.btns {
		on := b.id == "whole" && s != nil && s.whole && !w.asSite() || b.id == "site" && w.site || b.id == "scripts" && s != nil && s.runs
		off := b.id == "back" && w.at == 0 || b.id == "forward" && w.at+1 >= len(w.stops) ||
			b.id == "prev" && w.atStart() || b.id == "next" && w.atEnd() || b.id == "whole" && w.asSite() || b.id == "scripts" && (s == nil || s.scripts == 0)
		items = append(items, barItem{id: b.id, r: b.r, paint: func(c kobo.Canvas, r image.Rectangle) {
			b.r = r
			drawBarBtn(c, a, b, on, off, func(c kobo.Canvas, r image.Rectangle, ink, bg uint8) bool {
				m, h := r.Min.Add(r.Max).Div(2), r.Dy()/4
				switch b.id {
				case "back":
					c.Text(a.F.Panel, r, "‹", ink, kobo.AlignCenter)
				case "forward":
					c.Text(a.F.Panel, r, "›", ink, kobo.AlignCenter)
				case "whole": // ☰: the menus
					for k := -1; k <= 1; k++ {
						c.Fill(image.Rect(m.X-h, m.Y+k*h*2/3-1, m.X+h, m.Y+k*h*2/3+2), ink)
					}
				case "site": // a page with its site's bar and columns
					box := image.Rect(m.X-h-h/4, m.Y-h, m.X+h+h/4, m.Y+h)
					c.Frame(box, 2, ink)
					c.Fill(image.Rect(box.Min.X, box.Min.Y, box.Max.X, box.Min.Y+h/2), ink)
					c.Fill(image.Rect(box.Min.X+box.Dx()/3, box.Min.Y, box.Min.X+box.Dx()/3+2, box.Max.Y), ink)
				case "reload":
					if w.load != nil { // stop: ×
						c.Line(image.Pt(m.X-h, m.Y-h), image.Pt(m.X+h, m.Y+h), 1, ink, r)
						c.Line(image.Pt(m.X-h, m.Y+h), image.Pt(m.X+h, m.Y-h), 1, ink, r)
					} else {
						drawIcon(c, noteIcon("turn"), r, ink, bg)
					}
				default:
					return false
				}
				return true
			})
		}})
	}
	items = append(items, barItem{r: barCounter(w.btns, w.bar, false), paint: func(c kobo.Canvas, r image.Rectangle) {
		c.Text(a.F.Small, r, kobo.Fit(a.F.Small, w.counter(), r.Dx()), kobo.Black, kobo.AlignCenter)
	}})
	if n := len(w.btns); n > 2 {
		gap := image.Rect(w.btns[n-3].r.Max.X+barGap, w.bar.Min.Y+4, w.btns[n-1].r.Min.X-barGap, w.bar.Max.Y-4)
		text, ink := "an address, or words to look for", uint8(kobo.Mid)
		if addr := w.addr(); addr != "" && addr != webHome {
			text, ink = web.Short(addr), kobo.Black
		}
		if w.load != nil {
			text, ink = "getting "+web.Short(w.load.addr)+"…", kobo.Mid
		}
		if gap.Dx() >= 120 {
			items = append(items, barItem{id: "address", r: gap, paint: func(c kobo.Canvas, r image.Rectangle) {
				c.Frame(r, 2, kobo.Mid)
				in := image.Rect(r.Min.X+14, r.Min.Y, r.Max.X-10, r.Max.Y)
				c.Text(a.F.Small, in, kobo.Fit(a.F.Small, text, in.Dx()), ink, kobo.AlignLeft)
			}})
		}
	}
	return items
}

func (w *webWin) inkBodies(a *bro) []inkBody {
	if w.ui != nil && w.ui.shows(w.bar) && !w.p.Outer.Empty() && a.shows(w) {
		return []inkBody{w.ui}
	}
	return nil
}

func (w *webWin) barPress(a *bro, id string) {
	switch id {
	case "back":
		w.back(a, -1)
	case "forward":
		w.back(a, 1)
	case "reload":
		w.reload(a)
	case "whole":
		w.flipWhole(a)
	case "site":
		w.flipSite(a)
	case "scripts":
		w.exDo(a, "scripts")
	case "address":
		w.exOpen(a, "open ")
	case "prev":
		w.turn(a, -1)
	case "next":
		w.turn(a, 1)
	}
}

// flipWhole shows the page with its menus, or only its text.
func (w *webWin) flipWhole(a *bro) {
	s := w.stop()
	if s == nil || s.page == 0 || w.asSite() {
		return
	}
	s.whole = !s.whole
	w.draw(a)
	a.Notify(map[bool]string{true: "the whole page, its menus too", false: "only the page's text"}[s.whole])
}

// --- turning, tapping ---

func (w *webWin) step() int {
	if w.laid.two {
		return 2
	}
	return 1
}

func (w *webWin) atEnd() bool {
	if v := w.look.view; w.asSite() {
		return v == nil || v.Y+v.H >= v.Height
	}
	return w.page+w.step() >= len(w.pages)
}

func (w *webWin) atStart() bool {
	if v := w.look.view; w.asSite() {
		return v == nil || v.Y == 0
	}
	return w.page == 0
}

// turn goes d screenfuls on, or back.
func (w *webWin) turn(a *bro, d int) {
	if w.asSite() {
		w.lookTurn(a, d)
		return
	}
	if w.flow == nil || w.laying != nil || len(w.pages) == 0 {
		return
	}
	n := w.page + d*w.step()
	last := len(w.pages) - 1
	if w.laid.two {
		last -= last % 2
	}
	if n = max(0, min(n, last)); n == w.page {
		return
	}
	w.goTo(w.pages[n].Start)
	w.page, w.focus = n, "" // not PageAt's: a block may start where another page does
	w.turns++
	w.needPics(a)
	w.draw(a)
}

func (w *webWin) linkAt(p image.Point) string {
	best, far := "", 1<<30
	for _, pg := range w.seen() {
		if link, d := linkNear(pg.items, p.Sub(pg.at)); d < far {
			best, far = link, d
		}
	}
	return best
}

// follow taps link: shown pressed at once, as what it does may take a
// while.
func (w *webWin) follow(a *bro, link string) {
	n := w.flow.Target(link)
	if n == 0 || w.stop() == nil {
		return
	}
	for _, pg := range w.seen() {
		for i := range pg.items {
			if pg.items[i].Link == link {
				r := itemBox(&pg.items[i]).Add(pg.at).Inset(-2).Intersect(w.p.Body)
				invertGray(a.C.Gray, r)
				a.Mark(r, false)
			}
		}
	}
	w.click(a, n, nil)
}

func invertGray(g *image.Gray, r image.Rectangle) {
	r = r.Intersect(g.Rect)
	for y := r.Min.Y; y < r.Max.Y; y++ {
		row := g.Pix[g.PixOffset(r.Min.X, y):g.PixOffset(r.Max.X, y)]
		for i := range row {
			row[i] = ^row[i]
		}
	}
}

// tabLink goes d links on from the one in focus, on the pages shown.
func (w *webWin) tabLink(a *bro, d int) {
	if w.asSite() {
		w.lookTab(a, d)
		return
	}
	if w.laying != nil {
		return
	}
	var links []string
	for _, pg := range w.seen() {
		for _, it := range pg.items {
			if it.Link != "" && !slices.Contains(links, it.Link) {
				links = append(links, it.Link)
			}
		}
	}
	if len(links) == 0 {
		return
	}
	i := slices.Index(links, w.focus)
	switch {
	case i < 0 && d < 0:
		i = len(links) - 1
	case i < 0:
		i = 0
	default:
		i = (i + d + len(links)) % len(links)
	}
	w.focus = links[i]
	w.draw(a)
}

func (w *webWin) press(a *bro, code uint16, value int32) bool {
	m := &a.tv.mods
	if value != 0 && w.ex == nil {
		switch {
		case m.alt && !m.ctrl && !m.meta && code == 105, m.alt && !m.ctrl && !m.meta && code == 106: // as every browser's
			w.back(a, map[uint16]int{105: -1, 106: 1}[code])
			return true
		case m.ctrl && !m.alt && !m.meta && code == 38: // Ctrl+L
			w.exOpen(a, "open ")
			return true
		}
	}
	if m.ctrl || m.alt || m.meta || value == 0 {
		return false
	}
	ch, _ := kobo.KeyChar(code, m.shift, m.caps)
	if e := w.ex; e != nil {
		done, ok := exKey(e, code, ch)
		if !done {
			a.drawEx(a.exStrip(w.p.Body), e, w.exCmds(a))
			return true
		}
		w.ex = nil
		a.vkAsk(false)
		switch {
		case ok && e.do != nil:
			e.do(e.text)
		case ok:
			w.exDo(a, e.text)
		}
		if !w.gone && !a.overlay() {
			w.shown = w.shown && !w.asSite() // the line was over it
			w.draw(a)
		}
		return true
	}
	if a.hintKey(&w.hints, code, ch, value) || w.gKeys(a, code, ch) {
		return true
	}
	switch {
	case ch == ":":
		w.exOpen(a, "")
	case ch == "/":
		w.exOpen(a, "/")
	case ch == "f" || ch == "F" || ch == "Y": // a link by its letters
		w.startHints(a, ch)
	case ch == "y":
		a.copyText(w.addr(), "")
	case ch == "o":
		w.exOpen(a, "open ")
	case ch == "t":
		w.exOpen(a, "tab ")
	case ch == "e": // the address shown, to change its end
		w.exOpen(a, "open "+strings.TrimPrefix(w.addr(), webHome))
	case ch == "?":
		a.showSheet("Browser: keys and commands", webKeys, w.exCmds(a))
	case code == kobo.KeyTab:
		w.tabLink(a, map[bool]int{false: 1, true: -1}[m.shift])
	case code == kobo.KeyEnter:
		if w.asSite() {
			if w.look.spot != 0 && w.look.view != nil && w.look.doing == nil {
				w.lookPress(a, w.look.spot)
			}
		} else if w.focus != "" && w.laying == nil {
			w.follow(a, w.focus)
		}
	case code == kobo.KeyEsc:
		if w.load != nil {
			w.stopLoading(a)
		} else if w.focus != "" || w.look.spot != 0 {
			w.focus, w.look.spot, w.shown = "", 0, false
			w.draw(a)
		}
	case code == kobo.KeyBackspace || ch == "H":
		w.back(a, -1)
	case ch == "L":
		w.back(a, 1)
	case ch == "r":
		w.reload(a)
	case ch == "m":
		w.flipWhole(a)
	case ch == "v":
		w.flipSite(a)
	case ch == "s":
		w.exDo(a, "scripts")
	case ch == "q":
		w.get(a, webHome, webPush)
	case code == kobo.KeySpace || code == 106 || code == 109 || code == 108 || ch == "j" || ch == "l" || ch == "n":
		w.turn(a, 1)
	case code == 105 || code == 104 || code == 103 || ch == "k" || ch == "h" || ch == "p":
		w.turn(a, -1)
	case code == 102: // Home
		w.turn(a, -webFar)
	case code == 107 || ch == "G": // End
		w.turn(a, webFar)
	case ch == "+" || ch == "=":
		if w.asSite() {
			a.setWebZoom(a.zoomStep(1))
		} else {
			a.setWebPx(a.webPx() + bookPxStep)
		}
	case ch == "-":
		if w.asSite() {
			a.setWebZoom(a.zoomStep(-1))
		} else {
			a.setWebPx(a.webPx() - bookPxStep)
		}
	default:
		return false
	}
	return true
}

// setWebPx sets every page in another size.
func (a *bro) setWebPx(px int) {
	a.mem.WebPx = max(bookPxMin, min(bookPxMax, px))
	a.mem.save()
	a.webRestyle()
	a.Notify(fmt.Sprintf("%d px", a.webPx()))
}

// webRestyle draws the browsers again, as pages are set now.
func (a *bro) webRestyle() {
	for _, win := range a.windows() {
		if w, ok := win.(*webWin); ok {
			w.place(a, w.p)
			if a.shows(w) {
				w.draw(a)
			}
		}
	}
}

// tap: a link under it; else the left third back, the rest on.
func (w *webWin) tap(a *bro, p image.Point) {
	body := w.p.Body
	if !p.In(body) {
		return
	}
	if w.ex != nil { // elsewhere: the line's left
		w.ex = nil
		a.vkAsk(false)
		w.shown = w.shown && !w.asSite()
		w.draw(a)
		return
	}
	if p.In(w.bar) { // its buttons are ink's
		return
	}
	a.dropHints(&w.hints, a.shows(w))
	if w.asSite() {
		w.lookTap(a, p)
		return
	}
	link := ""
	if w.shown && w.laying == nil { // else it's the page before, still
		link = w.linkAt(p)
	}
	switch {
	case link != "":
		w.follow(a, link)
	case p.X < body.Min.X+body.Dx()/3:
		w.turn(a, -1)
	default:
		w.turn(a, 1)
	}
}

// swipe: across, the page turned; a text's as a book's.
func (w *webWin) swipe(a *bro, from, to image.Point) {
	d := to.Sub(from)
	if kobo.Abs(d.X) < 60 || kobo.Abs(d.X) <= 2*kobo.Abs(d.Y) {
		return
	}
	if d.X < 0 {
		w.turn(a, 1)
	} else {
		w.turn(a, -1)
	}
}

func (w *webWin) closing(a *bro) {
	if w.ex != nil {
		w.ex = nil
		a.vkAsk(false)
	}
	w.gone = true
	if w.notePlace(a) {
		a.mem.save()
	}
	if w.load != nil {
		w.load.cancel()
	}
	if s := w.stop(); s != nil {
		s.leave()
	}
	w.lookStop()
	w.load, w.stops = nil, nil
	w.tidy(a)
	a.webIdle()
	w.place(a, kobo.Panel{})
}

// webSafe runs f, a page's work: what it trips over in a page from who
// knows where is an error, not the end of hellobro and its terminals.
func webSafe(f func() error) (err error) {
	defer func() {
		if r := recover(); r != nil {
			log.Printf("web: %v", r)
			err = fmt.Errorf("something's wrong with the page (%s)", strings.SplitN(fmt.Sprint(r), "\n", 2)[0])
		}
	}()
	return f()
}
