package daemon

import (
	"io"
	"net"
	"net/netip"
	"sync/atomic"
	"testing"
)

func TestForwardServesNetworksOnly(t *testing.T) {
	listen := func() net.Listener {
		ln, err := net.Listen("tcp4", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { ln.Close() })
		return ln
	}
	service := listen()
	go func() {
		for {
			c, err := service.Accept()
			if err != nil {
				return
			}
			go func() {
				b, _ := io.ReadAll(c) // answers only after the client has finished sending
				c.Write(append([]byte("got "), b...))
				c.Close()
			}()
		}
	}()
	var inside atomic.Bool
	ln := listen()
	go serveForward(t.Context(), networkListener{ln, func(netip.Addr) bool { return inside.Load() }}, service.Addr().String())

	ask := func() string {
		c, err := net.Dial("tcp", ln.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		c.Write([]byte("hello"))
		c.(*net.TCPConn).CloseWrite()
		b, _ := io.ReadAll(c)
		return string(b)
	}
	if got := ask(); got != "" {
		t.Errorf("an address outside the networks answered %q", got)
	}
	inside.Store(true)
	if got := ask(); got != "got hello" {
		t.Errorf("got %q", got)
	}
}
