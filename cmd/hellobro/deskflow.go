package main

// A computer's mouse and keyboard here, through Deskflow (or Barrier,
// Input Leap: one protocol): its mouse gone past its screen's edge is our
// pointer, and what's typed there comes here, till it goes back. The
// computer runs the server, with a screen by our name in its layout; we
// call it (the deskflow package), while Settings has it on and the Kobo
// is awake. deskflow.conf, next to us, says where:
//
//	192.168.1.5[:port]  [our screen's name, kobo]  [plain]
//
// What types here can do all a keyboard can, a root shell among it, so
// the computer is known by its certificate: the first time, its
// fingerprint is asked about on the screen, and kept (deskflow_known).
// Deskflow knows us the same way, by ours (deskflow.pem, made here), and
// asks there. plain is without any of it.

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"math/big"
	"net"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"hellobro/deskflow"
	"hellobro/kobo"
)

const (
	deskConfTxt  = "deskflow.conf"
	deskKnownTxt = "deskflow_known"
	deskPem      = "deskflow.pem"

	deskRetryMin = 5 * time.Second
	deskRetryMax = time.Minute
	deskRetryYou = 10 * time.Second // it's someone at the computer we wait for
)

const deskConfHead = `# hellobro and Deskflow: the computer whose mouse and keyboard come here,
#   address[:port]  [this screen's name there, kobo]  [plain]
# plain is without TLS: what's typed can be read by anyone on the network.
`

type deskConf struct {
	addr  string // host:port
	name  string
	plain bool
}

type deskState struct {
	stop   chan struct{} // closed to end it
	client *deskflow.Client
	w, h   int // the screen, as the client has it
	conf   deskConf
	status string // how it is, for Settings
	here   bool   // the computer's pointer is here, and its keyboard
}

var deskNameRe = regexp.MustCompile(`^\w([\w.-]{0,62}\w)?$`)

// parseDesk reads deskflow.conf: its one line that's no comment.
func parseDesk(conf string) (deskConf, error) {
	for _, line := range strings.Split(conf, "\n") {
		line, _, _ = strings.Cut(line, "#")
		f := strings.Fields(line)
		if len(f) == 0 {
			continue
		}
		c := deskConf{addr: f[0], name: "kobo"}
		host, port, err := net.SplitHostPort(c.addr)
		if err != nil { // no port
			host, port = strings.Trim(c.addr, "[]"), strconv.Itoa(deskflow.Port)
		}
		if n, err := strconv.Atoi(port); err != nil || n < 1 || n > 65535 || host == "" || strings.ContainsAny(host, "/@") {
			return deskConf{}, fmt.Errorf("%q isn't an address", f[0])
		}
		c.addr = net.JoinHostPort(host, port)
		for _, w := range f[1:] {
			switch {
			case w == "plain":
				c.plain = true
			case !deskNameRe.MatchString(w):
				return deskConf{}, fmt.Errorf("%q isn't a screen's name", w)
			default:
				c.name = w
			}
		}
		return c, nil
	}
	return deskConf{}, errDeskNowhere
}

var errDeskNowhere = errors.New("which computer? tap to say")

// String is c as deskflow.conf has it.
func (c deskConf) String() string {
	s := c.addr
	if h, p, _ := net.SplitHostPort(c.addr); p == strconv.Itoa(deskflow.Port) && !strings.Contains(h, ":") {
		s = h
	}
	if c.name != "kobo" {
		s += "  " + c.name
	}
	if c.plain {
		s += "  plain"
	}
	return s
}

func loadDesk() (deskConf, error) {
	b, err := os.ReadFile(kobo.AppFile(deskConfTxt))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return deskConf{}, err
	}
	return parseDesk(string(b))
}

// deskApply starts or stops it as the setting says.
func (a *bro) deskApply() {
	d := &a.desk
	on := a.setting("deskflow") == "on"
	switch {
	case !on && d.stop != nil:
		a.deskStop()
		log.Print("deskflow: off")
	case on && d.stop == nil && !a.slp.asleep && a.C.Gray != nil: // not before there's a screen
		c, err := loadDesk()
		if err != nil {
			d.status = err.Error()
			break
		}
		log.Printf("deskflow: on, %s", c)
		size := a.C.Bounds().Size()
		d.conf, d.status, d.stop = c, "connecting…", make(chan struct{})
		d.w, d.h = size.X, size.Y
		r := &deskRun{a: a, conf: c, stop: d.stop}
		d.client = deskflow.New(deskflow.Config{
			Addr: c.addr, Name: c.name, Plain: c.plain, Trust: r.trust,
			Sink: deskSink{a.Remote("Deskflow"), r}, Up: r.up,
			Log: func(f string, v ...any) { log.Printf("deskflow: "+f, v...) },
		}, d.w, d.h)
		r.client = d.client
		go r.run()
	}
	a.drawSettings()
}

