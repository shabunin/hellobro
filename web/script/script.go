// Package script runs a page's scripts. The engine is sobek (goja, with
// modules): all Go, an interpreter, so slow, and stopped when asked. The DOM
// is the page's own tree (web.Page): the nodes themselves in dom.go, and
// what's round them (events, fetch, styles, storage) in prelude.js.
//
// A page's scripts run on one goroutine, a turn at a time, as a browser's
// do: a script, a timer, an answer that came, a tap. A turn holds the page's
// Lock, so what shows is never made of half a change.
//
// What's different from a browser is for e-ink and a small battery. What
// changes is told a moment later, together. Timers stop a while after the
// page came or was last tapped: nothing goes on blinking, and nothing eats
// the battery. And there's a limit to what a turn, and all of them, may
// take.
package script

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"log"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/grafana/sobek"
	"golang.org/x/net/html"

	"hellobro/web"
)

const (
	spendMost = 60 * time.Second // all turns', since the page came or was tapped
	awake     = 20 * time.Second // timers run this long after
	quietFor  = 300 * time.Millisecond
	restless  = 4 * time.Second
	tellAfter = 400 * time.Millisecond // a change, with what changes till then
	tellLate  = 2 * time.Second        // but not later than this
	askAtOnce = 6
	timersMax = 2000
	consoleN  = 100
	storeMost = 5 << 20
)

var turnMost = 20 * time.Second // a turn's, at most

// What's told of a page (Options.On).
const (
	Changed = "changed" // what shows may have
	Titled  = "titled"  // its title: text
	Says    = "says"    // an alert: text
	Stopped = "stopped" // its scripts were, why: text
)

// Options are what a page's scripts are given.
type Options struct {
	Client *web.Client
	W, H   int // the window, as CSS has it
	Stores *Stores
	On     func(kind, text string) // not to wait in
	Act    func(web.Action)        // it wants to go somewhere, or send a form, by itself

	// Went says its address is another, the page the same: the way back's
	// nth. New: it was put there, after the one before; jump: it's a place in
	// the page, to go to. Back goes the same way.
	Went func(addr string, n int, new, jump bool)
}

// Stores are the sites' localStorage, kept while the browser runs.
type Stores struct {
	mu sync.Mutex
	m  map[string]*store
}

type store struct {
	mu   sync.Mutex
	m    map[string]string
	keys []string // in order
	size int
}

func (t *store) drop(k string) {
	if v, ok := t.m[k]; ok {
		t.size -= len(k) + len(v)
		delete(t.m, k)
		t.keys = slices.DeleteFunc(t.keys, func(o string) bool { return o == k })
	}
}

