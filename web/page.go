package web

import (
	"bytes"
	"errors"
	"fmt"
	stdhtml "html"
	"io"
	"mime"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
	"golang.org/x/net/html/charset"
)

// Page is a page that's open: its tree, where it came from. The window
// lays it out aside while it takes taps and its scripts run, so what reads
// or changes the tree holds mu (Lock, for package script).
type Page struct {
	// URL is its address. A script may change it (history.pushState), to
	// another of the same site: read it with Lock held once they run.
	URL *url.URL
	// Scripting is whether its scripts run (package script). The parser wants
	// to know: what's in a <noscript> is elements if they don't, and text if
	// they do.
	Scripting bool

	mu    sync.Mutex
	doc   *html.Node
	base  *url.URL
	files bool
	count atomic.Int64       // how often the tree changed
	ids   map[*html.Node]int // elements by number, from 1: what the window calls them
	nodes []*html.Node

	shadows, hosts map[*html.Node]*html.Node
}

// Lock keeps the tree still, or lets one change it.
func (p *Page) Lock()   { p.mu.Lock() }
func (p *Page) Unlock() { p.mu.Unlock() }

// Doc is the page's tree. The caller holds Lock.
func (p *Page) Doc() *html.Node { return p.doc }

// Touch notes that the tree changed. The caller holds Lock.
func (p *Page) Touch() { p.count.Add(1) }

// Changes is how often the tree changed.
func (p *Page) Changes() int { return int(p.count.Load()) }

// ID is n's number, its own as long as the page is open. The caller holds
// Lock.
func (p *Page) ID(n *html.Node) int { return p.id(n) }

func (p *Page) id(n *html.Node) int {
	if i, ok := p.ids[n]; ok {
		return i
	}
	if p.ids == nil {
		p.ids = map[*html.Node]int{}
	}
	p.nodes = append(p.nodes, n)
	p.ids[n] = len(p.nodes)
	return len(p.nodes)
}

// Node is the element numbered id; nil if there's none.
func (p *Page) Node(id int) *html.Node {
	if id < 1 || id > len(p.nodes) {
		return nil
	}
	return p.nodes[id-1]
}

// Open makes a page of what came: HTML, text, or a picture. scripting says
// its scripts are to run.
func Open(r *Response, scripting bool) (*Page, error) {
	t, _, err := mime.ParseMediaType(r.Type)
	if err != nil {
		t, _, _ = strings.Cut(r.Type, ";")
		t = strings.ToLower(strings.TrimSpace(t))
	}
	switch {
	case t == "text/html", t == "application/xhtml+xml", t == "":
		in, err := charset.NewReader(bytes.NewReader(r.Body), r.Type)
		if err != nil { // an encoding there's none of: as it is
			in = bytes.NewReader(r.Body)
		}
		return parsePage(r.URL, in, scripting)
	case strings.HasPrefix(t, "image/"):
		src := stdhtml.EscapeString(r.URL.String())
		return Parse(r.URL, strings.NewReader(`<img src="`+src+`">`))
	case strings.HasPrefix(t, "text/"), strings.HasSuffix(t, "json"), strings.HasSuffix(t, "xml"), strings.HasSuffix(t, "javascript"),
		strings.HasSuffix(t, "yaml"), strings.HasSuffix(t, "toml"), t == "application/x-sh":
		in, err := charset.NewReader(bytes.NewReader(r.Body), r.Type)
		if err != nil {
			in = bytes.NewReader(r.Body)
		}
		b, _ := io.ReadAll(in)
		return Parse(r.URL, strings.NewReader("<pre>\n"+stdhtml.EscapeString(string(b))+"</pre>"))
	}
	return nil, fmt.Errorf("%s: can't show that kind of file", t)
}

// Parse reads a page's HTML, UTF-8 already, its scripts not to run.
func Parse(u *url.URL, r io.Reader) (*Page, error) { return parsePage(u, r, false) }

