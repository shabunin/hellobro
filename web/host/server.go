package host

import (
	"cmp"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"log"
	"net/url"
	"runtime/debug"
	"runtime/metrics"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"hellobro/web"
	"hellobro/web/look"
	"hellobro/web/script"
)

const (
	memSoft  = 320 << 20 // the collector works harder from here,
	memStop  = 420 << 20 // what's being done is stopped here,
	memMost  = 520 << 20 // and here it's the end: the Kobo has 868 MB for all of it
	tilesMax = 4         // windowfuls kept

	scriptWait = 8 * time.Second // for the scripts of a page with nothing in it yet, or before it's laid out as its site has it
	fewWords   = 25
)

// Server has the pages. Its methods are net/rpc's calls.
type Server struct {
	mu     sync.Mutex
	client *web.Client
	stores *script.Stores
	pages  map[int]*page
	calls  map[int64]func() // those going on, to stop
	early  map[int64]bool   // stopped before they began

	events chan Event
	ended  chan struct{}
}

func newServer() *Server {
	return &Server{client: web.NewClient(), stores: &script.Stores{}, pages: map[int]*page{}, calls: map[int64]func(){}, early: map[int64]bool{}, events: make(chan Event, 256), ended: make(chan struct{})}
}

// page is a page that's open.
type page struct {
	id    int
	pg    *web.Page
	parts *parts
	js    *script.Scripts // nil: none run
	first atomic.Bool     // its scripts were waited for

	mu    sync.Mutex // the look's: one thing at a time
	look  *look.Look
	of    lookOf
	made  [32]byte // the look's, of this markup
	tiles []*View

	pre struct { // the next windowful, drawn before it's asked for
		sync.Mutex
		y      int
		cancel func()
	}
}

type lookOf struct {
	w, h, changes, pics int
	zoom                float64
}

// begin is the context of call n, till done.
func (s *Server) begin(n int64) (ctx context.Context, done func()) {
	ctx, cancel := context.WithCancel(context.Background())
	s.mu.Lock()
	defer s.mu.Unlock()
	select {
	case <-s.ended:
		cancel()
	default:
	}
	if s.early[n] {
		delete(s.early, n)
		cancel()
	}
	s.calls[n] = cancel
	return ctx, func() {
		s.mu.Lock()
		delete(s.calls, n)
		s.mu.Unlock()
		cancel()
	}
}

// end stops all that's going on: nobody's there to hear of it.
func (s *Server) end() {
	close(s.ended)
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, stop := range s.calls {
		stop()
	}
	for _, p := range s.pages {
		p.parts.stop()
		p.stopScripts()
	}
}

func (p *page) stopScripts() {
	if p.js != nil {
		p.js.Stop()
	}
}

// Stop stops call n.
func (s *Server) Stop(n int64, _ *int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if c := s.calls[n]; c != nil {
		c()
	} else if len(s.early) < 1000 { // it's done, or not begun yet
		s.early[n] = true
	}
	return nil
}

func (s *Server) page(id int) (*page, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if p := s.pages[id]; p != nil {
		return p, nil
	}
	return nil, errors.New("that page isn't open any more")
}

// say queues an event: one like the last of its page's, not heard yet, is
// that one.
func (s *Server) say(e Event) {
	select {
	case s.events <- e:
	default: // nobody hears: the window's gone, or a script says too much
	}
}

// Next waits for events.
func (s *Server) Next(_ int, evs *[]Event) error {
	add := func(e Event) {
		for i, o := range *evs {
			if o.Page == e.Page && o.Kind == e.Kind && e.Kind != Says && e.Kind != Went && e.Kind != Go {
				(*evs)[i] = e
				return
			}
		}
		*evs = append(*evs, e)
	}
	select {
	case e := <-s.events:
		add(e)
	case <-s.ended:
		return errors.New("the end")
	}
	for {
		select {
		case e := <-s.events:
			add(e)
		default:
			return nil
		}
	}
}

// safe runs f, a page's work: what it trips over is an error.
func safe(f func() error) (err error) {
	defer func() {
		if r := recover(); r != nil {
			log.Printf("web: %v\n%s", r, debug.Stack())
			err = fmt.Errorf("something's wrong with the page (%s)", strings.SplitN(fmt.Sprint(r), "\n", 2)[0])
		}
	}()
	return f()
}

