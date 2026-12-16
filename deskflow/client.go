// Package deskflow is a client of Deskflow's (and Barrier's, Input
// Leap's, Synergy's) server: a computer whose mouse, gone past the edge
// of its screen, comes to ours, and its keyboard with it. It speaks their
// protocol (version 1.6, which they all do) over TLS, and hands what
// comes to a Sink: evdev's key codes, the pointer's places. No screen and
// no devices here.
//
// The protocol: every message is its length (4 bytes, big endian), a
// code of four letters, and numbers (big endian) or strings (a length
// first). The server says hello, we answer with our screen's name, it
// asks for the screen's size (QINF), and from then on it talks: the
// pointer came (CINN) or left (COUT), moved, keys. It says it's alive
// every 3 s, and wants to hear the same back.
package deskflow

import (
	"bufio"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"sync"
	"sync/atomic"
	"time"
)

const (
	Port = 24800 // the server's, if it's not said

	major, minor = 1, 6 // what we speak: later ones add the languages, which we've no use for

	dialWait  = 10 * time.Second
	helloWait = 10 * time.Second
	writeWait = 10 * time.Second
	aliveRate = 3 * time.Second // the server's, unless its options say
	deadAfter = 3               // this many missed, and it's gone

	maxMessage = 4 << 20 // as the server has it: the clipboard's may be big
	keepOf     = 1 << 10 // what we read of one: ours are short, the rest is thrown away

	moveEvery = 8 * time.Millisecond // a gaming mouse says a thousand moves a second: no more than this of them

	repeatDelay = 400 * time.Millisecond // a key held, till it repeats,
	repeatEvery = 40 * time.Millisecond  // and then this often
)

// Sink is where the computer's keyboard and mouse go. It's called from
// the client's goroutines, one call at a time.
type Sink interface {
	// Enter is the pointer coming, at x, y; Leave is it gone (the keys
	// and buttons it held have been let up already).
	Enter(x, y int)
	Leave()
	// Key is a key (evdev's code): 1 down, 0 up, 2 repeated.
	Key(code uint16, value int32)
	Move(x, y int)
	MoveBy(dx, dy int) // the mouse alone, for a server told to lock it to the screen
	Button(n int, down bool)
	// Wheel is the wheel turned, in 120ths of a click: up and right more.
	Wheel(dx, dy int)
}

// The mouse's buttons.
const (
	Left = iota
	Right
	Middle
)

// Config is a client's: where to, and who we are.
type Config struct {
	Addr string // host:port
	Name string // our screen's, as the server's layout has it
	// Plain is without TLS: anyone on the network reads what's typed, and
	// anyone may say they're the server.
	Plain bool
	Cert  tls.Certificate // ours: the server may want to know us by it
	// Trust says whether the server with this fingerprint (SHA-256 of its
	// certificate) is the one; an error ends the connection, before
	// anything is said.
	Trust func(fp Fingerprint) error
	Sink  Sink
	Up    func() // it took us
	Log   func(format string, args ...any)
}

// What the server says no with.
var (
	ErrUnknown = errors.New("it has no screen by our name")
	ErrBusy    = errors.New("a screen by our name is connected already")
	// ErrShut is the server hanging up before its hello: with TLS, how it
	// says it doesn't trust our certificate.
	ErrShut = errors.New("it hung up at once")
)

// Fingerprint is a certificate's SHA-256, how Deskflow knows it.
type Fingerprint [sha256.Size]byte

// String is the fingerprint as Deskflow's window shows it: A1:B2:….
func (f Fingerprint) String() string {
	b := make([]byte, 0, 3*len(f))
	for i, c := range f {
		if i > 0 {
			b = append(b, ':')
		}
		b = fmt.Appendf(b, "%02X", c)
	}
	return string(b)
}

// FingerprintOf is a certificate's, as DER.
func FingerprintOf(der []byte) Fingerprint { return sha256.Sum256(der) }

// Client is one connection at a time to a server.
type Client struct {
	cfg  Config
	size atomic.Uint64 // the screen's, w<<32 | h

	wmu  sync.Mutex // the writing, and conn
	conn net.Conn

	stale atomic.Bool // the size was sent, its ack not here yet: the moves are the old one's

	mu      sync.Mutex // what's held, and the calls to the sink
	here    bool       // the pointer's on our screen
	held    map[uint16]uint16
	buttons map[int]bool
	keys    keyMap
	rep     uint16 // the button of the key repeating
	repT    *time.Timer
	repGen  int
	repeats bool // the server says the repeats itself
	moved   time.Time
	pend    *[2]int // a move held back,
	pendT   *time.Timer
}

