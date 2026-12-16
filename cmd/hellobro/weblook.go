package main

// A page as its site means it to look (package look, in the pages' process):
// its columns, its colours in grays, a windowful at a time. It takes the
// Kobo a while, so a book's way (webwin.go) is what a page opens in unless
// this was asked for; the key v goes between them, and the place stays.

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"log"
	"slices"
	"time"

	"hellobro/kobo"
	"hellobro/web/host"
)

const (
	webZoomDefault = 150 // percent: the panel's pixels are small
	webSpotReach   = 36  // px: a link's no smaller than this to a finger
)

var webZooms = []int{75, 100, 125, 150, 175, 200, 250, 300}

// webLook is a page's windowful, as its site means it, and what's being
// made of the next.
type webLook struct {
	view  *host.View
	of    lookSpec // what it was made for
	doing *lookSpec
	stop  func() // what's being done
	there bool   // which goes to the stop's anchor
	turns int    // to go when it's drawn
	told  bool   // that it's still being laid out
	spot  int    // the element Tab went to
	more  int    // how often pictures came late
	left  bool   // it's shown as a book meanwhile
}

// lookSpec is all that the look of a page depends on.
type lookSpec struct {
	page, changes, more int
	size                image.Point
	zoom                int
}

func (a *bro) webZoom() int {
	if z := a.mem.WebZoom; slices.Contains(webZooms, z) {
		return z
	}
	return webZoomDefault
}

// asSite says if the stop shown is to be shown as its site has it: not our
// own start page.
func (w *webWin) asSite() bool {
	s := w.stop()
	return w.site && s != nil && s.addr != webHome
}

// siteArea is where it shows: all the window but the bar. Full screen it's
// as wide as in a frame, so that it needn't be laid out again for that; the
// slivers beside it are as its edges are (siteSides).
func (w *webWin) siteArea() image.Rectangle {
	r := w.p.Body
	if !w.bar.Empty() {
		r.Min.Y = w.bar.Max.Y + 4
	}
	if w.p.Body == w.p.Outer && r.Min.X == 0 && !r.Empty() {
		in := wmGap + kobo.PanelBorder // half at the screen's edge, half round the window
		r.Min.X, r.Max.X = r.Min.X+in, r.Max.X-in
	}
	return r
}

// siteSides has the pixels at the edges of r go on to those of body.
func siteSides(g *image.Gray, r, body image.Rectangle) {
	r = r.Intersect(g.Rect)
	body = body.Intersect(g.Rect)
	if r.Empty() {
		return
	}
	for y := r.Min.Y; y < r.Max.Y; y++ {
		row := g.Pix[g.PixOffset(0, y):][:g.Rect.Dx()]
		for x := body.Min.X; x < r.Min.X; x++ {
			row[x] = row[r.Min.X]
		}
		for x := r.Max.X; x < body.Max.X; x++ {
			row[x] = row[r.Max.X-1]
		}
	}
}

func (w *webWin) lookStop() {
	if w.look.stop != nil {
		w.look.stop()
	}
	w.look = webLook{more: w.look.more}
}

// flipSite shows the page as its site has it, or as a book.
func (w *webWin) flipSite(a *bro) {
	w.setSite(a, !w.site)
	a.mem.WebSite = w.site
	a.mem.save()
	a.Notify(map[bool]string{true: "as the site has it (v: as a book)", false: "as a book (v: as the site has it)"}[w.site])
}

func (w *webWin) setSite(a *bro, site bool) {
	if w.site == site {
		return
	}
	w.site = site
	if w.look.doing != nil && w.look.doing.page == w.stop().page { // it may take long, and be wanted again: it goes on
		w.look.left, w.look.view, w.look.turns = true, nil, 0
	} else {
		w.lookStop()
	}
	w.focus, w.shown, w.turns = "", false, bookFlashEvery
	if s := w.stop(); s != nil && !site && w.flow != nil && w.laid.page == s.page && s.page != 0 {
		w.findPlace()
	}
	if a.shows(w) {
		w.draw(a)
	}
}

func (w *webWin) lookWant(a *bro) lookSpec {
	s := w.stop()
	return lookSpec{s.page, s.changes, w.look.more, w.siteArea().Size(), a.webZoom()}
}

