package web

// What a page shows, as a book's blocks: its tree walked, each element
// set as a browser does when a page has no style of its own. A site's
// CSS isn't read: its colours and columns are for another screen. Of the
// style attributes, what hides things counts.

import (
	"cmp"
	"net/url"
	"strconv"
	"strings"
	"unicode"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"

	"hellobro/book"
)

// Flow is what a page shows, as it was when it was made.
type Flow struct {
	book.Chapter
	Nodes   []int // each block's element (Page.ID): the place in the page that stays, however it's shown
	Targets []int // what can be tapped: a span's or a picture's Link is "t" and its place here
	Pics    []Pic // its pictures, in order, each once
}

// Pic is a picture: its whole address, which is its block's Src, and its
// size if the page says.
type Pic struct {
	Src  string
	W, H int
}

// Target is the element link, an Item's, stands for; 0 if none.
func (f *Flow) Target(link string) int {
	if i, err := strconv.Atoi(strings.TrimPrefix(link, "t")); err == nil && i >= 0 && i < len(f.Targets) {
		return f.Targets[i]
	}
	return 0
}

// Find is the next place after at with text in it, in any case, round
// from the end to the start.
func (f *Flow) Find(at book.Pos, text string) (book.Pos, bool) {
	q := strings.ToLower(text)
	n := len(f.Blocks)
	if q == "" || n == 0 {
		return book.Pos{}, false
	}
	first := min(max(0, at.Block), n-1)
	for k := 0; k <= n; k++ {
		i := (first + k) % n
		var b strings.Builder
		for _, sp := range f.Blocks[i].Spans {
			b.WriteString(sp.Text)
		}
		s, from := strings.ToLower(b.String()), 0
		if k == 0 {
			from = min(len(s), at.Off+1)
		}
		if j := strings.Index(s[from:], q); j >= 0 {
			return book.Pos{Block: i, Off: from + j}, true
		}
	}
	return book.Pos{}, false
}

// Flow is what the page shows now: its text, without the site's menus
// round it unless whole.
func (p *Page) Flow(whole bool) *Flow {
	p.mu.Lock()
	defer p.mu.Unlock()
	body := bodyOf(p.doc)
	root, main := body, false
	if !whole {
		if m := mainOf(body); m != nil {
			root, main = m, true
		}
	}
	f := p.flow(root, whole, main)
	if !whole && words(f) < 40 { // all menus, or the text isn't where it's said to be
		if g := p.flow(body, true, false); words(g) > words(f) {
			f = g
		}
	}
	return f
}

func bodyOf(doc *html.Node) *html.Node {
	if b := find(doc, func(n *html.Node) bool { return n.DataAtom == atom.Body }); b != nil {
		return b
	}
	return doc
}

// Words is how much there is to read in it.
func (f *Flow) Words() int { return words(f) }

func words(f *Flow) int {
	n := len(f.Pics) * 40
	for _, b := range f.Blocks {
		for _, sp := range b.Spans {
			n += len(strings.Fields(sp.Text))
		}
	}
	return n
}

// mainOf is where the page says its text is; nil if it doesn't, or says
// so of several. An article in it, if it's the one and there's a text in
// it, is more to the point: a README, under its project's files.
func mainOf(body *html.Node) *html.Node {
	m := find(body, func(n *html.Node) bool { return (n.DataAtom == atom.Main || attr(n, "role") == "main") && !hidden(n) })
	if m == nil {
		return oneArticle(body)
	}
	if art := oneArticle(m); art != nil && len(strings.Fields(textOf(art))) >= 100 {
		return art
	}
	return m
}

// oneArticle is the article in n, if there's just one.
func oneArticle(body *html.Node) *html.Node {
	var art *html.Node
	for n := range body.Descendants() {
		if n.DataAtom == atom.Article {
			if art != nil { // a list of them: a blog's front page
				return nil
			}
			art = n
		}
	}
	return art
}