func parsePage(u *url.URL, r io.Reader, scripting bool) (*Page, error) {
	doc, err := html.ParseWithOptions(r, html.ParseOptionEnableScripting(scripting))
	if err != nil {
		return nil, err
	}
	p := &Page{URL: u, Scripting: scripting, doc: doc, base: u, files: u.Scheme == "file" || u.Scheme == "about"}
	if b := find(doc, func(n *html.Node) bool { return n.DataAtom == atom.Base && attr(n, "href") != "" }); b != nil {
		if bu, err := u.Parse(attr(b, "href")); err == nil && (bu.Scheme == "http" || bu.Scheme == "https") {
			p.base = bu
		}
	}
	p.shades()
	return p, nil
}

// shades makes the <template>s that say they're their elements' shadows
// that.
func (p *Page) shades() {
	var ts []*html.Node
	for n := range p.doc.Descendants() {
		if n.DataAtom == atom.Template {
			if _, ok := hasAttr(n, "shadowrootmode"); ok {
				ts = append(ts, n)
			}
		}
	}
	for _, t := range ts {
		h := t.Parent
		if h.Type != html.ElementNode || p.shadows[h] != nil {
			continue
		}
		f := &html.Node{Type: html.DocumentNode}
		for c := t.FirstChild; c != nil; c = t.FirstChild {
			t.RemoveChild(c)
			f.AppendChild(c)
		}
		h.RemoveChild(t)
		p.SetShadow(h, f)
	}
}

// slotted is what a shadow's <slot> shows: what the element the shadow is of
// has for it; nil for what's in the slot itself.
func (p *Page) slotted(slot *html.Node) []*html.Node {
	r := slot
	for r.Parent != nil {
		r = r.Parent
	}
	h := p.hosts[r]
	if h == nil {
		return nil
	}
	var out []*html.Node
	for c := range h.ChildNodes() {
		if (c.Type == html.TextNode && strings.TrimSpace(c.Data) != "" || c.Type == html.ElementNode) && attr(c, "slot") == attr(slot, "name") {
			out = append(out, c)
		}
	}
	return out
}

// Shadow is the tree an element shows in place of its own (a web
// component's shadow root), nil if it has none; Host is the element a root
// is of. The caller holds Lock.
func (p *Page) Shadow(n *html.Node) *html.Node  { return p.shadows[n] }
func (p *Page) Host(root *html.Node) *html.Node { return p.hosts[root] }

func (p *Page) SetShadow(n, root *html.Node) {
	if p.shadows == nil {
		p.shadows, p.hosts = map[*html.Node]*html.Node{}, map[*html.Node]*html.Node{}
	}
	p.shadows[n], p.hosts[root] = root, n
}

// Title is the page's, or its address if it has none.
func (p *Page) Title() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	if t := find(p.doc, func(n *html.Node) bool { return n.DataAtom == atom.Title && n.Namespace == "" }); t != nil {
		if s := strings.Join(strings.Fields(textOf(t)), " "); s != "" {
			return s
		}
	}
	return Short(p.URL.String())
}

// Refresh is where the page says to go on to by itself (a meta refresh
// within a few seconds): a site's way of sending you on. "" if it doesn't.
func (p *Page) Refresh() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	m := find(p.doc, func(n *html.Node) bool {
		return n.DataAtom == atom.Meta && strings.EqualFold(attr(n, "http-equiv"), "refresh")
	})
	if m == nil {
		return ""
	}
	secs, to, ok := strings.Cut(attr(m, "content"), ";")
	if n, err := strconv.ParseFloat(strings.TrimSpace(secs), 64); !ok || err != nil || n > 5 {
		return ""
	}
	to = strings.TrimSpace(to)
	if len(to) < 4 || !strings.EqualFold(to[:3], "url") {
		return ""
	}
	to = strings.Trim(strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(to[3:]), "=")), `"'`)
	u, err := p.resolve(to)
	if err != nil || u.String() == p.URL.String() {
		return ""
	}
	return u.String()
}

