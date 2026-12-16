package main

// A link tapped on an EPUB's page: what it points at shows in a box over
// the page, a note most often (its number, raised), so it's read without
// leaving the page. "go there" goes to it; the bar over the page then
// has "‹ back", after ‹ All Books. A link to a whole chapter
// goes there at once. The notes may be in a file not read in order (the
// end notes), and a long one: it's read aside.

import (
	"fmt"
	"image"
	"log"
	"slices"
	"strings"

	"hellobro/book"
	"hellobro/ink"
	"hellobro/ink/text"
	"hellobro/kobo"
)

// bookNote is a link's target, or a word looked up (bookdict.go), shown in
// a box over the page.
type bookNote struct {
	link  string
	page  *book.Page // laid out for the box; nil while it's read
	box   image.Rectangle
	there image.Rectangle // "go there", or for a word "next", if there's more

	word  string          // the word, not a link
	pages []book.Page     // the box's pages; page is one of them
	under image.Rectangle // a line under the word on the page
	top   bool            // the box at the top: the word's at the foot
}

// bookFrom is where a link was followed from, to go back to.
type bookFrom struct {
	spine int
	at    book.Pos
}

const linkReach = 56 // a link's number grown to a finger's size

// linkAt is the link under p on the page shown, the nearest; "" none.
func (w *bookWin) linkAt(p image.Point) string {
	if w.b == nil || w.pdf != nil || w.page >= len(w.pages) {
		return ""
	}
	type shown struct {
		n  int
		at image.Point
	}
	pages := []shown{{w.page, w.area.Min}}
	if w.laid.two && w.page+1 < len(w.pages) {
		pages = append(pages, shown{w.page + 1, w.area.Min.Add(image.Pt(w.laid.w+bookGutter, 0))})
	}
	best, far := "", 1<<30
	for _, s := range pages {
		if link, d := linkNear(w.pages[s.n].Items, p.Sub(s.at)); d < far {
			best, far = link, d
		}
	}
	return best
}

// itemBox is where it is on its page.
func itemBox(it *book.Item) image.Rectangle {
	if it.Kind == book.ItemText {
		return image.Rect(it.X, it.Y-it.Px, it.X+it.W, it.Y+it.Px/3)
	}
	return image.Rect(it.X, it.Y, it.X+it.W, it.Y+it.H)
}

// linkNear is the link of items under p, or near enough for a finger,
// the nearest, and how near (squared; no link: very far).
func linkNear(items []book.Item, p image.Point) (string, int) {
	best, far := "", 1<<30
	for i := range items {
		it := &items[i]
		if it.Link == "" {
			continue
		}
		r := itemBox(it)
		if d := linkReach - r.Dx(); d > 0 {
			r.Min.X, r.Max.X = r.Min.X-d/2, r.Max.X+d-d/2
		}
		if d := linkReach - r.Dy(); d > 0 {
			r.Min.Y, r.Max.Y = r.Min.Y-d/2, r.Max.Y+d-d/2
		}
		if !p.In(r) {
			continue
		}
		m := r.Min.Add(r.Max).Div(2).Sub(p)
		if d := m.X*m.X + m.Y*m.Y; d < far {
			best, far = it.Link, d
		}
	}
	return best, far
}

// followLink shows what link points at, or goes to a chapter.
func (w *bookWin) followLink(a *bro, link string) {
	if _, id, _ := strings.Cut(link, "#"); id == "" {
		w.goThere(a, link)
		return
	}
	w.note = &bookNote{link: link}
	b := w.b
	go func() {
		bs, err := b.Note(link)
		a.Do(func() { w.noteRead(a, link, bs, err) })
	}()
}

// noteRead lays out the note read aside, in a box at the page's foot as
// high as it needs (three fifths of the page at most), and shows it.
func (w *bookWin) noteRead(a *bro, link string, bs []book.Block, err error) {
	if w.gone || w.note == nil || w.note.link != link {
		return
	}
	if err != nil {
		log.Printf("book: link %s: %v", link, err)
		w.note = nil
		w.goThere(a, link) // an id it can't find: the chapter, at least
		return
	}
	var text []book.Block
	for _, b := range bs { // no pictures in the box
		if b.Kind != book.Picture {
			text = append(text, b)
		}
	}
	st := a.bookStyle()
	st.px = max(bookPxMin, st.px*85/100)
	if !w.noteBox(a, w.note, text, st) {
		w.note = nil
		w.goThere(a, link)
		return
	}
	if a.shows(w) {
		w.draw(a)
	}
}

// noteBox lays text out for the box as high as it needs, three fifths of
// the page at most; false if there's no room for it.
func (w *bookWin) noteBox(a *bro, n *bookNote, text []book.Block, st bookStyle) bool {
	rowH := a.libRowH()
	room := image.Pt(w.area.Dx()-2*noteBoxPad, w.area.Dy()*3/5-2*noteBoxPad-rowH)
	if len(text) == 0 || room.X < 100 || room.Y < 2*st.px {
		return false
	}
	n.pages = book.Layout(&book.Chapter{Blocks: text}, st.settings(room, w.b.Lang), w.bookFaces(a), nil)
	n.show(0, w.area, rowH)
	return true
}

const noteBoxPad = 24