// lookLay has the page laid out for the window, if it isn't.
func (w *webWin) lookLay(a *bro) {
	s := w.stop()
	if s == nil || s.page == 0 || w.siteArea().Empty() {
		return
	}
	want := w.lookWant(a)
	if w.look.view != nil && w.look.of == want && s.frag == "" || w.look.doing != nil && *w.look.doing == want {
		return
	}
	if d := w.look.doing; d != nil && w.look.there && d.page == want.page && d.size == want.size && d.zoom == want.zoom {
		return // a script or a late picture changed the page: begun again each time, it might never be done
	}
	args := host.LookArgs{W: want.size.X, H: want.size.Y, Zoom: float64(want.zoom) / 100, Frag: s.frag, Part: s.part}
	if len(s.node) > 0 {
		args.Nodes = s.node
	}
	if w.look.of.page == want.page && w.look.of.size == want.size && w.look.of.zoom == want.zoom && w.look.view != nil {
		args.Y, args.Nodes = w.look.view.Y, nil // only what's on the page changed
		if s.fresh {
			args.Y = 0
		}
	}
	first := w.look.view == nil
	w.lookDo(a, want, func(ctx context.Context, h *host.Host) (*host.View, error) {
		if args := args; first {
			args.First = true
			v, err := h.Look(ctx, s.page, args)
			if err != nil || !v.Partial {
				return v, err
			}
			a.Do(func() { w.lookEarly(a, s, want, v) })
		}
		return h.Look(ctx, s.page, args)
	})
	w.look.there = true
}

// lookEarly shows v, of a page still being laid out.
func (w *webWin) lookEarly(a *bro, s *webStop, want lookSpec, v *host.View) {
	if w.gone || w.look.left || w.look.view != nil || w.stop() != s || w.look.doing == nil || *w.look.doing != want {
		return
	}
	w.look.view, w.look.of = v, want
	if a.shows(w) {
		w.shown = false
		w.draw(a)
	}
}

