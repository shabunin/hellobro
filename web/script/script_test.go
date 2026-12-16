package script

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"hellobro/web"
)

type ran struct {
	t  *testing.T
	pg *web.Page
	s  *Scripts

	mu   sync.Mutex
	told []string
}

func (r *ran) on(kind, text string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.told = append(r.told, strings.TrimSpace(kind+" "+text))
}

func (r *ran) heard() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return strings.Join(r.told, "|")
}

func run(t *testing.T, at, src string) *ran {
	t.Helper()
	u, err := url.Parse(at)
	if err != nil {
		t.Fatal(err)
	}
	pg, err := web.Open(&web.Response{URL: u, Type: "text/html; charset=utf-8", Body: []byte(src)}, true)
	if err != nil {
		t.Fatal(err)
	}
	r := &ran{t: t, pg: pg}
	r.s = New(pg, Options{Client: web.NewClient(), W: 900, H: 1200, Stores: &Stores{}, On: r.on,
		Act:  func(a web.Action) { r.on("go", a.URL) },
		Went: func(addr string, n int, new, jump bool) { r.on("went", fmt.Sprint(addr, " ", n, new, jump)) }})
	r.s.Start()
	t.Cleanup(r.s.Stop)
	r.s.Quiet(context.Background(), 10*time.Second)
	return r
}

// text is what the page says now.
func (r *ran) text() string {
	var b strings.Builder
	for _, bl := range r.pg.Flow(true).Blocks {
		for _, s := range bl.Spans {
			b.WriteString(s.Text)
		}
		b.WriteByte('\n')
	}
	return strings.TrimSpace(b.String())
}

func (r *ran) check(want string) {
	r.t.Helper()
	if got := r.text(); got != want {
		r.t.Errorf("the page says:\n%s\nwant:\n%s", got, want)
	}
	for _, l := range r.s.Console() {
		if strings.HasPrefix(l, "error") {
			r.t.Error(l)
		}
	}
}

const here = "https://x.org/dir/page.html?q=1#frag"

