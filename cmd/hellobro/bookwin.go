package main

// The reader: a book in a window, a page at a time, in the Kobo's own
// fonts (bookfonts.go), laid out by package book. Without a book it's
// the shelf, All Books: the EPUBs and PDFs on the Kobo, in tabs, the
// last read first, all by name, or a folder at a time (library.go). Where each
// book was left is kept in hellobro.json, as a place in a chapter, so a
// new size or font finds the page again.

import (
	"fmt"
	"image"
	"io/fs"
	"log"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	xdraw "golang.org/x/image/draw"
	"golang.org/x/image/font"

	"hellobro/book"
	"hellobro/ink/inkkobo"
	"hellobro/kobo"
	"hellobro/pdf"
)

const (
	bookPxDefault        = 34 // about 11 points on the Elipsa
	bookPxMin, bookPxMax = 20, 64
	bookPxStep           = 2
	bookFlashEvery       = 8                // page turns between flashes, which clear the ghosts
	bookSaveEvery        = 20 * time.Second // the place is kept at most this often while reading
	bookShelfMax         = 500
	bookLeadingDefault   = 135 // a line's height, % of the size
	bookLeadingMin       = 110
	bookLeadingMax       = 200
	bookMarginDefault    = 3 // of 1-5: bookMargins
)

// bookMargins are the sides' margins, % of the window's width, by level.
var bookMargins = [6]int{0, 3, 5, 7, 10, 14}

// bookStyle is how books are set, as chosen in the reader's style panel
// (bookstyle.go): kept in hellobro.json, the same for every book.
type bookStyle struct {
	font            string
	px, leading     int
	margin          int
	ragged, noHyphs bool
	pdfWidth        bool // PDFs (bookpdf.go): fit their pages' width, not the whole page
	pdfNoTrim       bool // and keep their white margins
	pdfZoom         int  // and zoom them, % of the fit: each PDF's own (bookzoom.go)
}

// bookPageModes are the ways a book's pages show (each book its own,
// kept with its place): one, two side by side, or two if the window is
// wider than tall; and their switches' words.
var (
	bookPageModes = []string{"one", "two", "auto"}
	bookPageWords = map[string]string{"one": "one page", "two": "two side by side", "auto": "two if wide"}
)

// nextPages is the mode d (1 or -1; 0: 1) on from pages.
func nextPages(pages string, d int) string {
	if d == 0 {
		d = 1
	}
	n := len(bookPageModes)
	return bookPageModes[(slices.Index(bookPageModes, pages)+d+n)%n]
}

const bookGutter = 48 // px between two pages side by side

func (a *bro) bookStyle() bookStyle {
	m := &a.mem
	st := bookStyle{font: a.bookFaces().fam.name, px: a.bookPx(), leading: m.BookLeading, margin: m.BookMargin, ragged: m.BookRagged, noHyphs: m.BookNoHyph, pdfWidth: m.PDFWidth, pdfNoTrim: m.PDFNoTrim, pdfZoom: pdfZoomMin}
	if st.leading < bookLeadingMin || st.leading > bookLeadingMax {
		st.leading = bookLeadingDefault
	}
	if st.margin < 1 || st.margin >= len(bookMargins) {
		st.margin = bookMarginDefault
	}
	return st
}

// setBookStyle keeps st and sets the books again in it.
func (a *bro) setBookStyle(st bookStyle) {
	m := &a.mem
	if st.font != a.bookFaces().fam.name {
		a.bk.faces = nil
	}
	m.BookFont, m.BookPx, m.BookLeading, m.BookMargin, m.BookRagged, m.BookNoHyph = st.font, st.px, st.leading, st.margin, st.ragged, st.noHyphs
	m.PDFWidth, m.PDFNoTrim = st.pdfWidth, st.pdfNoTrim
	a.mem.save()
	for _, win := range a.windows() {
		if w, ok := win.(*bookWin); ok && w.b != nil {
			w.place(a, w.p)
			if a.shows(w) {
				w.draw(a)
			}
		}
	}
	a.webRestyle() // set in the same font
}

// bookPlace is where a book was left.
type bookPlace struct {
	Title string `json:"title,omitempty"`
	Name  string `json:"name,omitempty"` // given on the shelf (bookrename.go)
	Spine int    `json:"spine"`
	Block int    `json:"block"`
	Off   int    `json:"off"`
	Pct   int    `json:"pct"`  // how far in, for the shelf
	Read  int64  `json:"read"` // when, Unix seconds

	Marks []bookMark `json:"marks,omitempty"` // bookmarks.go
	Pages string     `json:"pages,omitempty"` // how its pages show: bookPageModes; "" one
	Zoom  int        `json:"zoom,omitempty"`  // a PDF's, % of the fit (bookzoom.go)

	NoOwnFonts bool `json:"no-own-fonts,omitempty"` // its own fonts turned off (bookfonts.go)
}

// bookState is what the readers share: the fonts, the size.
type bookState struct {
	fams    []bookFamily
	faces   *bookFaces
	names   map[string]font.Face // each family's regular, to show it by (bookstyle.go)
	hold    *kobo.Gesture        // a finger still on a book, maybe holding a word (bookdict.go)
	cut     *bookCut             // a gesture cutting a part of a PDF's page out (bookcut.go)
	cutPane *inkkobo.Pane        // its buttons' paint
}

type bookLaid struct {
	w, h int // a page's: half the window's width, less the gutter, if two show
	st   bookStyle
	two  bool // two pages side by side
	own  bool // in the book's own fonts, where it has them
}

type bookRow struct {
	r  image.Rectangle
	do func()
}

type shelfBook struct {
	path, name string
	pct        int
	read       int64
}

