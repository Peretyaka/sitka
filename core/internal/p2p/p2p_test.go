package p2p

import (
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/pion/stun/v4"
	"golang.zx2c4.com/wireguard/conn"
	"golang.zx2c4.com/wireguard/device"
)

type side struct {
	bind *Bind
	peer *Peer
	recv conn.ReceiveFunc
}

// connectSides links two nodes with an in-memory coordinator.
func connectSides(t *testing.T) (a, b *side, keyA, keyB string) {
	keyA, keyB = strings.Repeat("aa", 32), strings.Repeat("bb", 32)
	a, b = &side{}, &side{}
	setup := func(s, other *side, self, peer string) {
		s.bind = NewBind()
		fns, _, err := s.bind.Open(0)
		if err != nil {
			t.Fatal(err)
		}
		s.recv = fns[0]
		s.peer = s.bind.Add(peer, Config{
			Self: self, Servers: func() []*stun.URI { return nil },
			Avoid: func(netip.Addr) bool { return false },
			Send:  func(_ string, m []byte) { go func() { other.peer.Receive(m) }() },
		})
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
