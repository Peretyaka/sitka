package p2p

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pion/stun/v4"
	"golang.zx2c4.com/wireguard/conn"
	"golang.zx2c4.com/wireguard/device"

	"sitka/internal/client"
	"sitka/internal/coordinator"
)

type side struct {
	bind *Bind
	peer *Peer
	recv conn.ReceiveFunc
}

// connectSides links two nodes with an in-memory coordinator.
func connectSides(t *testing.T, change ...func(*Config)) (a, b *side, keyA, keyB string) {
	keyA, keyB = strings.Repeat("aa", 32), strings.Repeat("bb", 32)
	a, b = &side{}, &side{}
	setup := func(s, other *side, self, peer string) {
		s.bind = NewBind()
		fns, _, err := s.bind.Open(0)
		if err != nil {
			t.Fatal(err)
		}
		s.recv = fns[0]
		cfg := Config{
			Self: self, Servers: func() []*stun.URI { return nil },
			Avoid: func(netip.Addr) bool { return false },
			Send:  func(_ string, m []byte) { go func() { other.peer.Receive(m) }() },
		}
		for _, f := range change {
			f(&cfg)
		}
		s.peer = s.bind.Add(peer, cfg)
		t.Cleanup(func() { s.bind.RemoveAll(); s.bind.Close() })
	}
	setup(a, b, keyA, keyB)
	setup(b, a, keyB, keyA)
	return a, b, keyA, keyB
}

func exchange(t *testing.T, from, to *side, key string) {
	t.Helper()
	ep, err := from.bind.ParseEndpoint(key)
	if err != nil {
		t.Fatal(err)
	}
	got := make(chan string, 1)
	go func() {
		buf, sizes, eps := make([]byte, maxPacket), make([]int, 1), make([]conn.Endpoint, 1)
		if n, err := to.recv([][]byte{buf}, sizes, eps); err == nil && n == 1 {
			got <- string(buf[:sizes[0]])
		}
	}()
	deadline := time.After(20 * time.Second)
	for {
		from.bind.Send([][]byte{[]byte("hello")}, ep)
		select {
		case s := <-got:
			if s != "hello" {
				t.Fatalf("got %q", s)
			}
			return
		case <-deadline:
			t.Fatal("no packet")
		case <-time.After(50 * time.Millisecond):
		}
	}
}

func TestPeersConnectAndRecover(t *testing.T) {
	a, b, keyA, keyB := connectSides(t)
	a.peer.SetOnline(true)
	b.peer.SetOnline(true)
	exchange(t, a, b, keyB)
	exchange(t, b, a, keyA)
	if a.peer.Path() == "" || a.peer.Path() == "relay" {
		t.Fatalf("path %q", a.peer.Path())
	}

	// The answering side loses its connection and asks for a new offer.
	b.peer.Receive([]byte(`{"type":"offer","id":"bogus","ufrag":"x","pwd":"y"}`))
	exchange(t, a, b, keyB)
	exchange(t, b, a, keyA)
}

func TestHandshakesDoNotCross(t *testing.T) {
	for _, c := range []struct {
		name             string
		fromA, fromB     bool // who has a handshake waiting; a makes offers
		reachB, reachesA bool
	}{
		{"both", true, true, true, false},
		{"only the answering side", false, true, false, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			a, b, keyA, keyB := connectSides(t)
			hello := func(from *side, key string) {
				ep, _ := from.bind.ParseEndpoint(key)
				from.bind.Send([][]byte{{device.MessageInitiationType, 0, 0, 0}}, ep)
			}
			if c.fromA {
				hello(a, keyB)
			}
			if c.fromB {
				hello(b, keyA)
			}
			arrives := func(s *side) chan bool {
				got := make(chan bool, 1)
				go func() {
					_, err := s.recv([][]byte{make([]byte, maxPacket)}, make([]int, 1), make([]conn.Endpoint, 1))
					got <- err == nil
				}()
				return got
			}
			atA, atB := arrives(a), arrives(b)
			a.peer.SetOnline(true)
			b.peer.SetOnline(true)
			for end := time.Now().Add(10 * time.Second); a.peer.Path() == "" || b.peer.Path() == ""; time.Sleep(10 * time.Millisecond) {
				if time.Now().After(end) {
					t.Fatal("not connected")
				}
			}
			time.Sleep(3 * quiet)
			if len(atA) == 1 != c.reachesA || len(atB) == 1 != c.reachB {
				t.Fatalf("arrived at a: %v, at b: %v", len(atA) == 1, len(atB) == 1)
			}
		})
	}
}