func (s *Stores) of(u *url.URL) *store {
	if s == nil {
		return &store{m: map[string]string{}}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	k := web.Origin(u)
	if k == "null" {
		k = u.String()
	}
	if s.m == nil {
		s.m = map[string]*store{}
	}
	if s.m[k] == nil {
		s.m[k] = &store{m: map[string]string{}}
	}
	return s.m[k]
}

// Scripts are a page's.
type Scripts struct {
	pg     *web.Page
	from0  *url.URL // where it was got
	o      Options
	ctx    context.Context
	cancel func()
	slots  chan struct{}

	mu      sync.Mutex
	queue   []func()
	wake    chan struct{}
	asleep  time.Time // timers don't run after this,
	asking  int       // answers on their way
	loaded  bool
	dead    bool
	since0  time.Time // it was loaded
	changed time.Time // when the tree did last
	lines   []string  // what the console said

	// The loop's own.
	vm      *sobek.Runtime
	js      hooks
	objs    map[*html.Node]*sobek.Object
	nodes   map[*sobek.Object]*html.Node
	protos  map[string]*sobek.Object
	lists   map[*html.Node]*sobek.Object
	inside  map[*html.Node]*html.Node // a <template>'s content
	docs    map[*html.Node]bool       // documents besides the page's (DOMParser)
	begun   map[*html.Node]bool       // scripts that ran, or aren't to
	byID    map[string]*html.Node
	timers  []*timer
	lost    []*sobek.Promise // rejected this turn
	lastT   int
	spent   time.Duration
	ran     time.Duration // in all, till it was loaded,
	longest time.Duration // and the longest turn
	told    int           // the page's changes
	since   time.Time     // what's changed and not told yet
	tell    *time.Timer
	title   string
	watch   int // MutationObservers
	mods    map[string]*module
	urls    map[any]*url.URL // the modules', by record
	maps    map[string]string
	here    *html.Node  // the script that's running
	act     *web.Action // the tap's that's being heard
	store   *store
}

// hooks are the prelude's, for Go to call.
type hooks struct {
	proto, fire, click, fill, record, connected, attr, hash, travel sobek.Callable
}

//go:embed prelude.js
var preludeJS string

var prelude = sync.OnceValues(func() (*sobek.Program, error) {
	return sobek.Compile("prelude.js", preludeJS, true)
})

// New makes ready to run pg's scripts; Start runs them.
func New(pg *web.Page, o Options) *Scripts {
	ctx, cancel := context.WithCancel(context.Background())
	if o.On == nil {
		o.On = func(string, string) {}
	}
	if o.Went == nil {
		o.Went = func(string, int, bool, bool) {}
	}
	if o.Act == nil {
		o.Act = func(web.Action) {}
	}
	s := &Scripts{
		pg: pg, from0: pg.URL, o: o, ctx: ctx, cancel: cancel, slots: make(chan struct{}, askAtOnce), wake: make(chan struct{}, 1),
		objs: map[*html.Node]*sobek.Object{}, nodes: map[*sobek.Object]*html.Node{}, protos: map[string]*sobek.Object{},
		lists: map[*html.Node]*sobek.Object{}, inside: map[*html.Node]*html.Node{}, docs: map[*html.Node]bool{}, begun: map[*html.Node]bool{},
		byID: map[string]*html.Node{}, mods: map[string]*module{}, urls: map[any]*url.URL{}, maps: map[string]string{},
		store: o.Stores.of(pg.URL), told: pg.Changes(), title: pg.Title(),
	}
	s.asleep = time.Now().Add(awake)
	return s
}

// Start runs the page's scripts, aside.
func (s *Scripts) Start() {
	go s.loop()
}

// Stop ends them; nothing's told after.
func (s *Scripts) Stop() { s.end("") }

func (s *Scripts) end(why string) {
	s.mu.Lock()
	was := s.dead
	s.dead, s.queue = true, nil
	vm := s.vm
	s.mu.Unlock()
	s.cancel()
	if vm != nil {
		vm.Interrupt(errStopped)
	}
	if !was && why != "" {
		s.o.On(Stopped, why)
	}
}

var (
	errStopped = errors.New("stopped")
	errLong    = errors.New("it took too long")
)

// TooMuch stops them, as the page takes more memory than there is.
func (s *Scripts) TooMuch() { s.end("this page's scripts took too much memory: stopped") }

// add queues a turn.
func (s *Scripts) add(f func()) {
	s.mu.Lock()
	if !s.dead {
		s.queue = append(s.queue, f)
	}
	s.mu.Unlock()
	s.poke()
}

func (s *Scripts) poke() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// Live says if they run still.
func (s *Scripts) Live() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return !s.dead
}

// Console is what the page's scripts said, and what went wrong in them.
func (s *Scripts) Console() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.lines...)
}

var loud = os.Getenv("HELLOBRO_WEB_CONSOLE") != ""

func (s *Scripts) say(kind, line string) {
	if len(line) > 2000 {
		line = line[:2000] + "…"
	}
	if loud { // else it isn't in the log: that's copied about
		log.Printf("console: %s: %s", kind, line)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.lines) >= consoleN {
		s.lines = s.lines[1:]
	}
	s.lines = append(s.lines, kind+": "+line)
}

// Quiet waits till the page is loaded and nothing more is coming or
// changing it, most at the longest; and not so long after it's loaded, as
// some never stop.
func (s *Scripts) Quiet(ctx context.Context, most time.Duration) {
	end := time.Now().Add(most)
	for time.Now().Before(end) {
		s.mu.Lock()
		still := s.dead || s.loaded && s.asking == 0 && len(s.queue) == 0 && time.Since(s.changed) > quietFor ||
			s.loaded && time.Since(s.since0) > restless
		s.mu.Unlock()
		if still {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(50 * time.Millisecond):
		}
	}
}

