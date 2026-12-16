package script

// The DOM's nodes, as scripts see them: each an object standing for a node
// of the page's tree, the same one each time. What's asked of them most is
// here, in Go; the rest is prelude.js's.

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/andybalholm/cascadia"
	"github.com/dlclark/regexp2/v2"
	"github.com/grafana/sobek"
	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
	"golang.org/x/net/html/charset"

	"hellobro/web"
)

func init() { regexp2.DefaultMatchTimeout = 5 * time.Second } // one can go on for ever

type (
	value = sobek.Value
	call  = sobek.FunctionCall
)

func attr(n *html.Node, key string) (string, bool) {
	for _, a := range n.Attr {
		if a.Key == key {
			return a.Val, true
		}
	}
	return "", false
}

func text(n *html.Node) string {
	switch n.Type {
	case html.TextNode, html.CommentNode:
		return n.Data
	}
	var b strings.Builder
	for d := range n.Descendants() {
		if d.Type == html.TextNode {
			b.WriteString(d.Data)
		}
	}
	return b.String()
}

// --- nodes and their objects ---

func (s *Scripts) wrap(n *html.Node) value {
	if n == nil {
		return sobek.Null()
	}
	if o := s.objs[n]; o != nil {
		return o
	}
	kind := s.kind(n)
	if kind == 11 && s.pg.Host(n) != nil {
		kind = 12
	}
	key := fmt.Sprint(kind, n.Namespace, " ")
	if n.Type == html.ElementNode {
		key += n.Data
	}
	proto := s.protos[key]
	if proto == nil {
		v, err := s.js.proto(sobek.Undefined(), s.vm.ToValue(kind), s.vm.ToValue(n.Data), s.vm.ToValue(n.Namespace))
		if err != nil {
			panic(err)
		}
		proto = v.ToObject(s.vm)
		s.protos[key] = proto
	}
	o := s.vm.CreateObject(proto)
	s.objs[n], s.nodes[o] = o, n
	return o
}

// kind is a node's nodeType.
func (s *Scripts) kind(n *html.Node) int {
	switch n.Type {
	case html.ElementNode:
		return 1
	case html.TextNode:
		return 3
	case html.CommentNode:
		return 8
	case html.DoctypeNode:
		return 10
	}
	if n == s.pg.Doc() || s.docs[n] {
		return 9
	}
	return 11
}

func (s *Scripts) node(v value) *html.Node {
	if o, ok := v.(*sobek.Object); ok {
		return s.nodes[o]
	}
	return nil
}

// need is the node v is, or a TypeError.
func (s *Scripts) need(v value) *html.Node {
	n := s.node(v)
	if n == nil {
		panic(s.vm.NewTypeError("not a node"))
	}
	return n
}

func (s *Scripts) throw(name, msg string) {
	c, _ := sobek.AssertConstructor(s.vm.Get("DOMException"))
	o, err := c(nil, s.vm.ToValue(msg), s.vm.ToValue(name))
	if err != nil {
		panic(s.vm.NewTypeError(msg))
	}
	panic(o)
}

func (s *Scripts) str(v string) value { return s.vm.ToValue(v) }

func (s *Scripts) array(ns []*html.Node) value {
	vs := make([]any, len(ns))
	for i, n := range ns {
		vs[i] = s.wrap(n)
	}
	a := s.vm.NewArray(vs...)
	a.SetPrototype(s.proto("NodeList"))
	return a
}

func (s *Scripts) proto(class string) *sobek.Object {
	if p := s.protos[class]; p != nil {
		return p
	}
	p := s.vm.Get(class).ToObject(s.vm).Get("prototype").ToObject(s.vm)
	s.protos[class] = p
	return p
}

// list is a live one: what of gives now, asked again once the tree changed.
type list struct {
	s    *Scripts
	of   func() []*html.Node
	at   int
	ns   []*html.Node
	once bool
}

func (l *list) now() []*html.Node {
	if c := l.s.pg.Changes(); !l.once || l.at != c {
		l.ns, l.at, l.once = l.of(), c, true
	}
	return l.ns
}
func (l *list) Len() int { return len(l.now()) }
func (l *list) Get(i int) value {
	if ns := l.now(); i >= 0 && i < len(ns) {
		return l.s.wrap(ns[i])
	}
	return nil
}
func (l *list) Set(int, value) bool { return false }
func (l *list) SetLen(int) bool     { return false }

func (s *Scripts) live(class string, of func() []*html.Node) *sobek.Object {
	a := s.vm.NewDynamicArray(&list{s: s, of: of})
	a.SetPrototype(s.proto(class))
	return a
}

func kids(n *html.Node, elements bool) []*html.Node {
	var out []*html.Node
	for c := range n.ChildNodes() {
		if !elements || c.Type == html.ElementNode {
			out = append(out, c)
		}
	}
	return out
}

func below(n *html.Node, ok func(*html.Node) bool) []*html.Node {
	var out []*html.Node
	for d := range n.Descendants() {
		if d.Type == html.ElementNode && ok(d) {
			out = append(out, d)
		}
	}
	return out
}

// next and prev go over what isn't an element; nil at the end.
func element(n *html.Node, to func(*html.Node) *html.Node) *html.Node {
	for n != nil && n.Type != html.ElementNode {
		n = to(n)
	}
	return n
}
func after(n *html.Node) *html.Node  { return n.NextSibling }
func before(n *html.Node) *html.Node { return n.PrevSibling }

func root(n *html.Node) *html.Node {
	for n.Parent != nil {
		n = n.Parent
	}
	return n
}

// connected says if n is in the page, or in the shadow of what is.
func (s *Scripts) connected(n *html.Node) bool {
	for {
		r := root(n)
		if r == s.pg.Doc() {
			return true
		}
		h := s.pg.Host(r)
		if h == nil {
			return false
		}
		n = h
	}
}

func within(n, in *html.Node) bool {
	for ; n != nil; n = n.Parent {
		if n == in {
			return true
		}
	}
	return false
}

// content is what's in a <template>: apart from the page.
func (s *Scripts) content(t *html.Node) *html.Node {
	if f := s.inside[t]; f != nil {
		return f
	}
	f := &html.Node{Type: html.DocumentNode}
	for c := t.FirstChild; c != nil; c = t.FirstChild {
		t.RemoveChild(c)
		f.AppendChild(c)
	}
	s.inside[t] = f
	return f
}

// --- changing the tree ---

