package daemon

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/http/httputil"
	"net/netip"
	"net/url"
	"strings"
	"sync"
	"time"

	"sitka/internal/client"
)

const (
	certificateAge   = 24 * time.Hour // names and the authority change; the server may be down for weeks
	certificateRetry = time.Minute
)

// siteCertificate is what a node shows to visitors of its sites in one network. It
// stays in memory: after a restart the node asks for another one.
type siteCertificate struct {
	ask func() (*tls.Certificate, error)

	asking sync.Mutex // held while the server is asked
	mu     sync.Mutex // guards the fields below
	cert   *tls.Certificate
	asked  time.Time
	err    error
}

// get returns a certificate for a name. It asks for a new one if it is time or the name
// is new. Visitors wait for that only if the present certificate does not suit them.
func (s *siteCertificate) get(name string) (*tls.Certificate, error) {
	if cert, _ := s.present(); cert != nil && (name == "" || cert.Leaf.VerifyHostname(name) == nil) {
		if s.due(certificateAge) {
			go s.renew(certificateAge)
		}
		return cert, nil
	}
	s.renew(certificateRetry)
	return s.present() // if it is for other names, the browser explains the problem best
}

func (s *siteCertificate) present() (*tls.Certificate, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cert != nil && time.Now().Before(s.cert.Leaf.NotAfter) {
		return s.cert, nil
	}
	return nil, s.err
}

// due tells whether the last answer is older than age. After a failure it is time sooner.
func (s *siteCertificate) due(age time.Duration) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.err != nil {
		age = certificateRetry
	}
	return time.Since(s.asked) >= age
}

func (s *siteCertificate) renew(age time.Duration) {
	s.asking.Lock()
	defer s.asking.Unlock()
	if !s.due(age) {
		return // somebody else has just asked
	}
	cert, err := s.ask()
	if err != nil {
		slog.Warn("no new certificate for sites", "err", err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.asked, s.err = time.Now(), err
	if err == nil {
		s.cert = cert
	}
}

func (d *Daemon) certificate(l *link, name string) (*tls.Certificate, error) {
	d.mu.Lock()
	if d.certificates == nil {
		d.certificates = map[*link]*siteCertificate{}
	}
	s := d.certificates[l]
	if s == nil {
		s = &siteCertificate{ask: func() (*tls.Certificate, error) {
			d.mu.Lock()
			a, ok := d.state.account(l.Server, l.Email)
			d.mu.Unlock()
			if !ok {
				return nil, errors.New("not signed in")
			}
			return askCertificate(a, l)
		}}
		d.certificates[l] = s
	}
	d.mu.Unlock()
	return s.get(name)
}

func askCertificate(a client.Account, l *link) (*tls.Certificate, error) {
	_, node, err := decodeKey(l.PrivateKey)
	if err != nil {
		return nil, err
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	public, err := x509.MarshalPKIXPublicKey(key.Public())
	if err != nil {
		return nil, err
	}
	text, err := a.Certificate(context.Background(), l.NetworkID, node, base64.StdEncoding.EncodeToString(public))
	if err != nil {
		return nil, err
	}
	private, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return nil, err
	}
	cert, err := tls.X509KeyPair([]byte(text), pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: private}))
	return &cert, err
}

// SiteFiles are for a web server that does HTTPS itself.
type SiteFiles struct {
	Certificate string `json:"certificate"`
	Key         string `json:"key"`
}

// Certificate returns a certificate for all names of this device in a network.
func (d *Daemon) Certificate(name, email string) (f SiteFiles, err error) {
	l, err := d.find(name, email)
	if err != nil {
		return f, err
	}
	c, err := d.certificate(l, "")
	if err != nil {
		return f, err
	}
	key, err := x509.MarshalPKCS8PrivateKey(c.PrivateKey)
	if err != nil {
		return f, err
	}
	return SiteFiles{
		Certificate: string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: c.Certificate[0]})),
		Key:         string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: key})),
	}, nil
}

// ServeHTTPS publishes a web service to the networks over HTTPS, with a certificate for
// the names of this device. The rule is the same as in Forward.
func (d *Daemon) ServeHTTPS(ctx context.Context, rule string) error {
	port, target, ok := strings.Cut(rule, "=")
	if _, _, err := net.SplitHostPort(target); !ok || err != nil {
		return fmt.Errorf("invalid rule %q, expected PORT=HOST:PORT", rule)
	}
	ln, err := net.Listen("tcp4", ":"+port)
	if err != nil {
		return err
	}
	srv := httpsServer(target, func(local netip.Addr, name string) (*tls.Certificate, error) {
		l := d.linkAt(local)
		if l == nil {
			return nil, errors.New("not an address in a network")
		}
		return d.certificate(l, name)
	})
	context.AfterFunc(ctx, func() { srv.Close() })
	go func() {
		if err := srv.ServeTLS(networkListener{ln, d.inVPN}, "", ""); !errors.Is(err, http.ErrServerClosed) {
			slog.Error("https", "port", port, "err", err)
		}
	}()
	return nil
}

func httpsServer(target string, certificate func(netip.Addr, string) (*tls.Certificate, error)) *http.Server {
	proxy := &httputil.ReverseProxy{Rewrite: func(r *httputil.ProxyRequest) {
		r.SetURL(&url.URL{Scheme: "http", Host: target})
		r.Out.Host = r.In.Host
		r.SetXForwarded()
	}}
	return &http.Server{Handler: proxy, ReadHeaderTimeout: 10 * time.Second, TLSConfig: &tls.Config{
		GetCertificate: func(hello *tls.ClientHelloInfo) (*tls.Certificate, error) {
			name := hello.ServerName
			if !strings.HasSuffix(name, ".sitka") {
				name = "" // we have none for it, do not ask again and again
			}
			return certificate(localAddr(hello.Conn), name)
		},
	}}
}

// networkListener accepts connections to addresses in networks. They come and go, so
// it listens everywhere and checks here.
type networkListener struct {
	net.Listener
	allowed func(netip.Addr) bool
}

func (l networkListener) Accept() (net.Conn, error) {
	for {
		c, err := l.Listener.Accept()
		if err != nil || l.allowed(localAddr(c)) {
			return c, err
		}
		c.Close()
	}
}

func localAddr(c net.Conn) netip.Addr { return c.LocalAddr().(*net.TCPAddr).AddrPort().Addr().Unmap() }