// flowing is the style an element hands on to what's in it.
type flowing struct {
	style  book.Style
	scale  float32
	align  book.Align
	indent float32
	pre    bool
	link   string
	head   int
	cell   bool // in a table's row set as one line: its blocks don't break it
}

type flower struct {
	p      *Page
	f      *Flow
	whole  bool
	main   bool
	cur    *book.Block
	node   *html.Node // cur's
	block  *html.Node // the block element we're in
	gap    float32
	bullet string
	col    int // the column in a <pre>'s line, for its tabs
	seen   map[string]bool
	deep   int // in so many shadows
}

func (p *Page) flow(root *html.Node, whole, main bool) *Flow {
	w := &flower{p: p, f: &Flow{Chapter: book.Chapter{IDs: map[string]int{}}}, whole: whole, main: main, block: root, seen: map[string]bool{}}
	st := flowing{scale: 1, align: book.Left}
	if root.Type == html.ElementNode {
		w.element(root, st)
	} else {
		w.children(root, st)
	}
	w.flush()
	return w.f
}

func (w *flower) children(n *html.Node, st flowing) {
	if s := w.p.shadows[n]; s != nil && w.deep < 50 { // shown in its place
		w.deep++
		defer func() { w.deep-- }()
		n = s
	} else if n.DataAtom == atom.Slot && w.deep > 0 {
		if in := w.p.slotted(n); in != nil {
			for _, c := range in {
				w.child(c, st)
			}
			return
		}
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		w.child(c, st)
	}
}

func (w *flower) child(c *html.Node, st flowing) {
	switch c.Type {
	case html.TextNode:
		w.text(c.Data, st)
	case html.ElementNode:
		w.element(c, st)
	}
}

// blocks are the elements that start a line of their own.
var blocks = map[atom.Atom]bool{
	atom.Address: true, atom.Article: true, atom.Aside: true, atom.Blockquote: true, atom.Body: true, atom.Caption: true, atom.Center: true,
	atom.Dd: true, atom.Details: true, atom.Dialog: true, atom.Div: true, atom.Dl: true, atom.Dt: true, atom.Fieldset: true, atom.Figcaption: true,
	atom.Figure: true, atom.Footer: true, atom.Form: true, atom.H1: true, atom.H2: true, atom.H3: true, atom.H4: true, atom.H5: true, atom.H6: true,
	atom.Header: true, atom.Hr: true, atom.Legend: true, atom.Li: true, atom.Main: true, atom.Menu: true, atom.Nav: true, atom.Ol: true, atom.P: true,
	atom.Pre: true, atom.Section: true, atom.Summary: true, atom.Table: true, atom.Tr: true, atom.Ul: true,
}

// unshown are the elements with nothing to read in them.
var unshown = map[atom.Atom]bool{
	atom.Head: true, atom.Script: true, atom.Style: true, atom.Template: true, atom.Svg: true, atom.Canvas: true, atom.Object: true, atom.Embed: true,
	atom.Datalist: true, atom.Title: true, atom.Link: true, atom.Meta: true, atom.Map: true,
	atom.Progress: true, atom.Meter: true,
}

// uiClasses are what the big sites' own print sheets leave out, and what
// many call their text for screen readers and the headings' ¶.
var uiClasses = map[string]bool{
	"noprint": true, "mw-editsection": true, "mw-jump-link": true, "sr-only": true, "visually-hidden": true, "visuallyhidden": true,
	"screen-reader-text": true, "skip-link": true, "skip-to-content": true, "headerlink": true, "vector-dropdown": true, "vector-menu": true,
}

func hidden(n *html.Node) bool {
	if _, ok := hasAttr(n, "hidden"); ok || attr(n, "aria-hidden") == "true" {
		return true
	}
	if s := attr(n, "style"); s != "" {
		s = strings.ToLower(strings.Join(strings.Fields(s), ""))
		if strings.Contains(s, "display:none") || strings.Contains(s, "visibility:hidden") {
			return true
		}
	}
	return false
}

var headScale = [7]float32{1, 1.5, 1.3, 1.15, 1.05, 1, 0.9}