// Click taps the element numbered id: the scripts hear of it first, and if
// they don't stop it, the page does with it what it would anyway.
func (s *Scripts) Click(ctx context.Context, id int) (web.Action, error) {
	return s.tap(ctx, func() web.Action { return s.pg.Click(id) }, func(n *html.Node) web.Action {
		if n == nil || s.clicked(n) {
			return web.Action{}
		}
		return s.within(s.pg.Default(n))
	}, id)
}

// Back takes the page to the nth of its addresses, behind or ahead.
func (s *Scripts) Back(n int) {
	s.wakeUp()
	s.add(func() { s.call(s.js.travel, s.vm.ToValue(n)) })
}

// Rest stops the timers till the page is tapped: nobody's looking.
func (s *Scripts) Rest() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.asleep = time.Now()
}

func (s *Scripts) wakeUp() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.asleep = time.Now().Add(awake)
}

// Fill types v in the field numbered id, and Enter.
func (s *Scripts) Fill(ctx context.Context, id int, v string) (web.Action, error) {
	return s.tap(ctx, func() web.Action { return s.pg.Fill(id, v) }, func(n *html.Node) web.Action {
		if n == nil {
			return web.Action{}
		}
		if n.Data == "select" || n.Data == "textarea" {
			s.pg.SetValue(n, v)
		}
		s.call(s.js.fill, s.wrap(n), s.vm.ToValue(v), s.vm.ToValue(s.pg.Alone(n) != nil))
		return web.Action{}
	}, id)
}

// tap runs do, for the element numbered id, in a turn of its own, or plain
// if the scripts are no more. What they do of it where they'd go somewhere is
// what it comes to.
func (s *Scripts) tap(ctx context.Context, plain func() web.Action, do func(*html.Node) web.Action, id int) (web.Action, error) {
	done := make(chan web.Action, 1)
	s.mu.Lock()
	dead := s.dead
	s.mu.Unlock()
	if dead {
		return plain(), nil
	}
	s.wakeUp()
	s.add(func() {
		s.spent = 0
		var theirs web.Action
		was := s.pg.Changes()
		s.act = &theirs
		act := do(s.pg.Node(id))
		s.act = nil
		if theirs != (web.Action{}) {
			act = theirs
		}
		act.Changed = s.pg.Changes() != was
		if act.Changed { // told by this
			s.told = s.pg.Changes()
		}
		done <- act
	})
	select {
	case a := <-done:
		return a, nil
	case <-s.ctx.Done():
		return web.Action{}, nil
	case <-ctx.Done():
		return web.Action{}, ctx.Err()
	}
}

// goes is where a script would go.
func (s *Scripts) goes(a web.Action) {
	if a == (web.Action{}) {
		return
	}
	if s.act != nil {
		*s.act = a
	} else {
		s.o.Act(a)
	}
}

// clicked gives the scripts a click on n: true if they took it.
func (s *Scripts) clicked(n *html.Node) bool {
	if n.Type == html.TextNode {
		n = n.Parent
	}
	v, err := s.js.click(sobek.Undefined(), s.wrap(n))
	return s.check(err) && v.ToBoolean()
}

// --- the loop ---

func (s *Scripts) loop() {
	defer func() {
		if r := recover(); r != nil {
			log.Printf("web: scripts: %v", r)
			s.end("something went wrong with this page's scripts")
		}
		s.mu.Lock() // they're done: the memory's to go, the page stays
		defer s.mu.Unlock()
		s.vm, s.js, s.timers = nil, hooks{}, nil
		s.objs, s.nodes, s.protos, s.lists, s.inside, s.docs, s.mods, s.urls = nil, nil, nil, nil, nil, nil, nil, nil
	}()
	s.turn(s.begin)
	s.loadAll()
	for {
		f, wait := s.next()
		if f != nil {
			s.turn(f)
			continue
		}
		if wait == 0 {
			return
		}
		t := time.NewTimer(wait)
		select {
		case <-s.wake:
		case <-t.C:
		case <-s.ctx.Done():
			t.Stop()
			return
		}
		t.Stop()
	}
}