// Each case's script says what it found with out(), a line each.
func TestAPI(t *testing.T) {
	for _, c := range []struct{ name, html, js, want string }{
		{"the body's handlers are the window's", `<body onload="out('loaded', this === window, event.type) /* a remark */ " onclick="out('tapped', this === document.body) // and one"><form name=f><input name=q value=v><button type=button onclick="out(q.value, name, title)" name=b>x</button></form>`, `
			out(typeof window.onload, window.onload === document.body.onload, typeof window.onclick);
			document.title = 'T';
			document.querySelector('button').click();
			document.body.onresize = () => out('resized'); dispatchEvent(new Event('resize'));`,
			"function true object\nv b \ntapped true\nresized\nloaded true load"},
		{"the tree", `<div id=a class="x y"><p>one</p><p>two</p></div>`, `
			const a = document.getElementById('a');
			out(a.children.length, a.firstElementChild.textContent, a.nodeName, a.className, a.parentNode === document.body);
			const p = document.createElement('p'); p.textContent = 'three'; a.append(p);
			out(a.children.length, a.lastChild === p, p.previousSibling.textContent, p.isConnected);
			p.replaceWith('bare ', 'text'); out(a.lastChild.nodeType, a.childNodes.length);
			a.removeChild(a.firstChild); out(a.innerHTML);
			out(a instanceof HTMLDivElement, a instanceof HTMLElement, a instanceof Node, Object.prototype.toString.call(a));
			try { a.appendChild(a) } catch (e) { out(e.name) }`,
			"2 one DIV x y true\n3 true two true\n3 4\n<p>two</p>bare text\ntrue true true [object HTMLDivElement]\nHierarchyRequestError"},
		{"by its name", `<form name=login action=/in><input name=q value=v><input type=radio name=r value=1><input type=radio name=r value=2 checked></form><img name=pic>`, `
			const f = document.login; out(f === document.forms[0], f.q.value, f.r.length, f.nothing, f.action.slice(-3), document.pic.localName, document.nothing);
			f.q.value = 'w'; out(new FormData(f).get('q'), f instanceof HTMLElement, f instanceof HTMLFormElement, document instanceof Node);
			try { f.appendChild(document.body) } catch (e) { out(e.code === DOMException.HIERARCHY_REQUEST_ERR, e.INVALID_NODE_TYPE_ERR, new DOMException('', 'InvalidNodeTypeError').code) }`,
			"true v 2  /in img \nw true true true\ntrue 24 24"},
		{"selectors", `<ul><li class=a>1<li class="a b" data-k=v>2<li>3</ul>`, `
			out([...document.querySelectorAll('li.a')].map(e => e.textContent).join());
			out(document.querySelector('ul > li:not(.a)').textContent, document.querySelector('[data-k="v"]').matches('li:nth-child(2)'));
			out(document.querySelectorAll(':is(.b, .none), li:where(:last-child)').length, document.querySelector('.b').closest('ul').localName);
			out(document.querySelector('ul').querySelectorAll(':scope > li').length);
			try { document.querySelector('[') } catch (e) { out(e.name) }`,
			"1,2\n3 true\n2 ul\n3\nSyntaxError"},
		{"states", `<a href=x>a</a><input disabled><input checked type=checkbox><my-el>`, `
			for (const q of ['a:defined', ':not(:defined), a', 'a:link', 'a:not(:hover)', 'a:hover', ':disabled', 'input:enabled', ':checked', 'a:not(:visited):not(.x)']) out(q, document.querySelectorAll(q).length)`,
			"a:defined 1\n:not(:defined), a 1\na:link 1\na:not(:hover) 1\na:hover 0\n:disabled 1\ninput:enabled 1\n:checked 1\na:not(:visited):not(.x) 1"},
		{"async generators", ``, `
			class N { static async *[Symbol.asyncIterator]() { yield 'x' } async *two() { yield 1; yield await Promise.resolve(2) } }
			(async () => { let s = 0; for await (const n of new N().two()) s += n; for await (const x of N) out(s, x);
				const r = new Response('body').body; for await (const b of r) out(b.length) })()`, "3 x\n4"},
		{"super in a field", ``, `class D extends Date { #t = super.getTime(); static n = 2; get t() { return this.#t + D.n } } out(new D(5).t)`, "7"},
		{"a selector left open", `<p class=abc>`, `out(document.querySelector('[class^="ab"').className, document.querySelector('[class^="ab').className)`, "abc abc"},
		{"text as it is", `<script type=application/json id=j>{"a": "<b>&"}</script><style id=s>a>b{}</style><p id=p>a &amp; b</p>`, `
			out(JSON.parse(document.getElementById('j').innerHTML).a, document.getElementById('s').innerHTML, document.getElementById('p').innerHTML)`, "<b>& a>b{} a &amp; b"},
		{"a canvas", `<canvas id=c width=10>`, `const c = document.getElementById('c'), x = c.getContext('2d'); x.fillStyle = 'red'; x.fillRect(0, 0, 1, 1);
			out(c.getContext('webgl'), x.canvas === c, x.measureText('abc').width > 0, x.fillStyle, x.getImageData(0, 0, 2, 2).data.length)`, "true true red 16"},
		{"live lists", `<b class=k>1</b><b class=k>2</b>`, `
			const l = document.getElementsByClassName('k'); let n = 0;
			while (l.length) { l[0].className = ''; n++ }
			out(n, l.length, Array.from(document.body.childNodes).length > 2)`, "2 0 true"},
		{"attributes and styles", `<a id=l href="../up?x=1" data-some-key=7>l</a>`, `
			const l = document.getElementById('l');
			out(l.href, l.getAttribute('href'), l.pathname, l.dataset.someKey);
			l.dataset.newOne = 'n'; l.classList.add('p', 'q'); l.classList.toggle('p'); l.style.backgroundColor = 'red'; l.style.setProperty('--v', '1');
			out(l.outerHTML); out(l.style.backgroundColor, 'some-key' in l.dataset, Object.keys(l.dataset).join());
			l.style.backgroundColor = ''; out(l.getAttribute('style'), getComputedStyle(l).display, getComputedStyle(l).getPropertyValue('--v'))`,
			"https://x.org/up?x=1 ../up?x=1 /up 7\n" + `<a data-some-key="7" href="../up?x=1" id="l" data-new-one="n" class="q" style="background-color: red; --v: 1;">l</a>` + "\nred true someKey,newOne\n--v: 1; inline 1"},
		{"events", `<div id=o><button id=b onclick="out('attr', event.type)">b</button></div>`, `
			const o = document.getElementById('o'), b = document.getElementById('b');
			window.addEventListener('click', e => out('window', e.eventPhase, e.target === b, e.currentTarget === window), true);
			o.addEventListener('click', e => out('out', e.eventPhase));
			b.addEventListener('click', { handleEvent(e) { out('object', this !== window) } }, { once: true });
			b.click(); b.onclick = null; o.addEventListener('click', e => e.stopPropagation(), true); b.click();
			const e = new CustomEvent('my', { detail: 5, cancelable: true }); b.addEventListener('my', e => { out(e.detail); e.preventDefault() }); out(b.dispatchEvent(e))`,
			"window 1 true true\nattr click\nobject true\nout 3\nwindow 1 true true\n5\nfalse"},
		{"turns", ``, `
			setTimeout(() => out('timer'), 0); Promise.resolve().then(() => out('job')); queueMicrotask(() => out('micro'));
			(async () => { await null; out('async') })(); const t = setTimeout(() => out('never'), 1); clearTimeout(t);
			let n = 0; const i = setInterval(() => { if (++n == 2) { clearInterval(i); out('twice') } }, 1);
			addEventListener('load', () => out('load', document.readyState)); document.addEventListener('DOMContentLoaded', () => out('dom', document.readyState)); out(document.readyState)`,
			"loading\njob\nmicro\nasync\ndom interactive\nload complete\ntimer\ntwice"},
		{"addresses", ``, `
			const u = new URL('../a/b?x=1&y=a%20b#h', location.href);
			out(u.href, u.origin, u.searchParams.get('y')); u.searchParams.append('z', '&'); u.pathname = '/c'; out(u + '');
			out(location.pathname, location.search, location.hash, new URLSearchParams({ a: 1, b: 'c d' }).toString());
			out(URL.canParse('nothing'), new URL('http://h:80/').host, encodeURIComponent('é'))`,
			"https://x.org/a/b?x=1&y=a%20b#h https://x.org a b\nhttps://x.org/c?x=1&y=a+b&z=%26#h\n/dir/page.html ?q=1 #frag a=1&b=c+d\nfalse h %C3%A9"},
		{"watching", `<div id=w></div>`, `
			const w = document.getElementById('w');
			const m = new MutationObserver(l => out(l.map(r => r.type + (r.attributeName || r.addedNodes.length)).join()));
			m.observe(w, { childList: true, attributes: true, subtree: true });
			w.setAttribute('k', 1); w.innerHTML = '<p>x</p>'; w.firstChild.className = 'c';
			new IntersectionObserver((l, o) => { out('seen', l[0].isIntersecting); o.disconnect() }).observe(w)`,
			"attributesk,childList1,attributesclass\nseen true"},
		{"custom elements", `<my-el name=one></my-el>`, `
			class My extends HTMLElement { static get observedAttributes() { return ['name'] } constructor() { super(); this.n = 0 }
				connectedCallback() { out('in', this.getAttribute('name'), this.n) } disconnectedCallback() { out('gone') } attributeChangedCallback(k, a, b) { this.n++; out(k, a, b) } }
			customElements.define('my-el', My);
			const e = document.querySelector('my-el'); out(e instanceof My); e.setAttribute('name', 'two'); e.remove();
			const f = new My(); out(f.localName, document.createElement('my-el') instanceof My); document.body.append(f)`,
			"name  one\nin one 1\ntrue\nname one two\ngone\nmy-el true\nin  0"},
		{"templates", `<template id=t><p>in</p></template>`, `
			const t = document.getElementById('t'); out(t.childNodes.length, t.content.childNodes.length, t.innerHTML);
			document.body.append(t.content.cloneNode(true)); out(t.outerHTML, t.content.childNodes.length); out(t.content.firstChild.textContent, document.querySelectorAll('body > p').length)
			document.querySelector('body > p').remove()`,
			"0 1 <p>in</p>\n<template id=\"t\"><p>in</p></template> 1\nin 1"},
		{"storage", ``, `
			localStorage.setItem('a', 1); localStorage.b = 'two'; out(localStorage.getItem('a') + 1, localStorage.b, localStorage.length, localStorage.getItem('none'));
			delete localStorage.b; out('b' in localStorage, Object.keys(localStorage).join()); document.cookie = 'k=v'; out(document.cookie)`,
			"11 two 2 \nfalse a\nk=v"},
		{"odds", ``, `
			out(atob(btoa('bro')), new TextDecoder().decode(new TextEncoder().encode('да')), structuredClone({ a: [1, new Date(0)] }).a[1].getTime());
			out(matchMedia('(min-width: 800px)').matches, matchMedia('(min-width: 1000px) and (orientation: portrait)').matches, crypto.randomUUID().length, innerWidth);
			out((1234567.891).toLocaleString(), new Intl.NumberFormat('en', { notation: 'compact' }).format(12345), new Date(Date.UTC(2026, 11, 5)).toLocaleDateString('en', { dateStyle: 'long', timeZone: 'UTC' }));
			out(/(?<y>\d+)/u.exec('in 2026').groups.y, [3, 1, 2].toSorted().join(), Object.groupBy ? 'g' : '-', [1, 2].at(-1), 'a-b'.replaceAll('-', '+'))`,
			"bro да 0\ntrue false 36 900\n1,234,567.891 12K December 5, 2026\n2026 1,2,3 g 2 a+b"},
		{"forms", `<form><input name=a value=1><input type=checkbox name=c><select name=s><option>x<option selected>y</select><textarea name=t>words</textarea></form>`, `
			const f = document.forms[0]; out(new URLSearchParams(new FormData(f)).toString(), f.elements.s.value, f.elements.length);
			f.elements.s.value = 'x'; f.elements.c.checked = true; f.elements.a.value = 'new'; out([...new FormData(f)].join(';'));
			f.addEventListener('submit', e => { e.preventDefault(); out('sent') }); f.requestSubmit(); f.remove()`,
			"a=1&s=y&t=words y 4\na,new;c,on;s,x;t,words\nsent"},
		{"an error in one listener", ``, `
			addEventListener('my', () => { throw new Error('!') }); addEventListener('my', () => out('still'));
			window.onerror = () => out('told'); dispatchEvent(new Event('my'))`, "told\nstill"},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := run(t, here, c.html+`<pre id=out></pre><script>function out(...a) { document.getElementById('out').append(a.join(' ') + '\n') }</script><script>`+c.js+`</script>`)
			r.s.Quiet(context.Background(), time.Second)
			r.pg.Lock()
			got := strings.TrimSpace(text(r.s.elementByID("out")))
			r.pg.Unlock()
			if got != c.want {
				t.Errorf("got:\n%s\nwant:\n%s", got, c.want)
			}
			for _, l := range r.s.Console() {
				if strings.HasPrefix(l, "error") && c.name != "an error in one listener" {
					t.Error(l)
				}
			}
		})
	}
}