// resolve is the page's link or picture ref as a whole address. A page
// from the web has no business with the Kobo's files, which hellobro
// reads as root.
func (p *Page) resolve(ref string) (*url.URL, error) {
	u, err := p.base.Parse(strings.TrimSpace(ref))
	if err != nil {
		return nil, err
	}
	if u.Scheme == "file" && !p.files {
		return nil, errors.New("a web page can't open the Kobo's files")
	}
	return u, nil
}

// Action is what came of a tap: one of these, or none.
type Action struct {
	URL  string  // go there
	Post *Post   // and send it this
	Frag string  // to this place in the page
	Say  string  // it can't, and why
	Ask  *Asking // type this (Fill)

	Changed bool // the page changed: make what shows of it again (Flow)
}

// Click taps the element numbered id, one of a Flow's targets say, of a
// page with no scripts (else it's package script's). What it's in, from it
// out, may do something with it; the first that does has it. Not for a main
// loop: it waits for a Flow being made.
func (p *Page) Click(id int) Action {
	p.mu.Lock()
	defer p.mu.Unlock()
	n := p.Node(id)
	if n == nil {
		return Action{}
	}
	was := p.Changes()
	act := p.Default(n)
	act.Changed = p.Changes() != was
	return act
}

// Default is what a click on n does by itself. The caller holds Lock.
func (p *Page) Default(n *html.Node) Action {
	for ; n != nil; n = n.Parent {
		if act, ok := p.control(n); ok {
			return act
		}
		switch n.DataAtom {
		case atom.A, atom.Area:
			if href, ok := hasAttr(n, "href"); ok {
				return p.Follow(href)
			}
		case atom.Iframe, atom.Video, atom.Audio, atom.Source:
			if src := mediaSrc(n); src != "" {
				return p.Follow(src)
			}
		case atom.Summary:
			if d := n.Parent; d != nil && d.DataAtom == atom.Details { // opened, or shut
				if _, open := hasAttr(d, "open"); open {
					delAttr(d, "open")
				} else {
					d.Attr = append(d.Attr, html.Attribute{Key: "open"})
				}
				p.Touch()
				return Action{}
			}
		}
	}
	return Action{}
}

// Move gives the page another address, its own still (history.pushState).
// The caller holds Lock.
func (p *Page) Move(u *url.URL) {
	if p.base == p.URL { // no <base> says otherwise
		p.base = u
	}
	p.URL = u
}

// Scripts is how many it has that would do something: none, and there's no
// need to run any.
func (p *Page) Scripts() int {
	n := 0
	for d := range p.doc.Descendants() {
		if d.Type != html.ElementNode {
			continue
		}
		if d.DataAtom == atom.Script {
			if t := strings.ToLower(attr(d, "type")); t == "" || t == "module" || strings.Contains(t, "javascript") {
				n++
			}
			continue
		}
		for _, a := range d.Attr {
			if len(a.Key) > 4 && strings.HasPrefix(a.Key, "on") {
				n++
				break
			}
		}
	}
	return n
}

// Follow is what a link to href does. The caller holds Lock.
func (p *Page) Follow(href string) Action {
	u, err := p.resolve(href)
	switch {
	case err != nil:
		return Action{Say: err.Error()}
	case u.Scheme == "javascript":
		if p.Scripting { // a link that's only a button: its click was a script's
			return Action{}
		}
		return Action{Say: "that link is a script (s: let this site's run)"}
	case !knownScheme(u.Scheme):
		return Action{Say: "can't open " + u.Scheme + ": links"}
	}
	if u.Fragment != "" || strings.HasSuffix(href, "#") {
		here, there := *p.URL, *u
		here.Fragment, here.RawFragment, there.Fragment, there.RawFragment = "", "", "", ""
		if here.String() == there.String() {
			return Action{Frag: u.Fragment}
		}
	}
	return Action{URL: u.String()}
}

