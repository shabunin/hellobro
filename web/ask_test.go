package web

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strings"
	"testing"
)

// Another site's answer is for a page's scripts only if that site says so,
// and its cookies go with it only if they ask for that and it agrees.
func TestAskCross(t *testing.T) {
	var asked []string
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, r.Method+" "+r.URL.Path+" "+r.Header.Get("Cookie"))
		switch r.URL.Path {
		case "/open":
			w.Header().Set("Access-Control-Allow-Origin", "*")
		case "/ours":
			w.Header().Set("Access-Control-Allow-Origin", r.Header.Get("Origin"))
			w.Header().Set("Access-Control-Allow-Credentials", "true")
			w.Header().Set("Access-Control-Allow-Headers", "x-a")
		case "/set":
			http.SetCookie(w, &http.Cookie{Name: "id", Value: "7", HttpOnly: true, Path: "/"})
			http.SetCookie(w, &http.Cookie{Name: "seen", Value: "1", Path: "/"})
		}
		io.WriteString(w, "words")
	}))
	defer other.Close()
	page := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/on" {
			http.Redirect(w, r, other.URL+"/shut", 302)
			return
		}
		io.WriteString(w, "mine "+r.Header.Get("Cookie"))
	}))
	defer page.Close()
	c := NewClient()
	at := func(s string) *url.URL { u, _ := url.Parse(s); return u }
	if _, err := c.Get(context.Background(), at(other.URL+"/set"), ""); err != nil {
		t.Fatal(err)
	}
	// Hosts differ by their ports here, which cookies don't look at.
	from := at(strings.Replace(page.URL, "127.0.0.1", "localhost", 1))
	for _, q := range []struct {
		name   string
		ask    Ask
		ok     bool
		asked  string // the last
		opaque bool
	}{
		{"read by anyone", Ask{URL: at(other.URL + "/open"), Mode: "cors"}, true, "GET /open ", false},
		{"by nobody", Ask{URL: at(other.URL + "/shut"), Mode: "cors"}, false, "GET /shut ", false},
		{"by anyone, not with cookies", Ask{URL: at(other.URL + "/open"), Mode: "cors", Cookies: "include"}, false, "GET /open id=7; seen=1", false},
		{"by us, with them", Ask{URL: at(other.URL + "/ours"), Mode: "cors", Cookies: "include"}, true, "GET /ours id=7; seen=1", false},
		{"a header it takes", Ask{URL: at(other.URL + "/ours"), Mode: "cors", Header: http.Header{"X-A": {"1"}}}, true, "GET /ours ", false},
		{"one it doesn't", Ask{URL: at(other.URL + "/ours"), Mode: "cors", Header: http.Header{"X-B": {"1"}}}, false, "OPTIONS /ours ", false},
		{"a method it doesn't", Ask{URL: at(other.URL + "/ours"), Mode: "cors", Method: "DELETE"}, false, "OPTIONS /ours ", false},
		{"not to be read", Ask{URL: at(other.URL + "/shut"), Mode: "no-cors"}, true, "GET /shut ", true},
		{"only its own", Ask{URL: at(other.URL + "/open"), Mode: "same-origin"}, false, "", false},
		{"its own, sent to another", Ask{URL: at(from.String() + "/on"), Mode: "cors"}, false, "GET /shut ", false},
	} {
		asked = []string{""}
		q.ask.From = from
		a, err := c.Ask(context.Background(), q.ask)
		if (err == nil) != q.ok {
			t.Errorf("%s: %v", q.name, err)
		}
		if got := asked[len(asked)-1]; got != q.asked {
			t.Errorf("%s: asked %q, want %q", q.name, got, q.asked)
		}
		if err == nil && (a.Opaque != q.opaque || (len(a.Body) == 0) != q.opaque) {
			t.Errorf("%s: %q, opaque %v", q.name, a.Body, a.Opaque)
		}
	}
	if got := c.Cookies(at(other.URL)); got != "seen=1" {
		t.Errorf("a script sees %q", got)
	}
	c.SetCookie(at(other.URL), "id=8")
	c.SetCookie(at(other.URL), "mine=2; path=/")
	if got := c.Cookies(at(other.URL)); got != "seen=1; mine=2" {
		t.Errorf("then %q", got)
	}
}

// A page out on the web doesn't get to the network at home, nor to files.
func TestAskHome(t *testing.T) {
	hit := false
	home := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hit = true }))
	defer home.Close()
	c := NewClient()
	from, _ := url.Parse("http://203.0.113.5/")
	u, _ := url.Parse(home.URL)
	for _, mode := range []string{"cors", "no-cors", ""} {
		if _, err := c.Ask(context.Background(), Ask{From: from, URL: u, Mode: mode}); err == nil || hit {
			t.Errorf("%q: got home: %v", mode, err)
		}
	}
	f, _ := url.Parse("file:///etc/hostname")
	local, _ := url.Parse("file:///mnt/onboard/a.html")
	for _, p := range []*url.URL{from, local} {
		if _, err := c.Ask(context.Background(), Ask{From: p, URL: f}); err == nil {
			t.Errorf("%s: got a file", p)
		}
	}
	for a, want := range map[string]bool{"192.168.1.1": true, "10.1.2.3": true, "127.0.0.1": true, "::1": true, "fd00::1": true, "::ffff:192.168.1.1": true, "169.254.1.1": true, "0.0.0.0": true, "100.100.1.1": true, "1.1.1.1": false, "2606:4700::1111": false} {
		if got := private(netip.MustParseAddr(a)); got != want {
			t.Errorf("%s: %v", a, got)
		}
	}
}