// deskStop ends it: what's held is let up, the pointer goes.
func (a *bro) deskStop() {
	d := &a.desk
	if d.stop == nil {
		return
	}
	close(d.stop)
	*d = deskState{}
	a.vk.since = time.Now()
}

// deskLaid is the screen laid out: there, the first time, or turned,
// which the computer is told.
func (a *bro) deskLaid() {
	d := &a.desk
	if d.client == nil {
		a.deskApply()
		return
	}
	if s := a.C.Bounds().Size(); s.X != d.w || s.Y != d.h {
		d.w, d.h = s.X, s.Y
		go d.client.Resize(d.w, d.h)
	}
}

// deskShown is how it is, for the settings' row.
func (a *bro) deskShown() string {
	d := &a.desk
	c, err := loadDesk()
	switch {
	case err != nil:
		return err.Error()
	case d.stop == nil:
		return c.String()
	}
	return d.conf.String() + ": " + d.status
}

// deskAsk asks which computer.
func (a *bro) deskAsk() {
	was := ""
	if c, err := loadDesk(); err == nil {
		was = c.String()
	}
	a.askText("Deskflow: which computer?",
		"Its address, as 192.168.1.5. Deskflow there is the server, with a screen called kobo in its layout (another name: say it after the address).",
		"address  [name]", was, "connect", func(text string) {
			c, err := parseDesk(text)
			if err == nil {
				err = writeAtomic(kobo.AppFile(deskConfTxt), []byte(deskConfHead+c.String()+"\n"))
			}
			if err != nil {
				a.Toast("Deskflow: "+err.Error(), 5*time.Second)
				return
			}
			a.deskStop()
			a.setSettingTo("deskflow", "on")
			a.deskApply()
		})
}

// hasKeyboard says whether there's one to type on: ours, or the
// computer's, while it's here.
func (a *bro) hasKeyboard() bool { return a.Keyboard != "" || a.desk.here }

// --- the connection, on its own goroutine ---

type deskRun struct {
	a      *bro
	conf   deskConf
	client *deskflow.Client
	stop   chan struct{}
}

// deskSink is where the computer's keys and moves go, and who hears that
// they come.
type deskSink struct {
	*kobo.Remote
	r *deskRun
}

func (s deskSink) Enter(x, y int) {
	s.r.do(func(d *deskState) { d.here = true })
	s.Remote.Enter(x, y)
}

func (s deskSink) Leave() {
	s.Remote.Leave()
	s.r.do(func(d *deskState) {
		d.here = false
		s.r.a.vk.since = time.Now()
	})
}

// do runs f on the UI loop, if we're still the one that's on.
func (r *deskRun) do(f func(d *deskState)) {
	r.a.Do(func() {
		if r.a.desk.stop == r.stop {
			f(&r.a.desk)
		}
	})
}

func (r *deskRun) say(status string) {
	r.do(func(d *deskState) {
		d.status = status
		r.a.drawSettings()
	})
}

func (r *deskRun) up() {
	log.Printf("deskflow: connected to %s", r.conf.addr)
	r.say("connected")
}

// untrusted is a server whose fingerprint isn't kept.
type untrusted struct{ fp deskflow.Fingerprint }

func (untrusted) Error() string { return "its certificate isn't trusted" }

func (r *deskRun) trust(fp deskflow.Fingerprint) error {
	if known, _ := deskKnown(r.conf.addr, fp); known {
		return nil
	}
	return untrusted{fp}
}

// deskKnown says whether the fingerprint is kept, and if not, whether
// another is for that address.
func deskKnown(addr string, fp deskflow.Fingerprint) (known, other bool) {
	b, _ := os.ReadFile(kobo.AppFile(deskKnownTxt))
	for _, line := range strings.Split(string(b), "\n") {
		if f := strings.Fields(line); len(f) == 2 {
			known = known || f[1] == fp.String() // the computer, whatever its address is today
			other = other || f[0] == addr && f[1] != fp.String()
		}
	}
	return known, other && !known
}

// deskKeep keeps the fingerprint as that address's, and no other for it.
func deskKeep(addr string, fp deskflow.Fingerprint) error {
	path := kobo.AppFile(deskKnownTxt)
	b, _ := os.ReadFile(path)
	var out strings.Builder
	for _, line := range strings.Split(string(b), "\n") {
		if f := strings.Fields(line); len(f) == 2 && f[0] != addr {
			out.WriteString(line + "\n")
		}
	}
	fmt.Fprintf(&out, "%s %s\n", addr, fp)
	return writeAtomic(path, []byte(out.String()))
}

