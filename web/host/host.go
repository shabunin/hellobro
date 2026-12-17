// Package host keeps the browser's pages in a process of their own, and
// lets hellobro's windows ask for them. A page is whatever its writer put
// in it: its layout may want more memory than the Kobo has, its scripts may
// never end, and Go has no way back from either. So when it goes wrong it's
// this process that goes, not hellobro with its terminals.
//
// The process is hellobro --web (Serve), spoken to over its stdin and
// stdout: calls are net/rpc's (Host's methods, Server's the same), and what
// happens by itself, a script changing its page say, comes back as Events
// (Next, a call that waits for them).
package host

import (
	"context"
	"errors"
	"image"
	"io"
	"net/rpc"
	"sync"
	"sync/atomic"

	"hellobro/web"
	"hellobro/web/look"
)

// Event is something that happened in a page without its being asked.
type Event struct {
	Page int
	Kind string // one of these
	Text string
	Act  *web.Action // Go's

	// Went's: which of the page's addresses it is (Back), if it's a new one,
	// and if it's a place in the page to go to.
	N         int
	New, Jump bool
}

const (
	Changed = "changed" // the page: show it again (Flow, Look)
	Titled  = "titled"  // Text: its title
	Went    = "went"    // Text: its address now; the page is the same
	Go      = "go"      // Act: where it wants to go
	Says    = "says"    // Text: what it has to say (alert)
	Scripts = "scripts" // Text: why its scripts were stopped
	More    = "more"    // pictures came after the page was laid out: Look again
)

// Call numbers a call, for Stop to say which.
type Call struct{ N int64 }

func (c *Call) number(n int64) { c.N = n }

type numbered interface{ number(int64) }

// OpenArgs ask for a page. It's called ID from then on.
type OpenArgs struct {
	Call
	ID   int
	Addr string
	From string // the page with the link
	HTML string // if it's one of ours, about:home: the page itself
	Post *web.Post

	Scripts []string // the sites whose scripts run (web.Site); "*": all
	W, H    int      // the window, for them
}

// Opened is the page that came.
type Opened struct {
	Addr, Title string
	Refresh     string // where it sends you on to
	Scripts     int    // how many it has,
	Runs        bool   // and if they run
	Size        int    // its bytes
}

// What's asked of a page, for net/rpc.
type (
	PageArgs struct {
		Call
		ID int
	}
	FlowArgs struct {
		PageArgs
		Whole bool
	}
	ClickArgs struct {
		PageArgs
		Node int
	}
	FillArgs struct {
		ClickArgs
		Text string
	}
	BackArgs struct {
		PageArgs
		To int
	}
	PictureArgs struct {
		PageArgs
		Src string
	}
	LookArgs struct {
		PageArgs
		W, H int
		Zoom float64
		// What to show first: Frag's element, or else the first of Nodes that
		// shows, or Part of the way in, or Y.
		Y     int
		Nodes []int
		Part  float64
		Frag  string
		First bool // a big page: its windowful early, if it can be (View.Partial), and ask again for all of it
	}
	DrawArgs struct {
		PageArgs
		Y int
	}
	FindArgs struct {
		PageArgs
		Y     int
		Words string
	}
	HitArgs struct {
		PageArgs
		Y int
		P image.Point
	}
)

// Gray is a picture on its way.
type Gray struct {
	W, H int
	Pix  []byte
	Size image.Point // a picture's own
}

func (g *Gray) Image() *image.Gray {
	return &image.Gray{Pix: g.Pix, Stride: g.W, Rect: image.Rect(0, 0, g.W, g.H)}
}

// View is a windowful of a page as its site means it.
type View struct {
	Gray
	Y, Height  int
	Next, Prev int         // where the windowfuls round it start
	Spots      []look.Spot // what can be tapped in it
	At         []int       // the element at its top, and what that's in, from it out
	Partial    bool        // LookArgs.First: the rest of the page isn't known yet
	Found      bool        // Find's
}

// Spot is look's.
type Spot = look.Spot

// Host is the process, as hellobro has it.
type Host struct {
	rpc  *rpc.Client
	last atomic.Int64
	Gone chan struct{} // closed when it's gone

	once sync.Once
}

// Dial talks to the process at the other end of conn. on gets what happens
// in its pages, in turn, on a goroutine of its own.
func Dial(conn io.ReadWriteCloser, on func(Event)) *Host {
	h := &Host{rpc: rpc.NewClient(conn), Gone: make(chan struct{})}
	go func() {
		defer h.Close()
		for {
			var evs []Event
			if err := h.rpc.Call("Server.Next", 0, &evs); err != nil {
				return
			}
			for _, e := range evs {
				on(e)
			}
		}
	}()
	return h
}

// Close ends the process: its stdin shut.
func (h *Host) Close() {
	h.once.Do(func() {
		close(h.Gone)
		h.rpc.Close()
	})
}

// ErrGone is the answer once the process is gone.
var ErrGone = errors.New("the page was too much for the Kobo")