// Open gets a page.
func (s *Server) Open(a *OpenArgs, o *Opened) error {
	ctx, done := s.begin(a.N)
	defer done()
	s.mu.Lock()
	client, stores := s.client, s.stores
	s.mu.Unlock()
	u, err := url.Parse(a.Addr)
	if err != nil {
		return err
	}
	var pg *web.Page
	err = safe(func() error {
		if a.HTML != "" {
			o.Size = len(a.HTML)
			pg, err = web.Parse(u, strings.NewReader(a.HTML))
			return err
		}
		t := time.Now()
		var r *web.Response
		if a.Post != nil {
			r, err = client.Send(ctx, u, a.From, a.Post)
		} else {
			r, err = client.Get(ctx, u, a.From)
		}
		if err != nil {
			return err
		}
		o.Size = len(r.Body)
		log.Printf("web: %d KB in %v", len(r.Body)>>10, time.Since(t).Round(time.Millisecond)) // not whose: the log's copied about
		if r.URL.Fragment == "" {                                                              // sent on: the place asked for holds
			r.URL.Fragment = u.Fragment
		}
		runs := slices.Contains(a.Scripts, "*") || slices.Contains(a.Scripts, web.Site(r.URL))
		if pg, err = web.Open(r, runs); err == nil {
			o.Scripts = pg.Scripts()
			o.Runs = runs && o.Scripts > 0
		}
		return err
	})
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	o.Addr, o.Title, o.Refresh = pg.URL.String(), pg.Title(), pg.Refresh()
	p := &page{id: a.ID, pg: pg}
	p.parts = newParts(client, pg, func() { s.say(Event{Page: a.ID, Kind: More}) })
	if o.Runs {
		p.js = script.New(pg, script.Options{
			Client: client, Stores: stores, W: cmp.Or(a.W, 900), H: cmp.Or(a.H, 1200),
			On: func(kind, text string) {
				if kind == script.Stopped {
					kind = Scripts
				}
				s.say(Event{Page: a.ID, Kind: kind, Text: text})
			},
			Act: func(act web.Action) { s.say(Event{Page: a.ID, Kind: Go, Act: &act}) },
			Went: func(addr string, n int, new, jump bool) {
				s.say(Event{Page: a.ID, Kind: Went, Text: addr, N: n, New: new, Jump: jump})
			},
		})
	}
	s.mu.Lock()
	old := s.pages[a.ID]
	s.pages[a.ID] = p
	s.mu.Unlock()
	if old != nil {
		old.shut()
	}
	if p.js != nil {
		p.js.Start()
	}
	return nil
}

// settle waits for the scripts of a page that's shown the first time.
func (p *page) settle(ctx context.Context) {
	if p.js != nil && p.first.CompareAndSwap(false, true) {
		t := time.Now()
		p.js.Quiet(ctx, scriptWait)
		log.Printf("web: %v for its scripts", time.Since(t).Round(time.Millisecond))
	}
}

func (s *Server) Flow(a *FlowArgs, f *web.Flow) error {
	p, err := s.page(a.ID)
	if err != nil {
		return err
	}
	ctx, done := s.begin(a.N)
	defer done()
	return safe(func() error {
		g := p.pg.Flow(a.Whole)
		if p.js != nil && g.Words() < fewWords && !p.first.Load() { // else what there is, at once
			p.settle(ctx)
			g = p.pg.Flow(a.Whole)
		}
		*f = *g
		return nil
	})
}

func (s *Server) Click(a *ClickArgs, act *web.Action) error {
	p, err := s.page(a.ID)
	if err != nil {
		return err
	}
	ctx, done := s.begin(a.N)
	defer done()
	return safe(func() (err error) {
		if p.js != nil {
			*act, err = p.js.Click(ctx, a.Node)
			return err
		}
		*act = p.pg.Click(a.Node)
		return nil
	})
}

func (s *Server) Fill(a *FillArgs, act *web.Action) error {
	p, err := s.page(a.ID)
	if err != nil {
		return err
	}
	ctx, done := s.begin(a.N)
	defer done()
	return safe(func() (err error) {
		if p.js != nil {
			*act, err = p.js.Fill(ctx, a.Node, a.Text)
			return err
		}
		*act = p.pg.Fill(a.Node, a.Text)
		return nil
	})
}

func (s *Server) Back(a *BackArgs, _ *int) error {
	if p, err := s.page(a.ID); err == nil && p.js != nil {
		p.js.Back(a.To)
	}
	return nil
}

func (s *Server) Console(a *PageArgs, lines *[]string) error {
	p, err := s.page(a.ID)
	if err == nil && p.js != nil {
		*lines = p.js.Console()
	}
	return err
}

