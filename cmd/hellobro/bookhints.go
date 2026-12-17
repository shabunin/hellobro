package main

// The readers' links by the keyboard (hints.go): f follows one, as a tap on
// an EPUB's does (its note in a box, or there), F opens where it leads in a
// tab beside. A PDF's are read from it when they're asked for, and those
// to the web open in the browser.

import (
	"cmp"
	"image"
	"log"
	"slices"
	"strings"

	"hellobro/book"
	"hellobro/pdf"
)

// bookStart is where a book opened in a tab starts, not where it was left.
type bookStart struct {
	spine int
	frag  string  // an EPUB's: the anchor,
	dest  *pdfPos // a PDF's: the place on the page
}

// pdfPos is a place on a PDF's page, in points.
type pdfPos struct{ x, y float64 }

// startHints puts labels on the links that show; tab: to open in a tab.
func (w *bookWin) startHints(a *bro, tab bool) {
	a.dropHints(&w.hints, a.shows(w))
	if w.b == nil || w.laying != nil || !w.pageShown || !a.shows(w) {
		return
	}
	if w.pdf != nil {
		w.startPDFHints(a, tab)
		return
	}
	var hs []*hint
	for _, s := range w.shownPages() {
		for _, l := range bookLinks(w.pages[s.n].Items, s.at) {
			hs = append(hs, &hint{link: l.at, do: func() {
				file, frag, _ := strings.Cut(l.link, "#")
				if spine := w.b.SpineOf(file); tab && spine >= 0 {
					w.openTab(a, bookStart{spine: spine, frag: frag})
					return
				}
				w.followLink(a, l.link) // notes kept out of the reading order have no page to open
			}})
		}
	}
	w.hints = a.newHints(hs, w.pageClip())
}

// pageClip is where labels may be: the window under its bar.
func (w *bookWin) pageClip() image.Rectangle {
	r := w.p.Body
	r.Min.Y = max(r.Min.Y, w.bar.Max.Y)
	return r
}

// bookLinks are the links of items, a page's at at: each once where it
// starts, a line's end or another style in it aside; the same one again
// further on is another.
func bookLinks(items []book.Item, at image.Point) []shownLink {
	var ls []shownLink
	last := ""
	for i := range items {
		it := &items[i]
		if it.Link != "" && it.Link != last {
			ls = append(ls, shownLink{it.Link, itemBox(it).Add(at)})
		}
		last = it.Link
	}
	return ls
}

func (w *bookWin) startPDFHints(a *bro, tab bool) {
	views, d := slices.Clone(w.views), w.pdf
	go func() { // it may be drawing the next page: one thing at a time
		links := make([][]pdf.Link, len(views))
		for i, v := range views {
			var err error
			if links[i], err = d.Links(v.spine); err != nil {
				log.Printf("pdf: page %d's links: %v", v.spine+1, err)
			}
		}
		a.Do(func() {
			if w.gone || w.hints != nil || w.list || w.styling || w.ex != nil || !a.shows(w) || !slices.Equal(views, w.views) {
				return
			}
			var hs []*hint
			for i, v := range views {
				for _, l := range pdfLinks(links[i], v) {
					hs = append(hs, &hint{link: l.at, do: func() { w.followPDF(a, l.link, tab) }})
				}
			}
			w.hints = a.newHints(hs, w.pageClip())
		})
	}()
}

// pdfLinkAt is a link of a PDF's page shown.
type pdfLinkAt struct {
	link pdf.Link
	at   image.Rectangle
}