func (h *Host) call(ctx context.Context, what string, args numbered, reply any) error {
	n := h.last.Add(1)
	args.number(n)
	c := h.rpc.Go("Server."+what, args, reply, make(chan *rpc.Call, 1))
	select {
	case <-c.Done:
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if _, its := c.Error.(rpc.ServerError); c.Error != nil && !its {
			return ErrGone
		}
		return c.Error
	case <-ctx.Done():
		h.rpc.Go("Server.Stop", n, new(int), make(chan *rpc.Call, 1))
		return ctx.Err()
	}
}

// Open gets a page.
func (h *Host) Open(ctx context.Context, a OpenArgs) (o Opened, err error) {
	err = h.call(ctx, "Open", &a, &o)
	return o, err
}

// Flow is what page id shows, for the book's way.
func (h *Host) Flow(ctx context.Context, id int, whole bool) (*web.Flow, error) {
	f := &web.Flow{}
	if err := h.call(ctx, "Flow", &FlowArgs{PageArgs{ID: id}, whole}, f); err != nil {
		return nil, err
	}
	if f.IDs == nil {
		f.IDs = map[string]int{}
	}
	return f, nil
}

// Click taps an element of page id.
func (h *Host) Click(ctx context.Context, id, node int) (act web.Action, err error) {
	err = h.call(ctx, "Click", &ClickArgs{PageArgs{ID: id}, node}, &act)
	return act, err
}

// Address is where a link of page id leads, "" if it's none.
func (h *Host) Address(ctx context.Context, id, node int) (addr string, err error) {
	err = h.call(ctx, "Address", &ClickArgs{PageArgs{ID: id}, node}, &addr)
	return addr, err
}

// Fill types text in a field of page id, and Enter.
func (h *Host) Fill(ctx context.Context, id, node int, text string) (act web.Action, err error) {
	err = h.call(ctx, "Fill", &FillArgs{ClickArgs{PageArgs{ID: id}, node}, text}, &act)
	return act, err
}

// Back takes page id to another of its addresses (Event.N).
func (h *Host) Back(id, n int) {
	h.rpc.Go("Server.Back", &BackArgs{PageArgs{ID: id}, n}, new(int), make(chan *rpc.Call, 1))
}

// Console is what page id's scripts said.
func (h *Host) Console(ctx context.Context, id int) (lines []string, err error) {
	err = h.call(ctx, "Console", &PageArgs{ID: id}, &lines)
	return lines, err
}

// Picture is one of page id's, gray, and its own size.
func (h *Host) Picture(ctx context.Context, id int, src string) (*image.Gray, image.Point, error) {
	var g Gray
	if err := h.call(ctx, "Picture", &PictureArgs{PageArgs{ID: id}, src}, &g); err != nil {
		return nil, image.Point{}, err
	}
	return g.Image(), g.Size, nil
}

// Look lays page id out as its site means it, and shows a windowful.
func (h *Host) Look(ctx context.Context, id int, a LookArgs) (*View, error) {
	a.ID = id
	v := &View{}
	return v, h.call(ctx, "Look", &a, v)
}

// Draw shows another windowful of it, from y on.
func (h *Host) Draw(ctx context.Context, id, y int) (*View, error) {
	v := &View{}
	return v, h.call(ctx, "Draw", &DrawArgs{PageArgs{ID: id}, y}, v)
}

// Find shows the windowful with the next place with words in it.
func (h *Host) Find(ctx context.Context, id, y int, words string) (*View, error) {
	v := &View{}
	return v, h.call(ctx, "Find", &FindArgs{PageArgs{ID: id}, y, words}, v)
}

// Hit is the element at p in the windowful from y on.
func (h *Host) Hit(ctx context.Context, id, y int, p image.Point) (node int, err error) {
	err = h.call(ctx, "Hit", &HitArgs{PageArgs{ID: id}, y, p}, &node)
	return node, err
}

// Leave says page id isn't looked at now: it's kept, what it was shown with
// isn't. Shut lets it go.
func (h *Host) Leave(id int) { h.tell("Leave", id) }
func (h *Host) Shut(id int)  { h.tell("Shut", id) }

// Forget forgets the sites' cookies, and what they stored.
func (h *Host) Forget() { h.tell("Forget", 0) }

func (h *Host) tell(what string, id int) {
	h.rpc.Go("Server."+what, id, new(int), make(chan *rpc.Call, 1))
}

// Pipe is two one-way streams as one to Dial or Serve.
type Pipe struct {
	io.ReadCloser
	io.WriteCloser
}

func (p Pipe) Close() error {
	return errors.Join(p.WriteCloser.Close(), p.ReadCloser.Close())
}

// Serve is the process's own end: it keeps the pages till conn ends.
func Serve(conn io.ReadWriteCloser) error {
	s := newServer()
	srv := rpc.NewServer()
	if err := srv.Register(s); err != nil {
		return err
	}
	go s.watch()
	srv.ServeConn(&ending{ReadWriteCloser: conn, end: s.end})
	return nil
}

// ending is a connection that says when it ends: net/rpc then waits for the
// calls going on, and those are to be stopped.
type ending struct {
	io.ReadWriteCloser
	once sync.Once
	end  func()
}

func (e *ending) Read(b []byte) (int, error) {
	n, err := e.ReadWriteCloser.Read(b)
	if err != nil {
		e.once.Do(e.end)
	}
	return n, err
}