// New is a client for a screen of w × h pixels.
func New(cfg Config, w, h int) *Client {
	if cfg.Log == nil {
		cfg.Log = func(string, ...any) {}
	}
	c := &Client{cfg: cfg}
	c.setSize(w, h)
	return c
}

// SetCert is our certificate, before Run.
func (c *Client) SetCert(cert tls.Certificate) { c.cfg.Cert = cert }

func (c *Client) setSize(w, h int) { c.size.Store(uint64(uint32(w))<<32 | uint64(uint32(h))) }

// Resize is the screen turned: the server is told, if it's there. It may
// wait for the network.
func (c *Client) Resize(w, h int) {
	old := c.size.Load()
	c.setSize(w, h)
	if c.size.Load() == old {
		return
	}
	c.wmu.Lock()
	up := c.conn != nil
	c.wmu.Unlock()
	if up {
		c.stale.Store(true)
		c.sendInfo()
	}
}

// Run connects and serves the connection till it's lost, or stop closes.
// What was held is let up whatever happens.
func (c *Client) Run(stop <-chan struct{}) error {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		select {
		case <-stop:
			cancel()
		case <-ctx.Done():
		}
	}()
	conn, err := c.dial(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	defer context.AfterFunc(ctx, func() { conn.Close() })()

	r := bufio.NewReader(conn)
	if err := c.hello(conn, r); err != nil {
		return err
	}
	c.reset()
	c.wmu.Lock()
	c.conn = conn
	c.wmu.Unlock()
	defer func() {
		c.wmu.Lock()
		c.conn = nil
		c.wmu.Unlock()
		c.leave()
	}()
	err = c.serve(conn, r)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return err
}

func (c *Client) dial(ctx context.Context) (net.Conn, error) {
	d := net.Dialer{Timeout: dialWait}
	conn, err := d.DialContext(ctx, "tcp", c.cfg.Addr)
	if err != nil || c.cfg.Plain {
		return conn, err
	}
	// The certificates are self-signed, both: they're known by their
	// fingerprints, the server's asked about here.
	tc := tls.Client(conn, &tls.Config{
		MinVersion:         tls.VersionTLS12,
		InsecureSkipVerify: true,
		VerifyConnection: func(st tls.ConnectionState) error {
			if len(st.PeerCertificates) == 0 {
				return errors.New("no certificate")
			}
			return c.cfg.Trust(FingerprintOf(st.PeerCertificates[0].Raw))
		},
		GetClientCertificate: func(*tls.CertificateRequestInfo) (*tls.Certificate, error) { return &c.cfg.Cert, nil },
	})
	hctx, cancel := context.WithTimeout(ctx, helloWait)
	defer cancel()
	if err := tc.HandshakeContext(hctx); err != nil {
		conn.Close()
		var rec tls.RecordHeaderError
		if errors.As(err, &rec) {
			return nil, fmt.Errorf("it doesn't speak TLS (%w)", err)
		}
		return nil, err
	}
	return tc, nil
}

// hello waits for the server's and says ours.
func (c *Client) hello(conn net.Conn, r *bufio.Reader) error {
	conn.SetDeadline(time.Now().Add(helloWait))
	defer conn.SetDeadline(time.Time{})
	m, err := readMessage(r)
	if err != nil {
		var ne net.Error
		if errors.As(err, &ne) && ne.Timeout() {
			return errors.New("it said nothing: is it Deskflow, with TLS off?")
		}
		return fmt.Errorf("%w (%v)", ErrShut, err)
	}
	if len(m) < 11 || string(m[:7]) != "Barrier" && string(m[:7]) != "Synergy" {
		return errors.New("it isn't Deskflow")
	}
	maj, min := binary.BigEndian.Uint16(m[7:]), binary.BigEndian.Uint16(m[9:])
	if maj != major || min < 3 { // 1.3 has the keepalives
		return fmt.Errorf("it speaks version %d.%d, not ours", maj, min)
	}
	if min > minor {
		min = minor
	}
	b := append([]byte(nil), m[:7]...)
	b = binary.BigEndian.AppendUint16(b, major)
	b = binary.BigEndian.AppendUint16(b, min)
	b = binary.BigEndian.AppendUint32(b, uint32(len(c.cfg.Name)))
	b = append(b, c.cfg.Name...)
	return writeMessage(conn, b)
}