func (s *Scripts) detach(n *html.Node) {
	p := n.Parent
	if p == nil {
		return
	}
	prev, next, was := n.PrevSibling, n.NextSibling, s.connected(n)
	p.RemoveChild(n)
	s.pg.Touch()
	if s.watch > 0 {
		s.record("childList", p, "", nil, nil, []*html.Node{n}, prev, next)
	}
	if was {
		for _, e := range s.custom(n) {
			s.call(s.js.connected, s.wrap(e), s.vm.ToValue(false))
		}
	}
}

// insert puts child, or what's in it if it's a fragment, in p before ref.
func (s *Scripts) insert(p, child, ref *html.Node) {
	if child.Type == html.DocumentNode && s.kind(child) == 9 || p.Type != html.ElementNode && p.Type != html.DocumentNode {
		s.throw("HierarchyRequestError", "can't put that there")
	}
	if ref != nil && ref.Parent != p {
		s.throw("NotFoundError", "the node before which to put it isn't a child of this node")
	}
	ns := []*html.Node{child}
	if child.Type == html.DocumentNode {
		ns = kids(child, false)
	}
	if within(p, child) {
		s.throw("HierarchyRequestError", "a node can't be in itself")
	}
	if len(ns) == 0 {
		return
	}
	for ref != nil && ref == child {
		ref = ref.NextSibling
	}
	for _, n := range ns {
		if child.Type == html.DocumentNode {
			child.RemoveChild(n)
		} else {
			s.detach(n)
		}
	}
	prev := p.LastChild
	if ref != nil {
		prev = ref.PrevSibling
	}
	for _, n := range ns {
		p.InsertBefore(n, ref)
	}
	s.pg.Touch()
	if s.watch > 0 {
		s.record("childList", p, "", nil, ns, nil, prev, ref)
	}
	if s.connected(p) {
		for _, n := range ns {
			s.arrived(n)
		}
	}
}

// custom are the custom elements in n, and n if it's one.
func (s *Scripts) custom(n *html.Node) []*html.Node {
	var out []*html.Node
	if n.Type != html.ElementNode {
		return nil
	}
	if strings.Contains(n.Data, "-") {
		out = append(out, n)
	}
	for d := range n.Descendants() {
		if d.Type == html.ElementNode && strings.Contains(d.Data, "-") {
			out = append(out, d)
		}
	}
	return out
}

// arrived is for n put in the page: scripts run, custom elements hear of it,
// and what waits for a style sheet or a picture is told it's here.
func (s *Scripts) arrived(n *html.Node) {
	if n.Type != html.ElementNode {
		return
	}
	var ns []*html.Node
	see := func(e *html.Node) {
		if e.Type == html.ElementNode && (e.DataAtom == atom.Script || e.DataAtom == atom.Link || strings.Contains(e.Data, "-")) {
			ns = append(ns, e)
		}
	}
	see(n)
	for d := range n.Descendants() {
		see(d)
	}
	for _, e := range ns {
		switch e.DataAtom {
		case atom.Script:
			s.insertedScript(e)
		case atom.Link:
			s.soon(e, "load")
		default:
			s.call(s.js.connected, s.wrap(e), s.vm.ToValue(true))
		}
	}
}

// soon has an event happen to n in a turn of its own.
func (s *Scripts) soon(n *html.Node, what string) { s.add(func() { s.fire(n, what) }) }

func (s *Scripts) record(kind string, n *html.Node, name string, old *string, added, removed []*html.Node, prev, next *html.Node) {
	was := sobek.Null()
	if old != nil {
		was = s.str(*old)
	}
	s.call(s.js.record, s.str(kind), s.wrap(n), s.str(name), was, s.array(added), s.array(removed), s.wrap(prev), s.wrap(next))
}

func (s *Scripts) setText(n *html.Node, v string) {
	switch n.Type {
	case html.TextNode, html.CommentNode:
		if n.Data == v {
			return
		}
		old := n.Data
		n.Data = v
		s.pg.Touch()
		if s.watch > 0 {
			s.record("characterData", n, "", &old, nil, nil, nil, nil)
		}
	case html.ElementNode, html.DocumentNode:
		if c := n.FirstChild; c != nil && c.NextSibling == nil && c.Type == html.TextNode && s.watch == 0 && v != "" && s.objs[c] == nil {
			if c.Data != v {
				c.Data = v
				s.pg.Touch()
			}
			return
		}
		s.empty(n)
		if v != "" {
			s.insert(n, &html.Node{Type: html.TextNode, Data: v}, nil)
		}
	}
}

func (s *Scripts) empty(n *html.Node) {
	for c := n.FirstChild; c != nil; c = n.FirstChild {
		s.detach(c)
	}
}

func (s *Scripts) setAttr(n *html.Node, ns, key, v string) {
	for i := range n.Attr {
		if a := &n.Attr[i]; a.Key == key && (ns == "" || a.Namespace == ns) {
			old := a.Val
			if old != v {
				a.Val = v
				s.pg.Touch()
			}
			s.attrChanged(n, key, &old, &v)
			return
		}
	}
	n.Attr = append(n.Attr, html.Attribute{Namespace: ns, Key: key, Val: v})
	s.pg.Touch()
	s.attrChanged(n, key, nil, &v)
}

func (s *Scripts) delAttr(n *html.Node, key string) {
	for i, a := range n.Attr {
		if a.Key == key {
			n.Attr = append(n.Attr[:i:i], n.Attr[i+1:]...)
			s.pg.Touch()
			s.attrChanged(n, key, &a.Val, nil)
			return
		}
	}
}

func (s *Scripts) attrChanged(n *html.Node, key string, old, v *string) {
	if s.watch > 0 {
		s.record("attributes", n, key, old, nil, nil, nil, nil)
	}
	if strings.Contains(n.Data, "-") {
		arg := func(p *string) value {
			if p == nil {
				return sobek.Null()
			}
			return s.str(*p)
		}
		s.call(s.js.attr, s.wrap(n), s.str(key), arg(old), arg(v))
	}
	if v != nil && (n.DataAtom == atom.Img && (key == "src" || key == "srcset")) { // a loader waits to hear
		s.soon(n, "load")
	}
}

// name is an attribute's, as it's kept: in an HTML element, small letters.
func name(n *html.Node, key string) string {
	if n.Namespace == "" {
		return strings.ToLower(key)
	}
	return key
}