type bookWin struct {
	path      string // "": the shelf
	b         *book.Book
	pdf       *pdf.Doc // a PDF's: b is made of it, a chapter a page (bookpdf.go)
	shown     []pdfShown
	ahead     *pdfAhead       // a page being drawn ahead
	tiles     []image.Point   // where each screenful starts in the page drawn
	view      pdfView         // the page a cut is on, or would be: the left one of two
	views     []pdfView       // the pages showing
	cut       image.Rectangle // a part cut out, on the screen (bookcut.go)
	cutRows   []bookRow       // its buttons
	cutLabels []string        // and what they say, to show one pressed
	bar       image.Rectangle // the bar along the top of a page (toolbar.go), and its buttons as last drawn
	btns      []barBtn
	selecting bool         // the select tool: taps place the cut's corners
	corner    *image.Point // the first corner, placed
	grab      int          // a corner of the cut picked, to be moved: 1–4; 0 none
	shot      *image.Gray  // an EPUB's pages shown, drawn aside: what's under a cut (bookcut.go)
	shotOf    bookShotOf   // what shot is of
	err       string
	opening   bool           // the book's being opened (newBookWin)
	laying    *bookLayingOut // an EPUB's chapter being laid out, aside
	pagesFor  bookLayingOut  // what the pages are laid out for
	pageShown bool           // the page is what the window shows: it stays while the next is laid out
	frag      string         // the anchor the contents went to, found once its chapter's laid out
	gone      bool           // the window's closed
	spine     int
	at        book.Pos // the page shown starts here
	ch        *book.Chapter
	pages     []book.Page
	page      int
	laid      bookLaid // what the pages are laid out for
	pageMode  string   // its pages: one, two, auto (bookPageModes)
	zoom      int      // a PDF's, % of the fit (bookzoom.go)
	noOwn     bool     // its own fonts turned off
	own       *ownFonts
	faces     *readerFaces // the main loop's (bookFaces, for a chapter laid out aside, its clone)
	ownTile   font.Face    // the style panel's name for its own fonts, in them
	panned    bool         // its page moved by a finger: shown from w.at, not a screenful's start

	p       kobo.Panel
	area    image.Rectangle // the text's, in the body
	turns   int
	savedAt time.Time
	pics    map[string]*image.Gray // the page's pictures, scaled

	marks     []bookMark
	list      bool       // the contents (or the shelf) show
	listMks   bool       // the list is the bookmarks, not the contents
	listPages bool       // a PDF's pages, small (bookpages.go)
	listCols  int        // how many across, then
	thumbs    *pdfThumbs // the pages drawn small
	styling   bool       // the style panel shows (bookstyle.go)
	sel       int
	top       int
	listN     int // the rows the list has room for
	rows      []bookRow
	shelf     []shelfBook
	looking   bool      // the shelf is being looked for
	shelfTab  int       // its tab: libRecent, libAll, libFolders
	shelfDir  string    // the folder it shows, under booksRoot
	back      string    // the book it was opened from, to go back to
	named     string    // the name it was given, if it was (bookrename.go)
	note      *bookNote // a link's target over the page (booknote.go)
	notePane  *inkkobo.Pane
	zoomPane  *inkkobo.Pane // a pinch's zoom, said (bookzoom.go)
	from      *bookFrom     // where a link was followed from
	hints     *hints        // the links' labels, while one's typed (bookhints.go)
	g         bool          // a g was typed: gg, gt, gT
	dest      *pdfPos       // where on a PDF's page a link went, till it's drawn
	start     *bookStart    // where it opens, if not where it was left
	beside    *bookWin      // the window it's a tab of, to look something up
	ex        *exLine       // a ":" command being typed (bookex.go)
	found     *bookFind     // the word looked for last
	finding   *atomic.Bool  // set, the look going on is no longer wanted
	edit      *noteEdit     // a shelf's book's name being typed: key its path
	lib       *libUI        // the lists, in ink: the shelf, the contents, the bookmarks
	style     *styleUI      // the style panel's ink
	barUI     *barUI        // the bar's
}

func (w *bookWin) Title() string {
	switch {
	case w.path == "":
		return "Books"
	case w.named != "":
		return w.named
	case w.b != nil && w.b.Title != "":
		t, _, _ := strings.Cut(w.b.Title, " / ") // Gutenberg's: "Alice… / Illustrated by…"
		return t
	}
	return strings.TrimSuffix(filepath.Base(w.path), filepath.Ext(w.path))
}
func (w *bookWin) Class() string    { return "hellobro" }
func (w *bookWin) Instance() string { return "book" }

// openShelf opens the shelf in a window.
func (a *bro) openShelf() { a.openWin(a.newBookWin("")) }

// newBookWin is a window with the book at path in it, where it was
// left; "": the shelf.
func (a *bro) newBookWin(path string) *bookWin {
	w := &bookWin{path: path}
	if path == "" {
		w.list = true
		w.shelfTab, w.shelfDir = max(0, min(libFolders, a.mem.ShelfTab)), a.mem.ShelfDir
		a.findBooks(w)
		return w
	}
	w.opening, w.named = true, a.mem.Books[path].Name
	go func() { // a big book, or a damaged PDF MuPDF reads whole, takes a while: the screen doesn't wait
		t := time.Now()
		o := openBookFile(path)
		log.Printf("book: %s opened in %v", filepath.Base(path), time.Since(t).Round(time.Millisecond))
		a.Do(func() { w.opened(a, o) })
	}()
	return w
}

// bookOpened is a book as opened, away from the main loop.
type bookOpened struct {
	b   *book.Book
	pdf *pdf.Doc // a PDF's
	err error
}

// openBookFile opens the book at path: an EPUB, or a PDF as a book.
func openBookFile(path string) bookOpened {
	if isPDF(path) {
		d, b, err := openPDF(path)
		return bookOpened{b: b, pdf: d, err: err}
	}
	b, err := book.Open(path)
	return bookOpened{b: b, err: err}
}