// readMessage is the next message, no more of it than we'd use.
func readMessage(r *bufio.Reader) ([]byte, error) {
	var l [4]byte
	if _, err := io.ReadFull(r, l[:]); err != nil {
		return nil, err
	}
	n := int(binary.BigEndian.Uint32(l[:]))
	if n > maxMessage {
		return nil, fmt.Errorf("a message of %d bytes", n)
	}
	b := make([]byte, min(n, keepOf))
	if _, err := io.ReadFull(r, b); err != nil {
		return nil, err
	}
	if _, err := io.CopyN(io.Discard, r, int64(n-len(b))); err != nil {
		return nil, err
	}
	return b, nil
}

func writeMessage(w io.Writer, m []byte) error {
	_, err := w.Write(append(binary.BigEndian.AppendUint32(nil, uint32(len(m))), m...))
	return err
}

func (c *Client) send(m []byte) error {
	c.wmu.Lock()
	defer c.wmu.Unlock()
	if c.conn == nil {
		return net.ErrClosed
	}
	c.conn.SetWriteDeadline(time.Now().Add(writeWait))
	return writeMessage(c.conn, m)
}

// sendInfo says how big the screen is (its corner at 0, 0), and where
// the pointer is, which the server makes nothing of: mid-screen.
func (c *Client) sendInfo() error {
	s := c.size.Load()
	w, h := uint16(s>>32), uint16(s)
	b := []byte("DINF")
	for _, v := range []uint16{0, 0, w, h, 0, w / 2, h / 2} {
		b = binary.BigEndian.AppendUint16(b, v)
	}
	return c.send(b)
}

// serve takes the server's messages till there are no more.
func (c *Client) serve(conn net.Conn, r *bufio.Reader) error {
	alive := aliveRate
	up := false
	for {
		if alive > 0 {
			conn.SetReadDeadline(time.Now().Add(deadAfter * alive))
		} else {
			conn.SetReadDeadline(time.Time{})
		}
		m, err := readMessage(r)
		if err != nil {
			var ne net.Error
			if errors.As(err, &ne) && ne.Timeout() {
				return errors.New("it stopped answering")
			}
			if errors.Is(err, io.EOF) {
				return errors.New("it closed the connection")
			}
			return err
		}
		if len(m) < 4 {
			return fmt.Errorf("a message of %d bytes", len(m))
		}
		code, args := string(m[:4]), args(m[4:])
		switch code {
		case "QINF":
			err = c.sendInfo()
		case "CIAK":
			c.stale.Store(false)
		case "CALV":
			err = c.send([]byte("CALV"))
		case "CROP":
			alive = aliveRate
		case "DSOP": // it took us
			if ms, ok := heartbeat(args); ok {
				alive = time.Duration(ms) * time.Millisecond
			}
			if !up && c.cfg.Up != nil {
				c.cfg.Up()
			}
			up = true
		case "CBYE":
			return errors.New("it said bye")
		case "EUNK":
			return ErrUnknown
		case "EBSY":
			return ErrBusy
		case "EICV":
			return errors.New("it wants another version of the protocol")
		case "EBAD":
			return errors.New("it didn't understand us")
		default:
			c.input(code, args)
		}
		if err != nil {
			return err
		}
	}
}

// args are a message's numbers: i's, of two bytes each; 0 past its end.
type args []byte

func (a args) at(i int) uint16 {
	if len(a) < 2*i+2 {
		return 0
	}
	return binary.BigEndian.Uint16(a[2*i:])
}

func (a args) int(i int) int { return int(int16(a.at(i))) }

// heartbeat is how often the server says it's alive, if its options say:
// pairs of a name and a number, four bytes each, their count before them.
func heartbeat(a args) (ms uint32, ok bool) {
	if len(a) < 4 {
		return 0, false
	}
	for a = a[4:]; len(a) >= 8; a = a[8:] {
		if string(a[:4]) == "HART" {
			return min(binary.BigEndian.Uint32(a[4:]), 10*60*1000), true
		}
	}
	return 0, false
}