// fragment reads HTML as it would be in n. Its scripts don't run.
func (s *Scripts) fragment(src string, n *html.Node) *html.Node {
	in := n
	if in.Type != html.ElementNode {
		in = &html.Node{Type: html.ElementNode, Data: "body", DataAtom: atom.Body}
	} else { // the parser reads only what it is
		in = &html.Node{Type: html.ElementNode, Data: n.Data, DataAtom: n.DataAtom, Namespace: n.Namespace}
	}
	f := &html.Node{Type: html.DocumentNode}
	ns, err := html.ParseFragmentWithOptions(strings.NewReader(src), in, html.ParseOptionEnableScripting(true))
	if err != nil {
		s.throw("SyntaxError", err.Error())
	}
	for _, c := range ns {
		f.AppendChild(c)
	}
	s.still(f)
	return f
}

// still keeps the scripts in n from running, as they came as text, and what
// its <template>s have apart.
func (s *Scripts) still(n *html.Node) {
	for d := range n.Descendants() {
		if d.DataAtom == atom.Script {
			s.begun[d] = true
		}
	}
	s.apart(n)
}

// apart takes what <template>s in n have out of the tree.
func (s *Scripts) apart(n *html.Node) {
	var ts []*html.Node
	for d := range n.Descendants() {
		if d.DataAtom == atom.Template && d.Namespace == "" {
			ts = append(ts, d)
		}
	}
	for _, t := range ts {
		s.content(t)
	}
}

func (s *Scripts) inner(n *html.Node) string {
	if f := s.inside[n]; f != nil {
		n = f
	}
	var b bytes.Buffer
	for c := range n.ChildNodes() {
		if c.Type == html.TextNode && n.Namespace == "" && (n.DataAtom == atom.Script || n.DataAtom == atom.Style || n.DataAtom == atom.Noscript) {
			b.WriteString(c.Data) // as it is in there
		} else {
			s.render(&b, c)
		}
	}
	return b.String()
}

// render writes n out, its <template>s with what's in them.
func (s *Scripts) render(b *bytes.Buffer, n *html.Node) {
	var ts []*html.Node
	back := func(to, from *html.Node) {
		for c := from.FirstChild; c != nil; c = from.FirstChild {
			from.RemoveChild(c)
			to.AppendChild(c)
		}
	}
	put := func(d *html.Node) {
		if f := s.inside[d]; f != nil {
			back(d, f)
			ts = append(ts, d)
		}
	}
	put(n)
	for d := range n.Descendants() {
		put(d)
	}
	html.Render(b, n)
	for _, t := range slices.Backward(ts) {
		back(s.inside[t], t)
	}
}

func (s *Scripts) setInner(n *html.Node, src string) {
	f := s.fragment(src, n)
	if n.DataAtom == atom.Template && n.Namespace == "" {
		n = s.content(n)
	}
	s.empty(n)
	s.insert(n, f, nil)
}

func (s *Scripts) clone(n *html.Node, deep bool) *html.Node {
	c := &html.Node{Type: n.Type, Data: n.Data, DataAtom: n.DataAtom, Namespace: n.Namespace, Attr: append([]html.Attribute(nil), n.Attr...)}
	if s.begun[n] {
		s.begun[c] = true
	}
	if deep {
		for k := range n.ChildNodes() {
			c.AppendChild(s.clone(k, true))
		}
		if f := s.inside[n]; f != nil {
			s.inside[c] = s.clone(f, true)
		}
	}
	return c
}

// --- selectors ---

type selector struct {
	g   cascadia.SelectorGroup
	err error
}

// never is a selector nothing fits.
const never = "hb-none"

var states = strings.NewReplacer(":hover", ":not(*)", ":focus-within", ":not(*)", ":focus-visible", ":not(*)", ":focus", ":not(*)", ":active", ":not(*)",
	":visited", ":not(*)", ":any-link", ":link", ":defined", ":not("+never+")", ":popover-open", ":not(*)", ":modal", ":not(*)", ":fullscreen", ":not(*)", ":target", ":not(*)",
	"::before", ":not(*)", "::after", ":not(*)", ":host", ":not(*)", ":placeholder-shown", ":not(*)", ":indeterminate", ":not(*)", ":invalid", ":not(*)", ":valid", "", ":autofill", ":not(*)", ":-webkit-autofill", ":not(*)",
	":read-only", ":not(input)", ":scope", "["+scopeAttr+"]", "\n", " ")

const scopeAttr = "data-hb-scope"

// either writes :is(a, b) and :where(a, b) out, which cascadia doesn't know.
func either(q string, most int) []string {
	for _, p := range []string{":is(", ":where("} {
		i := strings.Index(q, p)
		if i < 0 {
			continue
		}
		depth, start, parts := 1, i+len(p), []string(nil)
		at := start
		for j := start; j < len(q); j++ {
			switch q[j] {
			case '(', '[':
				depth++
			case ')', ']':
				depth--
			case ',':
				if depth == 1 {
					parts = append(parts, q[at:j])
					at = j + 1
				}
			}
			if depth > 0 {
				continue
			}
			parts = append(parts, q[at:j])
			var out []string
			for _, o := range parts {
				o = strings.TrimSpace(o)
				pre := q[:i]
				if o != "" && o[0] != '.' && o[0] != '#' && o[0] != '[' && o[0] != ':' && pre != "" && !strings.ContainsAny(pre[len(pre)-1:], " >+~,(") {
					o = ":not(:not(" + o + "))" // a:is(b)
				}
				if most--; most < 0 {
					return []string{q}
				}
				out = append(out, either(pre+o+q[j+1:], most)...)
			}
			return out
		}
	}
	return []string{q}
}

var (
	selMu     sync.Mutex
	selectors = map[string]selector{}
)

func (s *Scripts) selector(q string) cascadia.SelectorGroup {
	selMu.Lock()
	c, ok := selectors[q]
	selMu.Unlock()
	if !ok {
		for _, end := range []string{"", "]", `"]`, ")"} { // CSS ends by itself what's left open
			if c.g, c.err = cascadia.ParseGroup(strings.Join(either(states.Replace(q+end), 64), ",")); c.err == nil {
				break
			}
		}
		selMu.Lock()
		if len(selectors) > 2000 {
			clear(selectors)
		}
		selectors[q] = c
		selMu.Unlock()
	}
	if c.err != nil {
		s.throw("SyntaxError", "'"+q+"' isn't a selector we know: "+c.err.Error())
	}
	return c.g
}

