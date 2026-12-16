package web

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"hellobro/book"
)

func parse(t *testing.T, at, src string) *Page {
	t.Helper()
	u, err := url.Parse(at)
	if err != nil {
		t.Fatal(err)
	}
	p, err := Parse(u, strings.NewReader(src))
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// dump is a flow a line a block: what kind it is, its mark, its text,
// links as <text>.
func dump(f *Flow) string {
	var b strings.Builder
	for _, bl := range f.Blocks {
		switch {
		case bl.Kind == book.Picture:
			b.WriteString("pic " + bl.Src)
		case bl.Kind == book.Rule:
			b.WriteString("---")
		case bl.Head > 0:
			fmt.Fprintf(&b, "h%d ", bl.Head)
		case bl.Pre:
			b.WriteString("pre ")
		}
		if bl.Bullet != "" {
			b.WriteString(bl.Bullet + " ")
		}
		for _, s := range bl.Spans {
			if s.Link != "" {
				b.WriteString("<" + s.Text + ">")
			} else {
				b.WriteString(s.Text)
			}
		}
		b.WriteByte('\n')
	}
	return strings.ReplaceAll(strings.TrimSuffix(b.String(), "\n"), "\n\n", "\n")
}

func TestFlow(t *testing.T) {
	for _, c := range []struct{ name, src, want string }{
		{"spaces", "<p>  one \n <b> two</b>  three </p>four", "one two three\nfour"},
		{"tags left open", "<ul><li>a<li>b</ul><p>x<p>y", "• a\n• b\nx\ny"},
		{"numbers", `<ol start=3><li>a<li value=7>b<li>c<ul><li>d</ul></ol>`, "3. a\n7. b\n8. c\n• d"},
		{"code", "<pre><code>a {\n\tb\n}\n</code></pre>", "pre a {\n    b\n}"},
		{"heading", `<h2 id=x>Head<a class=headerlink href="#x">¶</a></h2>t`, "h2 Head\nt"},
		{"links", `see <a href=/a>a <i>b</i></a>, <a name=z>c</a>`, "see <a ><b>, c"},
		{"hidden", `a<script>no()</script><div hidden>no</div><p style="display: none">no</p><span aria-hidden=true>no</span> b`, "a b"},
		{"noscript", `<noscript><p>without</p></noscript>`, "without"},
		{"data", "<table><tr><th>k<th>v<tr><td>a<td><p>b</p><tr><td><td>c</table>", "k  |  v\na  |  b\n|  c"},
		{"empty cells", "<table><tr><th>k<th>v<th>w<tr><td>a<td><td><tr><td>b<td><td>c</table>", "k  |  v  |  w\na\nb  |    |  c"},
		{"summary", "<details><summary><div>One</div><p>two</p></summary>x</details><details><summary><svg></svg></summary>y</details>z", "<+ One two>\nz"},
		{"layout", `<table><tr><td>a<td>b</table>`, "a  b"},
		{"long cells", `<table><tr><td>a<td><ul><li>b<li>c</ul></table>`, "a\n• b\n• c"},
		{"pictures", `<p>a<img src=p.png width=300 height=200>b<img src=i.png width=16><img src=d.svg alt=drawn></p>`, "a\npic http://x.org/d/p.png\nb[drawn]"},
		{"lazy", `<img src="data:image/gif;base64,R0" data-src=/l.jpg>`, "pic http://x.org/l.jpg"},
		{"rule", "a<hr>b", "a\n---\nb"},
		{"dialog", "a<dialog>no</dialog>", "a"},
		{"no width", "a\u200bb\ufeff", "ab"},
	} {
		p := parse(t, "http://x.org/d/e", "<body>"+c.src)
		if got := dump(p.Flow(false)); got != c.want {
			t.Errorf("%s:\n%s\nwant:\n%s", c.name, got, c.want)
		}
	}
}

func TestMainText(t *testing.T) {
	text := strings.Repeat("word ", 60)
	page := "<body><header>site</header><nav>menu</nav><main><header><h1>T</h1></header><nav>crumbs</nav>" + text + "<aside>note</aside></main><footer>foot</footer>"
	p := parse(t, "http://x.org/", page)
	got := dump(p.Flow(false))
	for word, want := range map[string]bool{"site": false, "menu": false, "crumbs": false, "foot": false, "h1 T": true, "note": true} {
		if strings.Contains(got, word) != want {
			t.Errorf("%q shows: %v", word, !want)
		}
	}
	whole := dump(p.Flow(true))
	for _, word := range []string{"site", "menu", "crumbs", "foot"} {
		if !strings.Contains(whole, word) {
			t.Errorf("whole: no %q", word)
		}
	}
	// a README under its project's files
	p = parse(t, "http://x.org/", "<main><ul><li>file.go</ul><article>"+strings.Repeat("readme ", 120)+"</article></main>")
	if got := dump(p.Flow(false)); strings.Contains(got, "file.go") || !strings.Contains(got, "readme") {
		t.Errorf("an article in main: %.60q", got)
	}
	// all menus: shown, rather than nothing
	if got := dump(parse(t, "http://x.org/", "<body><nav><a href=/a>one</a></nav><main></main>").Flow(false)); got != "<one>" {
		t.Errorf("menus alone: %q", got)
	}
}

func TestClick(t *testing.T) {
	p := parse(t, "https://x.org/a/b", `<a href="../c?q=1">1</a> <a href="#f"><b>2</b></a> <a href="https://x.org/a/b#g%20h">3</a>
		<a href="javascript:x()">4</a> <a href="mailto:a@b.c">5</a> <a href="file:///etc/shadow">6</a> <a href="/z#y">7</a>`)
	f := p.Flow(false)
	want := []Action{{URL: "https://x.org/c?q=1"}, {Frag: "f"}, {Frag: "g h"}, {}, {}, {}, {URL: "https://x.org/z#y"}}
	if len(f.Targets) != len(want) {
		t.Fatalf("%d targets", len(f.Targets))
	}
	for i, w := range want {
		got := p.Click(f.Targets[i])
		if w == (Action{}) {
			if got.Say == "" || got.URL != "" {
				t.Errorf("%d: %+v, want it refused", i+1, got)
			}
		} else if got != w {
			t.Errorf("%d: %+v, want %+v", i+1, got, w)
		}
	}
}

// A tap may change the page: it's the tree that does, and what shows is
// made of it again. A script will change it just so.
func TestDetails(t *testing.T) {
	p := parse(t, "https://x.org/", "<p>a</p><details><summary>More</summary>inside</details><p>b</p>")
	f := p.Flow(false)
	if got := dump(f); got != "a\n<+ More>\nb" {
		t.Fatalf("shut: %q", got)
	}
	if a := p.Click(f.Targets[0]); !a.Changed {
		t.Fatalf("opened: %+v", a)
	}
	g := p.Flow(false)
	if got := dump(g); got != "a\n<− More>\ninside\nb" {
		t.Errorf("open: %q", got)
	}
	if g.Nodes[3] != f.Nodes[2] {
		t.Error("the last paragraph's node isn't the one it was")
	}
	p.Click(g.Targets[0])
	if got := dump(p.Flow(false)); got != dump(f) {
		t.Errorf("shut again: %q", got)
	}
}

func TestIDs(t *testing.T) {
	f := parse(t, "https://x.org/", "<p>a</p><h2 id=h>H</h2><p>b <a name=n></a>c</p><div id=d><p>e</p></div>").Flow(false)
	for id, want := range map[string]int{"h": 1, "n": 2, "d": 3} {
		if got := f.IDs[id]; got != want {
			t.Errorf("%s: block %d, want %d", id, got, want)
		}
	}
	if len(f.Nodes) != len(f.Blocks) {
		t.Errorf("%d nodes, %d blocks", len(f.Nodes), len(f.Blocks))
	}
}

func TestFind(t *testing.T) {
	f := parse(t, "https://x.org/", "<p>One two</p><p>three <b>Tw</b>o</p>").Flow(false)
	at, ok := f.Find(book.Pos{Off: -1}, "two")
	if !ok || at != (book.Pos{Block: 0, Off: 4}) {
		t.Fatalf("first: %v %v", at, ok)
	}
	if at, ok = f.Find(at, "two"); !ok || at != (book.Pos{Block: 1, Off: 6}) {
		t.Fatalf("second: %v %v", at, ok)
	}
	if at, ok = f.Find(at, "two"); !ok || at.Block != 0 {
		t.Fatalf("round: %v %v", at, ok)
	}
	if _, ok = f.Find(at, "four"); ok {
		t.Error("found what isn't there")
	}
}

func TestAddress(t *testing.T) {
	for in, want := range map[string]string{
		"":                        "",
		"go.dev/doc":              "https://go.dev/doc",
		" http://a.b/c ":          "http://a.b/c",
		"192.168.1.5:8000/x":      "http://192.168.1.5:8000/x",
		"pc.local":                "http://pc.local",
		"localhost:80":            "http://localhost:80",
		"/mnt/onboard/a b.html":   "file:///mnt/onboard/a%20b.html",
		"file:///tmp/a.html":      "file:///tmp/a.html",
		"about:home":              "about:home",
		"e-ink waveforms":         search + "e-ink+waveforms",
		"what is x.org":           search + "what+is+x.org",
		"golang":                  search + "golang",
		"f(x.y)":                  search + "f%28x.y%29",
		"javascript:alert(1)":     search + "javascript%3Aalert%281%29",
		"en.wikipedia.org/wiki/E": "https://en.wikipedia.org/wiki/E",
	} {
		if got := Address(in); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}

func TestPlain(t *testing.T) {
	cert := errors.New("tls: failed to verify certificate: x509: certificate is not valid for any names")
	for _, c := range []struct {
		line string
		err  error
		want string
	}{
		{"acid3.acidtests.org/x", cert, "http://acid3.acidtests.org/x"},
		{"x.org", errors.New("dial tcp: connect: connection refused"), "http://x.org"},
		{"x.org", errors.New("no such host"), ""},
		{"https://x.org", cert, ""}, // as asked for
		{"some words", cert, ""},    // the search has it
	} {
		if got := Plain(c.line, Address(c.line), c.err); got != c.want {
			t.Errorf("%q, %v: %q, want %q", c.line, c.err, got, c.want)
		}
	}
}

func TestShort(t *testing.T) {
	for in, want := range map[string]string{
		"https://go.dev/":             "go.dev",
		"https://go.dev/doc/":         "go.dev/doc/",
		"http://a.b/":                 "http://a.b/",
		"file:///mnt/onboard/a%20b":   "/mnt/onboard/a b",
		"https://x.org/%D0%B0%0A?q=1": "x.org/а?q=1",
	} {
		if got := Short(in); got != want {
			t.Errorf("%s: %q, want %q", in, got, want)
		}
	}
}

func TestRefresh(t *testing.T) {
	for in, want := range map[string]string{
		`0;url=/b`:        "https://x.org/b",
		`1; URL='/c?d=e'`: "https://x.org/c?d=e",
		`600;url=/b`:      "",
		`30`:              "",
		`0;url=/a`:        "", // itself
	} {
		p := parse(t, "https://x.org/a", `<meta http-equiv="Refresh" content="`+in+`">`)
		if got := p.Refresh(); got != want {
			t.Errorf("%s: %q, want %q", in, got, want)
		}
	}
}

func TestGet(t *testing.T) {
	var ref, agent string
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ref, agent = r.Header.Get("Referer"), r.Header.Get("User-Agent")
		switch r.URL.Path {
		case "/go":
			http.Redirect(w, r, "/cp1251", http.StatusFound)
		case "/cp1251":
			w.Header().Set("Content-Type", "text/html; charset=windows-1251")
			w.Write([]byte("<title>\xc4\xe0</title>\xcf\xf0\xe8\xe2\xe5\xf2"))
		case "/txt":
			w.Header().Set("Content-Type", "text/plain")
			w.Write([]byte("a <b>\n  c"))
		case "/big":
			w.Write(make([]byte, picMax+1))
		case "/pdf":
			w.Header().Set("Content-Type", "application/pdf")
		case "/none":
			w.WriteHeader(http.StatusNotFound)
			w.Write([]byte("<p>nothing here"))
		}
	}))
	defer s.Close()
	c := NewClient()
	get := func(path string) (*Page, error) {
		u, _ := url.Parse(s.URL + path)
		r, err := c.Get(context.Background(), u, s.URL+"/from#x")
		if err != nil {
			return nil, err
		}
		return Open(r, false)
	}
	p, err := get("/go")
	if err != nil {
		t.Fatal(err)
	}
	if got := dump(p.Flow(false)); got != "Привет" || p.Title() != "Да" || p.URL.Path != "/cp1251" {
		t.Errorf("%q, %q, at %s", got, p.Title(), p.URL)
	}
	if !strings.HasSuffix(ref, "/from") && !strings.HasSuffix(ref, "/go") || strings.Contains(strings.ToLower(agent), "bro") {
		t.Errorf("referer %q, agent %q", ref, agent)
	}
	if p, err = get("/txt"); err != nil || dump(p.Flow(false)) != "pre a <b>\n  c" {
		t.Errorf("text: %v", err)
	}
	if p, err = get("/none"); err != nil || dump(p.Flow(false)) != "nothing here" {
		t.Errorf("a 404's own page: %v", err)
	}
	if _, err = get("/pdf"); err == nil {
		t.Error("a PDF as a page")
	}
	u, _ := url.Parse(s.URL + "/big")
	if _, err := c.Picture(context.Background(), u, ""); err == nil {
		t.Error("a picture too big")
	}
}