// withRelay starts a relay. Direct paths work only while direct is true.
func withRelay(t *testing.T, proto stun.ProtoType, port int, web func(context.Context) (net.Conn, error)) (*coordinator.Relay, func(*Config), *atomic.Bool) {
	r, err := coordinator.NewRelay("127.0.0.1:0", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { r.Close() })
	cred, err := r.Credentials("node")
	if err != nil {
		t.Fatal(err)
	}
	if port == 0 {
		port = int(cred.Port)
	}
	direct := new(atomic.Bool)
	return r, func(c *Config) {
		c.Servers = func() []*stun.URI {
			return []*stun.URI{{Scheme: stun.SchemeTypeTURN, Host: "127.0.0.1", Port: port, Username: cred.Username, Password: cred.Password, Proto: proto}}
		}
		c.Web = web
		c.Avoid = func(a netip.Addr) bool { return !a.IsLoopback() && !direct.Load() } // relayed addresses are loopback
	}, direct
}

func TestRelayThroughTheWeb(t *testing.T) {
	web := httptest.NewUnstartedServer(nil)
	// Nothing answers on the port of the relay itself.
	closed, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := closed.Addr().(*net.TCPAddr).Port
	closed.Close()
	var opened atomic.Int32
	relay, use, _ := withRelay(t, stun.ProtoTypeTCP, port, func(ctx context.Context) (net.Conn, error) {
		opened.Add(1)
		return client.Account{Server: web.URL}.Relay(ctx)
	})
	mux := http.NewServeMux()
	mux.Handle("GET /relay", relay)
	web.Config.Handler = mux
	web.Start()
	t.Cleanup(web.Close)

	a, b, keyA, keyB := connectSides(t, use)
	a.peer.SetOnline(true)
	b.peer.SetOnline(true)
	exchange(t, a, b, keyB)
	exchange(t, b, a, keyA)
	if a.peer.Path() != "relay" || opened.Load() != 2 {
		t.Fatalf("path %q, %d connections through the web", a.peer.Path(), opened.Load())
	}
}

func TestLeavesTheRelayWhenItCan(t *testing.T) {
	old := improveAfter
	improveAfter = []time.Duration{300 * time.Millisecond}
	defer func() { improveAfter = old }()
	_, use, direct := withRelay(t, stun.ProtoTypeUDP, 0, nil)
	t.Run("", func(t *testing.T) { // peers stop before improveAfter is restored
		a, b, keyA, keyB := connectSides(t, use)
		a.peer.SetOnline(true)
		b.peer.SetOnline(true)
		exchange(t, a, b, keyB)
		time.Sleep(time.Second) // several failed attempts must not disturb the relay
		if a.peer.Path() != "relay" || b.peer.Path() != "relay" {
			t.Fatalf("paths %q, %q", a.peer.Path(), b.peer.Path())
		}
		exchange(t, b, a, keyA)
		direct.Store(true)
		relayed := func(s *side) bool { return s.peer.Path() == "relay" || s.peer.Path() == "" }
		for end := time.Now().Add(15 * time.Second); relayed(a) || relayed(b); time.Sleep(10 * time.Millisecond) {
			if a.peer.Path() == "" || b.peer.Path() == "" {
				t.Fatal("the connection was interrupted")
			}
			if time.Now().After(end) {
				t.Fatal("still relayed")
			}
		}
		exchange(t, a, b, keyB)
		exchange(t, b, a, keyA)
	})
}

func TestFirst(t *testing.T) {
	way := func(after time.Duration, err error) func(context.Context) (net.Conn, error) {
		return func(ctx context.Context) (net.Conn, error) {
			select {
			case <-time.After(after):
			case <-ctx.Done():
				return nil, ctx.Err()
			}
			if err != nil {
				return nil, err
			}
			c, _ := net.Pipe()
			return c, nil
		}
	}
	broken := errors.New("broken")
	for name, c := range map[string]struct {
		ways []func(context.Context) (net.Conn, error)
		ok   bool
		max  time.Duration
	}{
		"only one":           {[]func(context.Context) (net.Conn, error){way(0, nil), nil}, true, time.Second},
		"a failure is quick": {[]func(context.Context) (net.Conn, error){way(0, broken), way(0, nil)}, true, time.Second},
		"a silent port":      {[]func(context.Context) (net.Conn, error){way(time.Hour, nil), way(0, nil)}, true, 4 * time.Second},
		"nothing works":      {[]func(context.Context) (net.Conn, error){way(0, broken), way(0, broken)}, false, time.Second},
	} {
		start := time.Now()
		conn, err := first(t.Context(), 2*time.Second, c.ways...)
		if (err == nil) != c.ok || (conn != nil) != c.ok || time.Since(start) > c.max {
			t.Errorf("%s: %v, %v after %v", name, conn, err, time.Since(start))
		}
	}
}

func TestSendWithoutPeerIsDropped(t *testing.T) {
	b := NewBind()
	ep, _ := b.ParseEndpoint(strings.Repeat("cc", 32))
	if err := b.Send([][]byte{{1}}, ep); err != nil {
		t.Fatal(err)
	}
	if _, err := b.ParseEndpoint("192.0.2.1:1"); err == nil {
		t.Fatal("an address was accepted as an endpoint")
	}
}