// query gives what in n q fits to f, till it says enough.
func (s *Scripts) query(n *html.Node, q string, f func(*html.Node) bool) {
	g := s.selector(q)
	if strings.Contains(q, ":scope") && n.Type == html.ElementNode {
		n.Attr = append(n.Attr, html.Attribute{Key: scopeAttr})
		defer func() { n.Attr = n.Attr[:len(n.Attr)-1] }()
	}
	for d := range n.Descendants() {
		if d.Type == html.ElementNode && g.Match(d) && !f(d) {
			return
		}
	}
}

func (s *Scripts) first(n *html.Node, q string) (got *html.Node) {
	s.query(n, q, func(d *html.Node) bool { got = d; return false })
	return got
}

func (s *Scripts) elementByID(id string) *html.Node {
	if n := s.byID[id]; n != nil {
		if v, _ := attr(n, "id"); v == id && root(n) == s.pg.Doc() {
			return n
		}
	}
	if id == "" {
		return nil
	}
	for d := range s.pg.Doc().Descendants() {
		if v, ok := attr(d, "id"); ok && v == id && d.Type == html.ElementNode {
			s.byID[id] = d
			return d
		}
	}
	return nil
}

// --- what the prelude is given ---

// natives are the prelude's $.
func (s *Scripts) natives() *sobek.Object {
	vm := s.vm
	d := vm.NewObject()
	def := func(name string, f func(c call) value) { d.Set(name, f) }

	// The prototypes get what's theirs, once the prelude has made them.
	def("install", func(c call) value {
		s.install(c.Argument(0).ToObject(vm))
		hook := func(name string) sobek.Callable {
			f, ok := sobek.AssertFunction(c.Argument(1).ToObject(vm).Get(name))
			if !ok {
				panic(vm.NewTypeError("no " + name))
			}
			return f
		}
		s.js = hooks{hook("proto"), hook("fire"), hook("click"), hook("fill"), hook("record"), hook("connected"), hook("attr"), hook("hash"), hook("travel")}
		return nil
	})
	def("document", func(call) value { return s.wrap(s.pg.Doc()) })
	def("script", func(call) value { return s.wrap(s.here) })
	def("watch", func(c call) value { s.watch += int(c.Argument(0).ToInteger()); return nil })
	def("say", func(c call) value { s.say(c.Argument(0).String(), c.Argument(1).String()); return nil })
	def("alert", func(c call) value { s.o.On(Says, c.Argument(0).String()); return nil })
	def("size", func(call) value { return vm.NewArray(s.o.W, s.o.H) })

	// Nodes.
	def("element", func(c call) value {
		ns, tag := c.Argument(1).String(), c.Argument(0).String()
		n := &html.Node{Type: html.ElementNode, Data: tag, Namespace: ns}
		if ns == "" {
			n.Data = strings.ToLower(tag)
		}
		n.DataAtom = atom.Lookup([]byte(n.Data))
		return s.wrap(n)
	})
	def("text", func(c call) value { return s.wrap(&html.Node{Type: html.TextNode, Data: c.Argument(0).String()}) })
	def("comment", func(c call) value {
		return s.wrap(&html.Node{Type: html.CommentNode, Data: c.Argument(0).String()})
	})
	def("fragment", func(call) value { return s.wrap(&html.Node{Type: html.DocumentNode}) })
	def("parse", func(c call) value { // a document
		n, err := html.Parse(strings.NewReader(c.Argument(0).String()))
		if err != nil {
			s.throw("SyntaxError", err.Error())
		}
		s.docs[n] = true
		s.still(n)
		return s.wrap(n)
	})
	def("parseIn", func(c call) value { return s.wrap(s.fragment(c.Argument(0).String(), s.need(c.Argument(1)))) })
	def("content", func(c call) value { return s.wrap(s.content(s.need(c.Argument(0)))) })
	def("shadow", func(c call) value { // of a host
		h := s.need(c.Argument(0))
		r := s.pg.Shadow(h)
		if r == nil && c.Argument(1).ToBoolean() {
			r = &html.Node{Type: html.DocumentNode}
			s.pg.SetShadow(h, r)
			s.pg.Touch()
		}
		return s.wrap(r)
	})
	def("host", func(c call) value { return s.wrap(s.pg.Host(s.need(c.Argument(0)))) })
	def("path", func(c call) value { // where an event at a node goes, from it out
		var out []any
		for n := s.need(c.Argument(0)); n != nil; {
			out = append(out, s.wrap(n))
			if n.Parent == nil {
				n = s.pg.Host(n)
			} else {
				n = n.Parent
			}
		}
		return vm.NewArray(out...)
	})
	def("write", func(c call) value { // document.write: after the script that's running
		at, where := s.here, s.first(s.pg.Doc(), "body")
		var ref *html.Node
		if at != nil && at.Parent != nil {
			where, ref = at.Parent, at.NextSibling
		}
		if where == nil {
			return nil
		}
		f := s.fragment(c.Argument(0).String(), where)
		for d := range f.Descendants() { // these do run
			delete(s.begun, d)
		}
		s.insert(where, f, ref)
		return nil
	})

	// Time.
	start := time.Now()
	def("now", func(call) value { return vm.ToValue(float64(time.Since(start).Microseconds()) / 1000) })
	def("timer", func(c call) value {
		f, ok := sobek.AssertFunction(c.Argument(0))
		if !ok {
			return vm.ToValue(0)
		}
		var args []value
		if len(c.Arguments) > 3 {
			args = c.Arguments[3:]
		}
		ms := c.Argument(1).ToFloat()
		if ms != ms {
			ms = 0
		}
		return vm.ToValue(s.setTimer(f, ms, c.Argument(2).ToBoolean(), args))
	})
	def("clear", func(c call) value { s.clearTimer(int(c.Argument(0).ToInteger())); return nil })

	// Addresses.
	def("url", func(c call) value {
		u, err := url.Parse(strings.TrimSpace(c.Argument(0).String()))
		if b := c.Argument(1); err == nil && !sobek.IsUndefined(b) {
			var base *url.URL
			if base, err = url.Parse(b.String()); err == nil {
				u = base.ResolveReference(u)
			}
		}
		if err != nil || u.Scheme == "" {
			return sobek.Null()
		}
		return vm.NewArray(urlParts(u)...)
	})
	def("here", func(call) value { return s.str(s.pg.URL.String()) })
	def("base", func(call) value { return s.str(s.pg.Base().String()) })
	def("went", func(c call) value { // history's: the address, not the page
		u, err := s.pg.Base().Parse(c.Argument(0).String())
		if err != nil || web.Origin(u) != web.Origin(s.pg.URL) || u.Scheme != s.pg.URL.Scheme {
			s.throw("SecurityError", "another site's address")
		}
		s.pg.Move(u)
		s.o.Went(u.String(), int(c.Argument(1).ToInteger()), c.Argument(2).ToBoolean(), c.Argument(3).ToBoolean())
		return nil
	})
	def("go", func(c call) value {
		u, err := s.pg.Base().Parse(c.Argument(0).String())
		if err != nil {
			s.throw("SyntaxError", err.Error())
		}
		switch {
		case u.Scheme == "javascript":
			code, _ := url.PathUnescape(strings.TrimPrefix(u.String(), "javascript:"))
			if _, err := vm.RunString(code); err != nil {
				s.check(err)
			}
		case u.Scheme == "http" || u.Scheme == "https" || u.Scheme == "file" && s.pg.Files():
			s.goes(s.within(s.pg.Follow(u.String())))
		}
		return nil
	})
	def("send", func(c call) value { s.goes(s.pg.Submit(s.need(c.Argument(0)), s.node(c.Argument(1)))); return nil })

	// The web.
	def("fetch", s.fetch)
	def("cookie", func(call) value { return s.str(s.o.Client.Cookies(s.pg.URL)) })
	def("setCookie", func(c call) value { s.o.Client.SetCookie(s.pg.URL, c.Argument(0).String()); return nil })
	def("stored", func(call) value { return vm.NewDynamicObject(&stored{s, s.store}) })

	// Bytes.
	def("random", func(c call) value {
		b := make([]byte, max(0, min(65536, c.Argument(0).ToInteger())))
		rand.Read(b)
		return vm.ToValue(vm.NewArrayBuffer(b))
	})
	def("encode", func(c call) value { return vm.ToValue(vm.NewArrayBuffer([]byte(c.Argument(0).String()))) })
	def("decode", func(c call) value {
		b := bytesOf(c.Argument(0))
		if e, name := charset.Lookup(c.Argument(1).String()); e != nil && name != "utf-8" {
			if r, err := e.NewDecoder().Bytes(b); err == nil {
				b = r
			}
		}
		return s.str(strings.ToValidUTF8(strings.TrimPrefix(string(b), "\ufeff"), "�"))
	})
	def("btoa", func(c call) value {
		var b []byte
		for _, r := range c.Argument(0).String() {
			if r > 255 {
				s.throw("InvalidCharacterError", "a letter that isn't a byte")
			}
			b = append(b, byte(r))
		}
		return s.str(base64.StdEncoding.EncodeToString(b))
	})
	def("atob", func(c call) value {
		in := strings.TrimRight(strings.Join(strings.Fields(c.Argument(0).String()), ""), "=")
		b, err := base64.RawStdEncoding.DecodeString(in)
		if err != nil {
			s.throw("InvalidCharacterError", "not base64")
		}
		rs := make([]rune, len(b))
		for i, x := range b {
			rs[i] = rune(x)
		}
		return s.str(string(rs))
	})
	return d
}

