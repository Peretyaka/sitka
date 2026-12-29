package daemon

import (
	"context"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"golang.org/x/net/dns/dnsmessage"
	"golang.org/x/sys/windows/registry"

	"sitka/internal/dns"
)

// These tests change the network of the computer, so they run only where asked to.
func onRealWindows(t *testing.T) {
	if os.Getenv("SITKA_TEST_SYSTEM") == "" {
		t.Skip("SITKA_TEST_SYSTEM is not set")
	}
}

func TestWindowsInterface(t *testing.T) {
	onRealWindows(t)
	d, err := Open(filepath.Join(t.TempDir(), "state"), false)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	first, second := netip.MustParseAddr("10.77.0.2"), netip.MustParseAddr("198.19.4.2")
	networks := map[netip.Addr]netip.Prefix{first: netip.MustParsePrefix("10.77.0.0/24"), second: netip.MustParsePrefix("198.19.4.0/24")}
	for self, p := range networks {
		if err := d.iface.add(self, p); err != nil {
			t.Fatal(err)
		}
		if err := d.iface.add(self, p); err != nil {
			t.Errorf("adding %s again: %v", p, err)
		}
	}
	subnet := netip.MustParsePrefix("192.168.177.0/24")
	if err := d.iface.addRoute(first, subnet); err != nil {
		t.Fatal(err)
	}

	// Windows sends from the address of the right network.
	for to, want := range map[string]netip.Addr{"10.77.0.9:9": first, "198.19.4.9:9": second} {
		c, err := net.Dial("udp4", to)
		if err != nil {
			t.Fatal(err)
		}
		if got := netip.MustParseAddrPort(c.LocalAddr().String()).Addr(); got != want {
			t.Errorf("to %s from %s, want %s", to, got, want)
		}
		c.Close()
	}
	taken, err := d.iface.occupied()
	if err != nil || len(taken) == 0 {
		t.Errorf("occupied: %v, %v", taken, err)
	}
	if slices.Contains(taken, subnet) {
		t.Error("our own routes count as taken")
	}

	// A program looks up a name of a network in the usual way.
	d.dns.Set([]dns.Zone{{Network: "office", Organization: "acme", Names: map[string]netip.Addr{"git": netip.MustParseAddr("10.77.0.1")}}})
	if err := d.iface.addRoute(netip.Addr{}, netip.PrefixFrom(dns.Address, 32)); err != nil {
		t.Fatal(err)
	}
	// A site that opens through a device, which answers with an address of its own.
	sites := netip.MustParsePrefix("198.19.128.0/22")
	d.dns.SetSites([]dns.Site{{Domain: "crm.example.com", Real: sites, Local: sites, Ask: func(context.Context, string) (net.Conn, error) {
		here, there := net.Pipe()
		go func() {
			defer there.Close()
			b := make([]byte, 1024)
			if n, err := there.Read(b); err == nil {
				there.Write(dns.Respond(b[:n], dnsmessage.RCodeSuccess, netip.MustParseAddr("198.19.128.9")))
			}
		}()
		return here, nil
	}}})
	if err := d.iface.setDNS(dns.Address, []string{"crm.example.com", "office", "sitka"}); err != nil {
		t.Fatal(err)
	}
	var found []string
	for range 20 {
		ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
		found, err = (&net.Resolver{}).LookupHost(ctx, "git.office")
		cancel()
		if err == nil {
			break
		}
		time.Sleep(500 * time.Millisecond)
	}
	if !slices.Equal(found, []string{"10.77.0.1"}) {
		t.Errorf("git.office is %v, %v", found, err)
	}
	for _, name := range []string{"crm.example.com", "files.crm.example.com"} {
		if found, err := net.LookupHost(name); !slices.Equal(found, []string{"198.19.128.9"}) {
			t.Errorf("%s is %v, %v", name, found, err)
		}
	}
	if _, err := net.LookupHost("github.com"); err != nil {
		t.Errorf("names of the internet: %v", err)
	}

	if err := d.iface.setDNS(dns.Address, nil); err != nil {
		t.Error(err)
	}
	if k, err := registry.OpenKey(registry.LOCAL_MACHINE, dnsRule, registry.QUERY_VALUE); err == nil {
		k.Close()
		t.Error("the rule for names is left")
	}
	for self, p := range networks {
		if err := d.iface.remove(self, p); err != nil {
			t.Errorf("remove %s: %v", p, err)
		}
	}
}

func TestWindowsPipe(t *testing.T) {
	onRealWindows(t)
	const path = DefaultSocket + "-test"
	ln, err := Listen(path)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	d := &Daemon{tunnels: map[*link]*tunnel{}}
	go http.Serve(ln, d.Handler())
	var out []Status
	if err := Call(t.Context(), path, "status", Request{}, &out); err != nil {
		t.Fatal(err)
	}
	if _, err := Listen(path); err == nil {
		t.Error("a second service took the same name")
	}
}
