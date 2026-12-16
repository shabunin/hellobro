// Package web is the browser's inside (cmd/hellobro/webwin.go is its
// window): it gets a page, keeps it as a live tree (Page), and says what
// it shows as package book's blocks (Page.Flow), to be laid out as a
// book's chapter is. It draws nothing.
//
// The tree is the page, always: what shows is made of it again whenever
// it changes. Scripts aren't run yet, but they're left in the tree, and
// what they'd need is how the rest works already: a tap goes to a node
// (Page.Click), which may change the tree (Action.Changed). See
// docs/browser.md.
package web

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"html"
	"io"
	"io/fs"
	"mime"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	_ "golang.org/x/crypto/x509roots/fallback" // CA roots, in case the Kobo has none Go can find
	"golang.org/x/net/publicsuffix"
)

const (
	pageMax = 8 << 20 // a page's bytes, at most
	picMax  = 8 << 20 // a picture's
	agent   = "Mozilla/5.0 (X11; Linux armv7l) Gecko"
)

// Client gets pages and their pictures. Its cookies are in memory only:
// some sites send you round in circles without any.
type Client struct {
	http *http.Client
	home homes // ask.go
}

func NewClient() *Client {
	all, _ := cookiejar.New(&cookiejar.Options{PublicSuffixList: publicsuffix.List})
	c := &Client{}
	c.http = &http.Client{
		Jar: jar{all, &c.home},
		Transport: &http.Transport{
			Proxy:                 http.ProxyFromEnvironment,
			DialContext:           (&net.Dialer{Timeout: 15 * time.Second}).DialContext,
			TLSHandshakeTimeout:   20 * time.Second, // the Kobo's slow at it
			ResponseHeaderTimeout: 30 * time.Second,
			IdleConnTimeout:       30 * time.Second, // idle connections keep the radio up
			MaxIdleConnsPerHost:   3,
			ForceAttemptHTTP2:     true,
		},
	}
	return c
}

// Response is what came: from where in the end, what it is, all of it.
type Response struct {
	URL  *url.URL
	Type string // "text/html; charset=…"
	Body []byte
	// Status is the site's: 404 has a page too. 0 for what's no site's.
	Status int
}

// Get gets u: http, https, file (a directory is a page of links) or data.
// Who may ask for a file is the page's to say (Page.resolve).
func (c *Client) Get(ctx context.Context, u *url.URL, from string) (*Response, error) {
	return c.get(ctx, u, from, "text/html,application/xhtml+xml,text/plain;q=0.9,*/*;q=0.8", pageMax)
}