// opened puts the book opened in w, where it was left, and shows it.
func (w *bookWin) opened(a *bro, o bookOpened) {
	w.opening = false
	if w.gone { // closed while it opened
		if o.pdf != nil {
			o.pdf.Close()
		} else if o.b != nil {
			o.b.Close()
		}
		return
	}
	if o.err != nil {
		w.err = o.err.Error()
		log.Printf("book: %s: %v", w.path, o.err)
	} else {
		b := o.b
		w.b, w.pdf = b, o.pdf
		w.loadPageMode(a)
		w.noOwn = a.mem.Books[w.path].NoOwnFonts
		if w.pdf != nil {
			w.loadZoom(a)
		}
		if pl, ok := a.mem.Books[w.path]; ok {
			if pl.Spine < len(b.Spine) {
				w.spine, w.at = pl.Spine, book.Pos{Block: pl.Block, Off: pl.Off}
				w.panned = w.pdf != nil && w.zoom > pdfZoomMin // zoomed: just where it was, maybe moved by a finger
			}
			w.marks = slices.DeleteFunc(slices.Clone(pl.Marks), func(m bookMark) bool { return m.Spine >= len(b.Spine) })
		}
		if s := w.start; s != nil && s.spine < len(b.Spine) {
			w.spine, w.at, w.panned, w.frag, w.dest = s.spine, book.Pos{}, false, s.frag, s.dest
		}
	}
	w.place(a, w.p) // its title, its margins
	a.wmBar()
	if a.shows(w) {
		w.draw(a)
	}
}

// loadPageMode takes the book's way of showing its pages, as kept.
func (w *bookWin) loadPageMode(a *bro) {
	w.pageMode = "one"
	if pl, ok := a.mem.Books[w.path]; ok && slices.Contains(bookPageModes, pl.Pages) {
		w.pageMode = pl.Pages
	}
}

// setPageMode shows the book's pages as mode says, and keeps it.
func (w *bookWin) setPageMode(a *bro, mode string) {
	w.pageMode = mode
	w.laid = bookLaid{} // laid out again
	w.save(a)
	w.draw(a)
}

// bookFaces are what the window's book is set in: the reader's fonts as
// chosen, and the book's own unless turned off.
func (w *bookWin) bookFaces(a *bro) *readerFaces {
	base := a.bookFaces()
	want := w.b != nil && w.pdf == nil && !w.noOwn
	if w.faces == nil || w.faces.base != base || (w.faces.own != nil) != want {
		var own *ownFonts
		if want {
			if w.own == nil {
				w.own = newOwnFonts(w.b)
			}
			own = w.own
		}
		w.faces = newReaderFaces(base, own)
	}
	return w.faces
}

// hasOwnFonts says if the book's chapters read so far ask for fonts it has.
func (w *bookWin) hasOwnFonts() bool {
	return w.b != nil && w.pdf == nil && w.b.FontFamilies() > 0
}

// fontNames are the fonts to pick from: the book's own first, if it has any.
func (w *bookWin) fontNames(a *bro) []bookFamily {
	a.bookFaces() // the families, looked for
	if w.hasOwnFonts() {
		return append([]bookFamily{{name: bookOwnFont}}, a.bk.fams...)
	}
	return a.bk.fams
}

// fontPicked says if f is the font the book shows in.
func (w *bookWin) fontPicked(a *bro, f bookFamily) bool {
	if w.hasOwnFonts() && !w.noOwn {
		return f.name == bookOwnFont
	}
	return f.name == a.bookFaces().fam.name
}

// pickFont sets the book in the font called name. A font of the reader's
// wouldn't show over the book's own, so it turns those off, in this book;
// the other books keep theirs.
func (w *bookWin) pickFont(a *bro, name string) {
	if w.hasOwnFonts() {
		w.noOwn = name != bookOwnFont
		w.save(a)
	}
	if name == bookOwnFont {
		w.draw(a)
		return
	}
	st := a.bookStyle()
	st.font = name
	a.setBookStyle(st)
}

// restyleFont is pickFont from a key: the note says which.
func (w *bookWin) restyleFont(a *bro, name string) {
	w.pickFont(a, name)
	a.Notify(fmt.Sprintf("%s · %d px", name, a.bookPx()))
}

// faces are the reader's fonts, as chosen.
func (a *bro) bookFaces() *bookFaces {
	s := &a.bk
	if s.fams == nil {
		s.fams = bookFamilies()
	}
	if s.faces == nil {
		fam := s.fams[0]
		for _, f := range s.fams {
			if f.name == a.mem.BookFont {
				fam = f
			}
		}
		s.faces = newBookFaces(fam)
	}
	return s.faces
}

func (a *bro) bookPx() int {
	if px := a.mem.BookPx; px >= bookPxMin && px <= bookPxMax {
		return px
	}
	return bookPxDefault
}

// --- the window ---

func (w *bookWin) place(a *bro, p kobo.Panel) {
	p.Name = w.Title()
	a.dropHints(&w.hints, a.shows(w))
	w.p = p
	w.rows, w.btns = nil, nil
	w.pageShown = false
	w.dropCut()
	w.note = nil
	if p.Outer.Empty() {
		return
	}
	body := p.Body
	mx, my := max(16, body.Dx()*bookMargins[a.bookStyle().margin]/100), max(20, body.Dy()/40)
	if w.pdf != nil { // its own margins are enough
		mx, my = 8, 8
	}
	in := body.Inset(kobo.Pad / 2)
	w.bar = image.Rect(in.Min.X, in.Min.Y, in.Max.X, in.Min.Y+barHeight())
	if a.barOff(w, w.barKind()) { // the page has all of it: keys, pinches and the page's top for the rest
		w.bar = image.Rect(in.Min.X, body.Min.Y, in.Max.X, body.Min.Y)
		if w.selecting { // its button's gone with the bar: in hand, taps and swipes would only cut, never turn
			w.selecting = false
			log.Print("book: select tool false (no bar)")
		}
	}
	w.area = image.Rect(body.Min.X+mx, w.bar.Max.Y+my, body.Max.X-mx, body.Max.Y-my)
}

func (w *bookWin) panel(a *bro) kobo.Panel {
	p := w.p
	p.Name = w.Title()
	return a.winPanel(p, a.focusedWin() == window(w))
}

func (w *bookWin) drawTitle(a *bro) { a.DrawPanelTitle(w.panel(a), w.status()) }

func (w *bookWin) status() string {
	switch {
	case w.path == "":
		return fmt.Sprintf("%d books", len(w.shelf))
	case w.b == nil || len(w.pages) == 0:
		return ""
	}
	return fmt.Sprintf("%d%%", w.pct()) // the page and the chapter are on the bar
}

