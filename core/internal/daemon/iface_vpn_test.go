//go:build !windows

package daemon

import (
	"net/netip"
	"os"
	"slices"
	"syscall"
	"testing"
	"time"
)

func TestVPNInterfaceIsReplaced(t *testing.T) {
	type created struct {
		VPN
		app *os.File // the other end of the interface
	}
	got := make(chan created, 10)
	i := &vpnIface{dev: newVPNDevice(), routes: map[netip.Prefix]bool{}, establish: func(v VPN) (int, error) {
		if len(v.Addresses) == 0 {
			got <- created{VPN: v}
			return -1, nil
		}
		fds, err := syscall.Socketpair(syscall.AF_UNIX, syscall.SOCK_DGRAM, 0)
		if err != nil {
			return -1, err
		}
		got <- created{v, os.NewFile(uintptr(fds[0]), "app")}
		return fds[1], nil
	}}
	next := func() created {
		t.Helper()
		select {
		case c := <-got:
			return c
		case <-time.After(5 * time.Second):
			t.Fatal("no new interface")
			return created{}
		}
	}
	packets := make(chan string, 10)
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		for {
			buf, sizes := make([]byte, 100), make([]int, 1)
			if _, err := i.dev.Read([][]byte{buf}, sizes, 16); err != nil {
				return
			}
			packets <- string(buf[16 : 16+sizes[0]])
		}
	}()

	a, b := netip.MustParseAddr("10.7.0.2"), netip.MustParseAddr("10.8.0.2")
	office, lab := netip.MustParsePrefix("10.7.0.0/24"), netip.MustParsePrefix("10.8.0.0/24")
	i.add(a, office)
	i.addRoute(a, netip.MustParsePrefix("192.168.5.0/24")) // together with the previous change
	first := next()
	if len(first.Routes) != 2 || !slices.Equal(first.Addresses, []netip.Addr{a}) || first.MTU != mtu {
		t.Fatalf("first %+v", first.VPN)
	}
	first.app.Write([]byte("one"))
	if p := <-packets; p != "one" {
		t.Fatalf("got %q", p)
	}

	i.add(b, lab)
	second := next()
	if len(second.Routes) != 3 || len(second.Addresses) != 2 {
		t.Fatalf("second %+v", second.VPN)
	}
	second.app.Write([]byte("two"))
	if p := <-packets; p != "two" {
		t.Fatalf("got %q", p)
	}
	i.dev.Write([][]byte{append(make([]byte, 16), "three"...)}, 16)
	buf := make([]byte, 100)
	if n, _ := second.app.Read(buf); string(buf[:n]) != "three" {
		t.Fatalf("the app got %q", buf[:n])
	}

	i.addRoute(b, lab) // nothing new
	select {
	case c := <-got:
		t.Fatalf("created again: %+v", c.VPN)
	case <-time.After(300 * time.Millisecond):
	}

	i.setExit(netip.Addr{})
	i.remove(a, office)
	i.remove(b, lab)
	if c := next(); !slices.Equal(c.Routes, []netip.Prefix{everything}) || len(c.Addresses) != 1 || !c.Block6 {
		t.Fatalf("the internet is not blocked: %+v", c.VPN)
	}
	i.clearExit()
	i.delRoute(a, netip.MustParsePrefix("192.168.5.0/24"))
	if c := next(); len(c.Addresses) != 0 {
		t.Fatalf("still up: %+v", c.VPN)
	}
	i.dev.Close()
	select {
	case <-stopped:
	case <-time.After(5 * time.Second):
		t.Fatal("reading did not stop")
	}
}