// skips says if n isn't to be shown.
func (w *flower) skips(n *html.Node) bool {
	if unshown[n.DataAtom] || n.Namespace == "svg" || hidden(n) || n.DataAtom == atom.Noscript && w.p.Scripting {
		return true
	}
	if _, open := hasAttr(n, "open"); n.DataAtom == atom.Dialog && !open {
		return true
	}
	if w.whole {
		return false
	}
	switch n.DataAtom {
	case atom.Nav:
		return true
	case atom.Header, atom.Footer, atom.Aside: // of the site; the text's own has its title, its notes
		if !w.main {
			return true
		}
	}
	switch attr(n, "role") {
	case "navigation", "search", "dialog":
		return true
	}
	for _, c := range strings.Fields(attr(n, "class")) {
		if uiClasses[c] {
			return true
		}
	}
	return false
}

func (w *flower) element(n *html.Node, st flowing) {
	if w.skips(n) {
		return
	}
	tag, isBlock := n.DataAtom, blocks[n.DataAtom] && !st.cell
	if isBlock {
		w.flush()
	}
	if id := attr(n, "id"); id != "" {
		w.mark(id)
	}
	var above, below float32
	if isBlock {
		was := w.block
		w.block = n
		defer func() { w.block = was }()
	}
	switch tag {
	case atom.B, atom.Strong, atom.Th:
		st.style |= book.Bold
	case atom.I, atom.Em, atom.Cite, atom.Var, atom.Dfn:
		st.style |= book.Italic
	case atom.Code, atom.Tt, atom.Kbd, atom.Samp:
		st.style |= book.Mono
	case atom.Sup:
		st.style |= book.Sup
	case atom.Sub:
		st.style |= book.Sub
	case atom.Small:
		st.scale *= 0.85
	case atom.Big:
		st.scale *= 1.2
	case atom.Q:
		w.span("“", st)
		w.children(n, st)
		w.span("”", st)
		return
	case atom.A:
		if name := attr(n, "name"); name != "" {
			w.mark(name)
		}
		if _, ok := hasAttr(n, "href"); ok {
			if t := strings.TrimSpace(textOf(n)); t == "¶" || t == "#" || t == "§" || t == "🔗" { // a heading's link to itself
				return
			}
			if w.cur != nil && len(w.cur.Spans) > 0 && !w.endsSpace() && w.cur.Spans[len(w.cur.Spans)-1].Link != "" {
				w.span(" ", flowing{scale: st.scale, align: st.align, indent: st.indent}) // a menu's, apart by its style
			}
			st.link = w.target(n)
		}
	case atom.H1, atom.H2, atom.H3, atom.H4, atom.H5, atom.H6:
		st.head = int(n.Data[1] - '0')
		st.style |= book.Bold
		st.scale = headScale[st.head]
		above, below = 1.2, 0.5
	case atom.P:
		above, below = 0.5, 0.5
	case atom.Blockquote:
		st.indent += 1.5
		above, below = 0.5, 0.5
	case atom.Ul, atom.Ol, atom.Menu:
		w.list(n, st, isBlock)
		return
	case atom.Li: // in no list: w.list has the others
		if isBlock {
			st.indent += 1.5
			w.bullet = "•"
		}
	case atom.Dl:
		above, below = 0.4, 0.4
	case atom.Dt:
		above = 0.3
	case atom.Dd:
		st.indent += 1.5
	case atom.Pre, atom.Listing, atom.Plaintext, atom.Xmp:
		st.style |= book.Mono
		st.scale *= 0.95
		st.pre = !st.cell
		st.align = book.Left
		w.col = 0
		above, below = 0.5, 0.5
	case atom.Center:
		st.align = book.Center
	case atom.Figure:
		above, below = 0.5, 0.5
	case atom.Figcaption, atom.Caption:
		st.scale *= 0.9
		st.style |= book.Italic
		below = 0.4
	case atom.Details:
		w.gapped(0.4)
		w.details(n, st)
		w.flush()
		w.gapped(0.4)
		return
	case atom.Table:
		w.table(n, st)
		return
	case atom.Br:
		if st.cell {
			w.span(" ", st)
		} else {
			w.col = 0
			w.span("\n", st)
		}
		return
	case atom.Wbr:
		return
	case atom.Hr:
		if !st.cell {
			w.add(book.Block{Kind: book.Rule}, n)
		}
		return
	case atom.Img, atom.Image:
		w.picture(n, st)
		return
	case atom.Iframe, atom.Video, atom.Audio:
		if src := mediaSrc(n); src != "" {
			if u, err := w.p.resolve(src); err == nil && (u.Scheme == "http" || u.Scheme == "https") {
				st.link = w.target(n)
				what := map[atom.Atom]string{atom.Iframe: "frame", atom.Video: "video", atom.Audio: "sound"}[tag]
				w.span("["+what+": "+u.Host+"]", st)
			}
		}
		return
	case atom.Input:
		w.input(n, st)
		return
	case atom.Button:
		w.button(n, strings.ToLower(attr(n, "type")), textOf(n), st)
		return
	case atom.Select:
		if st.link = w.target(n); picked(n) >= 0 {
			w.span("["+oneLine(textOf(options(n)[picked(n)]))+" …]", st)
		}
		return
	case atom.Textarea:
		st.link = w.target(n)
		w.field(oneLine(textOf(n)), w.p.labelOf(n), st)
		return
	case atom.Math: // its text, as far as that goes
		st.style |= book.Italic
	case atom.Annotation, atom.AnnotationXml:
		return
	}
	if isBlock {
		switch strings.ToLower(attr(n, "align")) {
		case "center":
			st.align = book.Center
		case "right":
			st.align = book.Right
		case "left":
			st.align = book.Left
		}
		w.gapped(above)
	}
	w.children(n, st)
	if isBlock {
		w.flush()
		w.gapped(below)
		w.bullet = "" // an empty item's
	} else if blocks[tag] { // in a row's line: apart from what's next to it
		w.span(" ", st)
	}
}

