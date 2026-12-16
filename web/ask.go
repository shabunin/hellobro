package web

// What a page's scripts ask the web for (fetch, XMLHttpRequest, more
// scripts), under a browser's rules: its own site's answers are its to
// read, another's only if that one says so (CORS), and cookies go only
// where they're from. And two more: never a file of the Kobo's, and from a
// page out on the web nothing on the network at home.

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"
)

const askHops = 10

// Ask is a script's request.
type Ask struct {
	From    *url.URL // the page
	Method  string
	URL     *url.URL
	Header  http.Header
	Body    []byte
	Mode    string // cors, no-cors, same-origin, or "" for a script's own code: any site's
	Cookies string // same-origin, include, omit
	Stay    bool   // an error where it's sent on (redirect: error, manual)
}

// Answer is what came of it.
type Answer struct {
	Response
	Says   string // "200 OK"
	Header http.Header
	Sent   bool // on, to URL
	Opaque bool // another site's, not to be read (no-cors)
}

func origin(u *url.URL) string {
	port := u.Port()
	if port == "" {
		port = map[string]string{"http": "80", "https": "443"}[u.Scheme]
	}
	return u.Scheme + "://" + strings.ToLower(u.Hostname()) + ":" + port
}

// Origin is a page's, as it's said to others.
func Origin(u *url.URL) string {
	if u.Scheme != "http" && u.Scheme != "https" {
		return "null"
	}
	return u.Scheme + "://" + u.Host
}

// Ask asks.
func (c *Client) Ask(ctx context.Context, q Ask) (*Answer, error) {
	if q.Method == "" {
		q.Method = "GET"
	}
	q.Method = strings.ToUpper(q.Method)
	u, hdr, method, body := q.URL, q.Header.Clone(), q.Method, q.Body
	if hdr == nil {
		hdr = http.Header{}
	}
	for k := range hdr {
		if l := strings.ToLower(k); strings.HasPrefix(l, "sec-") || strings.HasPrefix(l, "proxy-") ||
			slices.Contains([]string{"cookie", "host", "origin", "referer", "connection", "content-length", "transfer-encoding", "user-agent", "accept-encoding", "te", "upgrade", "via", "date", "expect"}, l) {
			delete(hdr, k) // not a script's to say
		}
	}
	mine, crossed := origin(q.From), false
	rt := c.http.Transport
	if !c.atHome(ctx, q.From) {
		rt = c.out()
	}
	for hop := 0; ; hop++ {
		switch u.Scheme {
		case "http", "https":
		case "data":
			r, err := readData(u)
			if err != nil {
				return nil, err
			}
			return &Answer{Response: *r, Says: "200 OK", Header: http.Header{"Content-Type": {r.Type}}}, nil
		default:
			return nil, fmt.Errorf("a script can't ask for a %s: address", u.Scheme)
		}
		cross := crossed || origin(u) != mine
		if cross && q.Mode == "same-origin" {
			return nil, errors.New("another site's")
		}
		if q.From.Scheme == "https" && u.Scheme == "http" && !c.local(u) {
			return nil, errors.New("an http: address, from a page of https")
		}
		cookies := q.Cookies == "include" || q.Cookies != "omit" && !cross
		if cross && q.Mode == "cors" && !plainAsk(method, hdr) {
			if err := c.preflight(ctx, rt, q.From, u, method, hdr, cookies); err != nil {
				return nil, err
			}
		}
		req, err := http.NewRequestWithContext(ctx, method, u.String(), bytes.NewReader(body))
		if err != nil {
			return nil, err
		}
		if len(body) == 0 {
			req.Body, req.ContentLength = http.NoBody, 0
		}
		req.Header = hdr.Clone()
		req.Header.Set("User-Agent", agent)
		if req.Header.Get("Accept") == "" {
			req.Header.Set("Accept", "*/*")
		}
		if req.Header.Get("Accept-Language") == "" {
			req.Header.Set("Accept-Language", "en,*;q=0.5")
		}
		if cross && q.Mode == "cors" || method != "GET" && method != "HEAD" {
			req.Header.Set("Origin", Origin(q.From))
		}
		if !cross {
			f := *q.From
			f.User, f.Fragment, f.RawFragment = nil, "", ""
			req.Header.Set("Referer", f.String())
		}
		if cookies {
			for _, k := range c.http.Jar.Cookies(u) {
				req.AddCookie(k)
			}
		}
		resp, err := rt.RoundTrip(req)
		if err != nil {
			return nil, plainError(err)
		}
		if set := resp.Cookies(); cookies && len(set) > 0 {
			c.http.Jar.SetCookies(u, set)
		}
		if to := resp.Header.Get("Location"); to != "" && slices.Contains([]int{301, 302, 303, 307, 308}, resp.StatusCode) {
			resp.Body.Close()
			if q.Stay || hop >= askHops {
				return nil, errors.New("sent on elsewhere")
			}
			next, err := u.Parse(to)
			if err != nil {
				return nil, err
			}
			if cross && q.Mode == "cors" {
				if err := allowed(resp.Header, q.From, cookies); err != nil {
					return nil, err
				}
			}
			if resp.StatusCode == 303 && method != "HEAD" || resp.StatusCode < 303 && method == "POST" {
				method, body = "GET", nil
				hdr.Del("Content-Type")
			}
			if origin(next) != origin(u) {
				hdr.Del("Authorization")
				crossed = crossed || cross
			}
			u = next
			continue
		}
		defer resp.Body.Close()
		b, err := io.ReadAll(io.LimitReader(resp.Body, picMax+1))
		if err != nil {
			return nil, plainError(err)
		}
		if len(b) > picMax {
			return nil, fmt.Errorf("too big: over %d MB", picMax>>20)
		}
		a := &Answer{Response: Response{URL: u, Type: resp.Header.Get("Content-Type"), Body: b, Status: resp.StatusCode}, Says: resp.Status, Header: resp.Header, Sent: hop > 0}
		a.Header.Del("Set-Cookie")
		if cross {
			switch q.Mode {
			case "cors":
				if err := allowed(resp.Header, q.From, cookies); err != nil {
					return nil, err
				}
				shown := strings.Split(strings.ToLower(resp.Header.Get("Access-Control-Expose-Headers")), ",")
				for i := range shown {
					shown[i] = strings.TrimSpace(shown[i])
				}
				for k := range a.Header {
					if l := strings.ToLower(k); !slices.Contains([]string{"cache-control", "content-language", "content-length", "content-type", "expires", "last-modified", "pragma"}, l) &&
						!slices.Contains(shown, l) && (cookies || !slices.Contains(shown, "*")) {
						delete(a.Header, k)
					}
				}
			case "no-cors":
				a.Opaque, a.Body, a.Header = true, nil, http.Header{}
			}
		}
		return a, nil
	}
}