func (s *Server) Picture(a *PictureArgs, g *Gray) error {
	ctx, done := s.begin(a.N)
	defer done()
	p, err := s.page(a.ID)
	if err != nil {
		return err
	}
	return safe(func() error {
		b, err := p.parts.get(ctx, a.Src)
		if err != nil {
			return err
		}
		p.parts.drop(a.Src) // the window keeps the picture
		m, size, err := decodeGray(b)
		if err != nil {
			return err
		}
		*g = Gray{m.Rect.Dx(), m.Rect.Dy(), m.Pix, size}
		return nil
	})
}

// Look lays a page out as its site means it, if it isn't yet, and shows the
// windowful asked for.
func (s *Server) Look(a *LookArgs, v *View) error {
	ctx, done := s.begin(a.N)
	defer done()
	p, err := s.page(a.ID)
	if err != nil {
		return err
	}
	p.stopPre(-1)
	p.mu.Lock()
	defer p.mu.Unlock()
	return safe(func() error {
		if err := p.lay(ctx, a); err != nil {
			return err
		}
		y, nodes := a.Y, a.Nodes
		if a.Part > 0 {
			y = int(a.Part * float64(p.look.Height()))
		}
		if a.Frag != "" {
			if n := p.anchor(a.Frag); n > 0 {
				nodes = []int{n}
			}
		}
		for _, n := range nodes {
			if at, ok := p.look.Where(n); ok {
				if y = at; y > 0 {
					y = max(0, y-p.look.Bar(y)-int(6*a.Zoom))
				}
				break
			}
		}
		return p.show(ctx, y, v)
	})
}

func (p *page) anchor(frag string) int {
	p.pg.Lock()
	defer p.pg.Unlock()
	return p.pg.Anchor(frag)
}

// lay makes the look, if it isn't what's wanted already.
func (p *page) lay(ctx context.Context, a *LookArgs) error {
	p.settle(ctx)
	of := lookOf{a.W, a.H, p.pg.Changes(), p.parts.came(), a.Zoom}
	if p.look != nil && p.of == of {
		return nil
	}
	markup := p.pg.Markup()
	made := sha256.Sum256(markup)
	if was := p.of; p.look != nil && made == p.made { // a script changed nothing that shows
		if was.changes = of.changes; was == of {
			p.of = of
			return nil
		}
	}
	p.look, p.tiles = nil, nil // the old one's memory first
	t := time.Now()
	p.parts.start(ctx)
	waited := time.Since(t)
	l, err := look.New(ctx, markup, look.Options{
		W: a.W, H: a.H, Zoom: a.Zoom, Base: p.pg.Base().String(), Script: p.pg.Scripting,
		Bytes:   p.parts.bytes,
		Picture: func(addr string) (look.Picture, bool) { return p.parts.picture(addr, a.W) },
	})
	if ctx.Err() != nil { // half of it is missing
		return ctx.Err()
	}
	if err != nil {
		return err
	}
	of.pics = p.parts.came()
	p.look, p.of, p.made = l, of, made
	log.Printf("web: as its site has it: %v, and %v waiting for its parts; %d px high", (time.Since(t) - waited).Round(time.Millisecond), waited.Round(time.Millisecond), l.Height())
	return nil
}

func (s *Server) Draw(a *DrawArgs, v *View) error {
	ctx, done := s.begin(a.N)
	defer done()
	p, err := s.page(a.ID)
	if err != nil {
		return err
	}
	p.stopPre(a.Y)
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.look == nil {
		return errors.New("the page isn't laid out")
	}
	return safe(func() error { return p.show(ctx, a.Y, v) })
}

func (s *Server) Find(a *FindArgs, v *View) error {
	ctx, done := s.begin(a.N)
	defer done()
	p, err := s.page(a.ID)
	if err != nil {
		return err
	}
	p.stopPre(-1)
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.look == nil {
		return errors.New("the page isn't laid out")
	}
	return safe(func() error {
		y, ok := p.look.Find(a.Y, a.Words)
		if !ok {
			return nil
		}
		if err := p.show(ctx, y, v); err != nil {
			return err
		}
		v.Found = true
		return nil
	})
}

func (s *Server) Hit(a *HitArgs, node *int) error {
	p, err := s.page(a.ID)
	if err != nil {
		return err
	}
	p.stopPre(-1)
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.look == nil {
		return nil
	}
	return safe(func() error { *node = p.look.Hit(a.Y, a.P); return nil })
}