// pct is how far into the book the page is.
func (w *bookWin) pct() int {
	if w.b == nil || len(w.pages) == 0 {
		return 0
	}
	return int((float64(w.spine) + float64(w.page+1)/float64(len(w.pages))) * 100 / float64(len(w.b.Spine)))
}

// layout lays the chapter out again if it's not laid out for the page
// as it is now, and finds the place in it.
func (w *bookWin) layout(a *bro) {
	if w.b == nil || w.area.Empty() {
		return
	}
	faces := w.bookFaces(a)
	laid := bookLaid{w: w.area.Dx(), h: w.area.Dy(), st: a.bookStyle(), own: faces.own != nil}
	if mode := w.pageMode; mode == "two" || mode == "auto" && w.area.Dx() > w.area.Dy() {
		laid.two, laid.w = true, (w.area.Dx()-bookGutter)/2
		laid.st.pdfWidth, laid.st.pdfZoom = false, 100 // a PDF's pages whole, each
	} else if w.pdf != nil {
		laid.st.pdfZoom = w.zoom
	}
	if w.ch != nil && laid == w.laid {
		return
	}
	if w.pdf != nil {
		w.layoutPDF(a, laid)
		return
	}
	want := bookLayingOut{spine: w.spine, laid: laid}
	if w.ch != nil && w.pagesFor == want { // laid out: gone to a place in it, its page
		w.laid = laid
		w.findPage()
		return
	}
	if w.laying != nil && *w.laying == want { // on its way
		return
	}
	// An EPUB's chapter is laid out aside: a long one takes the Kobo
	// most of a second, and the keys and the other windows don't wait.
	w.laying = &want
	b, ch := w.b, w.ch
	if w.pagesFor.spine != w.spine {
		ch = nil
	}
	st, faces := laid.st.settings(image.Pt(laid.w, laid.h), b.Lang), faces.clone()
	go func() {
		t := time.Now()
		var err error
		if ch == nil {
			if ch, err = b.Chapter(want.spine); err != nil {
				ch = &book.Chapter{}
			}
		}
		pages := book.Layout(ch, st, faces, func(src string) image.Point {
			p, _ := b.ImageSize(src)
			return p
		})
		log.Printf("book: chapter %d: %d pages in %v", want.spine, len(pages), time.Since(t).Round(time.Millisecond))
		a.Do(func() { w.laidOut(a, want, ch, pages, err) })
	}()
}

// bookLayingOut is what a chapter's pages are laid out for.
type bookLayingOut struct {
	spine int
	laid  bookLaid
}

// laidOut takes the pages laid out aside, if they're still the ones
// wanted, and shows them.
func (w *bookWin) laidOut(a *bro, want bookLayingOut, ch *book.Chapter, pages []book.Page, err error) {
	if w.gone || w.laying == nil || *w.laying != want { // closed, or other pages are wanted now
		return
	}
	w.laying = nil
	w.err = ""
	if err != nil {
		w.err = err.Error()
	}
	w.ch, w.pages, w.pagesFor, w.laid = ch, pages, want, want.laid
	w.findPage()
	if w.page < len(w.pages) && w.at.Block >= len(ch.Blocks) { // its last page: from where it starts
		w.at = w.pages[w.page].Start
	}
	if a.shows(w) {
		w.draw(a)
	}
}

// findPage finds the page w.at is on, in the pages laid out (or the
// anchor the contents went to).
func (w *bookWin) findPage() {
	if w.frag != "" {
		if bi, ok := w.ch.IDs[w.frag]; ok {
			w.at = book.Pos{Block: bi}
		}
		w.frag = ""
	}
	w.page = book.PageAt(w.pages, w.at)
	if w.laid.two { // a spread starts on an even page
		w.page -= w.page % 2
	}
}

func (w *bookWin) draw(a *bro) {
	p := w.panel(a)
	if p.Outer.Empty() {
		return
	}
	a.dropHints(&w.hints, a.shows(w))
	reading := !w.styling && !w.list && w.b != nil
	if reading {
		w.layout(a)
		if w.laying != nil && w.pageShown { // the page shown stays till the next is laid out
			return
		}
	}
	w.pageShown = false
	a.DrawPanel(p, w.status())
	body := p.Body
	a.C.Fill(body, kobo.White)
	note := func(s string, ink uint8) {
		a.C.Text(a.F.Body, image.Rect(w.area.Min.X, w.area.Min.Y, w.area.Max.X, w.area.Min.Y+40), s, ink, kobo.AlignLeft)
	}
	switch {
	case w.styling:
		w.drawStyle(a)
	case w.list:
		w.drawList(a)
	case w.opening, reading && w.laying != nil && w.pagesFor == bookLayingOut{}:
		note("opening "+filepath.Base(w.path)+"…", kobo.Mid)
	case reading && w.laying != nil:
		note("laying out…", kobo.Mid)
	case w.err != "" && w.b == nil:
		note("can't read it: "+w.err, kobo.Dark)
	default:
		w.drawPage(a)
		w.pageShown = true
	}
	if w.ex != nil {
		a.drawEx(a.exStrip(body), w.ex, w.exCmds(a))
	}
	if w.turns >= bookFlashEvery {
		w.turns = 0
		a.MarkFlash(body)
	} else {
		a.Mark(body, true)
	}
}

func (w *bookWin) drawPage(a *bro) {
	if w.page >= len(w.pages) {
		return
	}
	if w.pdf != nil {
		w.drawPDF(a)
		return
	}
	pics := map[string]*image.Gray{}
	w.views = nil
	for _, s := range w.shownPages() {
		w.drawLaid(a, a.C, s.n, s.at, pics)
		w.views = append(w.views, pdfView{dst: s.r, spine: s.n}) // where a cut may be (bookcut.go): an EPUB's page, not its chapter
	}
	w.pics = pics // only these pages' are kept
	w.pickView()
	w.drawCut(a)
	w.drawPageMark(a)
	w.drawBar(a)
	w.drawNote(a)
}

// bookShown is a page of the chapter shown: n, its top left at at, and
// r, where a cut on it may be: its margins too, so a finger's drag from
// one cuts.
type bookShown struct {
	n  int
	at image.Point
	r  image.Rectangle
}