// allowed says if a site lets From's scripts read its answer.
func allowed(h http.Header, from *url.URL, cookies bool) error {
	switch o := h.Get("Access-Control-Allow-Origin"); {
	case o == "*" && !cookies:
		return nil
	case o == Origin(from) && (!cookies || h.Get("Access-Control-Allow-Credentials") == "true"):
		return nil
	}
	return errors.New("the site doesn't let this page's scripts read it")
}

// plainAsk says if a request is one a form could make: those need no leave.
func plainAsk(method string, h http.Header) bool {
	if method != "GET" && method != "HEAD" && method != "POST" {
		return false
	}
	for k, v := range h {
		switch strings.ToLower(k) {
		case "accept", "accept-language", "content-language":
		case "content-type":
			t, _, _ := strings.Cut(strings.ToLower(v[0]), ";")
			if t = strings.TrimSpace(t); t != "application/x-www-form-urlencoded" && t != "multipart/form-data" && t != "text/plain" {
				return false
			}
		default:
			return false
		}
	}
	return true
}

// preflight asks u's site for leave to send it what a form couldn't.
func (c *Client) preflight(ctx context.Context, rt http.RoundTripper, from, u *url.URL, method string, h http.Header, cookies bool) error {
	req, err := http.NewRequestWithContext(ctx, "OPTIONS", u.String(), nil)
	if err != nil {
		return err
	}
	var names []string
	for k := range h {
		if one := (http.Header{k: h[k]}); !plainAsk("GET", one) {
			names = append(names, strings.ToLower(k))
		}
	}
	slices.Sort(names)
	req.Header.Set("User-Agent", agent)
	req.Header.Set("Origin", Origin(from))
	req.Header.Set("Access-Control-Request-Method", method)
	if len(names) > 0 {
		req.Header.Set("Access-Control-Request-Headers", strings.Join(names, ","))
	}
	resp, err := rt.RoundTrip(req)
	if err != nil {
		return plainError(err)
	}
	resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		return fmt.Errorf("the site doesn't let this page's scripts ask it: %d", resp.StatusCode)
	}
	if err := allowed(resp.Header, from, cookies); err != nil {
		return err
	}
	list := func(k string) []string {
		l := strings.Split(strings.ToLower(resp.Header.Get(k)), ",")
		for i := range l {
			l[i] = strings.TrimSpace(l[i])
		}
		return l
	}
	any := func(l []string) bool { return !cookies && slices.Contains(l, "*") }
	if ms := list("Access-Control-Allow-Methods"); method != "GET" && method != "HEAD" && method != "POST" && !any(ms) && !slices.Contains(ms, strings.ToLower(method)) {
		return errors.New("the site doesn't let this page's scripts " + method)
	}
	hs := list("Access-Control-Allow-Headers")
	for _, n := range names {
		if !slices.Contains(hs, n) && (!any(hs) || n == "authorization") {
			return errors.New("the site doesn't take " + n + " from this page's scripts")
		}
	}
	return nil
}

