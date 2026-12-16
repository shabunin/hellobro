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

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
	"golang.org/x/net/html/charset"
)

// Page is a page that's open: its tree, where it came from. The window
// lays it out aside while it takes taps, so what reads or changes the
// tree holds mu.
type Page struct {
	URL *url.URL

	mu    sync.Mutex
	doc   *html.Node
	base  *url.URL
	title string
}

// scripting is whether scripts run: not yet. The parser wants to know:
// what's in a <noscript> is elements if they don't, and text if they do.
const scripting = false

// Open makes a page of what came: HTML, text, or a picture.
func Open(r *Response) (*Page, error) {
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
		return Parse(r.URL, in)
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

// Parse reads a page's HTML, UTF-8 already.
func Parse(u *url.URL, r io.Reader) (*Page, error) {
	doc, err := html.ParseWithOptions(r, html.ParseOptionEnableScripting(scripting))
	if err != nil {
		return nil, err
	}
	p := &Page{URL: u, doc: doc, base: u}
	if b := find(doc, func(n *html.Node) bool { return n.DataAtom == atom.Base && attr(n, "href") != "" }); b != nil {
		if bu, err := u.Parse(attr(b, "href")); err == nil && (bu.Scheme == "http" || bu.Scheme == "https") {
			p.base = bu
		}
	}
	if t := find(doc, func(n *html.Node) bool { return n.DataAtom == atom.Title && n.Namespace == "" }); t != nil {
		p.title = strings.Join(strings.Fields(textOf(t)), " ")
	}
	return p, nil
}

// Title is the page's, or its address if it has none.
func (p *Page) Title() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.title != "" {
		return p.title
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
	if u.Scheme == "file" && p.URL.Scheme != "file" && p.URL.Scheme != "about" {
		return nil, errors.New("a web page can't open the Kobo's files")
	}
	return u, nil
}

// Action is what came of a tap: one of these, or none.
type Action struct {
	URL     string // go there
	Frag    string // to this place in the page
	Changed bool   // the page changed: make what shows of it again (Flow)
	Say     string // it can't, and why
}

// Click taps node n, one of a Flow's targets: what it's in hears of it,
// from it out, as a browser's click event goes; the first that does
// something with it has it. Not for a main loop: it waits for a Flow being
// made (and for scripts, once there are any).
func (p *Page) Click(n *html.Node) Action {
	p.mu.Lock()
	defer p.mu.Unlock()
	for ; n != nil; n = n.Parent {
		switch n.DataAtom {
		case atom.A, atom.Area:
			if href, ok := hasAttr(n, "href"); ok {
				return p.follow(href)
			}
		case atom.Iframe, atom.Video, atom.Audio, atom.Source:
			if src := mediaSrc(n); src != "" {
				return p.follow(src)
			}
		case atom.Summary:
			if d := n.Parent; d != nil && d.DataAtom == atom.Details { // opened, or shut
				if _, open := hasAttr(d, "open"); open {
					delAttr(d, "open")
				} else {
					d.Attr = append(d.Attr, html.Attribute{Key: "open"})
				}
				return Action{Changed: true}
			}
		}
	}
	return Action{}
}

func (p *Page) follow(href string) Action {
	u, err := p.resolve(href)
	switch {
	case err != nil:
		return Action{Say: err.Error()}
	case u.Scheme == "javascript":
		return Action{Say: "that link is a script: they don't run yet"}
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