// Address is where the link element id is, or is in, leads: to open it
// elsewhere, nothing of the page's hearing of a click. "" if it's no link,
// or not to somewhere we can go. Not for a main loop, as Click.
func (p *Page) Address(id int) string {
	p.mu.Lock()
	defer p.mu.Unlock()
	for n := p.Node(id); n != nil; n = n.Parent {
		href := ""
		switch n.DataAtom {
		case atom.A, atom.Area:
			href, _ = hasAttr(n, "href")
		case atom.Iframe, atom.Video, atom.Audio, atom.Source:
			href = mediaSrc(n)
		}
		if href == "" {
			continue
		}
		if u, err := p.resolve(href); err == nil && knownScheme(u.Scheme) {
			return u.String()
		}
		return ""
	}
	return ""
}

// --- the tree ---

func find(n *html.Node, ok func(*html.Node) bool) *html.Node {
	for d := range n.Descendants() {
		if d.Type == html.ElementNode && ok(d) {
			return d
		}
	}
	return nil
}

func hasAttr(n *html.Node, key string) (string, bool) {
	for _, a := range n.Attr {
		if a.Key == key && a.Namespace == "" {
			return a.Val, true
		}
	}
	return "", false
}

func attr(n *html.Node, key string) string {
	v, _ := hasAttr(n, key)
	return v
}

func delAttr(n *html.Node, key string) {
	for i, a := range n.Attr {
		if a.Key == key {
			n.Attr = append(n.Attr[:i:i], n.Attr[i+1:]...)
			return
		}
	}
}

func textOf(n *html.Node) string {
	var b strings.Builder
	for d := range n.Descendants() {
		if d.Type == html.TextNode {
			b.WriteString(d.Data)
		}
	}
	return b.String()
}

// mediaSrc is the address of what a <video>, <audio> or <iframe> has.
func mediaSrc(n *html.Node) string {
	if src := attr(n, "src"); src != "" {
		return src
	}
	if s := find(n, func(c *html.Node) bool { return c.DataAtom == atom.Source && attr(c, "src") != "" }); s != nil {
		return attr(s, "src")
	}
	return ""
}

// Anchor is the element an address's #frag is of; 0 if there's none. The
// caller holds Lock.
func (p *Page) Anchor(frag string) int {
	for n := range p.doc.Descendants() {
		if n.Type == html.ElementNode && (attr(n, "id") == frag || n.DataAtom == atom.A && attr(n, "name") == frag) {
			return p.id(n)
		}
	}
	return 0
}

// Files says if the page may have the Kobo's own: it's one of them.
func (p *Page) Files() bool { return p.files }

// Base is the address the page's own are from.
func (p *Page) Base() *url.URL { return p.base }

// Sheets and Images are the addresses of the page's style sheets and of its
// pictures, in full, for getting them together.
func (p *Page) Sheets() []string {
	return p.refs(func(n *html.Node) string {
		if n.DataAtom != atom.Link || attr(n, "media") == "print" {
			return ""
		}
		for _, rel := range strings.Fields(strings.ToLower(attr(n, "rel"))) {
			if rel == "stylesheet" {
				return attr(n, "href")
			}
		}
		return ""
	})
}

func (p *Page) Images() []string {
	return p.refs(func(n *html.Node) string {
		if n.DataAtom != atom.Img || attr(n, "srcset") != "" { // which of a set is the renderer's to say
			return ""
		}
		return attr(n, "src")
	})
}

func (p *Page) refs(of func(n *html.Node) string) []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	var out []string
	seen := map[string]bool{}
	for n := range p.doc.Descendants() {
		if n.Type != html.ElementNode {
			continue
		}
		ref := of(n)
		if ref == "" {
			continue
		}
		if u, err := p.resolve(ref); err == nil && u.Scheme != "data" && !seen[u.String()] {
			seen[u.String()] = true
			out = append(out, u.String())
		}
	}
	return out
}