// run keeps it connected till it's stopped, or told no.
func (r *deskRun) run() {
	mine := ""
	if !r.conf.plain {
		cert, err := deskCert(kobo.AppFile(deskPem))
		if err != nil {
			log.Printf("deskflow: our certificate: %v", err)
			r.say("no certificate of our own: " + err.Error())
			return
		}
		r.client.SetCert(cert)
		mine = deskflow.FingerprintOf(cert.Certificate[0]).String()
		log.Printf("deskflow: our fingerprint is %s", mine)
	}
	wait := deskRetryMin
	for {
		start := time.Now()
		err := r.client.Run(r.stop)
		select {
		case <-r.stop:
			return
		default:
		}
		if time.Since(start) > 2*deskRetryMax { // it was up a good while: try again soon
			wait = deskRetryMin
		}
		next, why := wait, err.Error()
		var un untrusted
		switch {
		case errors.As(err, &un):
			r.say("trust it? (the question)")
			switch r.ask(un.fp) {
			case "yes":
				continue
			case "no":
				r.say("not trusted: off and on again asks again")
				return
			}
			next, why = deskRetryYou, "not trusted yet"
		case errors.Is(err, deskflow.ErrShut) && mine != "":
			next, why = deskRetryYou, "it hung up: allow this Kobo in Deskflow there, its fingerprint "+mine[:11]+"…"+mine[len(mine)-11:]
		case errors.Is(err, deskflow.ErrUnknown):
			next, why = deskRetryYou, "there's no screen called "+r.conf.name+" in its layout: add one there"
		default:
			wait = min(2*wait, deskRetryMax)
		}
		log.Printf("deskflow: %v; again in %v", err, next)
		r.say(why + " (trying again)")
		select {
		case <-r.stop:
			return
		case <-time.After(next):
		}
	}
}

// ask asks on the screen whether the server with this fingerprint is the
// computer meant, and keeps it: "yes", "no", or "" for not now. It comes
// unasked, mid-typing maybe: as with another device's keys (askKeys),
// Enter says no, and the keys wait a moment.
func (r *deskRun) ask(fp deskflow.Fingerprint) string {
	a := r.a
	answer := make(chan string, 1)
	var q *askBox
	r.do(func(*deskState) {
		if a.Locked() || a.asking != nil || a.slp.asleep {
			answer <- ""
			return
		}
		_, other := deskKnown(r.conf.addr, fp)
		title, was := "Trust this computer to type here?", ""
		if other {
			title, was = "NOT the computer trusted before", "The one at this address had another certificate: made again there, or it's someone else. "
		}
		s := fp.String()
		a.choose(title, was+"Deskflow at "+r.conf.addr+" has the fingerprint "+s[:47]+" "+s[48:]+" (Deskflow there shows its own: the same?). Trusted, its keyboard and mouse do here whatever yours can, a shell too.",
			askOpt{"trust it", "", func() {
				if err := deskKeep(r.conf.addr, fp); err != nil {
					log.Printf("deskflow: %v", err)
				}
				answer <- "yes"
			}}, askOpt{"no", "n", func() { answer <- "no" }})
		q = a.asking
		q.sel, q.keysAt = 1, time.Now().Add(askKeysCalm)
		a.drawAsk()
	})
	var got string
	select {
	case got = <-answer:
		log.Printf("deskflow: trust %s at %s: %q", fp, r.conf.addr, got)
		return got
	case <-r.stop:
	case <-time.After(askKeysWait):
	}
	a.Do(func() {
		if q != nil && a.asking == q {
			a.answer(-1)
		}
	})
	return ""
}

// deskCert is our certificate, made the first time.
func deskCert(path string) (tls.Certificate, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		if b, err = newDeskCert(); err == nil {
			err = os.WriteFile(path, b, 0o600)
		}
	}
	if err != nil {
		return tls.Certificate{}, err
	}
	return tls.X509KeyPair(b, b)
}

// newDeskCert makes one, self-signed, with its key, as PEM. Deskflow
// knows it by its fingerprint: the dates are only there to be wide, the
// Kobo's clock may be anywhere.
func newDeskCert() ([]byte, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 120))
	if err != nil {
		return nil, err
	}
	tpl := &x509.Certificate{
		SerialNumber: serial, Subject: pkix.Name{CommonName: "hellobro"},
		NotBefore: time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC), NotAfter: time.Date(2049, 1, 1, 0, 0, 0, 0, time.UTC),
	}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &key.PublicKey, key)
	if err != nil {
		return nil, err
	}
	kder, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return nil, err
	}
	var out bytes.Buffer
	pem.Encode(&out, &pem.Block{Type: "CERTIFICATE", Bytes: der})
	pem.Encode(&out, &pem.Block{Type: "PRIVATE KEY", Bytes: kder})
	return out.Bytes(), nil
}