func (w *flower) list(n *html.Node, st flowing, isBlock bool) {
	if isBlock {
		w.gapped(0.3)
		st.indent += 1.5
	}
	num, _ := strconv.Atoi(attr(n, "start"))
	if num == 0 {
		num = 1
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if c.Type != html.ElementNode || w.skips(c) {
			continue
		}
		if c.DataAtom != atom.Li || !isBlock {
			w.element(c, st)
			continue
		}
		w.flush()
		w.bullet = "•"
		if n.DataAtom == atom.Ol {
			if v, err := strconv.Atoi(attr(c, "value")); err == nil {
				num = v
			}
			w.bullet = strconv.Itoa(num) + "."
			num++
		}
		if id := attr(c, "id"); id != "" {
			w.mark(id)
		}
		was := w.block
		w.block = c
		w.children(c, st)
		w.flush()
		w.block, w.bullet = was, ""
	}
	if isBlock {
		w.gapped(0.3)
	}
}

// details is what a <details> shows: its summary, a tap on which opens
// it, and if it's open the rest.
func (w *flower) details(n *html.Node, st flowing) {
	_, open := hasAttr(n, "open")
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if c.DataAtom == atom.Summary {
			w.flush()
			sst := st
			sst.style |= book.Bold
			sst.link, sst.cell = w.target(c), true
			mark := map[bool]string{true: "− ", false: "+ "}[open]
			was := w.block
			w.block = c
			w.span(mark, sst)
			w.children(c, sst)
			if len(w.cur.Spans) == 1 && w.cur.Spans[0].Text == mark { // an icon, likely
				w.cur = nil
			}
			w.flush()
			w.block = was
			break
		}
	}
	if !open {
		return
	}
	st.indent++
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		switch {
		case c.DataAtom == atom.Summary:
		case c.Type == html.TextNode:
			w.text(c.Data, st)
		case c.Type == html.ElementNode:
			w.element(c, st)
		}
	}
}

