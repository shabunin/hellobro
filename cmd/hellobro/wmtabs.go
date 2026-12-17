package main

// Tabs, for a link followed beside the page it's on: i3's, as Mod+W makes
// them, so whatever i3 does with tabs these do too.

import (
	"log"
	"slices"

	"hellobro/wm"
)

// openTab opens w in a tab beside old, which becomes one if it isn't: it
// keeps its place under w. Full screen, w is too. False if there are too
// many windows.
func (a *bro) openTab(old, w window) bool {
	n, t := a.nodeOf(old), a.wm.tree
	if n == nil || len(a.wm.wins) >= maxWins || n.Parent.Type == wm.FloatingCon {
		return a.openWin(w)
	}
	a.wm.wins[t.OpenTab(n, w)] = w
	log.Printf("wm: opened %s in a tab", w.Title())
	a.wmApply()
	return true
}

// tabStep goes d tabs on from w's, round; full screen, it stays so.
func (a *bro) tabStep(w window, d int) {
	n, t := a.nodeOf(w), a.wm.tree
	if n == nil {
		return
	}
	full := n.Fullscreen
	for c := n; c.Type == wm.Con && c.Parent != nil; c = c.Parent {
		p := c.Parent
		if p.Layout != wm.Tabbed && p.Layout != wm.Stacked || len(p.Nodes) < 2 {
			continue
		}
		i := slices.Index(p.Nodes, c)
		t.Focus(wmDescend(p.Nodes[(i+d+len(p.Nodes))%len(p.Nodes)]))
		if full {
			t.Run("fullscreen enable", wmHost{a})
		}
		a.wmApply()
		return
	}
	a.Notify("no other tab (F follows a link in one)")
}
