package deskflow

import (
	"bufio"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/binary"
	"errors"
	"fmt"
	"math/big"
	"net"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

// heard is a Sink that writes down what comes.
type heard struct {
	mu  sync.Mutex
	got []string
}

func (h *heard) say(f string, a ...any) {
	h.mu.Lock()
	h.got = append(h.got, fmt.Sprintf(f, a...))
	h.mu.Unlock()
}
func (h *heard) Enter(x, y int)          { h.say("enter %d,%d", x, y) }
func (h *heard) Leave()                  { h.say("leave") }
func (h *heard) Key(c uint16, v int32)   { h.say("key %d %d", c, v) }
func (h *heard) Move(x, y int)           { h.say("move %d,%d", x, y) }
func (h *heard) MoveBy(dx, dy int)       { h.say("by %d,%d", dx, dy) }
func (h *heard) Button(n int, down bool) { h.say("button %d %v", n, down) }
func (h *heard) Wheel(dx, dy int)        { h.say("wheel %d,%d", dx, dy) }
func (h *heard) list() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]string(nil), h.got...)
}

func testCert(t *testing.T) tls.Certificate {
	t.Helper()
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tpl := &x509.Certificate{SerialNumber: big.NewInt(1), NotAfter: time.Now().Add(time.Hour)}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &k.PublicKey, k)
	if err != nil {
		t.Fatal(err)
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: k}
}

// server is the other end: it takes one connection and says hello.
type server struct {
	t *testing.T
	net.Conn
	r *bufio.Reader
}

// msg is a message: its code, its bytes or numbers.
func msg(code string, vs ...any) []byte {
	b := []byte(code)
	for _, v := range vs {
		switch v := v.(type) {
		case byte:
			b = append(b, v)
		case int:
			b = binary.BigEndian.AppendUint16(b, uint16(v))
		case rune:
			b = binary.BigEndian.AppendUint16(b, uint16(v))
		case uint32:
			b = binary.BigEndian.AppendUint32(b, v)
		case string:
			b = append(binary.BigEndian.AppendUint32(b, uint32(len(v))), v...)
		default:
			panic(fmt.Sprintf("%T in a message", v))
		}
	}
	return b
}

func (s *server) say(m []byte) {
	s.t.Helper()
	if err := writeMessage(s, m); err != nil {
		s.t.Fatal(err)
	}
}

func (s *server) hear(want []byte) {
	s.t.Helper()
	s.SetReadDeadline(time.Now().Add(5 * time.Second))
	got, err := readMessage(s.r)
	if err != nil || string(got) != string(want) {
		s.t.Fatalf("heard %q (%v), want %q", got, err, want)
	}
}

// meet starts a client and does the server's side of the hello.
func meet(t *testing.T, cfg Config, h *heard) (*server, *Client, chan error, chan struct{}) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	cfg.Addr, cfg.Name, cfg.Plain, cfg.Sink = ln.Addr().String(), "kobo", true, h
	c := New(cfg, 1404, 1872)
	done, stop := make(chan error, 1), make(chan struct{})
	go func() { done <- c.Run(stop) }()
	conn, err := ln.Accept()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	s := &server{t, conn, bufio.NewReader(conn)}
	s.say(append([]byte("Barrier"), 0, 1, 0, 8))
	s.hear(append([]byte("Barrier"), 0, 1, 0, 6, 0, 0, 0, 4, 'k', 'o', 'b', 'o'))
	s.say(msg("QINF"))
	s.hear(msg("DINF", 0, 0, 1404, 1872, 0, 702, 936))
	s.say(msg("CIAK"))
	s.say(msg("CROP"))
	s.say(msg("DSOP", uint32(0)))
	return s, c, done, stop
}

// settle has the server ask and hear: all before it was taken.
func (s *server) settle() {
	s.t.Helper()
	s.say(msg("CALV"))
	s.hear(msg("CALV"))
}

