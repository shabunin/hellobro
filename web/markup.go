package web

// A page written out again, as it is now, for the renderer (package look),
// which has a tree of its own: each element says its number, so what's
// tapped there is found here.

import (
	"bytes"
	"strconv"
	"strings"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

// NumberAttr is the attribute each element's number is in.
const NumberAttr = "data-hb"

// rawText are the elements whose text is written as it is.
var rawText = map[atom.Atom]bool{atom.Style: true, atom.Script: true, atom.Xmp: true, atom.Iframe: true, atom.Noembed: true, atom.Noframes: true, atom.Plaintext: true}

var voidTags = map[atom.Atom]bool{
	atom.Area: true, atom.Base: true, atom.Br: true, atom.Col: true, atom.Embed: true, atom.Hr: true, atom.Img: true,
	atom.Input: true, atom.Link: true, atom.Meta: true, atom.Param: true, atom.Source: true, atom.Track: true, atom.Wbr: true,
}

var textEscape = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", "\u00a0", "&nbsp;")
var attrEscape = strings.NewReplacer("&", "&amp;", "\"", "&quot;", "\u00a0", "&nbsp;")

// Markup is the page as HTML, its elements numbered. What a script says is
// left out, as it's long and nobody looks at it there; so is what's only for
// those without scripts, if they run.
func (p *Page) Markup() []byte {
	p.mu.Lock()
	defer p.mu.Unlock()
	var b markup
	p.write(&b, p.doc, 0)
	return b.Bytes()
}

// MarkupTop is the page's start: its head, and most bytes of its body, from
// the start or, if there's an element numbered to, past that.
func (p *Page) MarkupTop(most, to int) []byte {
	p.mu.Lock()
	defer p.mu.Unlock()
	b := markup{most: most, to: to}
	p.write(&b, p.doc, 0)
	return b.Bytes()
}

// markup is what's written, and where to stop, if somewhere.
type markup struct {
	bytes.Buffer
	most, from, to int
}

// full says if what's left is to be left out.
func (b *markup) full() bool {
	return b.most > 0 && b.from > 0 && b.to == 0 && b.Len()-b.from > b.most
}

// write walks without recursion, but into shadows: a tree may be as deep as
// its writer liked.
func (p *Page) write(b *markup, root *html.Node, deep int) {
	n := root
	for {
		in := !b.full() && p.open(b, n)
		if s := p.shadows[n]; s != nil && in && deep < 50 {
			b.WriteString(`<template shadowrootmode="open">`)
			p.write(b, s, deep+1)
			b.WriteString("</template>")
		}
		if in && n.FirstChild != nil {
			n = n.FirstChild
			continue
		}
		for {
			if in {
				shut(&b.Buffer, n)
			}
			if n == root {
				return
			}
			if n.NextSibling != nil {
				n = n.NextSibling
				break
			}
			n, in = n.Parent, true
		}
	}
}

// open writes n up to what's in it; false if that's not to be written, nor
// its end.
func (p *Page) open(b *markup, n *html.Node) bool {
	switch n.Type {
	case html.TextNode:
		if n.Parent != nil && rawText[n.Parent.DataAtom] && n.Parent.Namespace == "" {
			if n.Parent.DataAtom != atom.Script {
				b.WriteString(n.Data)
			}
		} else {
			textEscape.WriteString(b, n.Data)
		}
		return false
	case html.DoctypeNode:
		b.WriteString("<!DOCTYPE " + n.Data)
		pub, sys := "", ""
		for _, a := range n.Attr {
			switch a.Key {
			case "public":
				pub = a.Val
			case "system":
				sys = a.Val
			}
		}
		if pub != "" { // how old pages are laid out hangs on it
			b.WriteString(` PUBLIC "` + pub + `"`)
			if sys != "" {
				b.WriteString(` "` + sys + `"`)
			}
		}
		b.WriteString(">")
		return false
	case html.DocumentNode:
		return true
	case html.ElementNode:
	default: // a comment
		return false
	}
	if p.Scripting && n.DataAtom == atom.Noscript {
		return false
	}
	b.WriteByte('<')
	b.WriteString(n.Data)
	b.WriteString(" " + NumberAttr + `="`)
	id := p.id(n)
	b.WriteString(strconv.Itoa(id))
	b.WriteByte('"')
	if n.DataAtom == atom.Body && b.from == 0 || id == b.to {
		b.from = b.Len()
	}
	if id == b.to {
		b.to = 0
	}
	for _, a := range n.Attr {
		if strings.ContainsAny(a.Key, " \t\n\f\r/>\"'=") || a.Key == "" || a.Key == NumberAttr {
			continue
		}
		b.WriteByte(' ')
		if a.Namespace != "" {
			b.WriteString(a.Namespace + ":")
		}
		b.WriteString(a.Key)
		if a.Val != "" {
			b.WriteString(`="`)
			attrEscape.WriteString(b, a.Val)
			b.WriteByte('"')
		}
	}
	b.WriteByte('>')
	if voidTags[n.DataAtom] && n.Namespace == "" {
		return false
	}
	if n.FirstChild != nil && n.FirstChild.Type == html.TextNode && strings.HasPrefix(n.FirstChild.Data, "\n") &&
		(n.DataAtom == atom.Pre || n.DataAtom == atom.Textarea || n.DataAtom == atom.Listing) {
		b.WriteByte('\n') // the parser drops the first
	}
	return true
}

func shut(b *bytes.Buffer, n *html.Node) {
	if n.Type == html.ElementNode && n.DataAtom != atom.Plaintext {
		b.WriteString("</" + n.Data + ">")
	}
}
