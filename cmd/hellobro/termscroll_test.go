package main

import (
	"fmt"
	"testing"

	uv "github.com/charmbracelet/ultraviolet"
)

// fakeScreen is three rows on screen, "s0".."s2", and five that
// scrolled off, "o0".."o4", the oldest first.
type fakeScreen struct{}

func (fakeScreen) CellAt(x, y int) *uv.Cell {
	if y < 0 || y > 2 {
		return nil
	}
	return &uv.Cell{Content: fmt.Sprint("s", y)}
}

func (fakeScreen) ScrollbackCellAt(x, y int) *uv.Cell {
	if y < 0 || y > 4 {
		return nil
	}
	return &uv.Cell{Content: fmt.Sprint("o", y)}
}

func (fakeScreen) ScrollbackLen() int { return 5 }

// Scrolled back, a panel's rows are the ones that many above: the last
// that scrolled off, then the screen's first.
func TestScrolledCell(t *testing.T) {
	for _, c := range []struct {
		back int
		want [3]string
	}{
		{0, [3]string{"s0", "s1", "s2"}},
		{1, [3]string{"o4", "s0", "s1"}},
		{3, [3]string{"o2", "o3", "o4"}},
		{5, [3]string{"o0", "o1", "o2"}},
	} {
		for y, want := range c.want {
			if got := scrolledCell(fakeScreen{}, c.back, 0, y); got == nil || got.Content != want {
				t.Errorf("%d back, row %d: %v, want %s", c.back, y, got, want)
			}
		}
	}
}
