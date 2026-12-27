package mux

import (
	"net/netip"
	"testing"

	"golang.zx2c4.com/wireguard/tun/tuntest"

	"sitka/internal/inet"
)

func TestExit(t *testing.T) {
	host := tuntest.NewChannelTUN()
	defer host.TUN().Close()
	m := New(host.TUN())
	attach := func(self string, local netip.Prefix, r Routes) *Port {
		t.Helper()
		p, err := m.Attach(addr(self), office, local)
		if err == nil {
			err = p.SetRoutes(r)
		}
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	var out [][2]netip.Addr
	exit := attach("10.7.0.1", mapped, Routes{Default: true})
	gives := attach("10.7.0.2", office, Routes{Exit: true, Deliver: func(b []byte) {
		s, d := addrs(b)
		out = append(out, [2]netip.Addr{s, d})
	}})
	udp := make([]byte, 12)
	const site = "203.0.113.10"

	for _, c := range []struct {
		src, dst string
		sent     bool
	}{
		{"100.64.3.1", site, true},
		{"100.64.3.1", inet.ExitDNS.String(), true},
		{"10.7.0.2", site, true},             // leaves with the right address, see flows
		{"192.168.1.5", site, false},         // a connection from before the exit
		{"100.64.3.1", "192.168.1.1", false}, // not the internet
		{"100.64.3.1", "169.254.169.254", false},
	} {
		m.send(build(protoUDP, c.src, c.dst, udp))
		if got := len(exit.queue) == 1; got != c.sent {
			t.Errorf("%s to %s: sent %v", c.src, c.dst, got)
		}
		if len(exit.queue) > 0 {
			pkt := <-exit.queue
			if s, d := addrs(pkt.b[:pkt.n]); s != addr("10.7.0.1") || d != addr(c.dst) {
				t.Errorf("sent %s to %s", s, d)
			}
		}
	}

	// What the exit sends back, or invents.
	exit.flows.list = nil // these packets are not from the connections above
	for _, c := range []struct {
		src, dst string
		got      bool
	}{
		{site, "10.7.0.1", true},
		{inet.ExitDNS.String(), "10.7.0.1", true},
		{site, "10.7.0.9", false},
		{"192.168.1.1", "10.7.0.1", false},
		{"100.64.3.9", "10.7.0.1", false},
		{"127.0.0.1", "10.7.0.1", false},
	} {
		done := make(chan struct{})
		go func() {
			exit.Write([][]byte{append(make([]byte, headroom), build(protoUDP, c.src, c.dst, udp)...)}, headroom)
			close(done)
		}()
		got := false
		select {
		case b := <-host.Inbound:
			s, d := addrs(b)
			got = s == addr(c.src) && d == addr("100.64.3.1")
			<-done
		case <-done:
		}
		if got != c.got {
			t.Errorf("%s to %s: received %v", c.src, c.dst, got)
		}
	}

	// The side that gives access passes on only what is for the internet.
	give := func(dst string) {
		gives.Write([][]byte{append(make([]byte, headroom), build(protoUDP, "10.7.0.5", dst, udp)...)}, headroom)
	}
	for _, dst := range []string{site, inet.ExitDNS.String(), "192.168.1.1", "127.0.0.1", "169.254.169.254", "100.64.3.1", "10.7.0.77"} {
		give(dst)
	}
	if len(out) != 2 || out[0][1] != addr(site) || out[1][1] != inet.ExitDNS {
		t.Errorf("passed on %v", out)
	}
	gives.SetRoutes(Routes{})
	give(site)
	if len(out) != 2 {
		t.Error("access was given without consent")
	}
}