// next is the next turn, or how long to wait for one; neither: the end.
func (s *Scripts) next() (func(), time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.dead {
		return nil, 0
	}
	if len(s.queue) > 0 {
		f := s.queue[0]
		s.queue = s.queue[1:]
		return f, 0
	}
	now := time.Now()
	if len(s.timers) == 0 || now.After(s.asleep) {
		return nil, time.Hour
	}
	t := s.timers[0]
	for _, o := range s.timers[1:] {
		if o.at.Before(t.at) {
			t = o
		}
	}
	if w := t.at.Sub(now); w > 0 {
		return nil, min(w, s.asleep.Sub(now)+time.Millisecond)
	}
	return func() { s.ring(t) }, 0
}

// turn runs f as one, and sees what came of it.
func (s *Scripts) turn(f func()) {
	s.mu.Lock()
	if s.dead {
		s.mu.Unlock()
		return
	}
	s.mu.Unlock()
	at := time.Now()
	guard := time.AfterFunc(turnMost, func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.vm != nil {
			s.vm.Interrupt(errLong)
		}
	})
	s.pg.Lock()
	func() {
		defer s.pg.Unlock()
		f()
		for _, p := range s.lost { // and nobody caught it
			s.settle(p)
		}
		s.lost = nil
	}()
	guard.Stop()
	took := time.Since(at)
	s.spent += took
	s.ran, s.longest = s.ran+took, max(s.longest, took)
	if s.spent > spendMost {
		s.end("this page's scripts took too long: stopped")
		return
	}
	s.after()
}

// after tells what a turn changed.
func (s *Scripts) after() {
	if n := s.pg.Changes(); n != s.told {
		s.mu.Lock()
		s.changed = time.Now()
		s.mu.Unlock()
		if s.tell == nil {
			s.since = time.Now()
			s.tell = time.AfterFunc(tellAfter, func() { s.add(s.tellNow) })
		} else if time.Since(s.since) < tellLate {
			s.tell.Reset(tellAfter)
		}
	}
	if t := s.pg.Title(); t != s.title {
		s.title = t
		s.o.On(Titled, t)
	}
}

func (s *Scripts) tellNow() {
	s.tell = nil
	if n := s.pg.Changes(); n != s.told {
		s.told = n
		s.o.On(Changed, "")
	}
}

// check says if err is none; what it is goes to the console, and the end of
// them all if they were stopped.
func (s *Scripts) check(err error) bool {
	if err == nil {
		return true
	}
	var stop *sobek.InterruptedError
	if errors.As(err, &stop) {
		if stop.Value() == any(errLong) {
			s.end("a script of this page took too long: stopped")
		}
		return false
	}
	s.say("error", plain(err))
	return false
}

func plain(err error) string {
	var e *sobek.Exception
	if errors.As(err, &e) {
		return e.String()
	}
	return err.Error()
}

// call calls one of the prelude's, or a script's own.
func (s *Scripts) call(f sobek.Callable, args ...sobek.Value) {
	_, err := f(sobek.Undefined(), args...)
	s.check(err)
}

// --- the page's scripts, as it loads ---

type pageScript struct {
	n      *html.Node
	src    *url.URL
	module bool
	ready  chan struct{}
	body   string
	prog   *sobek.Program
	err    error
}

// begin sets the engine up.
func (s *Scripts) begin() {
	vm := sobek.New()
	vm.SetMaxCallStackSize(4000)
	vm.SetTimeSource(time.Now)
	vm.SetPromiseRejectionTracker(func(p *sobek.Promise, op sobek.PromiseRejectionOperation) {
		if op == sobek.PromiseRejectionReject {
			s.lost = append(s.lost, p)
		} else {
			s.lost = slices.DeleteFunc(s.lost, func(o *sobek.Promise) bool { return o == p })
		}
	})
	s.mu.Lock()
	s.vm = vm
	s.mu.Unlock()
	s.hostModules()
	s.apart(s.pg.Doc())
	p, err := prelude()
	if err != nil {
		log.Printf("web: the prelude: %v", err)
		s.end("scripts can't run (see the log)")
		return
	}
	v, err := vm.RunProgram(p)
	if err == nil {
		f, _ := sobek.AssertFunction(v)
		_, err = f(sobek.Undefined(), s.natives(), vm.GlobalObject())
	}
	if err != nil {
		log.Printf("web: the prelude: %v", plain(err))
		s.end("scripts can't run (see the log)")
	}
}

