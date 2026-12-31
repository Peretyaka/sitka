package daemon

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"sync/atomic"
	"testing"
	"time"
)

type testAuthority struct {
	cert *x509.Certificate
	key  *ecdsa.PrivateKey
	pem  string
}

// newAuthority makes what a server makes, after a change.
func newAuthority(t *testing.T, change func(*x509.Certificate)) testAuthority {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	_, v4, _ := net.ParseCIDR("0.0.0.0/0")
	_, v6, _ := net.ParseCIDR("::/0")
	c := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "Sitka acme 0a1b2c3d"}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		BasicConstraintsValid: true, IsCA: true, MaxPathLenZero: true, KeyUsage: x509.KeyUsageCertSign, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		PermittedDNSDomainsCritical: true, PermittedDNSDomains: []string{"sitka"}, ExcludedIPRanges: []*net.IPNet{v4, v6},
	}
	change(c)
	raw, err := x509.CreateCertificate(rand.Reader, c, c, key.Public(), key)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(raw)
	if err != nil {
		t.Fatal(err)
	}
	return testAuthority{cert, key, string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: raw}))}
}

func (a testAuthority) site(t *testing.T, names ...string) *tls.Certificate {
	t.Helper()
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	raw, err := x509.CreateCertificate(rand.Reader, &x509.Certificate{
		SerialNumber: big.NewInt(2), DNSNames: names, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
	}, a.cert, key.Public(), a.key)
	if err != nil {
		t.Fatal(err)
	}
	leaf, _ := x509.ParseCertificate(raw)
	return &tls.Certificate{Certificate: [][]byte{raw}, PrivateKey: key, Leaf: leaf}
}

func TestOnlyLimitedAuthorities(t *testing.T) {
	good := newAuthority(t, func(*x509.Certificate) {})
	if _, err := parseAuthority(good.pem); err != nil {
		t.Fatal(err)
	}
	for name, change := range map[string]func(*x509.Certificate){
		"any name":            func(c *x509.Certificate) { c.PermittedDNSDomains = nil },
		"one more domain":     func(c *x509.Certificate) { c.PermittedDNSDomains = []string{"sitka", "com"} },
		"another domain":      func(c *x509.Certificate) { c.PermittedDNSDomains = []string{"example.com"} },
		"limits are optional": func(c *x509.Certificate) { c.PermittedDNSDomainsCritical = false },
		"any address":         func(c *x509.Certificate) { c.ExcludedIPRanges = nil },
		"any IPv6 address":    func(c *x509.Certificate) { c.ExcludedIPRanges = c.ExcludedIPRanges[:1] },
		"other authorities":   func(c *x509.Certificate) { c.MaxPathLenZero, c.MaxPathLen = false, 1 },
		"any purpose":         func(c *x509.Certificate) { c.ExtKeyUsage = nil },
		"programs":            func(c *x509.Certificate) { c.ExtKeyUsage = append(c.ExtKeyUsage, x509.ExtKeyUsageCodeSigning) },
		"not an authority":    func(c *x509.Certificate) { c.IsCA, c.MaxPathLenZero = false, false },
		"poses as another":    func(c *x509.Certificate) { c.Subject.CommonName = "Microsoft Root" },
	} {
		if _, err := parseAuthority(newAuthority(t, change).pem); err == nil {
			t.Errorf("accepted an authority with: %s", name)
		}
	}
	for _, text := range []string{"", "x", good.pem + good.pem, good.pem + "x"} {
		if _, err := parseAuthority(text); err == nil {
			t.Errorf("accepted %.20q", text)
		}
	}
}

func TestCertificatesAreRenewed(t *testing.T) {
	ca := newAuthority(t, func(*x509.Certificate) {})
	asked := 0
	names, fail := []string{"git.office.sitka"}, error(nil)
	s := &siteCertificate{ask: func() (*tls.Certificate, error) {
		asked++
		if fail != nil {
			return nil, fail
		}
		return ca.site(t, names...), nil
	}}
	get := func(name string, wantAsked int) *tls.Certificate {
		t.Helper()
		c, err := s.get(name)
		if err != nil || asked != wantAsked {
			t.Fatalf("%s: %v, asked %d times, not %d", name, err, asked, wantAsked)
		}
		return c
	}
	first := get("git.office.sitka", 1)
	get("git.office.sitka", 1)
	get("wiki.office.sitka", 1) // unknown, but we have just asked
	names = append(names, "wiki.office.sitka")
	s.asked = time.Now().Add(-certificateRetry)
	if get("wiki.office.sitka", 2) == first {
		t.Error("a new name has no certificate")
	}
	fail = errors.New("the server is down")
	s.asked = time.Now().Add(-certificateAge)
	if !s.due(certificateAge) {
		t.Error("an old certificate is not renewed")
	}
	s.renew(certificateAge)
	get("git.office.sitka", 3) // the old one still works
	s.cert.Leaf.NotAfter = time.Now()
	if _, err := s.get("git.office.sitka"); !errors.Is(err, fail) {
		t.Errorf("an expired certificate is in use: %v", err)
	}
}

func TestHTTPS(t *testing.T) {
	ca := newAuthority(t, func(*x509.Certificate) {})
	service := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(r.Host + " " + r.Header.Get("X-Forwarded-Proto") + " " + r.Header.Get("X-Forwarded-For")))
	}))
	defer service.Close()
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var inside atomic.Bool
	srv := httpsServer(service.Listener.Addr().String(), func(local netip.Addr, _ string) (*tls.Certificate, error) {
		if local.String() != "127.0.0.1" {
			t.Errorf("connection to %v", local)
		}
		return ca.site(t, "git.office.sitka"), nil
	})
	defer srv.Close()
	go srv.ServeTLS(networkListener{ln, func(netip.Addr) bool { return inside.Load() }}, "", "")

	roots := x509.NewCertPool()
	roots.AddCert(ca.cert)
	browser := http.Client{Transport: &http.Transport{DisableKeepAlives: true, TLSClientConfig: &tls.Config{RootCAs: roots},
		Dial: func(string, string) (net.Conn, error) { return net.Dial("tcp", ln.Addr().String()) }}}
	if _, err := browser.Get("https://git.office.sitka/"); err == nil {
		t.Error("the site is open outside the networks")
	}
	inside.Store(true)
	req, _ := http.NewRequest("GET", "https://git.office.sitka/", nil)
	req.Header.Set("X-Forwarded-For", "1.2.3.4") // must not be believed
	res, err := browser.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	b := make([]byte, 100)
	n, _ := res.Body.Read(b)
	if got := string(b[:n]); got != "git.office.sitka https 127.0.0.1" {
		t.Errorf("got %q", got)
	}
}