// show is the windowful from y on, drawn or kept; the next is drawn then,
// as it's what will be asked for.
func (p *page) show(ctx context.Context, y int, v *View) error {
	t, err := p.tile(ctx, y)
	if err != nil {
		return err
	}
	*v = *t
	if t.Next != t.Y {
		ctx, cancel := context.WithCancel(p.parts.ctx)
		p.pre.Lock()
		p.pre.y, p.pre.cancel = t.Next, cancel
		p.pre.Unlock()
		go func() {
			defer cancel()
			p.mu.Lock()
			defer p.mu.Unlock()
			if p.look != nil && ctx.Err() == nil {
				safe(func() error { _, err := p.tile(ctx, t.Next); return err })
			}
		}()
	}
	return nil
}

// stopPre stops drawing ahead, unless it's the windowful at y.
func (p *page) stopPre(y int) {
	p.pre.Lock()
	defer p.pre.Unlock()
	if p.pre.cancel != nil && p.pre.y != y {
		p.pre.cancel()
		p.pre.cancel = nil
	}
}

func (p *page) tile(ctx context.Context, y int) (*View, error) {
	y = max(0, min(y, p.look.Height()-p.of.h))
	for i, t := range p.tiles {
		if t.Y == y {
			p.tiles = append(append(p.tiles[:i:i], p.tiles[i+1:]...), t)
			return t, nil
		}
	}
	at := time.Now()
	p.parts.wait(drawWait)
	g, err := p.look.Draw(ctx, y)
	if err != nil {
		return nil, err
	}
	drawn := time.Since(at)
	t := &View{Gray: Gray{W: g.Rect.Dx(), H: g.Rect.Dy(), Pix: g.Pix}, Y: y, Height: p.look.Height()}
	t.Next, t.Prev, t.Spots, t.At = p.look.Next(y), p.look.Prev(y), p.look.Spots(y), p.look.At(y)
	log.Printf("web: drawn in %v, what's where in %v", drawn.Round(time.Millisecond), (time.Since(at) - drawn).Round(time.Millisecond))
	if len(p.tiles) >= tilesMax {
		p.tiles = p.tiles[1:]
	}
	p.tiles = append(p.tiles, t)
	return t, nil
}

func (s *Server) Leave(id int, _ *int) error {
	if p, err := s.page(id); err == nil {
		if p.js != nil {
			p.js.Rest()
		}
		p.leave()
		go debug.FreeOSMemory()
	}
	return nil
}

// leave lets what a page was shown with go.
func (p *page) leave() {
	p.stopPre(-1)
	p.mu.Lock()
	defer p.mu.Unlock()
	p.look, p.tiles = nil, nil
	p.parts.empty()
}

func (p *page) shut() {
	p.stopScripts()
	p.parts.stop()
	p.leave()
}

func (s *Server) Shut(id int, _ *int) error {
	s.mu.Lock()
	p := s.pages[id]
	delete(s.pages, id)
	s.mu.Unlock()
	if p != nil {
		go func() {
			p.shut()
			debug.FreeOSMemory()
		}()
	}
	return nil
}

func (s *Server) Forget(_ int, _ *int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.client, s.stores = web.NewClient(), &script.Stores{}
	return nil
}

// watch keeps the memory within what the Kobo can spare: a page that wants
// more is stopped, and if that's no help, all of them.
func (s *Server) watch() {
	debug.SetMemoryLimit(memSoft)
	m := []metrics.Sample{{Name: "/memory/classes/heap/objects:bytes"}, {Name: "/memory/classes/heap/stacks:bytes"}}
	for {
		select {
		case <-s.ended:
			return
		case <-time.After(200 * time.Millisecond):
		}
		metrics.Read(m)
		n := m[0].Value.Uint64() + m[1].Value.Uint64()
		if n < memStop {
			continue
		}
		log.Printf("web: %d MB in use: stopping what's being done", n>>20)
		s.mu.Lock()
		scripts := false
		for _, p := range s.pages { // the scripts first: the pages do without
			if p.js != nil && p.js.Live() {
				scripts = true
				go p.js.TooMuch()
			}
		}
		if scripts {
			s.mu.Unlock()
			if n < memMost {
				time.Sleep(300 * time.Millisecond) // they let go of it
				debug.FreeOSMemory()
				continue
			}
			s.mu.Lock()
		}
		for _, stop := range s.calls {
			stop()
		}
		s.mu.Unlock()
		if n > memMost {
			log.Fatal("web: too much memory: the pages are let go")
		}
	}
}
