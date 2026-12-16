package main

// The browser's pages doing things: their scripts, run for the sites they
// were let run for (the key s), and the fields one types in, which work with
// scripts or without. The scripts themselves are package web/script's, in
// the pages' process.

import (
	"context"
	"errors"
	"fmt"
	"image"
	"log"
	"net/url"
	"slices"
	"time"

	"hellobro/book"
	"hellobro/web"
	"hellobro/web/host"
)

const (
	webAllSites = "*"
	webSelfMost = 5  // how often a page may take one on by itself, till it's tapped
	webLittle   = 25 // words: fewer than these, and the page may want its scripts
)

// webSiteOf is what addr's site is called in hellobro.json.
func webSiteOf(addr string) string {
	u, err := url.Parse(addr)
	if err != nil {
		return ""
	}
	return web.Site(u)
}

func (a *bro) webRuns(site string) bool {
	return slices.Contains(a.mem.WebScripts, webAllSites) || slices.Contains(a.mem.WebScripts, site)
}

// setScripts lets site's scripts run, or no more, from its next page on.
func (a *bro) setScripts(site string, on bool) {
	a.mem.WebScripts = slices.DeleteFunc(a.mem.WebScripts, func(s string) bool { return s == site || site == webAllSites && !on })
	if on {
		a.mem.WebScripts = append(a.mem.WebScripts, site)
	}
	a.mem.save()
}

// flipScripts runs the site's scripts, or not, and gets the page again.
func (w *webWin) flipScripts(a *bro) error {
	s := w.stop()
	if s == nil || s.addr == webHome {
		return errors.New("that's for a site's pages")
	}
	site, name := webSiteOf(s.addr), ""
	if name = site; site == "file" {
		name = "this Kobo's files"
	}
	on := !a.webRuns(site)
	if !on && slices.Contains(a.mem.WebScripts, webAllSites) {
		return errors.New("every site's scripts run (:scripts none)")
	}
	a.setScripts(site, on)
	w.get(a, s.addr, w.at)
	a.Notify(map[bool]string{true: "scripts run on " + name + " (s: not)", false: "no scripts on " + name + " (s: run them)"}[on])
	return nil
}

// exScripts is :scripts.
func (w *webWin) exScripts(a *bro, arg string) error {
	switch arg {
	case "":
		return w.flipScripts(a)
	case "all", "none":
		a.setScripts(webAllSites, arg == "all")
		if s := w.stop(); s != nil && s.addr != webHome {
			w.get(a, s.addr, w.at)
		}
		a.Notify(map[bool]string{true: "every site's scripts run (:scripts none)", false: "no site's scripts run"}[arg == "all"])
		return nil
	}
	return errors.New(":scripts, or :scripts all, or :scripts none")
}

// exConsole is :console: what the page's scripts said.
func (w *webWin) exConsole(a *bro) error {
	s, h := w.stop(), a.web.host
	if s == nil || s.page == 0 || !s.runs || h == nil {
		return errors.New("no scripts run here")
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		ls, err := h.Console(ctx, s.page)
		a.Do(func() {
			switch {
			case w.gone || err != nil:
				return
			case len(ls) == 0:
				a.Notify("its scripts said nothing")
				return
			}
			var rows [][2]string
			for i, l := range ls[max(0, len(ls)-20):] {
				rows = append(rows, [2]string{fmt.Sprint(i + 1), cutText(l, 160)})
			}
			a.showInfo("Console", rows)
		})
	}()
	return nil
}

func cutText(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}

// cssSize is the window as a page's scripts are told of it.
func (w *webWin) cssSize(a *bro) image.Point {
	r := w.siteArea()
	if r.Empty() {
		return image.Point{}
	}
	return r.Size().Mul(100).Div(a.webZoom())
}

// little says, once, that a page with next to nothing in it may want its
// scripts.
func (w *webWin) little(a *bro) {
	s := w.stop()
	if s.said || s.runs || s.scripts == 0 || w.flow.Words() >= webLittle || len(w.pages) == 0 || len(w.pages[0].Items) == 0 {
		return
	}
	s.said = true
	a.Notify("not much here: the rest may be its scripts' (s: run them)")
}

// --- what a tap came to ---

// click taps element n of the page shown, and does what came of it; nothing
// is what none, if it isn't nil, is for.
func (w *webWin) click(a *bro, n int, none func()) {
	w.does(a, func(h *host.Host, page int) (web.Action, error) { return h.Click(context.Background(), page, n) }, none)
}

