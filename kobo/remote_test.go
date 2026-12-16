package kobo

import (
	"image"
	"slices"
	"testing"
	"time"
)

// A Remote's pointer is where it says, its button a finger there, its
// wheel a finger dragged; gone, so is the pointer.
func TestRemote(t *testing.T) {
	p := &mouseProg{}
	a := mouseApp(p)
	a.mice, a.keys = make(chan mouseEv, 64), make(chan KeyMsg, 64)
	drain := func() {
		for len(a.mice) > 0 {
			a.onMouse(<-a.mice)
		}
	}
	r := a.Remote("Deskflow")
	r.Enter(0, 50)
	drain()
	if want := image.Pt(0, 50); a.ptr.at != want || !a.ptr.shown || a.Mouse() != "Deskflow" {
		t.Errorf("come, the pointer's at %v shown %v, want %v", a.ptr.at, a.ptr.shown, want)
	}
	r.Move(100, 5000)
	r.Move(100, 200)
	r.Button(0, true)
	r.Move(100, 260)
	r.Button(0, false)
	drain()
	if want := []int{TouchDown, TouchMove, TouchUp}; !slices.Equal(p.got, want) || p.at[0] != image.Pt(100, 200) || p.at[1] != image.Pt(100, 260) {
		t.Errorf("dragged: %v at %v, want %v", p.got, p.at, want)
	}
	p.got, p.at = nil, nil
	r.Wheel(0, 120) // up: what's shown goes down
	r.Wheel(0, 120)
	drain()
	if want := []int{TouchDown, TouchMove, TouchMove}; !slices.Equal(p.got, want) || p.at[2] != image.Pt(100, 260+2*wheelStep) {
		t.Errorf("the wheel: %v at %v, want %v", p.got, p.at, want)
	}
	time.Sleep(wheelRest + 50*time.Millisecond)
	drain()
	if p.got[len(p.got)-1] != TouchUp {
		t.Errorf("the wheel at rest: %v, want it lifted", p.got)
	}
	r.Leave()
	drain()
	if a.ptr.shown || a.Mouse() != "" {
		t.Error("gone, the pointer still shows")
	}
	r.Key(KeyA, 1)
	if m := <-a.keys; m.Code != KeyA || m.Value != 1 || m.Dev != "Deskflow" || m.at.IsZero() {
		t.Errorf("a key: %+v", m)
	}
}