// What the page's scripts do with a tap, and what it does if they don't.
func TestTaps(t *testing.T) {
	r := run(t, here, `<button id=b>0</button><a id=l href="/on">on</a><a id=k href="/kept">kept</a><label id=w>c<input type=checkbox id=c></label><details><summary id=s>s</summary>in</details>
		<script>const $ = i => document.getElementById(i); let n = 0; $('b').onclick = () => { $('b').textContent = ++n; document.title = 'n' + n };
		$('k').addEventListener('click', e => { e.preventDefault(); history.pushState({ a: 1 }, '', '/state') }); $('c').onchange = () => { $('b').textContent = 'c' + $('c').checked }</script>`)
	for _, c := range []struct {
		id   string
		want web.Action
		b    string
	}{
		{"b", web.Action{Changed: true}, "1"},
		{"b", web.Action{Changed: true}, "2"},
		{"l", web.Action{URL: "https://x.org/on"}, "2"},
		{"k", web.Action{}, "2"},
		{"w", web.Action{Changed: true}, "ctrue"},
		{"c", web.Action{Changed: true}, "cfalse"},
		{"s", web.Action{Changed: true}, "cfalse"},
	} {
		r.pg.Lock()
		id := r.pg.ID(r.s.elementByID(c.id))
		r.pg.Unlock()
		a, err := r.s.Click(context.Background(), id)
		if err != nil || !reflect.DeepEqual(a, c.want) {
			t.Errorf("%s: %+v, %v; want %+v", c.id, a, err, c.want)
		}
		r.pg.Lock()
		got := text(r.s.elementByID("b"))
		r.pg.Unlock()
		if got != c.b {
			t.Errorf("after %s the button says %q, want %q", c.id, got, c.b)
		}
	}
	if got := r.heard(); got != "titled n1|titled n2|went https://x.org/state 1 true false" {
		t.Errorf("told %q", got)
	}
}

