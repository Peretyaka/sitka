package p2p

import (
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/pion/stun/v4"
	"golang.zx2c4.com/wireguard/conn"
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