// Send sends a form, and gets the page that comes of it.
func (c *Client) Send(ctx context.Context, u *url.URL, from string, q *Post) (*Response, error) {
	f, err := url.Parse(from)
	if err != nil || u.Scheme != "http" && u.Scheme != "https" {
		return nil, errors.New("can't send a form there")
	}
	req, err := http.NewRequestWithContext(ctx, "POST", u.String(), bytes.NewReader(q.Body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", q.Type)
	req.Header.Set("Origin", Origin(f)) // the site checks it's its own form
	return c.do(req, from, "text/html,application/xhtml+xml,text/plain;q=0.9,*/*;q=0.8", pageMax)
}

// Picture gets a picture's bytes.
func (c *Client) Picture(ctx context.Context, u *url.URL, from string) ([]byte, error) {
	r, err := c.get(ctx, u, from, "image/png,image/jpeg,image/webp,image/gif,image/*;q=0.5", picMax)
	if err != nil {
		return nil, err
	}
	return r.Body, nil
}

// Part gets what a page is made of besides: a style sheet, a font, a
// script.
func (c *Client) Part(ctx context.Context, u *url.URL, from string) (*Response, error) {
	r, err := c.get(ctx, u, from, "*/*", picMax)
	if err == nil && r.Status >= 400 {
		return nil, fmt.Errorf("%s says: %d", u.Host, r.Status)
	}
	return r, err
}

func (c *Client) get(ctx context.Context, u *url.URL, from, accept string, most int64) (*Response, error) {
	switch u.Scheme {
	case "file":
		return readFile(u, most)
	case "data":
		return readData(u)
	case "http", "https":
	default:
		return nil, fmt.Errorf("%s: can't open that kind of address", u.Scheme)
	}
	req, err := http.NewRequestWithContext(ctx, "GET", u.String(), nil)
	if err != nil {
		return nil, err
	}
	return c.do(req, from, accept, most)
}

func (c *Client) do(req *http.Request, from, accept string, most int64) (*Response, error) {
	u := req.URL
	req.Header.Set("User-Agent", agent)
	req.Header.Set("Accept", accept)
	req.Header.Set("Accept-Language", "en,*;q=0.5")
	if f, err := url.Parse(from); err == nil && f.Host == u.Host && f.Scheme == u.Scheme { // another site isn't told
		f.User, f.Fragment = nil, ""
		req.Header.Set("Referer", f.String())
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, plainError(err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, most+1))
	if err != nil {
		return nil, plainError(err)
	}
	if int64(len(body)) > most {
		return nil, fmt.Errorf("too big: over %d MB", most>>20)
	}
	if resp.StatusCode >= 400 && (len(body) == 0 || accept[0] == 'i') { // else the site's own words for it
		return nil, fmt.Errorf("%s says: %s", u.Host, resp.Status)
	}
	t := resp.Header.Get("Content-Type")
	if t == "" {
		t = http.DetectContentType(body)
	}
	return &Response{URL: resp.Request.URL, Type: t, Body: body, Status: resp.StatusCode}, nil
}

// plainError is err in fewer words than net/http's.
func plainError(err error) error {
	var dns *net.DNSError
	var op *net.OpError
	switch {
	case errors.Is(err, context.Canceled):
		return context.Canceled
	case errors.As(err, &dns) && dns.IsNotFound:
		return fmt.Errorf("no site called %s", dns.Name)
	case errors.As(err, &dns), errors.As(err, &op) && op.Op == "dial":
		return fmt.Errorf("can't reach it (is Wi-Fi on?): %w", errors.Unwrap(err))
	}
	if u := (*url.Error)(nil); errors.As(err, &u) {
		return u.Err
	}
	return err
}

// readFile is a file on the Kobo, or a directory as a page of links.
func readFile(u *url.URL, most int64) (*Response, error) {
	name := filepath.Clean(u.Path)
	fi, err := os.Stat(name)
	if err != nil {
		return nil, err
	}
	if fi.IsDir() {
		return listDir(name)
	}
	if !fi.Mode().IsRegular() { // a FIFO would never end
		return nil, fmt.Errorf("%s: not a file", name)
	}
	if fi.Size() > most {
		return nil, fmt.Errorf("too big: over %d MB", most>>20)
	}
	b, err := os.ReadFile(name)
	if err != nil {
		return nil, err
	}
	return &Response{URL: u, Type: fileType(name, b), Body: b}, nil
}

// fileType is what a file is, by its name: Go's own table, as the Kobo
// has no mime.types.
func fileType(name string, b []byte) string {
	ext := strings.ToLower(filepath.Ext(name))
	switch ext {
	case ".html", ".htm", ".xhtml":
		return "text/html"
	case ".md", ".txt", ".log", ".conf", "":
		return "text/plain; charset=utf-8"
	}
	if t := mime.TypeByExtension(ext); t != "" {
		return t
	}
	return http.DetectContentType(b)
}

// Shows says if a file called name is one a directory's page lists: what
// the browser can show.
func Shows(name string) bool {
	switch strings.ToLower(path.Ext(name)) {
	case ".html", ".htm", ".xhtml", ".txt", ".md", ".png", ".jpg", ".jpeg", ".gif", ".webp":
		return true
	}
	return false
}

func listDir(dir string) (*Response, error) {
	ents, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var b strings.Builder
	fmt.Fprintf(&b, "<title>%s</title><h2>%s</h2><ul>", html.EscapeString(filepath.Base(dir)), html.EscapeString(dir))
	link := func(p, name string) {
		fmt.Fprintf(&b, `<li><a href="%s">%s</a>`, html.EscapeString(FileURL(p)), html.EscapeString(name))
	}
	if dir != "/" {
		link(filepath.Dir(dir), "‹ up")
	}
	for _, dirs := range []bool{true, false} {
		for _, e := range ents {
			p := filepath.Join(dir, e.Name())
			isDir := e.IsDir()
			if e.Type()&fs.ModeSymlink != 0 {
				fi, err := os.Stat(p)
				isDir = err == nil && fi.IsDir()
			}
			if strings.HasPrefix(e.Name(), ".") || isDir != dirs || !isDir && !Shows(e.Name()) {
				continue
			}
			name := e.Name()
			if isDir {
				name += "/"
			}
			link(p, name)
		}
	}
	b.WriteString("</ul>")
	u, _ := url.Parse(FileURL(dir))
	return &Response{URL: u, Type: "text/html; charset=utf-8", Body: []byte(b.String())}, nil
}

// FileURL is the file at p as an address.
func FileURL(p string) string { return (&url.URL{Scheme: "file", Path: p}).String() }

// readData is what a data: address has in it.
func readData(u *url.URL) (*Response, error) {
	head, data, ok := strings.Cut(u.Opaque, ",")
	if !ok {
		return nil, errors.New("data: nothing in it")
	}
	data, err := url.PathUnescape(data)
	if err != nil {
		return nil, err
	}
	t, b64 := strings.CutSuffix(head, ";base64")
	if b64 {
		data = strings.Join(strings.Fields(data), "")
		b, err := base64.StdEncoding.DecodeString(data)
		if err != nil {
			b, err = base64.RawStdEncoding.DecodeString(data)
		}
		return &Response{URL: u, Type: t, Body: b}, err
	}
	return &Response{URL: u, Type: t, Body: []byte(data)}, nil
}

const search = "https://html.duckduckgo.com/html/?q="

// Address is what's typed as an address to go to: one written out, a
// site's name, a file's path; anything else is words to look for, on
// DuckDuckGo. "" is "".
func Address(s string) string {
	s = strings.TrimSpace(s)
	switch {
	case s == "":
		return ""
	case strings.HasPrefix(s, "/"):
		return FileURL(s)
	case LooksLikeAddress(s):
		if u, err := url.Parse(s); err == nil && knownScheme(u.Scheme) {
			return s
		}
		host := s
		if i := strings.IndexAny(s, "/?#"); i >= 0 {
			host = s[:i]
		}
		name, port, err := net.SplitHostPort(host)
		if err != nil {
			name = host
		}
		if net.ParseIP(name) != nil || name == "localhost" || strings.HasSuffix(name, ".local") || port != "" && port != "443" {
			return "http://" + s // at home, most likely: no certificate
		}
		return "https://" + s
	}
	return search + url.QueryEscape(s)
}

// Plain is addr, typed as line, by http, if it's to be tried so once https
// failed with err: nobody said https, and the site has none that works. ""
// if not.
func Plain(line, addr string, err error) string {
	rest, ok := strings.CutPrefix(addr, "https://")
	if !ok || strings.Contains(line, "://") || !LooksLikeAddress(strings.TrimSpace(line)) {
		return ""
	}
	for _, why := range []string{"x509: ", "tls: ", "connection refused"} {
		if strings.Contains(err.Error(), why) {
			return "http://" + rest
		}
	}
	return ""
}

func knownScheme(s string) bool {
	return s == "http" || s == "https" || s == "file" || s == "about"
}

// LooksLikeAddress says if s is an address rather than words.
func LooksLikeAddress(s string) bool {
	if s == "" || strings.ContainsAny(s, " \t") {
		return false
	}
	if u, err := url.Parse(s); err == nil && knownScheme(u.Scheme) && (u.Host != "" || u.Scheme == "file" || u.Opaque != "") {
		return true
	}
	if i := strings.IndexAny(s, "/?#"); i >= 0 {
		s = s[:i]
	}
	if name, _, err := net.SplitHostPort(s); err == nil {
		s = name
	}
	if s == "localhost" || net.ParseIP(s) != nil {
		return true
	}
	i := strings.LastIndexByte(s, '.')
	return i > 0 && i < len(s)-1 && !bytes.ContainsAny([]byte(s), `()[]{}"'<>,;`)
}

// Short is an address as it's shown: without what they all have.
func Short(addr string) string {
	s := strings.TrimPrefix(strings.TrimPrefix(addr, "https://"), "file://")
	if strings.HasPrefix(addr, "https://") && strings.Count(s, "/") == 1 {
		s = strings.TrimSuffix(s, "/")
	}
	if p, err := url.PathUnescape(s); err == nil {
		s = strings.Map(func(r rune) rune {
			if r < ' ' {
				return -1
			}
			return r
		}, p)
	}
	return s
}