func site(t *testing.T, files map[string]string) string {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, ok := files[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		if strings.HasSuffix(r.URL.Path, ".json") {
			w.Header().Set("Content-Type", "application/json")
		}
		io.WriteString(w, b)
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

// Scripts run in a browser's order; modules with what they import, some of
// them needing each other.
func TestLoading(t *testing.T) {
	at := site(t, map[string]string{
		"/a.js": "say('a')", "/d.js": "say('defer')", "/in.js": "say('inserted')", "/late.js": "class D extends Date { #t = super.getTime(); get t() { return this.#t } } export const x = 'late' + new D(5).t",
		"/m.js":    "import { b } from './b.js'; import { c } from './c.js'; import z from 'bare'; say('module', b, c(), z, import.meta.url.endsWith('/m.js'), typeof document.currentScript)",
		"/b.js":    "import { c } from './c.js'; export const b = 'b' + typeof c",
		"/c.js":    "import { b } from './b.js'; export function c() { return 'c' + b }",
		"/bare.js": "export default 'mapped'",
		"/x.json":  `{"k": "json"}`, "/bad.js": "throw new Error('mine')", "/half.js": "import { none } from './b.js'", "/not.js": "let = (",
	})
	r := run(t, at+"/page", `<script type=importmap>{"imports": {"bare": "/bare.js"}}</script>
		<script>function say(...a) { const p = document.createElement('p'); p.textContent = a.join(' '); document.body.append(p) }</script><script src=d.js defer></script><script type=module src=m.js></script>
		<script type=module>const { x } = await import('./late.js'); say(x); const r = await fetch('/x.json'); say(r.ok, (await r.json()).k); try { await fetch('http://nowhere.invalid/') } catch (e) { say(e.name) }</script>
		<script type=module>for (const m of ['bad', 'half', 'not', 'gone']) try { await import('/' + m + '.js') } catch (e) { e.message = 'caught'; say(m, e.name, e.message) }</script>
		<body><script src=a.js></script><script nomodule>say('old')</script><script>say('inline', document.currentScript.parentNode.localName); const s = document.createElement('script'); s.src = 'in.js'; s.onload = () => say('loaded'); document.head.append(s);
		document.write('<p>written</p><scr' + 'ipt>say("and run")</scr' + 'ipt>')</script>`)
	r.s.Quiet(context.Background(), 5*time.Second)
	got := r.text()
	for _, want := range []string{"a", "inline body", "written", "and run", "inserted\nloaded", "defer\n", "module bfunction cbfunction mapped true object", "late5\n", "true json\n", "\nTypeError", "bad Error caught", "half SyntaxError caught", "not TypeError caught", "gone TypeError caught"} {
		if !strings.Contains(got, want) {
			t.Errorf("no %q in:\n%s\n%v", want, got, r.s.Console())
		}
	}
	if strings.Contains(got, "old") || strings.Index(got, "defer") < strings.Index(got, "inline") || strings.Index(got, "defer") > strings.Index(got, "module") {
		t.Errorf("the order:\n%s", got)
	}
}

// A script that doesn't end is stopped, and all of them with it; the page
// stays, and its links.
func TestEndless(t *testing.T) {
	was := turnMost
	turnMost = 300 * time.Millisecond
	defer func() { turnMost = was }()
	r := run(t, here, `<p>text <a id=l href=/on>on</a></p><script>try { for (;;); } catch (e) { } finally { }</script><script>document.body.textContent = 'gone'</script>`)
	r.check("text on")
	if got := r.heard(); !strings.HasPrefix(got, "stopped ") {
		t.Errorf("told %q", got)
	}
	r.pg.Lock()
	id := r.pg.ID(r.s.elementByID("l"))
	r.pg.Unlock()
	if a, err := r.s.Click(context.Background(), id); err != nil || a.URL != "https://x.org/on" {
		t.Errorf("the link after: %+v, %v", a, err)
	}
}

// Changes are told together, after a moment.
func TestTold(t *testing.T) {
	r := run(t, here, `<p id=p></p><script>let n = 0; const i = setInterval(() => { document.getElementById('p').textContent = ++n; if (n == 5) clearInterval(i) }, 50)</script>`)
	time.Sleep(time.Second)
	if got := strings.Count(r.heard(), "changed"); got < 1 || got > 2 {
		t.Errorf("told %d times: %q", got, r.heard())
	}
	r.check("5")
}

// Nothing a script does may take the process down.
func FuzzScript(f *testing.F) {
	f.Add("document.body.innerHTML = '<p>'; document.body.firstChild.remove()")
	f.Add("a = {}; a.a = a; structuredClone(a); JSON.stringify(a)")
	f.Add("function r() { r() } r()")
	f.Add("document.body.childNodes.length = 5; document.body.childNodes[9] = 1; new HTMLElement()")
	f.Add("Node.prototype.appendChild.call({}, 1)")
	f.Add("document.documentElement.remove(); document.title = 'x'; document.write('y')")
	f.Add("document.appendChild(document.createElement('p')); document.body.append(document)")
	f.Fuzz(func(t *testing.T, js string) {
		u, _ := url.Parse("about:blank")
		pg, err := web.Open(&web.Response{URL: u, Type: "text/html", Body: []byte("<p>x<script>" + js + "</script>")}, true)
		if err != nil {
			t.Skip()
		}
		s := New(pg, Options{Client: web.NewClient(), W: 900, H: 900})
		s.Start()
		s.Quiet(context.Background(), 60*time.Millisecond)
		s.Stop()
		done := make(chan bool)
		go func() { pg.Flow(true); pg.Markup(); close(done) }()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			b := make([]byte, 1<<20)
			t.Fatalf("the page is held for good by %q\n%s", js, b[:runtime.Stack(b, true)])
		}
	})
}

func BenchmarkPage(b *testing.B) {
	u, _ := url.Parse(here)
	for b.Loop() {
		pg, _ := web.Open(&web.Response{URL: u, Type: "text/html", Body: []byte("<p>x")}, true)
		s := New(pg, Options{Client: web.NewClient(), W: 900, H: 900})
		s.turn(s.begin)
		s.Stop()
	}
}

func (r *ran) id(of string) int {
	r.pg.Lock()
	defer r.pg.Unlock()
	return r.pg.ID(r.s.elementByID(of))
}

func (r *ran) out() string {
	r.pg.Lock()
	defer r.pg.Unlock()
	return strings.TrimSpace(text(r.s.elementByID("out")))
}

const outJS = `<pre id=out></pre><script>const $ = i => document.getElementById(i); function out(...a) { $('out').append(a.join(' ') + '\n') }</script>`

// A page that goes about by itself: each address is a step of the way back,
// and there and back it hears where it is.
func TestHistory(t *testing.T) {
	r := run(t, "https://x.org/app", `<title>t</title><a id=h href="#/users">users</a><button id=p>p</button>`+outJS+`<script>
		addEventListener('hashchange', e => out('hash', location.hash, e.oldURL)); addEventListener('popstate', e => out('pop', location.pathname, JSON.stringify(e.state)));
		$('p').onclick = () => history.pushState({ n: 1 }, '', '/app/two'); $('out').ondblclick = 0; history.replaceState({ n: 0 }, '')</script>`)
	tap := func(id string) {
		if a, err := r.s.Click(context.Background(), r.id(id)); err != nil || a.URL+a.Frag != "" {
			t.Errorf("%s: %+v, %v", id, a, err)
		}
		r.s.Quiet(context.Background(), time.Second)
	}
	tap("p")
	tap("h")
	tap("h")
	for _, n := range []int{1, 0, 2} {
		r.s.Back(n)
		r.s.Quiet(context.Background(), time.Second)
	}
	if got, want := r.heard(), "went https://x.org/app 0 false false|went https://x.org/app/two 1 true false|went https://x.org/app/two#/users 2 true true|went https://x.org/app/two#/users 2 false true|"+
		"went https://x.org/app/two 1 false false|went https://x.org/app 0 false false|went https://x.org/app/two#/users 2 false false"; strings.ReplaceAll(got, "changed|", "") != want && strings.TrimSuffix(strings.ReplaceAll(got, "changed|", ""), "|changed") != want {
		t.Errorf("told\n%s, want\n%s", got, want)
	}
	if got, want := r.out(), `pop /app/two null
hash #/users https://x.org/app/two
pop /app/two {"n":1}
hash  https://x.org/app/two#/users
pop /app {"n":0}
pop /app/two null`; got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

// Typing in a field is told as a browser tells it, and Enter sends the form,
// unless a script has it.
func TestFill(t *testing.T) {
	r := run(t, here, `<form id=f action=/s><input id=q name=q></form><form id=g><input id=w></form><select id=s><option>a<option>b</select>`+outJS+`<script>
		$('q').oninput = e => out('input', e.target.value); $('q').onchange = () => out('change'); $('q').onkeydown = e => out(e.key);
		$('g').onsubmit = e => { e.preventDefault(); out('mine', $('w').value) }; $('s').onchange = e => out('picked', e.target.value)</script>`)
	for _, c := range []struct{ id, v, url string }{{"q", "bro", "https://x.org/s?q=bro"}, {"w", "x", ""}, {"s", "b", ""}} {
		a, err := r.s.Fill(context.Background(), r.id(c.id), c.v)
		if err != nil || a.URL != c.url || !a.Changed {
			t.Errorf("%s: %+v, %v", c.id, a, err)
		}
	}
	if got, want := r.out(), "input bro\nchange\nEnter\nmine x\npicked b"; got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}