func TestInput(t *testing.T) {
	h := &heard{}
	s, _, _, stop := meet(t, Config{}, h)
	defer close(stop)
	s.say(msg("DMMV", 5, 5)) // not here yet: not ours
	s.say(msg("DCLP", byte(0), uint32(0), byte(2), strings.Repeat("clip", 5000)))
	s.say(msg("CINN", 0, 300, uint32(1), 0))
	s.say(msg("DMMV", 10, 310))
	s.say(msg("DMDN", byte(1)))
	s.say(msg("DMUP", byte(1)))
	s.say(msg("DMDN", byte(3)))
	s.say(msg("DMUP", byte(3)))
	s.say(msg("DMWM", 0, -120))
	s.say(msg("DMRM", -3, 4))
	s.say(msg("DKDN", 0xEFE1, 0, 50)) // Shift, a, the a up as "a" with Shift up before it
	s.say(msg("DKDN", 'A', 1, 38))
	s.say(msg("DKUP", 0xEFE1, 1, 50))
	s.say(msg("DKUP", 'a', 0, 38))
	s.say(msg("DKUP", 'b', 0, 56)) // never went down
	s.say(msg("COUT"))
	s.say(msg("DKDN", 'a', 0, 38)) // gone: not ours
	s.settle()
	want := []string{"enter 0,300", "move 10,310", "button 0 true", "button 0 false", "button 1 true", "button 1 false",
		"wheel 0,-120", "by -3,4", "key 42 1", "key 30 1", "key 42 0", "key 30 0", "leave"}
	if got := h.list(); !reflect.DeepEqual(got, want) {
		t.Errorf("got  %v\nwant %v", got, want)
	}
}

// What's held is let up when the pointer leaves, and when the connection
// drops: what goes up after, nobody says.
func TestLetUp(t *testing.T) {
	for _, how := range []string{"leaves", "drops", "stops"} {
		h := &heard{}
		s, _, done, stop := meet(t, Config{}, h)
		s.say(msg("CINN", 0, 0, uint32(1), 0))
		s.say(msg("DKDN", 0xEFE3, 0, 37)) // Ctrl
		s.say(msg("DMDN", byte(1)))
		s.settle()
		switch how {
		case "leaves":
			s.say(msg("COUT"))
			s.settle()
			close(stop)
			<-done
		case "drops":
			s.Close()
			<-done
		case "stops":
			close(stop)
			<-done
		}
		want := []string{"enter 0,0", "key 29 1", "button 0 true", "key 29 0", "button 0 false", "leave"}
		if got := h.list(); !reflect.DeepEqual(got, want) {
			t.Errorf("%s: got %v, want %v", how, got, want)
		}
	}
}

// A key held repeats by itself, till it's up; a server that says the
// repeats has only its own.
func TestRepeat(t *testing.T) {
	h := &heard{}
	s, _, _, stop := meet(t, Config{}, h)
	defer close(stop)
	s.say(msg("CINN", 0, 0, uint32(1), 0))
	s.say(msg("DKDN", 0xEFE1, 0, 50)) // a modifier doesn't
	s.say(msg("DKDN", 0xEF54, 0, 116))
	time.Sleep(repeatDelay + 5*repeatEvery)
	s.say(msg("DKUP", 0xEF54, 0, 116))
	s.settle()
	got := h.list()
	n := 0
	for _, g := range got {
		if g == "key 108 2" {
			n++
		}
	}
	if n < 2 || n > 7 || got[len(got)-1] != "key 108 0" {
		t.Errorf("%d repeats: %v", n, got)
	}
	s.say(msg("DKDN", 0xEF54, 0, 116))
	s.say(msg("DKRP", 0xEF54, 0, 1, 116))
	s.settle()
	before := len(h.list())
	time.Sleep(repeatDelay + 3*repeatEvery)
	if got := h.list()[before:]; len(got) > 0 {
		t.Errorf("the server's repeats, and ours too: %v", got)
	}
}

// A thousand moves a second are fewer, the last one among them, and
// where it was comes before a click.
func TestMovesThinned(t *testing.T) {
	h := &heard{}
	s, _, _, stop := meet(t, Config{}, h)
	defer close(stop)
	s.say(msg("CINN", 0, 0, uint32(1), 0))
	for i := range 200 {
		s.say(msg("DMMV", i, i))
	}
	s.say(msg("DMDN", byte(1)))
	s.settle()
	got := h.list()
	if len(got) > 150 || got[len(got)-2] != "move 199,199" || got[len(got)-1] != "button 0 true" {
		t.Errorf("%d heard, the last %v", len(got), got[max(0, len(got)-3):])
	}
}

// Turned, the server hears the new size, and the moves in the old one's
// are nobody's till it says it has.
func TestResize(t *testing.T) {
	h := &heard{}
	s, c, _, stop := meet(t, Config{}, h)
	defer close(stop)
	s.say(msg("CINN", 0, 0, uint32(1), 0))
	s.settle()
	c.Resize(1404, 1872) // as it was
	c.Resize(1872, 1404)
	s.hear(msg("DINF", 0, 0, 1872, 1404, 0, 936, 702))
	s.say(msg("DMMV", 1, 1))
	s.say(msg("CIAK"))
	s.say(msg("DMMV", 2, 2))
	s.settle()
	if got, want := h.list(), []string{"enter 0,0", "move 2,2"}; !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

func TestRefused(t *testing.T) {
	for _, c := range []struct {
		m    []byte
		want error
	}{{msg("EUNK"), ErrUnknown}, {msg("EBSY"), ErrBusy}} {
		s, _, done, _ := meet(t, Config{}, &heard{})
		s.say(c.m)
		if err := <-done; !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", c.m, err, c.want)
		}
	}
}