// show puts the box's page i in it: as high as that page needs, at the
// page's foot, or its top if the word's at the foot.
func (n *bookNote) show(i int, area image.Rectangle, rowH int) {
	pad := noteBoxPad
	n.page = &n.pages[i]
	h := 0
	for _, it := range n.page.Items {
		switch it.Kind {
		case book.ItemText:
			h = max(h, it.Y+it.Px/3)
		default:
			h = max(h, it.Y+it.H)
		}
	}
	h += 2*pad + rowH
	n.box = image.Rect(area.Min.X, area.Max.Y-h, area.Max.X, area.Max.Y)
	if n.top {
		n.box = image.Rect(area.Min.X, area.Min.Y, area.Max.X, area.Min.Y+h)
	}
	n.there = image.Rect(n.box.Max.X-pad-220, n.box.Max.Y-pad/2-rowH, n.box.Max.X-pad, n.box.Max.Y-pad/2).Inset(4)
}

// at is which of the box's pages shows.
func (n *bookNote) at() int {
	return slices.IndexFunc(n.pages, func(p book.Page) bool { return p.Start == n.page.Start })
}

// noteNext shows the word's next page of what was found, round to the
// first; false if there's only one.
func (w *bookWin) noteNext(a *bro) bool {
	n := w.note
	if n == nil || len(n.pages) < 2 {
		return false
	}
	i := (n.at() + 1) % len(n.pages)
	n.show(i, w.area, a.libRowH())
	w.draw(a)
	return true
}

// drawNote paints the note's box over the page, in ink: its page laid
// out for it, "go there" (a word's: "next", if there's more), and that a
// tap elsewhere closes it. The taps are noteTap's.
func (w *bookWin) drawNote(a *bro) {
	n := w.note
	if n == nil || n.page == nil {
		return
	}
	a.inkPaint(&w.notePane, n.box, func(gtx ink.Ctx) ink.Dims { return w.noteLayout(gtx, a, n) })
	if !n.under.Empty() && !n.under.Overlaps(n.box) {
		a.C.Fill(n.under, kobo.Black)
	}
}

func (w *bookWin) noteLayout(gtx ink.Ctx, a *bro, n *bookNote) ink.Dims {
	th := a.theme()
	size := gtx.Constraints.Max
	box := image.Rectangle{Max: size}
	ink.Fill(gtx.Ops, box, th.Bg)
	ink.Frame(gtx.Ops, box, 1, ink.Dark)
	ink.Fill(gtx.Ops, image.Rect(0, 0, size.X, 3), th.Fg)
	in := box.Inset(noteBoxPad)
	faces, page := w.bookFaces(a), n.page
	ink.Draw(gtx.Ops, in, func(dst *image.Gray, r image.Rectangle) {
		c := kobo.Canvas{Gray: dst}
		for _, it := range page.Items {
			switch it.Kind {
			case book.ItemText:
				c.TextAt(faces.Face(it.Style, it.Px), r.Min.X+it.X, r.Min.Y+it.Y, it.Text, kobo.Black, r)
			case book.ItemRule:
				c.Fill(image.Rect(it.X, it.Y, it.X+it.W, it.Y+it.H).Add(r.Min).Intersect(r), kobo.Dark)
			}
		}
	})
	label := "go there"
	if n.word != "" {
		label = ""
		if len(n.pages) > 1 {
			label = fmt.Sprintf("next · %d/%d", n.at()+1, len(n.pages))
		}
	}
	there := n.there.Sub(n.box.Min)
	if label != "" {
		st := ink.Offset(gtx.Ops, there.Min)
		cg := gtx
		cg.Constraints = ink.Exact(there.Size())
		a.inkButton(label, false)(cg)
		st.Pop()
	}
	small := th.Face(gtx, th.TextSize*0.85, text.Regular)
	hint := text.Fit(small, "a tap elsewhere closes it", there.Min.X-in.Min.X-gtx.Dp(th.Pad))
	ink.TextAt(gtx.Ops, small, in.Min.X, there.Min.Y+(there.Dy()-text.Height(small))/2+text.Ascent(small), hint, th.Quiet)
	return ink.Dims{Size: size}
}

// noteTap takes a tap while a note shows: go there, or it goes.
func (w *bookWin) noteTap(a *bro, p image.Point) {
	n := w.note
	if n.word != "" && n.page != nil && p.In(n.there) && w.noteNext(a) {
		return
	}
	w.note = nil
	if n.page != nil && p.In(n.there) && n.word == "" {
		w.goThere(a, n.link)
		return
	}
	w.draw(a)
}

// goThere goes where link points, if it's in the book's reading order;
// "‹ back" comes back.
func (w *bookWin) goThere(a *bro, link string) {
	file, id, _ := strings.Cut(link, "#")
	spine := w.b.SpineOf(file)
	if spine < 0 {
		a.Notify("that link goes out of the book's pages")
		w.draw(a)
		return
	}
	from := &bookFrom{w.spine, w.at}
	w.goTo(spine, book.Pos{})
	w.frag, w.from = id, from
	w.draw(a)
}

// goBack goes back where the link was followed from.
func (w *bookWin) goBack(a *bro) {
	f := w.from
	w.goTo(f.spine, f.at)
	w.from = nil
	w.draw(a)
}