// loadAll runs the scripts the page came with, in a browser's order.
func (s *Scripts) loadAll() {
	var now, later, async []*pageScript
	s.pg.Lock()
	for n := range s.pg.Doc().Descendants() {
		if n.Type != html.ElementNode || n.Data != "script" {
			continue
		}
		p := s.script(n)
		if p == nil {
			continue
		}
		s.begun[n] = true
		_, isAsync := attr(n, "async")
		_, isDefer := attr(n, "defer")
		switch {
		case isAsync && (p.src != nil || p.module):
			async = append(async, p)
		case p.module || isDefer && p.src != nil:
			later = append(later, p)
		default:
			now = append(now, p)
		}
	}
	s.pg.Unlock()
	all := append(append(append([]*pageScript(nil), now...), later...), async...)
	for _, p := range all {
		s.get(p)
	}
	for _, p := range now {
		s.wait(p)
		s.turn(func() { s.runScript(p) })
	}
	s.turn(func() { s.state("interactive") })
	for _, p := range later {
		s.wait(p)
		s.turn(func() { s.runScript(p) })
	}
	s.turn(func() { s.fire(s.pg.Doc(), "DOMContentLoaded") })
	for _, p := range async {
		s.wait(p)
		s.turn(func() { s.runScript(p) })
	}
	s.turn(func() {
		s.state("complete")
		s.fireWindow("load")
		s.fireWindow("pageshow")
	})
	log.Printf("web: %d scripts ran for %v, %v at the longest", len(all), s.ran.Round(time.Millisecond), s.longest.Round(time.Millisecond))
	s.mu.Lock()
	s.loaded = true
	s.since0 = time.Now()
	s.changed = time.Now()
	s.mu.Unlock()
}

// script is what <script> n is to run; nil if it isn't one of ours.
func (s *Scripts) script(n *html.Node) *pageScript {
	p := &pageScript{n: n, ready: make(chan struct{})}
	t, _ := attr(n, "type")
	switch t, _, _ := strings.Cut(strings.ToLower(strings.TrimSpace(t)), ";"); t {
	case "", "text/javascript", "application/javascript", "application/x-javascript", "text/ecmascript", "application/ecmascript", "text/jscript":
	case "module":
		p.module = true
	case "importmap":
		s.importMap(text(n))
		return nil
	default:
		return nil
	}
	if _, old := attr(n, "nomodule"); old && !p.module {
		return nil
	}
	if src, ok := attr(n, "src"); ok {
		u, err := s.pg.Base().Parse(strings.TrimSpace(src))
		if err != nil || src == "" {
			return nil
		}
		p.src = u
	} else if p.body = text(n); strings.TrimSpace(p.body) == "" {
		return nil
	}
	return p
}

// get gets a script's code, and what its modules import, aside.
func (s *Scripts) get(p *pageScript) {
	s.await(1)
	go func() {
		defer s.await(-1)
		defer close(p.ready)
		switch {
		case p.module && p.src != nil:
			p.err = s.loadModule(p.src)
		case p.module:
			p.err = s.inlineModule(p)
		default:
			name := s.from0.String()
			if p.src != nil {
				name = p.src.String()
				p.body, p.err = s.code(p.src)
			}
			if p.err == nil {
				p.compile(name)
			}
		}
	}()
}

func (p *pageScript) compile(name string) {
	defer func() {
		if r := recover(); r != nil {
			p.err = fmt.Errorf("%s: %v", name, r)
		}
	}()
	p.prog, p.err = compile(name, p.body)
	p.body = ""
}

func (s *Scripts) wait(p *pageScript) {
	select {
	case <-p.ready:
	case <-s.ctx.Done():
	}
}