// Over TLS the server's certificate is asked about before anything is
// said, and it gets ours.
func TestTLS(t *testing.T) {
	srvCert, ourCert := testCert(t), testCert(t)
	for _, trusted := range []bool{true, false} {
		ln, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{Certificates: []tls.Certificate{srvCert}, ClientAuth: tls.RequireAnyClientCert})
		if err != nil {
			t.Fatal(err)
		}
		defer ln.Close()
		no := errors.New("not trusted")
		var asked Fingerprint
		c := New(Config{Addr: ln.Addr().String(), Name: "kobo", Cert: ourCert, Sink: &heard{}, Trust: func(fp Fingerprint) error {
			asked = fp
			if trusted {
				return nil
			}
			return no
		}}, 100, 200)
		done, stop := make(chan error, 1), make(chan struct{})
		go func() { done <- c.Run(stop) }()
		conn, err := ln.Accept()
		if err != nil {
			t.Fatal(err)
		}
		tc := conn.(*tls.Conn)
		herr := tc.Handshake()
		if trusted {
			if herr != nil {
				t.Fatal(herr)
			}
			if got := FingerprintOf(tc.ConnectionState().PeerCertificates[0].Raw); got != FingerprintOf(ourCert.Certificate[0]) {
				t.Errorf("the server saw %v", got)
			}
			conn.Close() // how it says it doesn't trust us
			if err := <-done; !errors.Is(err, ErrShut) {
				t.Errorf("hung up on: %v, want %v", err, ErrShut)
			}
		} else if err := <-done; !errors.Is(err, no) {
			t.Errorf("a server we don't trust: %v", err)
		}
		if asked != FingerprintOf(srvCert.Certificate[0]) {
			t.Errorf("asked about %v", asked)
		}
	}
}

func TestKeys(t *testing.T) {
	type key struct{ id, button, want uint16 }
	for _, c := range []struct {
		name string
		keys []key
	}{
		{"linux", []key{
			{'a', 38, 30}, {'A', 38, 30}, {'!', 10, 2}, {0xEF0D, 36, 28}, {0xEF51, 113, 105}, {0xEFBE, 67, 59}, {0xEFC9, 96, 88},
			{0x0444, 38, 30}, // ф, where a is
			{0xEE20, 23, 15}, // Shift+Tab
			{0xEF1B, 66, 1},  // Caps Lock made Escape there
			{0xEFEB, 133, 125}, {0xEFB7, 79, 8}, {'|', 51, 43}, {0xE0AE, 122, 114},
		}},
		{"linux, a letter of another alphabet first", []key{{0x0444, 38, 30}}},
		{"linux, german", []key{{0xEF0D, 36, 28}, {'z', 29, 21}, {0xF6, 47, 39}}},
		{"windows", []key{{'a', 30, 30}, {0x0444, 30, 30}, {0xEF0D, 28, 28}, {0xEF51, 0x14b, 105}}},
		{"mac", []key{{'a', 1, 30}, {'s', 2, 31}, {0xEF0D, 37, 28}, {' ', 50, 57}}},
	} {
		var m keyMap
		for _, k := range c.keys {
			if got := m.code(k.id, k.button); got != k.want {
				t.Errorf("%s: %#x, its key %d: %d, want %d", c.name, k.id, k.button, got, k.want)
			}
		}
	}
}

func TestHeartbeat(t *testing.T) {
	opt := func(b ...byte) args { return append(args{0, 0, 0, byte(len(b) / 4)}, b...) }
	for _, c := range []struct {
		a  args
		ms uint32
		ok bool
	}{
		{nil, 0, false},
		{opt(), 0, false},
		{opt('H', 'D', 'C', 'L', 0, 0, 0, 1, 'H', 'A', 'R', 'T', 0, 0, 0x13, 0x88), 5000, true},
		{opt('H', 'A', 'R', 'T'), 0, false},
	} {
		if ms, ok := heartbeat(c.a); ms != c.ms || ok != c.ok {
			t.Errorf("%v: %d %v, want %d %v", c.a, ms, ok, c.ms, c.ok)
		}
	}
}
