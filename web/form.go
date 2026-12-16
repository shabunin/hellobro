package web

// Forms: what a tap on a button, a box or a field does by itself, and what
// a form sends. Scripts have their say first, if the page's run (package
// script).

import (
	"bytes"
	"mime/multipart"
	"net/url"
	"slices"
	"strings"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

// Asking is a field that wants something typed, or picked of Options.
type Asking struct {
	ID      int
	Label   string
	Value   string
	Options []string
	Secret  bool // a password
}

// Post is what a form sends with its address.
type Post struct {
	Type string
	Body []byte
}

// control is what a tap on n, a form's control, does; ok if it's one.
func (p *Page) control(n *html.Node) (act Action, ok bool) {
	if _, off := hasAttr(n, "disabled"); off && (n.DataAtom == atom.Input || n.DataAtom == atom.Button || n.DataAtom == atom.Select || n.DataAtom == atom.Textarea) {
		return Action{}, true
	}
	switch n.DataAtom {
	case atom.Label:
		if c := p.labelled(n); c != nil {
			return p.control(c)
		}
	case atom.Select:
		a := &Asking{ID: p.id(n), Label: p.labelOf(n)}
		for _, o := range options(n) {
			a.Options = append(a.Options, oneLine(textOf(o)))
		}
		if i := picked(n); i >= 0 {
			a.Value = a.Options[i]
		}
		return Action{Ask: a}, true
	case atom.Textarea:
		return Action{Ask: &Asking{ID: p.id(n), Label: p.labelOf(n), Value: textOf(n)}}, true
	case atom.Button:
		switch t := strings.ToLower(attr(n, "type")); {
		case t == "button":
			return Action{}, true
		case t == "reset":
			return Action{}, true
		}
		if f := p.formOf(n); f != nil {
			return p.Submit(f, n), true
		}
		return Action{}, true
	case atom.Input:
		switch strings.ToLower(attr(n, "type")) {
		case "hidden", "button", "reset", "range", "color":
			return Action{}, true
		case "file":
			return Action{Say: "files can't be sent from here"}, true
		case "submit", "image":
			if f := p.formOf(n); f != nil {
				return p.Submit(f, n), true
			}
			return Action{}, true
		case "checkbox":
			p.check(n, !isOn(n, "checked"))
			return Action{}, true
		case "radio":
			for _, o := range p.controls(p.formOf(n)) {
				if o.DataAtom == atom.Input && strings.EqualFold(attr(o, "type"), "radio") && attr(o, "name") == attr(n, "name") {
					p.check(o, o == n)
				}
			}
			p.check(n, true)
			return Action{}, true
		}
		return Action{Ask: &Asking{ID: p.id(n), Label: p.labelOf(n), Value: attr(n, "value"), Secret: strings.EqualFold(attr(n, "type"), "password")}}, true
	}
	return Action{}, false
}

func isOn(n *html.Node, key string) bool { _, ok := hasAttr(n, key); return ok }

func (p *Page) check(n *html.Node, on bool) {
	if isOn(n, "checked") == on {
		return
	}
	if on {
		n.Attr = append(n.Attr, html.Attribute{Key: "checked"})
	} else {
		delAttr(n, "checked")
	}
	p.Touch()
}

func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

func options(sel *html.Node) []*html.Node {
	var out []*html.Node
	for d := range sel.Descendants() {
		if d.DataAtom == atom.Option {
			out = append(out, d)
		}
	}
	return out
}

// picked is which of a <select>'s options is the one; -1 if it has none.
func picked(sel *html.Node) int {
	os := options(sel)
	for i := len(os) - 1; i >= 0; i-- {
		if isOn(os[i], "selected") {
			return i
		}
	}
	return min(0, len(os)-1)
}

func (p *Page) byID(id string) *html.Node {
	return find(p.doc, func(n *html.Node) bool { return attr(n, "id") == id })
}

// formOf is the form n is in, or says it is.
func (p *Page) formOf(n *html.Node) *html.Node {
	if id, ok := hasAttr(n, "form"); ok {
		return p.byID(id)
	}
	for ; n != nil; n = n.Parent {
		if n.DataAtom == atom.Form {
			return n
		}
	}
	return nil
}

// controls are a form's; with none, all the page's that are in no form.
func (p *Page) controls(form *html.Node) []*html.Node {
	var out []*html.Node
	for n := range p.doc.Descendants() {
		switch n.DataAtom {
		case atom.Input, atom.Select, atom.Textarea, atom.Button:
			if p.formOf(n) == form {
				out = append(out, n)
			}
		}
	}
	return out
}

// labelled is the control a <label> is for.
func (p *Page) labelled(l *html.Node) *html.Node {
	if id := attr(l, "for"); id != "" {
		return p.byID(id)
	}
	return find(l, func(n *html.Node) bool {
		return n.DataAtom == atom.Input || n.DataAtom == atom.Select || n.DataAtom == atom.Textarea || n.DataAtom == atom.Button
	})
}

// labelOf is what a field is called.
func (p *Page) labelOf(n *html.Node) string {
	for _, k := range []string{"aria-label", "placeholder", "title"} {
		if s := oneLine(attr(n, k)); s != "" {
			return s
		}
	}
	var l *html.Node
	if id := attr(n, "id"); id != "" {
		l = find(p.doc, func(l *html.Node) bool { return l.DataAtom == atom.Label && attr(l, "for") == id })
	}
	for u := n.Parent; l == nil && u != nil; u = u.Parent {
		if u.DataAtom == atom.Label {
			l = u
		}
	}
	if l != nil {
		var b strings.Builder
		for d := range l.Descendants() {
			if d.Type == html.TextNode && d.Parent.DataAtom != atom.Option && d.Parent.DataAtom != atom.Textarea {
				b.WriteString(d.Data + " ")
			}
		}
		if s := strings.TrimRight(oneLine(b.String()), ": *"); s != "" {
			return s
		}
	}
	return attr(n, "name")
}

// Typed says if n is a field to type in.
func typed(n *html.Node) bool {
	if n.DataAtom != atom.Input {
		return n.DataAtom == atom.Textarea
	}
	switch strings.ToLower(attr(n, "type")) {
	case "hidden", "button", "reset", "range", "color", "file", "submit", "image", "checkbox", "radio":
		return false
	}
	return true
}

// SetValue puts v in field n; of a <select>, the option that says so is
// picked.
func (p *Page) SetValue(n *html.Node, v string) {
	switch n.DataAtom {
	case atom.Select:
		for _, o := range options(n) {
			delAttr(o, "selected")
			if oneLine(textOf(o)) == v {
				o.Attr = append(o.Attr, html.Attribute{Key: "selected"})
			}
		}
	case atom.Textarea:
		for c := n.FirstChild; c != nil; c = n.FirstChild {
			n.RemoveChild(c)
		}
		n.AppendChild(&html.Node{Type: html.TextNode, Data: v})
	default:
		delAttr(n, "value")
		n.Attr = append(n.Attr, html.Attribute{Key: "value", Val: v})
	}
	p.Touch()
}

// Alone is the form n is the one field to type in of: Enter sends it. Nil if
// there are others, or it's a text of many lines.
func (p *Page) Alone(n *html.Node) *html.Node {
	f := p.formOf(n)
	if f == nil || n.DataAtom != atom.Input {
		return nil
	}
	for _, c := range p.controls(f) {
		if c != n && typed(c) {
			return nil
		}
	}
	return f
}

// Fill types v in the field numbered id, and Enter, of a page with no
// scripts.
func (p *Page) Fill(id int, v string) Action {
	p.mu.Lock()
	defer p.mu.Unlock()
	n := p.Node(id)
	if n == nil {
		return Action{}
	}
	p.SetValue(n, v)
	var act Action
	if f := p.Alone(n); f != nil {
		act = p.Submit(f, nil)
	}
	act.Changed = true
	return act
}

// Submit is what sending a form does, with by the button tapped (nil: none,
// Enter). The caller holds Lock.
func (p *Page) Submit(form, by *html.Node) Action {
	cs := p.controls(form)
	if by == nil { // Enter is its first button
		for _, c := range cs {
			t := strings.ToLower(attr(c, "type"))
			if (c.DataAtom == atom.Button && (t == "" || t == "submit") || c.DataAtom == atom.Input && t == "submit") && !isOn(c, "disabled") {
				by = c
				break
			}
		}
	}
	var out [][2]string
	add := func(k, v string) {
		out = append(out, [2]string{k, strings.ReplaceAll(strings.ReplaceAll(v, "\r\n", "\n"), "\n", "\r\n")})
	}
	for _, c := range cs {
		name := attr(c, "name")
		if name == "" || isOn(c, "disabled") {
			continue
		}
		switch c.DataAtom {
		case atom.Select:
			os := options(c)
			val := func(o *html.Node) string {
				if v, ok := hasAttr(o, "value"); ok {
					return v
				}
				return oneLine(textOf(o))
			}
			if isOn(c, "multiple") {
				for _, o := range os {
					if isOn(o, "selected") {
						add(name, val(o))
					}
				}
			} else if i := picked(c); i >= 0 {
				add(name, val(os[i]))
			}
		case atom.Textarea:
			add(name, textOf(c))
		case atom.Button:
			if c == by {
				add(name, attr(c, "value"))
			}
		case atom.Input:
			v, has := hasAttr(c, "value")
			switch strings.ToLower(attr(c, "type")) {
			case "checkbox", "radio":
				if isOn(c, "checked") {
					if !has {
						v = "on"
					}
					add(name, v)
				}
			case "submit":
				if c == by {
					add(name, v)
				}
			case "image":
				if c == by {
					add(name+".x", "1")
					add(name+".y", "1")
				}
			case "button", "reset", "file":
			default:
				add(name, v)
			}
		}
	}
	say := func(key string) string { // the button's own, or the form's
		if by != nil {
			if v := attr(by, "form"+key); v != "" {
				return v
			}
		}
		return attr(form, key)
	}
	to, err := p.resolve(say("action"))
	if err != nil {
		return Action{Say: err.Error()}
	}
	if strings.TrimSpace(say("action")) == "" {
		u := *p.URL
		to = &u
	}
	if !slices.Contains([]string{"http", "https"}, to.Scheme) {
		return Action{Say: "can't send a form to " + to.Scheme + ":"}
	}
	to.Fragment, to.RawFragment = "", ""
	switch strings.ToLower(say("method")) {
	case "dialog":
		for d := form.Parent; d != nil; d = d.Parent {
			if d.DataAtom == atom.Dialog {
				delAttr(d, "open")
				p.Touch()
			}
		}
		return Action{}
	case "post":
		if strings.EqualFold(say("enctype"), "multipart/form-data") {
			var b bytes.Buffer
			w := multipart.NewWriter(&b)
			for _, kv := range out {
				w.WriteField(kv[0], kv[1])
			}
			w.Close()
			return Action{URL: to.String(), Post: &Post{Type: w.FormDataContentType(), Body: b.Bytes()}}
		}
		return Action{URL: to.String(), Post: &Post{Type: "application/x-www-form-urlencoded", Body: []byte(encode(out))}}
	}
	to.RawQuery = encode(out)
	return Action{URL: to.String()}
}

// encode is url.Values.Encode, the order kept.
func encode(kvs [][2]string) string {
	var b strings.Builder
	for _, kv := range kvs {
		if b.Len() > 0 {
			b.WriteByte('&')
		}
		b.WriteString(url.QueryEscape(kv[0]) + "=" + url.QueryEscape(kv[1]))
	}
	return b.String()
}