// shownPages are the chapter's pages on the screen: one, or two side by
// side.
func (w *bookWin) shownPages() []bookShown {
	if w.page >= len(w.pages) {
		return nil
	}
	body := w.p.Body
	r := image.Rect(body.Min.X, w.bar.Max.Y, body.Max.X, body.Max.Y)
	if !w.laid.two {
		return []bookShown{{w.page, w.area.Min, r}}
	}
	at := w.area.Min.Add(image.Pt(w.laid.w+bookGutter, 0))
	mid := at.X - bookGutter/2
	ps := []bookShown{{w.page, w.area.Min, image.Rect(r.Min.X, r.Min.Y, mid, r.Max.Y)}}
	if w.page+1 < len(w.pages) {
		ps = append(ps, bookShown{w.page + 1, at, image.Rect(mid, r.Min.Y, r.Max.X, r.Max.Y)})
	}
	return ps
}

// drawLaid draws page n of the chapter on c with its top left at at;
// the pictures drawn go in pics.
func (w *bookWin) drawLaid(a *bro, c kobo.Canvas, n int, at image.Point, pics map[string]*image.Gray) {
	faces := w.bookFaces(a)
	for _, it := range w.pages[n].Items {
		switch it.Kind {
		case book.ItemText:
			c.TextAt(faces.Face(it.Style, it.Px), at.X+it.X, at.Y+it.Y, it.Text, kobo.Black, w.p.Body)
		case book.ItemRule:
			c.Fill(image.Rect(it.X, it.Y, it.X+it.W, it.Y+it.H).Add(at), kobo.Dark)
		case book.ItemPicture:
			r := image.Rect(it.X, it.Y, it.X+it.W, it.Y+it.H).Add(at)
			key := fmt.Sprintf("%s@%dx%d", it.Text, it.W, it.H)
			g := w.pics[key]
			if g == nil {
				g = w.picture(it.Text, r.Size())
			}
			if g != nil {
				pics[key] = g
				kobo.CopyGray(c.Gray, r.Intersect(w.p.Body), g, image.Point{})
			}
		}
	}
}

// picture is the book's picture src, gray, scaled to size.
func (w *bookWin) picture(src string, size image.Point) *image.Gray {
	m, err := w.b.Image(src)
	if err != nil {
		log.Printf("book: %s: %v", src, err)
		return nil
	}
	g := image.NewGray(image.Rectangle{Max: size})
	xdraw.ApproxBiLinear.Scale(g, g.Bounds(), m, m.Bounds(), xdraw.Src, nil)
	return g
}

// chapterName is the contents' line for the chapter shown.
func (w *bookWin) chapterName() string {
	name := ""
	for _, e := range w.b.TOC {
		if e.Spine > w.spine {
			break
		}
		if e.Frag == "" || w.ch == nil || w.ch.IDs[e.Frag] <= w.pages[w.page].Start.Block {
			name = e.Title
		}
	}
	return name
}

// --- lists: the contents, the shelf ---

// shelfItems are the shelf's rows, as its tab and folder have them.
func (w *bookWin) shelfItems() []libItem {
	root := booksRoot()
	var es []libEntry
	for _, b := range w.shelf {
		rel, err := filepath.Rel(root, b.path)
		if err != nil {
			rel = filepath.Base(b.path)
		}
		es = append(es, libEntry{key: b.path, rel: filepath.ToSlash(rel), name: b.name, at: b.read, note: shelfNote(b)})
	}
	return libView(es, nil, w.shelfTab, w.shelfDir)
}

// shelfNote is what a shelf's row says beside the name: the book's type,
// and how far in if it was read.
func shelfNote(b shelfBook) string {
	kind := "epub"
	if isPDF(b.path) {
		kind = "pdf"
	}
	if b.read > 0 {
		return fmt.Sprintf("%s · %d%%", kind, b.pct)
	}
	return kind
}

// shelfGo shows the shelf's tab, in folder dir; the choice at the top.
func (w *bookWin) shelfGo(a *bro, tab int, dir string) {
	w.shelfTab, w.shelfDir, w.sel, w.top = tab, dir, 0, 0
	a.mem.ShelfTab, a.mem.ShelfDir = tab, dir
	a.mem.save()
	w.update(a)
}

// toShelf puts the shelf where the book is, to come back to it.
func (w *bookWin) toShelf(a *bro) {
	w.save(a)
	s := a.newBookWin("")
	s.back = w.path
	a.replaceWin(w, s)
}

// fromShelf goes back to the book the shelf was opened from.
func (w *bookWin) fromShelf(a *bro) {
	if w.back != "" {
		a.replaceWin(w, a.newBookWin(w.back))
	}
}

func (w *bookWin) listLines() []string {
	var ls []string
	if w.path == "" {
		for _, it := range w.shelfItems() {
			ls = append(ls, it.name)
		}
		return ls
	}
	if w.listMks {
		return w.markLines()
	}
	for _, e := range w.b.TOC {
		ls = append(ls, strings.Repeat("    ", min(e.Depth, 4))+e.Title)
	}
	return ls
}

func (w *bookWin) listOpen(a *bro, i int) {
	if i < 0 { // ↑ on an empty list: nothing drawn, so nothing kept the selection in it
		return
	}
	if w.path == "" {
		items := w.shelfItems()
		switch {
		case i >= len(items):
		case items[i].dir:
			w.shelfGo(a, libFolders, items[i].key)
		default:
			a.openBook(w, items[i].key)
		}
		return
	}
	if w.listPages {
		w.openThumb(a, i)
		return
	}
	if w.listMks {
		if i < len(w.marks) {
			w.goToMark(a, i)
		}
		return
	}
	if i >= len(w.b.TOC) {
		return
	}
	e := w.b.TOC[i]
	w.list = false
	w.goTo(e.Spine, book.Pos{})
	w.frag = e.Frag
	w.draw(a)
}

func (w *bookWin) drawList(a *bro) {
	w.libOf(a).put(a, w.p.Body, true)
}

// inkList says the list shows, in ink.
func (w *bookWin) inkList() bool { return w.list && !w.styling }