// --- at home, and out ---

// homes is what's known of where hosts are.
type homes struct {
	mu   sync.Mutex
	m    map[string]bool
	out  *http.Transport
	http map[string]bool // host and name: cookies scripts aren't to see (HttpOnly)
}

func private(a netip.Addr) bool {
	a = a.Unmap()
	return a.IsPrivate() || a.IsLoopback() || a.IsLinkLocalUnicast() || a.IsUnspecified() || a.IsMulticast() ||
		netip.MustParsePrefix("100.64.0.0/10").Contains(a) // a carrier's, or Tailscale's
}

// local says if u's host is on the network at home, by its name alone.
func (c *Client) local(u *url.URL) bool {
	h := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	if a, err := netip.ParseAddr(h); err == nil {
		return private(a)
	}
	return !strings.Contains(h, ".") || strings.HasSuffix(h, ".local") || strings.HasSuffix(h, ".lan") || strings.HasSuffix(h, ".localhost") || strings.HasSuffix(h, ".home.arpa")
}

// atHome says if the page at u is from the network at home itself: those
// may ask it for things.
func (c *Client) atHome(ctx context.Context, u *url.URL) bool {
	if u.Scheme != "http" && u.Scheme != "https" {
		return false
	}
	if c.local(u) {
		return true
	}
	h := u.Hostname()
	c.home.mu.Lock()
	home, ok := c.home.m[h]
	c.home.mu.Unlock()
	if ok {
		return home
	}
	as, err := net.DefaultResolver.LookupNetIP(ctx, "ip", h)
	if err != nil {
		return false
	}
	for _, a := range as {
		home = home || private(a)
	}
	c.home.mu.Lock()
	defer c.home.mu.Unlock()
	if c.home.m == nil {
		c.home.m = map[string]bool{}
	}
	c.home.m[h] = home
	return home
}

// out is a way to the web that doesn't reach the network at home, whatever
// a name turns out to be.
func (c *Client) out() http.RoundTripper {
	c.home.mu.Lock()
	defer c.home.mu.Unlock()
	if c.home.out == nil {
		t := c.http.Transport.(*http.Transport).Clone()
		t.Proxy = nil
		t.DialContext = (&net.Dialer{Timeout: 15 * time.Second, Control: func(_, addr string, _ syscall.RawConn) error {
			if a, err := netip.ParseAddrPort(addr); err != nil || private(a.Addr()) {
				return errors.New("a page from the web can't reach the network at home")
			}
			return nil
		}}).DialContext
		c.home.out = t
	}
	return c.home.out
}

// --- cookies, as scripts see them ---

// jar is a cookie jar that knows which of them aren't for scripts.
type jar struct {
	http.CookieJar
	home *homes
}

func (j jar) SetCookies(u *url.URL, cs []*http.Cookie) {
	j.home.mu.Lock()
	if j.home.http == nil {
		j.home.http = map[string]bool{}
	}
	for _, k := range cs {
		j.home.http[k.Name] = j.home.http[k.Name] || k.HttpOnly // of that name anywhere: better one too many
	}
	j.home.mu.Unlock()
	j.CookieJar.SetCookies(u, cs)
}

// Cookies are what a script at u sees.
func (c *Client) Cookies(u *url.URL) string {
	if u.Scheme != "http" && u.Scheme != "https" {
		return ""
	}
	var out []string
	for _, k := range c.http.Jar.Cookies(u) {
		c.home.mu.Lock()
		hid := c.home.http[k.Name]
		c.home.mu.Unlock()
		if !hid {
			out = append(out, k.Name+"="+k.Value)
		}
	}
	return strings.Join(out, "; ")
}

// SetCookie is one a script at u sets.
func (c *Client) SetCookie(u *url.URL, line string) {
	if u.Scheme != "http" && u.Scheme != "https" || len(line) > 4096 {
		return
	}
	k, err := http.ParseSetCookie(line)
	if err != nil || k.HttpOnly {
		return
	}
	c.home.mu.Lock()
	hid := c.home.http[k.Name]
	c.home.mu.Unlock()
	if !hid {
		c.http.Jar.SetCookies(u, []*http.Cookie{k})
	}
}

// Site is what u's site is called where it's remembered: its host, "www."
// or not; "file" for the Kobo's own.
func Site(u *url.URL) string {
	if u.Scheme == "file" {
		return "file"
	}
	return strings.TrimPrefix(strings.ToLower(u.Hostname()), "www.")
}
