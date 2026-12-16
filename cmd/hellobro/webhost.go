package main

// The process the browser's pages live in (package host): hellobro --web,
// started with the first browser window, let go with the last. If a page
// was too much for it, it's the process that's gone: the windows say so and
// get their pages again when asked.

import (
	"context"
	"errors"
	"log"
	"os"
	"os/exec"
	"strconv"
	"syscall"
	"time"

	"hellobro/web/host"
)

// webState is what the browsers share.
type webState struct {
	host  *host.Host
	pages int           // the last page's number
	pics  chan struct{} // a place for each picture being got
}

// webMain is the process.
func webMain() {
	log.SetFlags(0)
	log.SetPrefix("")
	// Out of memory, it's the one to go; and the terminals come first.
	os.WriteFile("/proc/self/oom_score_adj", []byte("1000"), 0)
	syscall.Setpriority(syscall.PRIO_PROCESS, 0, 5)
	if err := host.Serve(host.Pipe{ReadCloser: os.Stdin, WriteCloser: os.Stdout}); err != nil {
		log.Fatal(err)
	}
}

// webHost is the process, started if there's none; nil if it can't be.
func (a *bro) webHost() *host.Host {
	if a.web.pics == nil {
		a.web.pics = make(chan struct{}, 3)
	}
	if a.web.host != nil {
		select {
		case <-a.web.host.Gone: // and nobody's been told yet
		default:
			return a.web.host
		}
	}
	cmd := exec.Command("/proc/self/exe", "--web")
	in, err := cmd.StdinPipe()
	if err != nil {
		log.Printf("web: %v", err)
		return nil
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		log.Printf("web: %v", err)
		return nil
	}
	errW := logPipe("browser")
	if errW != nil {
		cmd.Stderr = errW
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL}
	err = cmd.Start()
	if errW != nil {
		errW.Close()
	}
	if err != nil {
		log.Printf("web: can't start the pages' process: %v", err)
		return nil
	}
	log.Printf("web: the pages' process: pid %d", cmd.Process.Pid)
	h := host.Dial(host.Pipe{ReadCloser: out, WriteCloser: in}, func(e host.Event) {
		a.Do(func() { a.webEvent(e) })
	})
	a.web.host = h
	go func() {
		<-h.Gone
		t := time.AfterFunc(2*time.Second, func() { cmd.Process.Kill() }) // it may be deep in a page
		err := cmd.Wait()
		t.Stop()
		log.Printf("web: the pages' process is gone: %v", err)
		a.Do(func() { a.webGone(h) })
	}()
	return h
}

// webEvent hears what happened in a page.
func (a *bro) webEvent(e host.Event) {
	for _, win := range a.windows() {
		w, ok := win.(*webWin)
		if !ok {
			continue
		}
		if s := w.stop(); s != nil && s.page == e.Page {
			w.event(a, s, e)
		} else if e.Kind == host.Changed { // one gone from: for when it's gone back to
			w.changed(e.Page)
		}
	}
}

// webGone is for when the process h is gone, its pages with it.
func (a *bro) webGone(h *host.Host) {
	if a.web.host != h {
		return
	}
	a.web.host = nil
	for _, win := range a.windows() {
		w, ok := win.(*webWin)
		if !ok {
			continue
		}
		clear(w.open)
		for _, s := range w.stops {
			s.page = 0
		}
		w.lookStop()
		w.laying = nil
		if w.load == nil && w.stop() != nil { // else the load hears of it itself
			w.err, w.failed = host.ErrGone.Error(), w.stop().addr
		}
		if a.shows(w) {
			w.shown = false
			w.draw(a)
		}
	}
}

// webIdle lets the process go when there's no browser left.
func (a *bro) webIdle() {
	for _, win := range a.windows() {
		if w, ok := win.(*webWin); ok && !w.gone {
			return
		}
	}
	if h := a.web.host; h != nil {
		a.web.host = nil
		go h.Close()
	}
}

var errNoHost = errors.New("can't start the browser's pages (see the log)")

// newPage is a number for a page of w's.
func (w *webWin) newPage(a *bro) int {
	a.web.pages++
	if w.open == nil {
		w.open = map[int]bool{}
	}
	w.open[a.web.pages] = true
	return a.web.pages
}

// tidy lets the pages go that no stop has any more.
func (w *webWin) tidy(a *bro) {
	for id := range w.open {
		used := w.load != nil && w.load.page == id
		for _, s := range w.stops {
			used = used || s.page == id
		}
		if !used {
			delete(w.open, id)
			if h := a.web.host; h != nil {
				h.Shut(id)
			}
		}
	}
}

// zoomText is a zoom, percent, as it's said.
func zoomText(pct int) string { return strconv.Itoa(pct) + "%" }

// ctxDone says if err is only that it was stopped.
func ctxDone(err error) bool {
	return errors.Is(err, context.Canceled)
}