// does has do done to the page shown, aside, and what comes of it here.
func (w *webWin) does(a *bro, do func(h *host.Host, page int) (web.Action, error), none func()) {
	s, h := w.stop(), a.webHost()
	if h == nil || s == nil || s.page == 0 {
		return
	}
	page := s.page
	s.alone, s.tapped = 0, true
	go func() {
		t := time.Now()
		act, err := do(h, page)
		if d := time.Since(t); d > 200*time.Millisecond {
			log.Printf("web: a tap took %v", d.Round(time.Millisecond))
		}
		a.Do(func() {
			if w.gone || w.stop() == nil || w.stop().page != page { // gone elsewhere meanwhile
				return
			}
			w.did(a, page, act, err, none)
		})
	}()
}

func (w *webWin) did(a *bro, page int, act web.Action, err error, none func()) {
	if act.Changed {
		w.changed(page)
	}
	switch {
	case err == host.ErrGone:
		return
	case err != nil:
		a.Notify(err.Error())
	case act.URL != "":
		w.getFrom(a, act.URL, webPush, 0, act.Post)
		return
	case act.Frag != "":
		w.toFrag(a, act.Frag)
		return
	case act.Ask != nil:
		w.ask(a, page, act.Ask)
		return
	case act.Say != "":
		a.Notify(act.Say)
	case none != nil && !act.Changed:
		none()
		return
	}
	w.shown = w.shown && !w.asSite() // a link's still shown pressed
	if a.shows(w) {
		w.draw(a)
	}
}

// changed counts a change of page's: every stop in it.
func (w *webWin) changed(page int) {
	for _, s := range w.stops {
		if s.page == page {
			s.changes++
		}
	}
}

// --- fields ---

// ask has a field's text typed on the line, or one of its options picked.
func (w *webWin) ask(a *bro, page int, q *web.Asking) {
	fill := func(v string) {
		if s := w.stop(); w.gone || s == nil || s.page != page {
			return
		}
		w.does(a, func(h *host.Host, page int) (web.Action, error) { return h.Fill(context.Background(), page, q.ID, v) }, nil)
	}
	w.shown = false // pressed
	label := cutText(q.Label, 40)
	if len(q.Options) > 0 {
		w.draw(a)
		var es []pickEntry
		for _, o := range q.Options {
			e := pickEntry{title: o, do: func() { fill(o) }}
			if o == q.Value {
				e.detail = "now"
			}
			es = append(es, e)
		}
		if label == "" {
			label = "Pick one"
		}
		a.openMenu(label, "type to narrow · Enter: it · Esc closes", es, nil)
		return
	}
	if label == "" {
		label = "text"
	}
	w.ex = &exLine{text: q.Value, ask: label, secret: q.Secret, do: fill}
	a.vkAsk(true)
	w.draw(a)
}

// --- the way back, as scripts have it ---

// went hears that the page has another address, itself the same.
func (w *webWin) went(a *bro, s *webStop, e host.Event) {
	if e.New {
		t := *s
		t.addr, t.state, t.frag = e.Text, e.N, ""
		t.pos, t.node, t.part, t.fresh = book.Pos{}, nil, 0, true
		if old := w.stops[w.at]; e.Jump { // a place in it: if there's none, it stays here
			t.pos, t.node, t.part, t.fresh = old.pos, old.node, old.part, false
		}
		w.stops = append(w.stops[:w.at+1], &t)
		w.at++
		s = &t
		a.webRemember(s)
	} else {
		for i, o := range w.stops { // it went back itself
			if o.page == s.page && o.state == e.N && i != w.at && s.state != e.N {
				w.at, s = i, o
				break
			}
		}
		s.addr = e.Text
	}
	if u, err := url.Parse(e.Text); err == nil && e.Jump {
		s.frag = u.Fragment
	}
	a.wm.changed = time.Now()
	if !a.shows(w) || w.ex != nil {
		return
	}
	if s.frag != "" {
		if !w.asSite() && w.flow != nil && w.laying == nil && w.laid.page == s.page {
			w.findPlace()
			w.shown = false
		}
		w.draw(a)
		return
	}
	w.drawBar(a)
	a.Mark(w.bar, true)
}

// goes takes the window where a page's script would go by itself: before
// it's been tapped, instead of it, as it's only sending us on.
func (w *webWin) goes(a *bro, s *webStop, act *web.Action) {
	if act == nil {
		return
	}
	if s.alone++; s.alone > webSelfMost {
		return
	}
	if act.URL == "" {
		w.did(a, s.page, *act, nil, nil)
		return
	}
	at := webPush
	if !s.tapped {
		at = w.at
	}
	w.getFrom(a, act.URL, at, s.alone, act.Post)
}
