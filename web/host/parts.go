package host

// What a page is made of besides itself: style sheets, fonts, pictures.
// They're got a few at a time, before the layout asks for them, as it asks
// for one at a time and waits.

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"net/url"
	"sync"
	"time"

	xdraw "golang.org/x/image/draw"
	_ "golang.org/x/image/webp"

	"hellobro/web"
	"hellobro/web/look"
)

const (
	partsAtOnce = 4
	partsMem    = 48 << 20         // a page's parts, together
	partsWait   = 15 * time.Second // for its sheets,
	askedWait   = 4 * time.Second  // for all the layout asks for then,
	picsWait    = 5 * time.Second  // for its pictures: those after it come when they come
	drawWait    = 3 * time.Second  // and for a windowful's backgrounds
	picsFirst   = 60
	picSide     = 1872
	picArea     = 16 << 20 // a picture's pixels, at most
)

type parts struct {
	client *web.Client
	pg     *web.Page
	from   string // its address
	ctx    context.Context
	stop   func()
	slots  chan struct{}
	more   func() // something the layout went without came

	mu     sync.Mutex
	m      map[string]*part
	size   int
	late   time.Time // when the layout stops waiting
	missed int       // asked for and not here yet
	n      int       // how often some that were missed came, all of them
}

type part struct {
	done   chan struct{}
	body   []byte
	err    error
	missed bool
	pic    *look.Picture
	bad    bool // it's no picture
}

func newParts(c *web.Client, pg *web.Page, more func()) *parts {
	ctx, stop := context.WithCancel(context.Background())
	return &parts{client: c, pg: pg, from: pg.URL.String(), ctx: ctx, stop: stop, slots: make(chan struct{}, partsAtOnce), more: more, m: map[string]*part{}}
}

// came counts the times pictures came after a layout without them.
func (p *parts) came() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.n
}

func (p *parts) want(addr string) *part {
	p.mu.Lock()
	defer p.mu.Unlock()
	if x := p.m[addr]; x != nil {
		return x
	}
	x := &part{done: make(chan struct{})}
	p.m[addr] = x
	go func() {
		x.body, x.err = p.fetch(addr)
		p.mu.Lock()
		if p.size += len(x.body); p.size > partsMem {
			x.body, x.err = nil, errors.New("the page has too many pictures")
		}
		close(x.done)
		tell := false
		if x.missed {
			if p.missed--; p.missed == 0 && p.ctx.Err() == nil {
				p.n++
				tell = true
			}
		}
		p.mu.Unlock()
		if tell {
			p.more()
		}
	}()
	return x
}

func (p *parts) fetch(addr string) ([]byte, error) {
	u, err := url.Parse(addr)
	if err != nil {
		return nil, err
	}
	if u.Scheme == "file" && !p.pg.Files() {
		return nil, errors.New("a web page can't have the Kobo's files")
	}
	select {
	case p.slots <- struct{}{}:
		defer func() { <-p.slots }()
	case <-p.ctx.Done():
		return nil, p.ctx.Err()
	}
	ctx, cancel := context.WithTimeout(p.ctx, 40*time.Second)
	defer cancel()
	r, err := p.client.Part(ctx, u, p.from)
	if err != nil {
		return nil, err
	}
	return r.Body, nil
}