// table sets a table a row at a time: a table of data as a line a row,
// its cells apart; one that only lays the page out (or has whole texts
// in its cells) as what's in them, one after another.
func (w *flower) table(n *html.Node, st flowing) {
	w.flush()
	st.align = book.Left
	data, rows := false, []*html.Node{}
	var caption *html.Node
	var walk func(n *html.Node)
	walk = func(n *html.Node) {
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			switch c.DataAtom {
			case atom.Tr:
				rows = append(rows, c)
				for d := c.FirstChild; d != nil; d = d.NextSibling {
					data = data || d.DataAtom == atom.Th
				}
			case atom.Thead, atom.Tbody, atom.Tfoot:
				if !w.skips(c) {
					walk(c)
				}
			case atom.Caption:
				caption = c
			}
		}
	}
	walk(n)
	w.gapped(0.5)
	if caption != nil {
		w.element(caption, st)
	}
	for _, r := range rows {
		if w.skips(r) {
			continue
		}
		w.flush()
		was := w.block
		w.block = r
		if id := attr(r, "id"); id != "" {
			w.mark(id)
		}
		line := !long(r)
		sep := "  "
		if data {
			sep = "  |  "
			w.gapped(0.25)
		}
		for c, k := r.FirstChild, 0; c != nil; c = c.NextSibling {
			if c.DataAtom != atom.Td && c.DataAtom != atom.Th || w.skips(c) {
				continue
			}
			cst := st
			if c.DataAtom == atom.Th {
				cst.style |= book.Bold
			}
			if id := attr(c, "id"); id != "" {
				w.mark(id)
			}
			if !line {
				w.flush()
				w.children(c, cst)
				w.flush()
				continue
			}
			cst.cell = true
			if k > 0 {
				w.raw(sep, st) // an empty cell's too
			}
			w.children(c, cst)
			k++
		}
		if line && w.cur != nil { // no marks after the last cell with something in it
			for last := &w.cur.Spans[len(w.cur.Spans)-1]; ; {
				t, cut := strings.CutSuffix(strings.TrimRight(last.Text, " "), strings.TrimRight(sep, " "))
				if !cut || !data {
					break
				}
				last.Text = t
			}
		}
		w.flush()
		w.block = was
	}
	w.gapped(0.5)
}

// long says if a row's cells have more in them than a line takes: lists,
// code, tables, pictures, several paragraphs.
func long(tr *html.Node) bool {
	paras := 0
	for d := range tr.Descendants() {
		switch d.DataAtom {
		case atom.Ul, atom.Ol, atom.Pre, atom.Table, atom.Dl, atom.Blockquote, atom.H1, atom.H2, atom.H3:
			return true
		case atom.Img:
			if w, h := sizeAttr(d); w == 0 || h == 0 || w > iconMax && h > iconMax {
				return true
			}
		case atom.P:
			if paras++; paras > 4 {
				return true
			}
		}
	}
	return false
}

const iconMax = 32 // a picture this small is an icon: not shown

func sizeAttr(n *html.Node) (int, int) {
	px := func(key string) int {
		v, err := strconv.ParseFloat(strings.TrimSuffix(strings.TrimSpace(attr(n, key)), "px"), 32)
		if err != nil || v < 0 || v > 20000 {
			return 0
		}
		return int(v)
	}
	return px("width"), px("height")
}

func (w *flower) picture(n *html.Node, st flowing) {
	alt := strings.Join(strings.Fields(attr(n, "alt")), " ")
	pw, ph := sizeAttr(n)
	u := w.picSrc(n)
	if u == nil || strings.HasSuffix(strings.ToLower(u.Path), ".svg") || u.Scheme == "data" && strings.HasPrefix(u.Opaque, "image/svg") {
		if alt != "" { // no SVGs yet: its words
			w.span("["+alt+"]", st)
		}
		return
	}
	if pw > 0 && pw <= iconMax || ph > 0 && ph <= iconMax || st.cell {
		return
	}
	w.flush()
	src := u.String()
	w.add(book.Block{Kind: book.Picture, Src: src, Align: book.Center, Link: st.link}, n)
	if !w.seen[src] {
		w.seen[src] = true
		w.f.Pics = append(w.f.Pics, Pic{src, pw, ph})
	}
}

