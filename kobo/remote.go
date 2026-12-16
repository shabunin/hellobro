package kobo

// A keyboard and a mouse that are no devices of ours: a computer's, whose
// pointer came here over the network (hellobro's deskflow.go). Its keys
// and moves go the way the devices' do. It's a mouse only while its
// pointer is here, and it isn't a keyboard that's connected at all: one
// gone leaves full screen, and the pointer comes and goes all the time.

import (
	"image"
	"sync"
	"time"
)

const (
	wheelStep = 100                    // px a finger drags for a click of the wheel
	wheelRest = 250 * time.Millisecond // the wheel still this long, the finger's lifted
)

// Remote is one. Its methods are for a goroutine: they wait for the UI
// loop when it's far behind.
type Remote struct {
	a    *App
	name string

	mu      sync.Mutex
	rolling *time.Timer // the wheel's finger is down, till then
	gen     int
}

// Remote is a keyboard and a mouse by that name.
func (a *App) Remote(name string) *Remote { return &Remote{a: a, name: name} }

// Enter is its pointer coming, at x, y on the screen.
func (r *Remote) Enter(x, y int) {
	r.a.mice <- mouseEv{connected: r.name}
	r.Move(x, y)
}

// Leave is its pointer gone.
func (r *Remote) Leave() {
	r.rollOver()
	r.a.mice <- mouseEv{gone: r.name}
}

// Key is a key: its code, and 1 pressed, 0 released, 2 repeated.
func (r *Remote) Key(code uint16, value int32) {
	r.a.keys <- KeyMsg{Code: code, Value: value, Dev: r.name, at: time.Now()}
}

// Move is the pointer at x, y.
func (r *Remote) Move(x, y int) {
	r.a.mice <- mouseEv{to: &image.Point{X: x, Y: y}, at: time.Now()}
}

// MoveBy is the mouse moved, as one here is.
func (r *Remote) MoveBy(dx, dy int) {
	r.a.mice <- mouseEv{dx: int32(dx), dy: int32(dy), at: time.Now()}
}

// Button is a button: 0 the left, 1 the right, 2 the middle.
func (r *Remote) Button(n int, down bool) {
	r.rollOver()
	r.a.mice <- mouseEv{buttons: []mouseButton{{n, down}}, at: time.Now()}
}

// Wheel is the wheel turned, in 120ths of a click: up and to the right
// more. There's no wheel here: it's a finger at the pointer, dragged the
// way that shows the same, down for up.
func (r *Remote) Wheel(dx, dy int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.rolling == nil {
		r.a.mice <- mouseEv{roll: rollStart, at: time.Now()}
	} else {
		r.rolling.Stop()
	}
	px := func(d int) int32 { return int32(float64(d) / 120 * wheelStep / rollScale) }
	r.a.mice <- mouseEv{roll: rollMove, dx: px(-dx), dy: px(dy), at: time.Now()}
	r.gen++
	gen := r.gen
	r.rolling = time.AfterFunc(wheelRest, func() {
		r.mu.Lock()
		defer r.mu.Unlock()
		if gen == r.gen {
			r.lift()
		}
	})
}

// rollOver lifts the wheel's finger now.
func (r *Remote) rollOver() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.lift()
}

func (r *Remote) lift() {
	if r.rolling != nil {
		r.rolling.Stop()
		r.rolling = nil
		r.gen++
		r.a.mice <- mouseEv{roll: rollEnd, at: time.Now()}
	}
}