// input is the keyboard and the mouse. What we don't know of (the
// clipboard, the screen saver, files dragged) is nothing.
func (c *Client) input(code string, a args) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if code == "CINN" {
		c.leaveLocked() // it never said it left
		c.here = true
		c.cfg.Sink.Enter(a.int(0), a.int(1))
		return
	}
	if !c.here {
		return
	}
	switch code {
	case "DMMV":
		if !c.stale.Load() {
			c.move(a.int(0), a.int(1))
		}
		return
	}
	c.flushMove() // where it was first
	switch code {
	case "COUT":
		c.leaveLocked()
	case "DMRM":
		c.cfg.Sink.MoveBy(a.int(0), a.int(1))
	case "DMDN", "DMUP":
		n, ok := -1, len(a) > 0
		if ok {
			n, ok = map[byte]int{1: Left, 2: Middle, 3: Right}[a[0]]
		}
		if down := code == "DMDN"; ok && c.buttons[n] != down {
			c.buttons[n] = down
			c.cfg.Sink.Button(n, down)
		}
	case "DMWM":
		c.cfg.Sink.Wheel(a.int(0), a.int(1))
	case "DKDN", "DKDL": // the key's meaning, the modifiers, the key itself (and from 1.8, a language)
		c.keyDown(a.at(0), a.at(2))
	case "DKRP": // … and how many times, before the key
		if k, ok := c.held[a.at(3)]; ok {
			c.repeats = true // it says them all, then: ours stop
			c.stopRepeat()
			for range min(a.int(2), 4) {
				c.cfg.Sink.Key(k, 2)
			}
		}
	case "DKUP": // the key says which: its meaning may be another by now, with Shift up before it
		button := a.at(2)
		if k, ok := c.held[button]; ok {
			delete(c.held, button)
			if c.rep == button {
				c.stopRepeat()
			}
			c.cfg.Sink.Key(k, 0)
		}
	}
}

func (c *Client) keyDown(id, button uint16) {
	if _, ok := c.held[button]; ok { // some servers say a repeat so
		return
	}
	k := c.keys.code(id, button)
	if k == 0 {
		c.cfg.Log("no key for %#04x (its key %d)", id, button)
		return
	}
	c.held[button] = k
	c.cfg.Sink.Key(k, 1)
	c.stopRepeat()
	if !c.repeats && !modifier(k) {
		c.rep = button
		c.repeatAfter(repeatDelay)
	}
}

// repeatAfter repeats the key held, d from now and on. A server on
// Wayland says nothing of repeats; one that does has its own (DKRP).
func (c *Client) repeatAfter(d time.Duration) {
	gen := c.repGen
	c.repT = time.AfterFunc(d, func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		if gen != c.repGen {
			return
		}
		c.cfg.Sink.Key(c.held[c.rep], 2)
		c.repeatAfter(repeatEvery)
	})
}

func (c *Client) stopRepeat() {
	c.repGen++ // one on its way too
	c.rep = 0
	if c.repT != nil {
		c.repT.Stop()
	}
}

// move is the pointer at x, y: now, or with the next ones, if they come
// quicker than anyone looks.
func (c *Client) move(x, y int) {
	if wait := moveEvery - time.Since(c.moved); wait > 0 {
		if c.pend == nil {
			c.pendT = time.AfterFunc(wait, func() {
				c.mu.Lock()
				defer c.mu.Unlock()
				c.flushMove()
			})
		}
		c.pend = &[2]int{x, y}
		return
	}
	c.moved = time.Now()
	c.cfg.Sink.Move(x, y)
}

func (c *Client) flushMove() {
	if p := c.pend; p != nil {
		c.pend = nil
		c.pendT.Stop()
		c.moved = time.Now()
		c.cfg.Sink.Move(p[0], p[1])
	}
}

// reset is a new connection, nothing held.
func (c *Client) reset() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.here, c.repeats, c.pend = false, false, nil
	c.held, c.buttons, c.keys = map[uint16]uint16{}, map[int]bool{}, keyMap{}
	c.stale.Store(false)
}

func (c *Client) leave() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.leaveLocked()
}

// leaveLocked lets up all that's held: what goes up on the computer's
// screen after this, we don't hear of.
func (c *Client) leaveLocked() {
	if !c.here {
		return
	}
	c.flushMove()
	c.stopRepeat()
	for b, k := range c.held {
		delete(c.held, b)
		c.cfg.Sink.Key(k, 0)
	}
	for n, down := range c.buttons {
		delete(c.buttons, n)
		if down {
			c.cfg.Sink.Button(n, false)
		}
	}
	c.here = false
	c.cfg.Sink.Leave()
}
