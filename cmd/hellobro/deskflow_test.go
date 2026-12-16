package main

import (
	"os"
	"path/filepath"
	"testing"

	"hellobro/deskflow"
	"hellobro/kobo"
)

func TestParseDesk(t *testing.T) {
	for _, c := range []struct {
		conf string
		want deskConf
		back string // as it's written again; "" for a conf that's wrong
	}{
		{deskConfHead + "192.168.1.5\n", deskConf{"192.168.1.5:24800", "kobo", false}, "192.168.1.5"},
		{"pc.lan:24801 elipsa # the desk's", deskConf{"pc.lan:24801", "elipsa", false}, "pc.lan:24801  elipsa"},
		{"10.0.0.2 plain", deskConf{"10.0.0.2:24800", "kobo", true}, "10.0.0.2  plain"},
		{"fe80::1 a plain", deskConf{"[fe80::1]:24800", "a", true}, "[fe80::1]:24800  a  plain"},
		{"me@host", deskConf{}, ""},
		{"host:0", deskConf{}, ""},
		{"host my/screen", deskConf{}, ""},
		{deskConfHead, deskConf{}, ""},
	} {
		got, err := parseDesk(c.conf)
		if (err != nil) != (c.back == "") || got != c.want {
			t.Errorf("%q: %+v, %v; want %+v", c.conf, got, err, c.want)
			continue
		}
		if err == nil {
			if got.String() != c.back {
				t.Errorf("%q is written %q, want %q", c.conf, got, c.back)
			}
			if again, err := parseDesk(got.String()); again != got || err != nil {
				t.Errorf("%q, read again: %+v, %v", got, again, err)
			}
		}
	}
}

// A computer's known by its certificate wherever it is; another one at
// its address is said to be another.
func TestDeskKnown(t *testing.T) {
	path := kobo.AppFile(deskKnownTxt)
	os.Remove(path)
	t.Cleanup(func() { os.Remove(path) })
	a, b := deskflow.FingerprintOf([]byte("a")), deskflow.FingerprintOf([]byte("b"))
	check := func(addr string, fp deskflow.Fingerprint, known, other bool) {
		t.Helper()
		if k, o := deskKnown(addr, fp); k != known || o != other {
			t.Errorf("%s: known %v, other %v; want %v, %v", addr, k, o, known, other)
		}
	}
	check("pc:1", a, false, false)
	if err := deskKeep("pc:1", a); err != nil {
		t.Fatal(err)
	}
	check("pc:1", a, true, false)
	check("pc:2", a, true, false)
	check("pc:1", b, false, true)
	check("pc:2", b, false, false)
	deskKeep("pc:1", b)
	check("pc:1", b, true, false)
	check("pc:1", a, false, true)
}

func TestDeskCert(t *testing.T) {
	path := filepath.Join(t.TempDir(), deskPem)
	a, err := deskCert(path)
	if err != nil {
		t.Fatal(err)
	}
	b, err := deskCert(path)
	if err != nil || deskflow.FingerprintOf(a.Certificate[0]) != deskflow.FingerprintOf(b.Certificate[0]) {
		t.Errorf("read again it's another one (%v)", err)
	}
}
