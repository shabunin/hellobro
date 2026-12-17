package main

// The browser's links by the keyboard (hints.go): f follows one, F opens
// it in a tab beside, Y copies its address. What can be tapped has a
// label, buttons and fields too; F on one of those is a tap on it, as it
// leads nowhere.

import (
	"context"
	"log"
)

// startHints puts labels on the links that show, for what: "f", "F" or
// "Y", as their keys.
func (w *webWin) startHints(a *bro, what string) {
	a.dropHints(&w.hints, a.shows(w))
	if !w.shown || !a.shows(w) {
		return
	}
	var hs []*hint
	clip := w.p.Body
	if w.asSite() {
		v := w.look.view
		if v == nil || w.look.doing != nil && !v.Partial { // as a tap then (lookTap): another windowful's coming
			return
		}
		clip = w.siteArea()
		for _, sp := range v.Spots {
			for _, at := range sp.At {
				if at = at.Add(clip.Min).Intersect(clip); !at.Empty() {
					hs = append(hs, &hint{link: at, do: func() { w.hinted(a, what, sp.ID, func() { w.lookPress(a, sp.ID) }) }})
					break
				}
			}
		}
	} else {
		if w.laying != nil || w.flow == nil {
			return
		}
		if !w.bar.Empty() {
			clip.Min.Y = w.bar.Max.Y
		}
		for _, l := range webLinks(w.seen()) {
			hs = append(hs, &hint{link: l.at, do: func() { w.hinted(a, what, w.flow.Target(l.link), func() { w.follow(a, l.link) }) }})
		}
	}
	w.hints = a.newHints(hs, clip)
}

// webLinks are the links of the pages shown, each once, in order.
func webLinks(pages []webSeen) []shownLink {
	var ls []shownLink
	seen := map[string]bool{}
	for _, pg := range pages {
		for i := range pg.items {
			if it := &pg.items[i]; it.Link != "" && !seen[it.Link] {
				seen[it.Link] = true
				ls = append(ls, shownLink{it.Link, itemBox(it).Add(pg.at)})
			}
		}
	}
	return ls
}

// hinted does what with element n, whose label was typed; tap taps it.
func (w *webWin) hinted(a *bro, what string, n int, tap func()) {
	s, h := w.stop(), a.webHost()
	if what == "f" {
		tap()
		return
	}
	if s == nil || h == nil || n == 0 {
		return
	}
	page := s.page
	go func() {
		addr, err := h.Address(context.Background(), page, n)
		a.Do(func() {
			if w.gone || w.stop() == nil || w.stop().page != page {
				return
			}
			if err != nil {
				log.Printf("web: where a link leads: %v", err)
				return
			}
			switch {
			case what == "Y" && addr == "":
				a.Notify("that's no link")
			case what == "Y":
				a.copyText(addr, "")
			case addr == "": // a button, say
				if w.shown && w.laying == nil {
					tap()
				}
			default:
				w.openTab(a, addr)
			}
		})
	}()
}

// openTab opens addr in a tab beside the page, shown the way it is.
func (w *webWin) openTab(a *bro, addr string) {
	t := a.newWebWin(addr)
	t.site = w.site
	a.openTab(w, t)
}

// gKeys does Vimperator's keys of two letters; false if it's another key.
func (w *webWin) gKeys(a *bro, code uint16, ch string) bool {
	whole, took := gKey(&w.g, code, ch)
	switch whole {
	case "gg":
		w.turn(a, -webFar)
	case "gt":
		a.tabStep(w, 1)
	case "gT":
		a.tabStep(w, -1)
	}
	return took
}