// picSrc is where n's picture is: its src, or what a page that waits for
// a script to load it keeps it in, or the first of its srcset.
func (w *flower) picSrc(n *html.Node) *url.URL {
	first := func(set string) string {
		if f := strings.Fields(set); len(f) > 0 {
			return strings.TrimSuffix(f[0], ",")
		}
		return ""
	}
	for _, ref := range []string{attr(n, "data-src"), attr(n, "data-lazy-src"), attr(n, "data-original"), attr(n, "src"), first(attr(n, "data-srcset")), first(attr(n, "srcset"))} {
		if ref == "" {
			continue
		}
		u, err := w.p.resolve(ref)
		if err != nil || u.Scheme != "http" && u.Scheme != "https" && u.Scheme != "file" && u.Scheme != "data" {
			continue
		}
		if u.Scheme == "data" && len(ref) < 200 { // a blank, till a script runs
			continue
		}
		return u
	}
	return nil
}

func (w *flower) target(n *html.Node) string {
	w.f.Targets = append(w.f.Targets, w.p.id(n))
	return "t" + strconv.Itoa(len(w.f.Targets)-1)
}

func (w *flower) mark(id string) {
	if _, ok := w.f.IDs[id]; !ok {
		w.f.IDs[id] = len(w.f.Blocks) // cur, if there's one, is the next
	}
}

func (w *flower) gapped(g float32) { w.gap = max(w.gap, g) }

// text adds a text node's: its spaces made one, over the spans too.
func (w *flower) text(s string, st flowing) {
	if st.pre {
		w.span(w.tabs(s), st)
		return
	}
	var b strings.Builder
	space := w.endsSpace()
	for _, r := range s {
		switch {
		case r == ' ' || r == '\n' || r == '\t' || r == '\r' || r == '\f':
			if !space {
				b.WriteByte(' ')
			}
			space = true
		case r == '\u200b' || r == '\u2060' || r == '\ufeff' || unicode.Is(unicode.Cc, r): // of no width: the fonts would show a box
		default:
			b.WriteRune(r)
			space = false
		}
	}
	if b.Len() > 0 {
		w.span(b.String(), st)
	}
}

// endsSpace says if what's before ends with a space: at a block's start,
// or a line's, as if it did.
func (w *flower) endsSpace() bool {
	if w.cur == nil || len(w.cur.Spans) == 0 {
		return true
	}
	t := w.cur.Spans[len(w.cur.Spans)-1].Text
	return strings.HasSuffix(t, " ") || strings.HasSuffix(t, "\n")
}

// tabs is a <pre>'s text with its tabs as spaces, to every eighth column
// as browsers do; but 4, as the lines here are short.
func (w *flower) tabs(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch r {
		case '\t':
			n := 4 - w.col%4
			b.WriteString("    "[:n])
			w.col += n
		case '\n':
			w.col = 0
			b.WriteByte('\n')
		case '\r', '\u200b', '\ufeff':
		default:
			w.col++
			b.WriteRune(r)
		}
	}
	return b.String()
}

// span adds text that has its spaces already, but one after another.
func (w *flower) span(s string, st flowing) {
	if s == " " && w.endsSpace() {
		return
	}
	w.raw(s, st)
}

func (w *flower) raw(s string, st flowing) {
	if s == "" {
		return
	}
	if w.cur == nil {
		w.cur = &book.Block{Align: st.align, Pre: st.pre, Indent: st.indent, Head: st.head}
		w.node = w.block
	}
	sp := w.cur.Spans
	if n := len(sp); n > 0 && s != "\n" && sp[n-1].Text != "\n" && sp[n-1].Style == st.style && sp[n-1].Scale == st.scale && sp[n-1].Link == st.link {
		sp[n-1].Text += s
		return
	}
	w.cur.Spans = append(sp, book.Span{Text: s, Style: st.style, Scale: st.scale, Link: st.link})
}