func urlParts(u *url.URL) []any {
	pass, _ := u.User.Password()
	path := u.EscapedPath()
	if u.Opaque != "" {
		path = u.Opaque
	} else if path == "" && u.Host != "" {
		path = "/"
	}
	search, hash := "", ""
	if u.RawQuery != "" {
		search = "?" + u.RawQuery
	}
	if u.Fragment != "" {
		hash = "#" + u.EscapedFragment()
	}
	port := u.Port()
	if u.Scheme == "http" && port == "80" || u.Scheme == "https" && port == "443" {
		port = ""
	}
	host := strings.ToLower(u.Hostname())
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	return []any{u.Scheme + ":", u.User.Username(), pass, host, port, path, search, hash}
}

func bytesOf(v value) []byte {
	switch b := v.Export().(type) {
	case sobek.ArrayBuffer:
		return b.Bytes()
	case []byte:
		return b
	case string:
		return []byte(b)
	}
	return nil
}

// fetch is $.fetch(method, address, headers, body, mode, cookies, redirect,
// done): done gets what went wrong, or the answer's parts. It returns how
// to stop it.
func (s *Scripts) fetch(c call) value {
	vm := s.vm
	done, _ := sobek.AssertFunction(c.Argument(7))
	u, err := s.pg.Base().Parse(c.Argument(1).String())
	q := web.Ask{Method: c.Argument(0).String(), URL: u, Header: http.Header{}, Mode: c.Argument(4).String(), Cookies: c.Argument(5).String()}
	q.Stay = c.Argument(6).String() != "follow"
	var hs [][]string
	vm.ExportTo(c.Argument(2), &hs)
	for _, h := range hs {
		if len(h) == 2 {
			q.Header.Add(h[0], h[1])
		}
	}
	if b := c.Argument(3); !sobek.IsNull(b) && !sobek.IsUndefined(b) {
		q.Body = append([]byte(nil), bytesOf(b)...)
	}
	if q.Mode != "no-cors" && q.Mode != "same-origin" {
		q.Mode = "cors"
	}
	stopped := false
	s.await(1)
	go func() {
		var a *web.Answer
		if err == nil {
			a, err = s.ask(q)
		}
		s.add(func() {
			defer s.await(-1)
			if stopped {
				return
			}
			if err != nil {
				s.say("error", fmt.Sprintf("%s: %v", u, err))
				s.call(done, s.str(err.Error()))
				return
			}
			var heads []any
			for k, vs := range a.Header {
				heads = append(heads, vm.NewArray(strings.ToLower(k), strings.Join(vs, ", ")))
			}
			kind := "basic"
			status, says := a.Status, strings.TrimSpace(strings.TrimPrefix(a.Says, fmt.Sprint(a.Status)))
			if status == 0 {
				status = 200
			}
			if a.Opaque {
				kind, status, says = "opaque", 0, ""
			}
			s.call(done, sobek.Null(), vm.ToValue(status), s.str(says), vm.NewArray(heads...), vm.ToValue(vm.NewArrayBuffer(a.Body)), s.str(a.URL.String()), vm.ToValue(a.Sent), s.str(kind))
		})
	}()
	return vm.ToValue(func(call) value { stopped = true; return nil })
}

