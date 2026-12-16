package web

import (
	"net/url"
	"reflect"
	"strings"
	"testing"

	"golang.org/x/net/html"
)

func formPage(t *testing.T, src string) (*Page, func(id string) int) {
	u, _ := url.Parse("https://x.org/a/b?old=1")
	p, err := Parse(u, strings.NewReader(src))
	if err != nil {
		t.Fatal(err)
	}
	return p, func(id string) int {
		n := find(p.doc, func(n *html.Node) bool { return attr(n, "id") == id })
		if n == nil {
			t.Fatalf("no %s", id)
		}
		return p.ID(n)
	}
}

func TestForms(t *testing.T) {
	const src = `<form action=/s><label for=q>Search</label> <input id=q name=q value="a b"><input type=hidden name=h value=1>
		<input type=checkbox id=c name=c><input type=radio id=r1 name=r value=1 checked><input type=radio id=r2 name=r value=2>
		<select id=s name=s><option value=x>Ex<option selected>Why</select><button id=b name=go value=yes>Go</button><button type=button id=n>N</button></form>
		<form method=post action=p><textarea id=t name=t aria-label=Text>one
two</textarea><input type=submit id=p value=Send><input type=password name=pw><input name=off disabled value=x></form><input id=lone>`
	p, id := formPage(t, src)
	for _, c := range []struct {
		id   string
		want Action
	}{
		{"b", Action{URL: "https://x.org/s?q=a+b&h=1&r=1&s=Why&go=yes"}},
		{"q", Action{Ask: &Asking{ID: id("q"), Label: "Search", Value: "a b"}}},
		{"c", Action{Changed: true}},
		{"r2", Action{Changed: true}},
		{"r2", Action{}},
		{"s", Action{Ask: &Asking{ID: id("s"), Label: "s", Value: "Why", Options: []string{"Ex", "Why"}}}},
		{"b", Action{URL: "https://x.org/s?q=a+b&h=1&c=on&r=2&s=Why&go=yes"}},
		{"n", Action{}},
		{"lone", Action{Ask: &Asking{ID: id("lone")}}},
		{"p", Action{URL: "https://x.org/a/p", Post: &Post{"application/x-www-form-urlencoded", []byte("t=one%0D%0Atwo&pw=")}}},
	} {
		if got := p.Click(id(c.id)); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: %+v, want %+v", c.id, got, c.want)
		}
	}
	if got := p.Fill(id("s"), "Ex"); !reflect.DeepEqual(got, Action{Changed: true}) {
		t.Errorf("picked: %+v", got)
	}
	if got := p.Fill(id("q"), "bro"); got.URL != "https://x.org/s?q=bro&h=1&c=on&r=2&s=x&go=yes" || !got.Changed {
		t.Errorf("typed, and Enter: %+v", got)
	}
	if got := p.Fill(id("t"), "new"); got.URL != "" { // not the one field
		t.Errorf("a text sends: %+v", got)
	}
}

// What a page with controls reads as; a button that's only a script's is
// there only if they run.
func TestControls(t *testing.T) {
	const src = `<form><p>Name: <input name=n placeholder="your name"> <input type=checkbox checked> yes <select><option>one</select></p><button>Go</button><button type=button>js</button></form>`
	for _, c := range []struct {
		js   bool
		want string
	}{{false, "Name: [your name ______] [x] yes [one …]|[Go]"}, {true, "Name: [your name ______] [x] yes [one …]|[Go] [js]"}} {
		p, _ := formPage(t, src)
		p.Scripting = c.js
		if got := said(p.Flow(true)); got != c.want {
			t.Errorf("scripts %v: %q, want %q", c.js, got, c.want)
		}
	}
}

// Links a page sets apart by its style are apart here too, and what's for
// those without scripts isn't shown to those with.
func TestApart(t *testing.T) {
	p, _ := formPage(t, `<p><a href=a>one</a><a href=b>two</a>, <a href=c>th</a>ree</p><noscript>none</noscript>`)
	if got := said(p.Flow(true)); got != "one two, three|none" {
		t.Errorf("%q", got)
	}
	u := p.URL
	if p, _ = Open(&Response{URL: u, Type: "text/html", Body: []byte("<p>a</p><noscript><p>none</p></noscript>")}, true); said(p.Flow(true)) != "a" {
		t.Errorf("with scripts: %q", said(p.Flow(true)))
	}
}

func said(f *Flow) string {
	var ls []string
	for _, b := range f.Blocks {
		var l strings.Builder
		for _, s := range b.Spans {
			l.WriteString(s.Text)
		}
		ls = append(ls, strings.TrimSpace(strings.ReplaceAll(l.String(), "  ", " ")))
	}
	return strings.Join(ls, "|")
}

// An element's shadow shows in its place, with what the element has in the
// shadow's slots.
func TestShadow(t *testing.T) {
	p, _ := formPage(t, `<p>before</p><my-el><template shadowrootmode=open><style>b{}</style><h2><slot name=t>none</slot></h2><div><slot></slot></div><p>own</p></template><span slot=t>Title</span><p>text</p>more</my-el><p>after</p>`)
	if got, want := said(p.Flow(true)), "before|Title|text|more|own|after"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	if m := string(p.Markup()); !strings.Contains(m, `><template shadowrootmode="open"><style`) || !strings.Contains(m, "</template><span") {
		t.Errorf("written out: %s", m)
	}
}