func (s *Scripts) await(d int) {
	s.mu.Lock()
	s.asking += d
	s.mu.Unlock()
}

// code is the script at u, any site's.
func (s *Scripts) code(u *url.URL) (string, error) {
	if u.Scheme == "file" { // a page of the Kobo's own, and what it came with
		if !s.pg.Files() {
			return "", errors.New("a web page can't have the Kobo's files")
		}
		r, err := s.o.Client.Part(s.ctx, u, s.from0.String())
		if err != nil {
			return "", err
		}
		return string(r.Body), nil
	}
	a, err := s.ask(web.Ask{URL: u, Cookies: "include"})
	if err != nil {
		return "", err
	}
	if a.Status >= 400 {
		return "", fmt.Errorf("%s: %s", u, a.Says)
	}
	return strings.TrimPrefix(string(a.Body), "\ufeff"), nil
}

// ask asks the web for q, a few at a time.
func (s *Scripts) ask(q web.Ask) (*web.Answer, error) {
	q.From = s.from0
	select {
	case s.slots <- struct{}{}:
		defer func() { <-s.slots }()
	case <-s.ctx.Done():
		return nil, s.ctx.Err()
	}
	ctx, cancel := context.WithTimeout(s.ctx, 40*time.Second)
	defer cancel()
	return s.o.Client.Ask(ctx, q)
}

// runScript runs p, which is here.
func (s *Scripts) runScript(p *pageScript) {
	if p.err != nil {
		s.say("error", p.err.Error())
		if p.src != nil {
			s.fire(p.n, "error")
		}
		return
	}
	was := s.here
	s.here = p.n
	if p.module {
		s.here = nil
		s.runModule(p)
	} else {
		if p.prog == nil {
			p.compile(s.from0.String())
		}
		if p.err != nil {
			s.say("error", plain(p.err))
		} else {
			_, err := s.vm.RunProgram(p.prog)
			s.check(err)
		}
	}
	s.here = was
	if p.src != nil {
		s.fire(p.n, "load")
	}
}

// insertedScript runs a <script> that scripts put in the page: at once if
// it's here, when it comes if it isn't.
func (s *Scripts) insertedScript(n *html.Node) {
	if s.begun[n] {
		return
	}
	p := s.script(n)
	if p == nil {
		return
	}
	s.begun[n] = true
	if p.src == nil && !p.module {
		s.runScript(p)
		return
	}
	s.get(p)
	go func() {
		s.wait(p)
		s.add(func() { s.runScript(p) })
	}()
}

func (s *Scripts) state(st string) {
	s.vm.Set("__ready", st)
	s.fire(s.pg.Doc(), "readystatechange")
}

// fire has an event happen to n; fireWindow to the window.
func (s *Scripts) fire(n *html.Node, what string) {
	s.call(s.js.fire, s.wrap(n), s.vm.ToValue(what))
}

func (s *Scripts) fireWindow(what string) {
	s.call(s.js.fire, s.vm.GlobalObject(), s.vm.ToValue(what))
}

// --- timers ---

type timer struct {
	id    int
	at    time.Time
	every time.Duration
	f     sobek.Callable
	args  []sobek.Value
}

func (s *Scripts) setTimer(f sobek.Callable, ms float64, again bool, args []sobek.Value) int {
	if len(s.timers) >= timersMax {
		return 0
	}
	d := time.Duration(max(0, min(ms, 1e9)) * float64(time.Millisecond))
	s.lastT++
	t := &timer{id: s.lastT, at: time.Now().Add(d), f: f, args: args}
	if again {
		t.every = max(d, 50*time.Millisecond)
	}
	s.timers = append(s.timers, t)
	return t.id
}

func (s *Scripts) clearTimer(id int) {
	for i, t := range s.timers {
		if t.id == id {
			s.timers = append(s.timers[:i:i], s.timers[i+1:]...)
			return
		}
	}
}

func (s *Scripts) ring(t *timer) {
	if t.every > 0 {
		t.at = time.Now().Add(t.every)
	} else {
		s.clearTimer(t.id)
	}
	_, err := t.f(sobek.Undefined(), t.args...)
	s.check(err)
}