// flush ends the block being made, if there's something in it to read.
func (w *flower) flush() {
	c := w.cur
	w.cur = nil
	if c == nil {
		return
	}
	blank := func(s string) bool { return strings.TrimSpace(s) == "" }
	if c.Pre { // only its first and last line ends go
		last := len(c.Spans) - 1
		c.Spans[last].Text = strings.TrimRight(c.Spans[last].Text, "\n ")
		for len(c.Spans) > 0 && blank(c.Spans[len(c.Spans)-1].Text) {
			c.Spans = c.Spans[:len(c.Spans)-1]
		}
	} else {
		for len(c.Spans) > 0 && blank(c.Spans[0].Text) {
			c.Spans = c.Spans[1:]
		}
		for len(c.Spans) > 0 && blank(c.Spans[len(c.Spans)-1].Text) {
			c.Spans = c.Spans[:len(c.Spans)-1]
		}
	}
	if len(c.Spans) == 0 {
		return
	}
	if !c.Pre {
		c.Spans[0].Text = strings.TrimLeft(c.Spans[0].Text, " ")
		last := len(c.Spans) - 1
		c.Spans[last].Text = strings.TrimRight(c.Spans[last].Text, " ")
	}
	c.Bullet, w.bullet = w.bullet, ""
	w.add(*c, w.node)
}

func (w *flower) add(b book.Block, n *html.Node) {
	w.flush() // what a picture or a rule comes after
	b.Above, w.gap = w.gap, 0
	w.f.Blocks = append(w.f.Blocks, b)
	w.f.Nodes = append(w.f.Nodes, w.p.id(n))
}

// --- a form's controls ---

// field is one to type in: what's in it, or what it's for.
func (w *flower) field(v, label string, st flowing) {
	if r := []rune(v); len(r) > 60 {
		v = string(r[:60]) + "…"
	}
	if v == "" {
		v = strings.TrimSpace(label + " ______")
	}
	w.span("["+v+"]", st)
}

func (w *flower) input(n *html.Node, st flowing) {
	_, on := hasAttr(n, "checked")
	_, off := hasAttr(n, "disabled")
	if !off { // else a list of things done, likely
		if t := strings.ToLower(attr(n, "type")); t != "hidden" {
			st.link = w.target(n)
		}
	}
	switch t := strings.ToLower(attr(n, "type")); t {
	case "checkbox":
		w.span(map[bool]string{true: "[x]", false: "[ ]"}[on], st)
		st.link = ""
		w.span(" ", st)
	case "radio":
		w.span(map[bool]string{true: "(x)", false: "( )"}[on], st)
		st.link = ""
		w.span(" ", st)
	case "submit", "button", "reset":
		w.button(n, t, cmp.Or(attr(n, "value"), map[string]string{"submit": "Send"}[t]), st)
	case "image":
		w.button(n, "submit", cmp.Or(attr(n, "alt"), "Send"), st)
	case "hidden", "range", "color", "file":
	case "password":
		w.field(strings.Repeat("•", min(12, len(attr(n, "value")))), w.p.labelOf(n), st)
	default:
		w.field(oneLine(attr(n, "value")), w.p.labelOf(n), st)
	}
}

// button is one that does something: sends a form, or is a script's.
func (w *flower) button(n *html.Node, kind, words string, st flowing) {
	words = oneLine(words)
	if words == "" { // an icon's
		words = oneLine(cmp.Or(attr(n, "aria-label"), attr(n, "title")))
	}
	if words == "" || kind == "reset" || !w.p.Scripting && (kind == "button" || w.p.formOf(n) == nil) {
		return
	}
	st.link = w.target(n)
	w.span(" ", flowing{scale: st.scale, align: st.align, indent: st.indent})
	w.span("["+words+"]", st)
	st.link = ""
	w.span(" ", st)
}
