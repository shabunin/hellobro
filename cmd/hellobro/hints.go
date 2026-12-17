package main

// Links followed by the keyboard, as Vimperator has it: f puts letters on
// every link that shows, and those of one, typed, follow it; F opens it in
// a tab beside. The browser's (webhints.go) and the readers'
// (bookhints.go) are the same labels over a page of theirs. They're drawn
// on the page as it is, and taken off it by what was under them: the page
// isn't drawn again for a letter typed.

import (
	"image"
	"strings"

	"hellobro/kobo"
)

const (
	hintKeys = "sadfjklewcmpgh" // where the fingers are, the easiest first
	hintsMax = 400              // labels on a page: past that it's no page to read
)

// hint is a link's label.
type hint struct {
	link  image.Rectangle // the link, on the screen
	do    func()          // follows it
	label string
	box   image.Rectangle // the label's
	under *image.Gray     // the page there
	shown bool
}

// shownLink is a link of a page laid out (package book), where it starts on
// the screen.
type shownLink struct {
	link string
	at   image.Rectangle
}

// hints are a page's, while one's being typed.
type hints struct {
	all   []*hint
	typed string
}

// hintLabels are n labels, as short as they come, the shortest first; none
// is the start of another, so a label typed is meant.
func hintLabels(n int) []string {
	if n <= 0 {
		return nil
	}
	ls, from := []string{""}, 0
	for len(ls)-from < n || len(ls) == 1 {
		l := ls[from]
		from++
		for _, k := range hintKeys {
			ls = append(ls, l+string(k))
		}
	}
	return ls[from : from+n]
}

// hintBoxes are where labels of the sizes go: on their links' starts, a
// little up and to the left so that the word can still be read, inside
// clip, and beside one already there that they'd hide (a little over it, on
// close lines, both can be read).
func hintBoxes(links []image.Rectangle, sizes []image.Point, clip image.Rectangle) []image.Rectangle {
	var boxes []image.Rectangle
	for i, l := range links {
		at := l.Min.Sub(image.Pt(sizes[i].X/3, sizes[i].Y/2))
		at.X = max(clip.Min.X, min(at.X, clip.Max.X-sizes[i].X))
		at.Y = max(clip.Min.Y, min(at.Y, clip.Max.Y-sizes[i].Y))
		b := image.Rectangle{Max: sizes[i]}.Add(at)
		for again := true; again; {
			again = false
			for _, o := range boxes {
				if d := o.Max.X + 2 - b.Min.X; kobo.Area(b.Intersect(o)) > kobo.Area(b)/4 && b.Max.X+d <= clip.Max.X {
					b, again = b.Add(image.Pt(d, 0)), true
				}
			}
		}
		boxes = append(boxes, b)
	}
	return boxes
}

// newHints puts labels on the links hs, inside clip; nil, and a word, if
// there are none.
func (a *bro) newHints(hs []*hint, clip image.Rectangle) *hints {
	if len(hs) == 0 {
		a.Notify("no links here")
		return nil
	}
	hs = hs[:min(len(hs), hintsMax)]
	f := a.F.Panel
	var links []image.Rectangle
	var sizes []image.Point
	for i, l := range hintLabels(len(hs)) {
		hs[i].label = l
		links = append(links, hs[i].link)
		sizes = append(sizes, image.Pt(kobo.TextWidth(f, strings.ToUpper(l))+12, f.Metrics().Height.Ceil()+2))
	}
	for i, b := range hintBoxes(links, sizes, clip) {
		hs[i].box = b
		hs[i].under = image.NewGray(b)
		kobo.CopyGray(hs[i].under, b, a.C.Gray, b.Min)
	}
	h := &hints{all: hs}
	h.draw(a)
	return h
}

// wants says whether a label could still be the one typed.
func (h *hints) wants(i int) bool { return strings.HasPrefix(h.all[i].label, h.typed) }

// draw shows the labels that could still be typed, and only those.
func (h *hints) draw(a *bro) {
	h.lift(a)
	for i, t := range h.all {
		on := h.wants(i)
		if on {
			a.C.Fill(t.box, kobo.White)
			a.C.Fill(t.box.Inset(1), kobo.Black)
			a.C.Text(a.F.Panel, t.box, strings.ToUpper(t.label), kobo.White, kobo.AlignCenter)
		}
		if on != t.shown {
			t.shown = on
			a.Mark(t.box, true)
		}
	}
}

// lift puts the page back as it was under them.
func (h *hints) lift(a *bro) {
	for _, t := range h.all {
		if t.shown {
			kobo.CopyGray(a.C.Gray, t.box, t.under, t.box.Min)
		}
	}
}

// dropHints takes the labels off, if any are on; here says if the page
// they're on still shows.
func (a *bro) dropHints(h **hints, here bool) {
	was := *h
	*h = nil
	if was == nil || !here {
		return
	}
	was.lift(a)
	for _, t := range was.all {
		if t.shown {
			a.Mark(t.box, true)
		}
	}
}

// hintKey types a key at the labels; false if it's not for them, and then
// they're gone (but for Shift and its like).
func (a *bro) hintKey(h **hints, code uint16, ch string, value int32) bool {
	on := *h
	switch {
	case on == nil || kobo.IsModifier(code):
		return false
	case value == 2: // f held down: not an f typed
		return true
	case code == kobo.KeyEsc, code == kobo.KeyBackspace && on.typed == "":
		a.dropHints(h, true)
		return true
	case code == kobo.KeyBackspace:
		on.typed = on.typed[:len(on.typed)-1]
		on.draw(a)
		return true
	}
	ch = strings.ToLower(ch)
	if len(ch) != 1 || ch < "a" || ch > "z" {
		a.dropHints(h, true)
		return false
	}
	was := on.typed
	on.typed += ch
	for i, t := range on.all {
		if t.label == on.typed {
			a.dropHints(h, true)
			t.do()
			return true
		}
		if on.wants(i) {
			on.draw(a)
			return true
		}
	}
	on.typed = was // no label goes on so
	return true
}

// gKey is vi's and Vimperator's keys that start with g, typed one after
// the other: "gg", "gt" or "gT" once it's whole. pend is whether a g was
// typed.
func gKey(pend *bool, code uint16, ch string) (whole string, took bool) {
	switch {
	case kobo.IsModifier(code): // gT's Shift
		return "", false
	case *pend:
		*pend = false
		if ch == "g" || ch == "t" || ch == "T" {
			return "g" + ch, true
		}
		return "", code == kobo.KeyEsc // only the g's taken back
	case ch == "g":
		*pend = true
		return "", true
	}
	return "", false
}