func TestFiles(t *testing.T) {
	dir := t.TempDir()
	os.Mkdir(filepath.Join(dir, "docs"), 0o755)
	for _, n := range []string{"a b.html", "x.bin", ".hid.html"} {
		os.WriteFile(filepath.Join(dir, n), []byte("<p>hi"), 0o644)
	}
	c := NewClient()
	open := func(p string) *Page {
		u, _ := url.Parse(FileURL(p))
		r, err := c.Get(context.Background(), u, "")
		if err != nil {
			t.Fatal(err)
		}
		pg, err := Open(r, false)
		if err != nil {
			t.Fatal(err)
		}
		return pg
	}
	p := open(dir)
	f := p.Flow(false)
	if got := dump(f); !strings.HasSuffix(got, "• <‹ up>\n• <docs/>\n• <a b.html>") {
		t.Errorf("list: %s", got)
	}
	if got := p.Click(f.Targets[2]).URL; got != FileURL(filepath.Join(dir, "a b.html")) {
		t.Errorf("a file's link: %s", got)
	}
	if got := dump(open(filepath.Join(dir, "a b.html")).Flow(false)); got != "hi" {
		t.Errorf("file: %q", got)
	}
}

func FuzzFlow(f *testing.F) {
	f.Add("<table><tr><td><p>a<table><caption>b")
	f.Add("<pre>\n\n</pre><li><details><summary>")
	f.Add("<dl><dt><dd><q><br><br></q><ol value=x>")
	f.Fuzz(func(t *testing.T, src string) {
		u, _ := url.Parse("https://x.org/")
		p, err := Parse(u, strings.NewReader(src))
		if err != nil {
			return
		}
		for _, whole := range []bool{false, true} {
			fl := p.Flow(whole)
			if len(fl.Nodes) != len(fl.Blocks) {
				t.Fatalf("%d nodes, %d blocks", len(fl.Nodes), len(fl.Blocks))
			}
			for _, n := range fl.Targets {
				p.Click(n)
			}
		}
	})
}