// install gives the prototypes in ps what's done in Go.
func (s *Scripts) install(ps *sobek.Object) {
	vm := s.vm
	of := func(name string) *sobek.Object { return ps.Get(name).ToObject(vm) }
	get := func(p *sobek.Object, name string, f func(n *html.Node) value, set func(n *html.Node, v value)) {
		var sv value
		if set != nil {
			sv = vm.ToValue(func(c call) value { set(s.need(c.This), c.Argument(0)); return nil })
		}
		p.DefineAccessorProperty(name, vm.ToValue(func(c call) value {
			n := s.node(c.This)
			if n == nil {
				return sobek.Undefined()
			}
			return f(n)
		}), sv, sobek.FLAG_TRUE, sobek.FLAG_TRUE)
	}
	fn := func(p *sobek.Object, name string, f func(n *html.Node, c call) value) {
		p.Set(name, func(c call) value { return f(s.need(c.This), c) })
	}
	orEmpty := func(v value) string {
		if sobek.IsNull(v) || sobek.IsUndefined(v) {
			return ""
		}
		return v.String()
	}
	// nodeOrText is an argument of append() and the like.
	nodes := func(args []value) *html.Node {
		if len(args) == 1 {
			if n := s.node(args[0]); n != nil {
				return n
			}
		}
		f := &html.Node{Type: html.DocumentNode}
		for _, a := range args {
			n := s.node(a)
			if n == nil {
				n = &html.Node{Type: html.TextNode, Data: a.String()}
			}
			s.insert(f, n, nil)
		}
		return f
	}

	p := of("Node")
	get(p, "nodeType", func(n *html.Node) value { return vm.ToValue(s.kind(n)) }, nil)
	get(p, "nodeName", func(n *html.Node) value { return s.str(nodeName(s, n)) }, nil)
	get(p, "parentNode", func(n *html.Node) value { return s.wrap(n.Parent) }, nil)
	get(p, "parentElement", func(n *html.Node) value {
		if n.Parent == nil || n.Parent.Type != html.ElementNode {
			return sobek.Null()
		}
		return s.wrap(n.Parent)
	}, nil)
	get(p, "firstChild", func(n *html.Node) value { return s.wrap(n.FirstChild) }, nil)
	get(p, "lastChild", func(n *html.Node) value { return s.wrap(n.LastChild) }, nil)
	get(p, "nextSibling", func(n *html.Node) value { return s.wrap(n.NextSibling) }, nil)
	get(p, "previousSibling", func(n *html.Node) value { return s.wrap(n.PrevSibling) }, nil)
	get(p, "childNodes", func(n *html.Node) value {
		if s.lists[n] == nil {
			s.lists[n] = s.live("NodeList", func() []*html.Node { return kids(n, false) })
		}
		return s.lists[n]
	}, nil)
	get(p, "isConnected", func(n *html.Node) value { return vm.ToValue(s.connected(n)) }, nil)
	get(p, "ownerDocument", func(n *html.Node) value {
		if s.kind(n) == 9 {
			return sobek.Null()
		}
		if r := root(n); s.docs[r] {
			return s.wrap(r)
		}
		return s.wrap(s.pg.Doc())
	}, nil)
	get(p, "nodeValue", func(n *html.Node) value {
		if n.Type == html.TextNode || n.Type == html.CommentNode {
			return s.str(n.Data)
		}
		return sobek.Null()
	}, func(n *html.Node, v value) {
		if n.Type == html.TextNode || n.Type == html.CommentNode {
			s.setText(n, orEmpty(v))
		}
	})
	get(p, "textContent", func(n *html.Node) value {
		if s.kind(n) == 9 {
			return sobek.Null()
		}
		return s.str(text(n))
	}, func(n *html.Node, v value) { s.setText(n, orEmpty(v)) })
	fn(p, "appendChild", func(n *html.Node, c call) value {
		s.insert(n, s.need(c.Argument(0)), nil)
		return c.Argument(0)
	})
	fn(p, "insertBefore", func(n *html.Node, c call) value {
		s.insert(n, s.need(c.Argument(0)), s.node(c.Argument(1)))
		return c.Argument(0)
	})
	fn(p, "removeChild", func(n *html.Node, c call) value {
		k := s.need(c.Argument(0))
		if k.Parent != n {
			s.throw("NotFoundError", "the node to be removed is not a child of this node")
		}
		s.detach(k)
		return c.Argument(0)
	})
	fn(p, "replaceChild", func(n *html.Node, c call) value {
		k, old := s.need(c.Argument(0)), s.need(c.Argument(1))
		if old.Parent != n {
			s.throw("NotFoundError", "the node to be replaced is not a child of this node")
		}
		if k != old {
			ref := old.NextSibling
			if ref == k {
				ref = k.NextSibling
			}
			s.detach(old)
			s.insert(n, k, ref)
		}
		return c.Argument(1)
	})
	fn(p, "cloneNode", func(n *html.Node, c call) value { return s.wrap(s.clone(n, c.Argument(0).ToBoolean())) })
	fn(p, "contains", func(n *html.Node, c call) value {
		o := s.node(c.Argument(0))
		return vm.ToValue(o != nil && within(o, n))
	})
	fn(p, "hasChildNodes", func(n *html.Node, c call) value { return vm.ToValue(n.FirstChild != nil) })
	fn(p, "compareDocumentPosition", func(n *html.Node, c call) value { return vm.ToValue(position(n, s.need(c.Argument(0)))) })
	fn(p, "isSameNode", func(n *html.Node, c call) value { return vm.ToValue(s.node(c.Argument(0)) == n) })
	fn(p, "isEqualNode", func(n *html.Node, c call) value {
		o := s.node(c.Argument(0))
		if o == nil {
			return vm.ToValue(false)
		}
		var a, b bytes.Buffer
		s.render(&a, n)
		s.render(&b, o)
		return vm.ToValue(bytes.Equal(a.Bytes(), b.Bytes()))
	})
	fn(p, "getRootNode", func(n *html.Node, c call) value {
		r := root(n)
		if o, ok := c.Argument(0).(*sobek.Object); ok && o.Get("composed") != nil && o.Get("composed").ToBoolean() {
			for h := s.pg.Host(r); h != nil; h = s.pg.Host(r) {
				r = root(h)
			}
		}
		return s.wrap(r)
	})
	fn(p, "normalize", func(n *html.Node, c call) value {
		for t := range n.Descendants() {
			for t.Type == html.TextNode && t.NextSibling != nil && t.NextSibling.Type == html.TextNode {
				next := t.NextSibling
				s.setText(t, t.Data+next.Data)
				s.detach(next)
			}
		}
		return nil
	})

	// What elements, documents and fragments all have.
	parents := []*sobek.Object{of("Element"), of("Document"), of("DocumentFragment")}
	for _, p := range parents {
		get(p, "children", func(n *html.Node) value {
			return s.live("HTMLCollection", func() []*html.Node { return kids(n, true) })
		}, nil)
		get(p, "childElementCount", func(n *html.Node) value { return vm.ToValue(len(kids(n, true))) }, nil)
		get(p, "firstElementChild", func(n *html.Node) value { return s.wrap(element(n.FirstChild, after)) }, nil)
		get(p, "lastElementChild", func(n *html.Node) value { return s.wrap(element(n.LastChild, before)) }, nil)
		fn(p, "querySelector", func(n *html.Node, c call) value { return s.wrap(s.first(n, c.Argument(0).String())) })
		fn(p, "querySelectorAll", func(n *html.Node, c call) value {
			var out []*html.Node
			s.query(n, c.Argument(0).String(), func(d *html.Node) bool { out = append(out, d); return true })
			return s.array(out)
		})
		fn(p, "getElementsByTagName", func(n *html.Node, c call) value {
			tag := c.Argument(0).String()
			low := strings.ToLower(tag)
			return s.live("HTMLCollection", func() []*html.Node {
				return below(n, func(d *html.Node) bool { return tag == "*" || d.Data == low || d.Data == tag })
			})
		})
		fn(p, "getElementsByClassName", func(n *html.Node, c call) value {
			want := strings.Fields(c.Argument(0).String())
			return s.live("HTMLCollection", func() []*html.Node {
				return below(n, func(d *html.Node) bool {
					v, ok := attr(d, "class")
					if !ok || len(want) == 0 {
						return false
					}
					for _, w := range want {
						if !hasWord(v, w) {
							return false
						}
					}
					return true
				})
			})
		})
		fn(p, "append", func(n *html.Node, c call) value { s.insert(n, nodes(c.Arguments), nil); return nil })
		fn(p, "prepend", func(n *html.Node, c call) value { s.insert(n, nodes(c.Arguments), n.FirstChild); return nil })
		fn(p, "replaceChildren", func(n *html.Node, c call) value {
			f := nodes(c.Arguments)
			s.empty(n)
			s.insert(n, f, nil)
			return nil
		})
	}
	for _, p := range []*sobek.Object{of("Element"), of("CharacterData")} {
		get(p, "nextElementSibling", func(n *html.Node) value { return s.wrap(element(n.NextSibling, after)) }, nil)
		get(p, "previousElementSibling", func(n *html.Node) value { return s.wrap(element(n.PrevSibling, before)) }, nil)
		fn(p, "remove", func(n *html.Node, c call) value { s.detach(n); return nil })
		fn(p, "before", func(n *html.Node, c call) value {
			if p := n.Parent; p != nil {
				s.insert(p, nodes(c.Arguments), n)
			}
			return nil
		})
		fn(p, "after", func(n *html.Node, c call) value {
			if p := n.Parent; p != nil {
				s.insert(p, nodes(c.Arguments), n.NextSibling)
			}
			return nil
		})
		fn(p, "replaceWith", func(n *html.Node, c call) value {
			if p := n.Parent; p != nil {
				mark := &html.Node{Type: html.CommentNode}
				p.InsertBefore(mark, n)
				s.detach(n)
				s.insert(p, nodes(c.Arguments), mark)
				p.RemoveChild(mark)
			}
			return nil
		})
	}

	p = of("CharacterData")
	get(p, "data", func(n *html.Node) value { return s.str(n.Data) }, func(n *html.Node, v value) { s.setText(n, orEmpty(v)) })

	p = of("Element")
	get(p, "localName", func(n *html.Node) value { return s.str(n.Data) }, nil)
	get(p, "tagName", func(n *html.Node) value { return s.str(nodeName(s, n)) }, nil)
	get(p, "namespaceURI", func(n *html.Node) value {
		return s.str(map[string]string{"svg": "http://www.w3.org/2000/svg", "math": "http://www.w3.org/1998/Math/MathML"}[n.Namespace] +
			map[bool]string{true: "http://www.w3.org/1999/xhtml"}[n.Namespace == ""])
	}, nil)
	for prop, key := range map[string]string{"id": "id", "className": "class"} {
		get(p, prop, func(n *html.Node) value { v, _ := attr(n, key); return s.str(v) }, func(n *html.Node, v value) { s.setAttr(n, "", key, v.String()) })
	}
	get(p, "innerHTML", func(n *html.Node) value { return s.str(s.inner(n)) }, func(n *html.Node, v value) { s.setInner(n, orEmpty(v)) })
	frag := of("DocumentFragment")
	get(frag, "innerHTML", func(n *html.Node) value { return s.str(s.inner(n)) }, func(n *html.Node, v value) { s.setInner(n, orEmpty(v)) })
	get(p, "outerHTML", func(n *html.Node) value {
		var b bytes.Buffer
		s.render(&b, n)
		return s.str(b.String())
	}, func(n *html.Node, v value) {
		if p := n.Parent; p != nil {
			f, ref := s.fragment(orEmpty(v), p), n.NextSibling
			s.detach(n)
			s.insert(p, f, ref)
		}
	})
	fn(p, "getAttribute", func(n *html.Node, c call) value {
		if v, ok := attr(n, name(n, c.Argument(0).String())); ok {
			return s.str(v)
		}
		return sobek.Null()
	})
	fn(p, "hasAttribute", func(n *html.Node, c call) value {
		_, ok := attr(n, name(n, c.Argument(0).String()))
		return vm.ToValue(ok)
	})
	fn(p, "hasAttributes", func(n *html.Node, c call) value { return vm.ToValue(len(n.Attr) > 0) })
	fn(p, "setAttribute", func(n *html.Node, c call) value {
		k := name(n, c.Argument(0).String())
		if k == "" || strings.ContainsAny(k, " \t\n\r\f>/=\x00") {
			s.throw("InvalidCharacterError", "'"+k+"' isn't an attribute's name")
		}
		s.setAttr(n, "", k, c.Argument(1).String())
		return nil
	})
	fn(p, "removeAttribute", func(n *html.Node, c call) value { s.delAttr(n, name(n, c.Argument(0).String())); return nil })
	local := func(k string) string {
		if _, l, ok := strings.Cut(k, ":"); ok {
			return l
		}
		return k
	}
	fn(p, "setAttributeNS", func(n *html.Node, c call) value {
		k, ns := c.Argument(1).String(), ""
		if strings.HasPrefix(k, "xlink:") {
			ns, k = "xlink", local(k)
		}
		s.setAttr(n, ns, k, c.Argument(2).String())
		return nil
	})
	fn(p, "getAttributeNS", func(n *html.Node, c call) value {
		if v, ok := attr(n, local(c.Argument(1).String())); ok {
			return s.str(v)
		}
		return sobek.Null()
	})
	fn(p, "hasAttributeNS", func(n *html.Node, c call) value {
		_, ok := attr(n, local(c.Argument(1).String()))
		return vm.ToValue(ok)
	})
	fn(p, "removeAttributeNS", func(n *html.Node, c call) value { s.delAttr(n, local(c.Argument(1).String())); return nil })
	fn(p, "getAttributeNames", func(n *html.Node, c call) value {
		out := make([]any, len(n.Attr))
		for i, a := range n.Attr {
			out[i] = a.Key
		}
		return vm.NewArray(out...)
	})
	fn(p, "matches", func(n *html.Node, c call) value { return vm.ToValue(s.selector(c.Argument(0).String()).Match(n)) })
	fn(p, "closest", func(n *html.Node, c call) value {
		g := s.selector(c.Argument(0).String())
		for ; n != nil && n.Type == html.ElementNode; n = n.Parent {
			if g.Match(n) {
				return s.wrap(n)
			}
		}
		return sobek.Null()
	})
	put := func(n *html.Node, where string, f *html.Node) {
		switch strings.ToLower(where) {
		case "beforebegin":
			if n.Parent != nil {
				s.insert(n.Parent, f, n)
			}
		case "afterbegin":
			s.insert(n, f, n.FirstChild)
		case "beforeend":
			s.insert(n, f, nil)
		case "afterend":
			if n.Parent != nil {
				s.insert(n.Parent, f, n.NextSibling)
			}
		default:
			s.throw("SyntaxError", "'"+where+"' isn't a place")
		}
	}
	fn(p, "insertAdjacentHTML", func(n *html.Node, c call) value {
		where, in := c.Argument(0).String(), n
		if strings.HasPrefix(where, "before") && where != "beforeend" || where == "afterend" {
			if in = n.Parent; in == nil {
				return nil
			}
		}
		put(n, where, s.fragment(c.Argument(1).String(), in))
		return nil
	})
	fn(p, "insertAdjacentElement", func(n *html.Node, c call) value {
		put(n, c.Argument(0).String(), s.need(c.Argument(1)))
		return c.Argument(1)
	})
	fn(p, "insertAdjacentText", func(n *html.Node, c call) value {
		put(n, c.Argument(0).String(), &html.Node{Type: html.TextNode, Data: c.Argument(1).String()})
		return nil
	})

	p = of("Document")
	part := func(a atom.Atom) func(n *html.Node) value {
		return func(n *html.Node) value {
			for h := range n.ChildNodes() {
				if h.DataAtom != atom.Html {
					continue
				}
				if a == atom.Html {
					return s.wrap(h)
				}
				for c := range h.ChildNodes() {
					if c.DataAtom == a {
						return s.wrap(c)
					}
				}
			}
			return sobek.Null()
		}
	}
	get(p, "documentElement", part(atom.Html), nil)
	get(p, "head", part(atom.Head), nil)
	get(p, "body", part(atom.Body), nil)
	fn(p, "getElementById", func(n *html.Node, c call) value {
		if n != s.pg.Doc() {
			id := c.Argument(0).String()
			for _, d := range below(n, func(d *html.Node) bool { v, ok := attr(d, "id"); return ok && v == id }) {
				return s.wrap(d)
			}
			return sobek.Null()
		}
		return s.wrap(s.elementByID(c.Argument(0).String()))
	})
	fn(frag, "getElementById", func(n *html.Node, c call) value {
		id := c.Argument(0).String()
		for _, d := range below(n, func(d *html.Node) bool { v, ok := attr(d, "id"); return ok && v == id }) {
			return s.wrap(d)
		}
		return sobek.Null()
	})
}