// lookDo has the process make a view, and shows it when it's there.
func (w *webWin) lookDo(a *bro, want lookSpec, do func(context.Context, *host.Host) (*host.View, error)) {
	if w.look.stop != nil {
		w.look.stop()
	}
	h := a.webHost()
	if h == nil {
		a.Notify(errNoHost.Error())
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	w.look.doing, w.look.stop, w.look.there, w.look.left, w.look.told = &want, cancel, false, false, false
	t := time.Now()
	doing := w.look.doing
	go func() {
		v, err := do(ctx, h)
		a.Do(func() {
			cancel()
			if w.gone || w.look.doing != doing { // something else is wanted now
				return
			}
			w.look.doing, w.look.stop = nil, nil
			if w.look.left { // the process has it now, for when it's wanted
				w.lookStop()
				if w.asSite() && a.shows(w) {
					w.draw(a)
				}
				return
			}
			if err != nil {
				w.look.turns = 0
				if w.look.view != nil && w.look.view.Partial {
					w.look.view = nil
				}
				if !ctxDone(err) {
					log.Printf("web: as its site has it: %v", err)
					w.lookFailed(a, err)
				}
				return
			}
			if d := time.Since(t); d > 300*time.Millisecond {
				log.Printf("web: shown in %v", d.Round(time.Millisecond))
			}
			s := w.stop()
			if w.look.there {
				s.frag, s.part, s.fresh = "", 0, false
			}
			if was := w.look.view; was != nil && w.shown && w.look.turns == 0 && was.Y == v.Y && (was.Height == v.Height || was.Partial) && bytes.Equal(was.Pix, v.Pix) {
				w.look.view, w.look.of = v, want // a script changed nothing that shows, or it was shown early
				w.lookAt(a, s)
				w.drawBar(a)
				a.Mark(w.bar, true)
				return
			}
			w.look.view, w.look.of = v, want
			w.lookAt(a, s)
			if n := w.look.turns; n != 0 { // turned meanwhile: on to there
				w.look.turns = 0
				if w.lookTurn(a, n) {
					return
				}
			}
			if a.shows(w) {
				w.shown = false
				w.draw(a)
			}
		})
	}()
}

// lookFailed goes back to the book's way, which nearly always works.
func (w *webWin) lookFailed(a *bro, err error) {
	if err == host.ErrGone || w.look.view != nil { // webGone says it; or the one shown stays
		return
	}
	a.Notify("can't show it as the site has it: " + err.Error())
	w.setSite(a, false)
}

// lookAt keeps the place the view is at.
func (w *webWin) lookAt(a *bro, s *webStop) {
	v := w.look.view
	if len(v.At) > 0 {
		s.node = v.At
	}
	if v.Height > v.H {
		s.part = float64(v.Y) / float64(v.Height)
	}
	w.look.spot = 0
}

// lookGo shows the windowful from y on.
func (w *webWin) lookGo(a *bro, y int) {
	s := w.stop()
	w.lookDo(a, w.look.of, func(ctx context.Context, h *host.Host) (*host.View, error) { return h.Draw(ctx, s.page, y) })
}

// lookTurn goes d windowfuls on, or back; false if it's there already.
func (w *webWin) lookTurn(a *bro, d int) bool {
	v := w.look.view
	if v == nil {
		return false
	}
	if w.look.doing != nil {
		if !w.look.there {
			w.look.turns = turnsWaiting(w.look.turns, d)
		} else if !w.look.told { // it may be long: turns kept for then would come when they aren't wanted any more
			w.look.told = true
			a.Notify("still laying the page out…")
		}
		return true
	}
	y := v.Y
	switch {
	case d > 100:
		y = v.Height
	case d < -100:
		y = 0
	case d > 0:
		y = v.Next
	case d < 0:
		y = v.Prev
	}
	if y = max(0, min(y, v.Height-v.H)); y == v.Y {
		return false
	}
	if d > 1 && d <= 100 || d < -1 && d >= -100 {
		w.look.turns = d - d/max(d, -d)
	}
	w.turns++
	w.lookGo(a, y)
	return true
}

// turnsWaiting is what's left to turn after one more key or tap, d, while a
// windowful is being drawn: one turn waits, no more, or they'd go on long
// after the last tap. One the other way stops those waiting.
func turnsWaiting(n, d int) int {
	switch {
	case n == 0 || d > 100 || d < -100:
		return d
	case n > 0 != (d > 0):
		return 0
	}
	return n
}

// lookPart goes part of the way into the page, percent.
func (w *webWin) lookPart(a *bro, pct int) {
	if v := w.look.view; v != nil && w.look.doing == nil {
		w.turns++
		w.lookGo(a, v.Height*min(pct, 100)/100)
	}
}

// drawSite draws the windowful, over the whole window but the bar.
func (w *webWin) drawSite(a *bro) {
	p := w.panel(a)
	w.lookLay(a)
	v := w.look.view
	if v != nil && w.shown { // it's on the screen: only the bar is new
		w.drawBar(a)
		a.Mark(w.bar, true)
		if w.ex != nil {
			a.drawEx(a.exStrip(p.Body), w.ex, w.exCmds(a))
		}
		return
	}
	a.DrawPanel(p, w.status())
	a.C.Fill(p.Body, kobo.White)
	w.drawBar(a)
	r := w.siteArea()
	if v == nil {
		a.C.Text(a.F.Body, image.Rect(w.area.Min.X, w.area.Min.Y, w.area.Max.X, w.area.Min.Y+40), "laying it out as the site has it…", kobo.Mid, kobo.AlignLeft)
	} else {
		kobo.CopyGray(a.C.Gray, r, v.Image(), image.Point{})
		siteSides(a.C.Gray, r, p.Body)
		for _, sp := range v.Spots {
			if sp.ID == w.look.spot {
				for _, at := range sp.At {
					a.C.Frame(at.Add(r.Min).Inset(-4).Intersect(r), 3, kobo.Black)
				}
			}
		}
		w.shown = true
	}
	if w.ex != nil {
		a.drawEx(a.exStrip(p.Body), w.ex, w.exCmds(a))
	}
	if w.turns >= bookFlashEvery && w.shown {
		w.turns = 0
		a.MarkFlash(p.Body)
	} else {
		a.Mark(p.Body, true)
	}
}

// lookTap taps the page at p: what's there, or else it turns.
func (w *webWin) lookTap(a *bro, p image.Point) {
	v, r, body := w.look.view, w.siteArea(), w.p.Body
	turn := func() {
		if p.X < body.Min.X+body.Dx()/3 {
			w.turn(a, -1)
		} else {
			w.turn(a, 1)
		}
	}
	if v == nil || !w.shown || w.look.doing != nil && !v.Partial || !p.In(r) {
		turn()
		return
	}
	if id := spotNear(v, p.Sub(r.Min)); id != 0 {
		w.lookPress(a, id)
		return
	}
	if s := w.stop(); s.runs && !v.Partial { // a script may hear of a tap anywhere
		h, y := a.webHost(), v.Y
		if h == nil {
			return
		}
		go func() {
			id, err := h.Hit(context.Background(), s.page, y, p.Sub(r.Min))
			a.Do(func() {
				if w.gone || w.stop() != s || w.look.view != v || w.look.doing != nil {
					return
				}
				if err != nil || id == 0 {
					turn()
					return
				}
				w.click(a, id, turn)
			})
		}()
		return
	}
	turn()
}

// spotNear is what can be tapped nearest to p, if it's near enough.
func spotNear(v *host.View, p image.Point) int {
	best, far := 0, 1<<30
	for _, sp := range v.Spots {
		for _, r := range sp.At {
			near := r
			if d := webSpotReach - r.Dx(); d > 0 {
				near.Min.X, near.Max.X = r.Min.X-d/2, r.Max.X+d-d/2
			}
			if d := webSpotReach - r.Dy(); d > 0 {
				near.Min.Y, near.Max.Y = r.Min.Y-d/2, r.Max.Y+d-d/2
			}
			if !p.In(near) {
				continue
			}
			m := r.Min.Add(r.Max).Div(2).Sub(p)
			d := m.X*m.X + m.Y*m.Y
			if p.In(r) { // on it: it's it, not one beside it
				d -= 1 << 28
			}
			if d < far {
				best, far = sp.ID, d
			}
		}
	}
	return best
}

// lookPress taps element id, shown pressed at once.
func (w *webWin) lookPress(a *bro, id int) {
	r := w.siteArea()
	for _, sp := range w.look.view.Spots {
		if sp.ID == id {
			for _, at := range sp.At {
				at = at.Add(r.Min).Intersect(r)
				invertGray(a.C.Gray, at)
				a.Mark(at, false)
			}
		}
	}
	w.click(a, id, nil)
}

// lookTab goes d links on from the one in focus.
func (w *webWin) lookTab(a *bro, d int) {
	v := w.look.view
	if v == nil || len(v.Spots) == 0 || w.look.doing != nil {
		return
	}
	i := slices.IndexFunc(v.Spots, func(s host.Spot) bool { return s.ID == w.look.spot })
	switch {
	case i < 0 && d < 0:
		i = len(v.Spots) - 1
	case i < 0:
		i = 0
	default:
		i = (i + d + len(v.Spots)) % len(v.Spots)
	}
	w.look.spot = v.Spots[i].ID
	w.shown = false
	w.draw(a)
}

// lookFind goes to the next place with words in it.
func (w *webWin) lookFind(a *bro, words string) error {
	v, s := w.look.view, w.stop()
	if v == nil || w.look.doing != nil {
		return fmt.Errorf("the page isn't here yet")
	}
	if words == "" {
		if words = w.found; words == "" {
			return fmt.Errorf(":/ what?")
		}
	}
	w.found = words
	of := w.look.of
	w.lookDo(a, of, func(ctx context.Context, h *host.Host) (*host.View, error) {
		n, err := h.Find(ctx, s.page, v.Y, words)
		if err == nil && !n.Found {
			a.Do(func() { a.Notify(words + ": not on this page") })
			return v, nil
		}
		return n, err
	})
	return nil
}

// setWebZoom shows every page as its site has it in another size.
func (a *bro) setWebZoom(pct int) {
	best := webZooms[0]
	for _, z := range webZooms {
		if kobo.Abs(z-pct) < kobo.Abs(best-pct) {
			best = z
		}
	}
	a.mem.WebZoom = best
	a.mem.save()
	a.webRestyle()
	a.Notify(zoomText(best))
}

// zoomStep is the next zoom up, or down.
func (a *bro) zoomStep(d int) int {
	i := slices.Index(webZooms, a.webZoom())
	return webZooms[max(0, min(i+d, len(webZooms)-1))]
}