// libOf is the lists' ink, made the first time.
func (w *bookWin) libOf(a *bro) *libUI {
	if w.lib == nil {
		w.lib = newLibUI(a, func() libSpec { return w.libSpec(a) })
	}
	return w.lib
}

func (w *bookWin) inkBodies(a *bro) []inkBody {
	var bs []inkBody
	switch {
	case w.p.Outer.Empty() || !a.shows(w):
		return nil
	case w.styling && w.style != nil && w.style.pane.At == w.p.Body:
		bs = append(bs, w.style)
	case w.lib != nil && w.inkList() && w.lib.pane.At == w.p.Body:
		bs = append(bs, w.lib)
	case w.barUI != nil && w.barUI.shows(w.bar) && w.b != nil && !w.list && !w.styling:
		bs = append(bs, w.barUI)
	}
	return bs
}

// inkBody is its list's ink, if that shows.
func (w *bookWin) inkBody(a *bro) inkBody {
	if w.lib != nil && w.inkList() && !w.p.Outer.Empty() && a.shows(w) && w.lib.pane.At == w.p.Body {
		return w.lib
	}
	return nil
}

// update draws what changed of the list, if it shows; else all of it.
func (w *bookWin) update(a *bro) {
	if b := w.inkBody(a); b != nil && w.ex == nil && !a.overlay() {
		w.lib.put(a, w.p.Body, false)
		return
	}
	w.draw(a)
}

// libSpec is the list as it is: the shelf, or the book's contents or
// its bookmarks.
func (w *bookWin) libSpec(a *bro) libSpec {
	s := libSpec{sel: &w.sel, shown: &w.listN, edit: -1, open: func(i int) { w.listOpen(a, i) }}
	if w.path == "" {
		s.id = fmt.Sprint("shelf ", w.shelfTab, w.shelfDir)
		back := ""
		if w.back != "" {
			back = "back to the book"
		}
		s.head = libHeadSpec{all: "All Books", here: true, toAll: func() { w.shelfGo(a, w.shelfTab, "") },
			back: back, toBack: func() { w.fromShelf(a) }, tabs: libTabs(w.shelfTab, func(k int) { w.shelfGo(a, k, w.shelfDir) })}
		s.items = w.shelfItems()
		s.empty = "no books here: put EPUBs or PDFs on the Kobo (anywhere but its dot folders)"
		if w.looking {
			s.empty = "looking for books…"
		}
		if e := w.edit; e != nil {
			for i, it := range s.items {
				if it.key == e.key && !it.dir {
					s.edit = i
				}
			}
			s.prompt, s.typed = "name:", e.text
			s.editOK, s.editNo = func() { w.endRename(a, true) }, func() { w.endRename(a, false) }
		}
		s.buttons = func(_ int, it libItem) []libTab {
			if it.dir {
				return nil
			}
			return []libTab{{"rename", false, func() { w.startRename(a, it.key, it.name) }}}
		}
		return s
	}
	s.head = libHeadSpec{all: "All Books", toAll: func() { w.toShelf(a) },
		back: "back to the book", toBack: func() { w.list = false; w.draw(a) }, tabs: w.listTabs(a)}
	for _, l := range w.listLines() {
		s.items = append(s.items, libItem{name: l})
	}
	s.empty, s.id = "no contents in this book", "contents"
	if w.listPages {
		s.id, s.grid, s.items = "pages", w.pageGrid(a), nil
		return s
	}
	if w.listMks {
		s.id = "marks"
		s.empty = "no bookmarks yet: b, or the ribbon over the page"
		s.buttons = func(i int, _ libItem) []libTab {
			return []libTab{{"×", false, func() { w.deleteMark(a, i) }}}
		}
	}
	return s
}

// openBook puts the book at path in the shelf's window.
func (a *bro) openBook(w *bookWin, path string) {
	nw := a.newBookWin(path)
	a.replaceWin(w, nw)
}

// booksRoot is where the books are looked for: the Kobo's storage.
func booksRoot() string {
	if root := os.Getenv("HELLOBRO_BOOKS"); root != "" {
		return root
	}
	return "/mnt/onboard"
}

// findBooks looks for the EPUBs on the Kobo, away from the main loop.
func (a *bro) findBooks(w *bookWin) {
	root := booksRoot()
	w.looking = true
	known := maps.Clone(a.mem.Books) // the walk's own: a book's place is written meanwhile
	go func() {
		var found []shelfBook
		filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			if d.IsDir() {
				if p != root && (strings.HasPrefix(d.Name(), ".") || strings.Count(strings.TrimPrefix(p, root), "/") > 5) {
					return filepath.SkipDir
				}
				return nil
			}
			if (strings.HasSuffix(strings.ToLower(d.Name()), ".epub") || isPDF(d.Name())) && len(found) < bookShelfMax {
				b := shelfBook{path: p, name: shelfName(d.Name())}
				if pl, ok := known[p]; ok {
					b.pct, b.read, b.name = pl.Pct, pl.Read, placeName(p, pl)
				}
				found = append(found, b)
			}
			return nil
		})
		a.Do(func() {
			w.shelf, w.looking = found, false
			if a.shows(w) {
				w.draw(a)
			}
		})
	}()
}

// shelfName is a book's name from its file's: ".epub", ".kepub.epub"
// and ".pdf" off, however they're written.
func shelfName(file string) string {
	for _, ext := range []string{".epub", ".kepub", ".pdf"} {
		if strings.HasSuffix(strings.ToLower(file), ext) {
			file = file[:len(file)-len(ext)]
		}
	}
	return file
}

// bookExit keeps where each book open is, for quitting and sleep: while
// reading, a place is only kept every 20 s.
func (a *bro) bookExit() {
	for _, w := range a.windows() {
		if b, ok := w.(*bookWin); ok {
			b.save(a)
		}
	}
}

// --- turning pages ---

// goTo shows chapter spine at pos.
func (w *bookWin) goTo(spine int, pos book.Pos) {
	if spine != w.spine {
		w.ch, w.pics, w.pages = nil, nil, nil
	}
	w.dropCut()
	w.note, w.dest = nil, nil
	w.spine, w.at, w.panned = spine, pos, false
	w.laid = bookLaid{}
}

