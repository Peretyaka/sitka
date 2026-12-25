package direct

import (
	"net"
	"net/netip"
	"testing"
)

// A server must be found again when names cannot be looked up.
func TestKnownAddress(t *testing.T) {
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	_, port, _ := net.SplitHostPort(ln.Addr().String())
	defer Remember(nil, nil)

	const host = "vpn.invalid"
	Remember(nil, nil)
	if _, err := DialContext(t.Context(), "tcp", net.JoinHostPort(host, port)); err == nil {
		t.Fatal("connected to an unknown host")
	}
	Remember(map[string]netip.Addr{host: netip.MustParseAddr("127.0.0.1")}, nil)
	c, err := DialContext(t.Context(), "tcp", net.JoinHostPort(host, port))
	if err != nil {
		t.Fatal(err)
	}
	c.Close()
	if a, err := Resolve("ip4", host); err != nil || a.String() != "127.0.0.1" {
		t.Errorf("got %v, %v", a, err)
	}

	var saved map[string]netip.Addr
	Remember(nil, func(a map[string]netip.Addr) { saved = a })
	c, err = DialContext(t.Context(), "tcp", net.JoinHostPort("localhost", port))
	if err != nil {
		t.Fatal(err)
	}
	c.Close()
	if !saved["localhost"].IsLoopback() {
		t.Errorf("saved %v", saved)
	}
}