// pdfLinks are those of links that show in v, as they're read: down, then
// across. One over two lines is two in the PDF, right under each other:
// it's one.
func pdfLinks(links []pdf.Link, v pdfView) []pdfLinkAt {
	links = slices.Clone(links)
	slices.SortStableFunc(links, func(x, y pdf.Link) int {
		if m := (y.Box.Y0 + y.Box.Y1) / 2; x.Box.Y0 < m && m < x.Box.Y1 { // on a line
			return cmp.Compare(x.Box.X0, y.Box.X0)
		}
		return cmp.Compare(x.Box.Y0, y.Box.Y0)
	})
	var ls []pdfLinkAt
	for _, l := range links {
		px := func(p float64) int { return int(p*v.zoom + 0.5) }
		at := image.Rect(px(l.Box.X0), px(l.Box.Y0), px(l.Box.X1), px(l.Box.Y1)).Sub(v.sp).Add(v.dst.Min).Intersect(v.dst)
		if at.Empty() {
			continue
		}
		if n := len(ls); n > 0 {
			if o := ls[n-1].link; o.URI == l.URI && l.Box.Y0 > o.Box.Y0 && l.Box.Y0 < o.Box.Y1+(o.Box.Y1-o.Box.Y0) {
				ls[n-1].link.Box = l.Box // and the next line's after this one
				continue
			}
		}
		ls = append(ls, pdfLinkAt{l, at})
	}
	return ls
}

// followPDF goes where l leads: a page of it ("‹ back" comes back), or the
// web.
func (w *bookWin) followPDF(a *bro, l pdf.Link, tab bool) {
	dest := &pdfPos{l.X, l.Y}
	switch uri := strings.ToLower(l.URI); {
	case l.Page >= 0 && l.Page < len(w.b.Spine) && tab:
		w.openTab(a, bookStart{spine: l.Page, dest: dest})
	case l.Page >= 0 && l.Page < len(w.b.Spine):
		from := &bookFrom{w.spine, w.at}
		w.goTo(l.Page, book.Pos{})
		w.dest, w.from = dest, from
		w.draw(a)
	case strings.HasPrefix(uri, "http://"), strings.HasPrefix(uri, "https://"): // never the Kobo's files
		a.openTab(w, a.newWebWin(l.URI))
	default:
		a.Notify("can't go there: " + cutText(l.URI, 60))
	}
}

// openTab opens the book at at, in a tab beside this window.
func (w *bookWin) openTab(a *bro, at bookStart) {
	w.save(a) // its place is this one's, and the tab's not
	t := a.newBookWin(w.path)
	t.start, t.beside = &at, w
	if !a.openTab(w, t) {
		t.gone = true
	}
}

// aside says if w is a tab to look something up in, from a window that
// still has the book: where the book was left is that one's to say.
func (w *bookWin) aside() bool {
	return w.beside != nil && !w.beside.gone && w.beside.path == w.path
}

// tileAt is which of the screenfuls starting at tiles, down then across,
// has p: the last that starts before it both ways.
func tileAt(tiles []image.Point, p image.Point) int {
	n := 0
	for i, t := range tiles {
		if t.X <= p.X && t.Y <= p.Y {
			n = i
		}
	}
	return n
}

// shareMarks has the other windows with the book know its bookmarks, as
// each keeps them all.
func (w *bookWin) shareMarks(a *bro) {
	if a.wm.tree == nil { // a test's
		return
	}
	for _, o := range a.windows() {
		if o, ok := o.(*bookWin); ok && o != w && o.b != nil && o.path == w.path {
			o.marks = slices.Clone(w.marks)
		}
	}
}

// gKeys does vi's and Vimperator's keys of two letters; false if it's
// another key.
func (w *bookWin) gKeys(a *bro, code uint16, ch string) bool {
	whole, took := gKey(&w.g, code, ch)
	switch whole {
	case "gg":
		w.jump(a, 0, book.Pos{})
	case "gt":
		a.tabStep(w, 1)
	case "gT":
		a.tabStep(w, -1)
	}
	return took
}

// jump goes far off, the book's start or its end: "‹ back" comes back.
func (w *bookWin) jump(a *bro, spine int, pos book.Pos) {
	if w.b == nil || len(w.b.Spine) == 0 {
		return
	}
	from := &bookFrom{w.spine, w.at}
	w.goTo(spine, pos)
	w.from = from
	w.draw(a)
}