// turn goes d pages on (back if negative), across chapters.
func (w *bookWin) turn(a *bro, d int) {
	if w.b == nil || len(w.pages) == 0 || w.laying != nil { // the next pages aren't laid out yet
		return
	}
	w.note = nil
	two, step := w.laid.two, 1 // two side by side: a PDF's chapters, its pages, go two at a time too
	if two && (d == 1 || d == -1) {
		d *= 2
	}
	if two && w.pdf != nil {
		step = 2
	}
	switch n := w.page + d; {
	case w.panned && (d == 1 || d == -1) && w.panStep(d): // moved by a finger: a screenful on from there
	case n >= len(w.pages):
		if w.spine+step >= len(w.b.Spine) {
			return
		}
		w.goTo(w.spine+step, book.Pos{})
	case n < 0:
		if w.spine == 0 {
			return
		}
		w.goTo(max(0, w.spine-step), book.Pos{Block: 1 << 30}) // its last page
	default:
		if two {
			n -= n % 2
		}
		w.page, w.panned = n, false
		w.at = w.pages[n].Start
		w.dropCut()
	}
	w.turns++
	w.draw(a)
	if w.ch != nil && w.page < len(w.pages) && !w.panned {
		w.at = w.pages[w.page].Start
	}
	if time.Since(w.savedAt) > bookSaveEvery {
		w.save(a)
	}
}

// save keeps the place.
func (w *bookWin) save(a *bro) {
	if w.b == nil {
		return
	}
	if a.mem.Books == nil {
		a.mem.Books = map[string]bookPlace{}
	}
	pct := w.pct()
	if len(w.pages) == 0 { // its chapter's being laid out: as far as it was
		pct = a.mem.Books[w.path].Pct
	}
	if pl, ok := a.mem.Books[w.path]; ok && w.aside() { // all but the place
		pl.Marks, pl.Pages, pl.Zoom, pl.NoOwnFonts = w.marks, w.pageMode, w.zoom, w.noOwn
		a.mem.Books[w.path] = pl
		a.mem.save()
		w.savedAt = time.Now()
		return
	}
	a.mem.Books[w.path] = bookPlace{Title: w.b.Title, Name: w.named, Spine: w.spine, Block: w.at.Block, Off: w.at.Off, Pct: pct, Read: time.Now().Unix(), Marks: w.marks, Pages: w.pageMode, Zoom: w.zoom, NoOwnFonts: w.noOwn}
	a.mem.save()
	w.savedAt = time.Now()
}

// restyle sets the books in another size or font, from a key: the
// note says which.
func (a *bro) restyle(px int, font string) {
	st := a.bookStyle()
	st.px, st.font = px, font
	a.setBookStyle(st)
	a.Notify(fmt.Sprintf("%s · %d px", a.bookFaces().fam.name, a.bookPx()))
}