// get waits for addr.
func (p *parts) get(ctx context.Context, addr string) ([]byte, error) {
	x := p.want(addr)
	select {
	case <-x.done:
		return x.body, x.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// drop lets addr go: it was got for something else that keeps it.
func (p *parts) drop(addr string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if x := p.m[addr]; x != nil && x.pic == nil {
		select {
		case <-x.done:
			p.size -= len(x.body)
			delete(p.m, addr)
		default:
		}
	}
}

// wait gives what the layout or the drawing asks for from now on d to come.
func (p *parts) wait(d time.Duration) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.late = time.Now().Add(d)
}

// start gets the page's sheets and first pictures, and waits a while for
// them.
func (p *parts) start(ctx context.Context) {
	p.wait(partsWait)
	wait := func(addrs []string, most time.Duration) {
		t := time.NewTimer(most)
		defer t.Stop()
		for _, a := range addrs {
			select {
			case <-p.want(a).done:
			case <-t.C:
				return
			case <-ctx.Done():
				return
			}
		}
	}
	sheets := p.pg.Sheets()
	for _, a := range sheets {
		p.want(a)
	}
	pics := p.pg.Images()
	pics = pics[:min(len(pics), picsFirst)]
	wait(sheets, partsWait)
	for _, a := range pics {
		p.want(a)
	}
	wait(pics, picsWait)
	p.wait(askedWait)
}

// bytes is addr's, for the layout: what isn't here in time, it goes
// without.
func (p *parts) bytes(addr string) ([]byte, bool) {
	x := p.here(addr)
	if x == nil || x.err != nil {
		return nil, false
	}
	return x.body, true
}

func (p *parts) here(addr string) *part {
	x := p.want(addr)
	p.mu.Lock()
	late := p.late
	p.mu.Unlock()
	t := time.NewTimer(time.Until(late))
	defer t.Stop()
	select {
	case <-x.done:
		return x
	case <-t.C:
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	select {
	case <-x.done: // just now
		return x
	default:
	}
	if !x.missed {
		x.missed = true
		p.missed++
	}
	return nil
}

// picture is addr's, no wider than w; false if it's none we can read (an
// SVG is the renderer's to draw, of bytes).
func (p *parts) picture(addr string, w int) (look.Picture, bool) {
	x := p.here(addr)
	if x == nil || x.err != nil || x.bad {
		return look.Picture{}, false
	}
	if x.pic == nil {
		m, size, err := decode(x.body, func(s image.Point) image.Point {
			if s.X > w {
				return image.Pt(w, max(1, s.Y*w/s.X))
			}
			return s
		})
		if err != nil {
			x.bad = true
			return look.Picture{}, false
		}
		x.pic = &look.Picture{W: size.X, H: size.Y, Img: m}
	}
	return *x.pic, true
}

// empty lets all of it go.
func (p *parts) empty() {
	p.mu.Lock()
	defer p.mu.Unlock()
	for a, x := range p.m {
		select {
		case <-x.done:
			delete(p.m, a)
		default:
		}
	}
	p.size = 0
}

// decode reads a picture, scaled to what to says of its size; and its own
// size.
func decode(b []byte, to func(image.Point) image.Point) (*image.NRGBA, image.Point, error) {
	c, _, err := image.DecodeConfig(bytes.NewReader(b))
	if err != nil {
		return nil, image.Point{}, err
	}
	if c.Width <= 0 || c.Height <= 0 || c.Width > picArea/c.Height {
		return nil, image.Point{}, fmt.Errorf("%d×%d is too big a picture", c.Width, c.Height)
	}
	m, _, err := image.Decode(bytes.NewReader(b))
	if err != nil {
		return nil, image.Point{}, err
	}
	size := image.Pt(c.Width, c.Height)
	out := image.NewNRGBA(image.Rectangle{Max: to(size)})
	xdraw.ApproxBiLinear.Scale(out, out.Rect, m, m.Bounds(), xdraw.Src, nil)
	return out, size, nil
}

// decodeGray reads a picture, gray on white, no bigger than the screen; and
// its own size.
func decodeGray(b []byte) (*image.Gray, image.Point, error) {
	c, _, err := image.DecodeConfig(bytes.NewReader(b))
	if err != nil {
		return nil, image.Point{}, err
	}
	if c.Width <= 0 || c.Height <= 0 || c.Width > picArea/c.Height {
		return nil, image.Point{}, fmt.Errorf("%d×%d is too big a picture", c.Width, c.Height)
	}
	m, _, err := image.Decode(bytes.NewReader(b))
	if err != nil {
		return nil, image.Point{}, err
	}
	size := image.Pt(c.Width, c.Height)
	to := size
	if most := max(to.X, to.Y); most > picSide {
		to = image.Pt(max(1, to.X*picSide/most), max(1, to.Y*picSide/most))
	}
	g := image.NewGray(image.Rectangle{Max: to})
	for i := range g.Pix { // what's see-through is the paper
		g.Pix[i] = 255
	}
	xdraw.ApproxBiLinear.Scale(g, g.Rect, m, m.Bounds(), xdraw.Over, nil)
	return g, size, nil
}