func hasWord(s, w string) bool {
	for f := range strings.FieldsSeq(s) {
		if f == w {
			return true
		}
	}
	return false
}

func nodeName(s *Scripts, n *html.Node) string {
	switch s.kind(n) {
	case 1:
		if n.Namespace == "" {
			return strings.ToUpper(n.Data)
		}
		return n.Data
	case 3:
		return "#text"
	case 8:
		return "#comment"
	case 9:
		return "#document"
	case 10:
		return n.Data
	}
	return "#document-fragment"
}

// position is compareDocumentPosition's: where b is, seen from a.
func position(a, b *html.Node) int {
	if a == b {
		return 0
	}
	if within(b, a) {
		return 16 + 4
	}
	if within(a, b) {
		return 8 + 2
	}
	if root(a) != root(b) {
		return 1 + 32 + 4
	}
	up := func(n *html.Node) (p []*html.Node) {
		for ; n != nil; n = n.Parent {
			p = append(p, n)
		}
		return p
	}
	pa, pb := up(a), up(b)
	i, j := len(pa)-1, len(pb)-1
	for pa[i] == pb[j] {
		i, j = i-1, j-1
	}
	for n := pa[i]; n != nil; n = n.NextSibling {
		if n == pb[j] {
			return 4
		}
	}
	return 2
}

// within is act, a place in this page gone to by the scripts' history: they
// hear of it, and the window from them.
func (s *Scripts) within(act web.Action) web.Action {
	if act.Frag == "" {
		return act
	}
	u := *s.pg.URL
	u.Fragment, u.RawFragment = act.Frag, ""
	s.call(s.js.hash, s.str(u.String()))
	return web.Action{}
}

// stored is a site's localStorage: several pages may have the same.
type stored struct {
	s *Scripts
	*store
}

func (d *stored) Get(k string) value {
	d.mu.Lock()
	defer d.mu.Unlock()
	if v, ok := d.m[k]; ok {
		return d.s.vm.ToValue(v)
	}
	return nil
}

func (d *stored) Set(k string, v value) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	was, ok := d.m[k]
	if !ok {
		d.keys = append(d.keys, k)
		d.size += len(k)
	}
	d.m[k] = v.String()
	if d.size += len(d.m[k]) - len(was); d.size > storeMost {
		d.drop(k)
		return false
	}
	return true
}

func (d *stored) Has(k string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	_, ok := d.m[k]
	return ok
}

func (d *stored) Delete(k string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.drop(k)
	return true
}

func (d *stored) Keys() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return slices.Clone(d.keys)
}