func (w *bookWin) press(a *bro, code uint16, value int32) bool {
	m := &a.tv.mods
	if m.ctrl || m.alt || m.meta {
		return false
	}
	ch, _ := kobo.KeyChar(code, m.shift, m.caps)
	if w.styling {
		return w.styleKey(a, code, ch, value) || value == 0
	}
	if value == 0 {
		return false
	}
	if e := w.edit; e != nil {
		if done, ok := nameKey(&e.text, code, ch); done {
			w.endRename(a, ok)
		} else {
			w.update(a)
		}
		return true
	}
	if e := w.ex; e != nil {
		done, ok := exKey(e, code, ch)
		if !done {
			a.drawEx(a.exStrip(w.p.Body), e, w.exCmds(a))
			return true
		}
		w.ex = nil
		a.vkAsk(false)
		if ok {
			a.exRun(w.exCmds(a), e.text, func(text string) { w.exOpen(a, text) })
		}
		if !w.gone && !a.overlay() { // :help's menu stays
			w.draw(a)
		}
		return true
	}
	if ch == ":" && w.b != nil && !w.styling {
		w.exOpen(a, "")
		return true
	}
	if ch == "q" && w.b != nil { // the book put away: the shelf
		w.toShelf(a)
		return true
	}
	if ch == "?" && w.b != nil {
		a.showSheet(w.Title()+": keys and commands", bookKeys(w.pdf != nil), w.exCmds(a))
		return true
	}
	if w.list && w.listPages {
		by := map[uint16]int{103: -w.listCols, 108: w.listCols, 105: -1, 106: 1, 104: -w.listN, 109: w.listN}
		switch {
		case by[code] != 0:
			w.sel += by[code]
		case code == kobo.KeyEnter:
			w.listOpen(a, w.sel)
			return true
		case code == kobo.KeyEsc, ch == "t", ch == "o":
			w.list = false
		case code == kobo.KeyTab:
			w.showList(a, false)
			return true
		case ch == "b":
			w.showList(a, true)
			return true
		default:
			return false
		}
		w.update(a)
		return true
	}
	if w.list {
		switch {
		case code == 103 || ch == "k": // up
			w.sel--
		case code == 108 || ch == "j":
			w.sel++
		case code == 104: // PgUp
			w.sel -= max(1, w.listN)
		case code == 109:
			w.sel += max(1, w.listN)
		case code == kobo.KeyEnter:
			w.listOpen(a, w.sel)
			return true
		case code == kobo.KeyTab && w.path == "": // the shelf's next tab
			w.shelfGo(a, (w.shelfTab+1)%len(libTabNames), w.shelfDir)
			return true
		case code == kobo.KeyBackspace && w.path == "" && w.shelfTab == libFolders && w.shelfDir != "": // up a folder
			w.listOpen(a, 0)
			return true
		case code == kobo.KeyEsc && w.path == "" && w.back != "":
			w.fromShelf(a)
			return true
		case code == 60 && w.path == "": // F2: rename
			if items := w.shelfItems(); w.sel < len(items) && !items[w.sel].dir {
				w.startRename(a, items[w.sel].key, items[w.sel].name)
			}
			return true
		case code == kobo.KeyEsc && w.b != nil, ch == "t" && w.b != nil:
			w.list = false
		case code == kobo.KeyTab && w.b != nil && w.listMks && w.pdf != nil, ch == "o" && w.pdf != nil:
			w.showPages(a)
			return true
		case code == kobo.KeyTab && w.b != nil:
			w.showList(a, !w.listMks)
			return true
		case ch == "b" && w.b != nil:
			w.showList(a, true)
			return true
		case (ch == "d" || code == 111) && w.listMks: // Delete
			w.deleteMark(a, w.sel)
			return true
		default:
			return false
		}
		w.update(a)
		return true
	}
	if a.hintKey(&w.hints, code, ch, value) {
		return true
	}
	if n := w.note; n != nil { // Enter goes there (a word's: its next page), Esc closes it, another key too and goes on
		if n.word != "" && (code == kobo.KeyEnter || code == kobo.KeySpace) && n.page != nil && w.noteNext(a) {
			return true
		}
		w.note = nil
		switch {
		case code == kobo.KeyEnter && n.page != nil && n.word != "":
			w.draw(a)
			return true
		case code == kobo.KeyEnter && n.page != nil:
			w.goThere(a, n.link)
			return true
		case code == kobo.KeyEsc:
			w.draw(a)
			return true
		}
		w.draw(a)
	}
	if w.gKeys(a, code, ch) {
		return true
	}
	switch {
	case ch == "f" || ch == "F": // a link by its letters
		w.startHints(a, ch == "F")
	case ch == "H" && w.from != nil:
		w.goBack(a)
	case ch == "G" && w.b != nil: // the book's last page
		last := len(w.b.Spine) - 1
		if w.pdf != nil && w.laid.two {
			last -= last % 2
		}
		w.jump(a, last, book.Pos{Block: 1 << 30})
	case code == kobo.KeyEsc && (!w.cut.Empty() || w.corner != nil):
		w.dropCut()
		w.draw(a)
	case code == kobo.KeyEsc && w.selecting: // nothing cut: the tool put down
		w.selecting = false
		w.draw(a)
	case (ch == "+" || ch == "=") && w.pdf != nil:
		w.zoomStep(a, 1)
	case ch == "-" && w.pdf != nil:
		w.zoomStep(a, -1)
	case code == kobo.KeySpace || code == 106 || code == 109 || code == 108 || ch == "j" || ch == "l" || ch == "n":
		w.turn(a, 1)
	case code == 105 || code == 104 || code == 103 || code == kobo.KeyBackspace || ch == "k" || ch == "h" || ch == "p":
		w.turn(a, -1)
	case code == 102: // Home: the chapter's start
		w.turn(a, -w.page)
	case code == 107: // End: the chapter's last page, of two side by side the last two
		last := len(w.pages) - 1
		if w.laid.two {
			last -= last % 2
		}
		if last != w.page {
			w.turn(a, last-w.page) // of two, an even step: turn doubles only one
		}
	case ch == "+" || ch == "=":
		a.restyle(min(bookPxMax, a.bookPx()+bookPxStep), a.bookFaces().fam.name)
	case ch == "-":
		a.restyle(max(bookPxMin, a.bookPx()-bookPxStep), a.bookFaces().fam.name)
	case (ch == "a" || ch == "A") && w.b != nil && w.pdf == nil: // Aa, as on the bar
		fams := w.fontNames(a)
		i := slices.IndexFunc(fams, func(f bookFamily) bool { return w.fontPicked(a, f) })
		d := 1
		if ch == "A" {
			d = len(fams) - 1
		}
		w.restyleFont(a, fams[(i+d)%len(fams)].name)
	case ch == "t" || code == kobo.KeyEnter:
		w.openContents(a)
	case ch == "s" && w.b != nil:
		w.openStyle(a)
	case ch == "b" && w.b != nil:
		w.toggleMark(a)
	case ch == "o" && w.pdf != nil:
		w.showPages(a)
	case code == kobo.KeyEsc:
		w.toShelf(a)
	default:
		return false
	}
	return true
}

// openContents shows the book's contents, the chapter shown picked;
// the bookmarks if it has no contents.
func (w *bookWin) openContents(a *bro) {
	if w.b != nil {
		w.showList(a, len(w.b.TOC) == 0)
	}
}

// tap: on the list or the style panel, a row; on a page, the left
// third back, the rest on, the top the contents but for its right
// corner, a bookmark; the bar over it, its buttons (bookmarks.go).
func (w *bookWin) tap(a *bro, p image.Point) {
	body := w.p.Body
	if !p.In(body) {
		return
	}
	if w.ex != nil { // a tap elsewhere leaves the line
		w.ex = nil
		a.vkAsk(false)
		w.draw(a)
		return
	}
	if w.list || w.styling {
		for _, r := range w.rows {
			if p.In(r.r) {
				r.do()
				return
			}
		}
		return
	}
	a.dropHints(&w.hints, a.shows(w))
	if w.selecting {
		if !(p.In(w.bar) && w.barTap(a, p)) {
			w.selectTap(a, p)
		}
		return
	}
	if w.note != nil {
		w.noteTap(a, p)
		return
	}
	if !w.cut.Empty() { // a part cut out: its buttons, or away with it
		for i, r := range w.cutRows {
			if p.In(r.r) {
				w.pressCut(a, i)
				return
			}
		}
		w.dropCut()
		w.draw(a)
		return
	}
	link := w.linkAt(p)
	switch {
	case p.In(w.bar) && w.b != nil:
		w.barTap(a, p)
	case p.In(w.markCorner()) && w.b != nil:
		w.toggleMark(a)
	case link != "":
		w.followLink(a, link)
	case p.Y < w.area.Min.Y+w.area.Dy()/8:
		w.openContents(a)
	case p.X < body.Min.X+body.Dx()/3:
		w.turn(a, -1)
	default:
		w.turn(a, 1)
	}
}

func (w *bookWin) closing(a *bro) {
	if w.ex != nil {
		w.ex = nil
		a.vkAsk(false)
	}
	if w.edit != nil {
		w.edit = nil
		a.vkAsk(false)
	}
	w.gone = true
	if w.finding != nil {
		w.finding.Store(true)
	}
	w.save(a)
	if w.pdf != nil {
		w.pdf.Close()
	} else if w.b != nil {
		w.b.Close()
	}
	w.place(a, kobo.Panel{})
}
