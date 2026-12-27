package daemon

import (
	"errors"
	"log/slog"
	"net/netip"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/wlynxg/anet"
	"golang.zx2c4.com/wireguard/tun"

	"sitka/internal/direct"
)

// VPN is what a phone needs to know to create the interface.
type VPN struct {
	Addresses []netip.Addr   `json:"addresses"` // none: no interface is needed
	Routes    []netip.Prefix `json:"routes"`
	DNS       []netip.Addr   `json:"dns"` // answers all queries, not only about networks
	MTU       int            `json:"mtu"`
	// Block IPv6: internet traffic goes through a device that has only IPv4.
	Block6 bool `json:"block6"`
}

// Establish creates an interface instead of the previous one and returns its file
// descriptor, which it gives away. For a VPN without addresses it returns -1.
type Establish func(VPN) (int, error)

// OpenVPN is Open for systems where an app gets its interface from a VPN service.
// Any change of addresses or routes there means a new interface.
func OpenVPN(dir, hostname string, insecure bool, establish Establish) (*Daemon, error) {
	return open(dir, hostname, insecure, func() (iface, error) {
		return &vpnIface{establish: establish, dev: newVPNDevice(), routes: map[netip.Prefix]bool{}}, nil
	})
}

// SetNameservers tells about the name servers of the network the phone is in.
func (d *Daemon) SetNameservers(list []netip.AddrPort) {
	direct.SetNameservers(list)
	d.updateNames()
}

type vpnIface struct {
	establish Establish
	dev       *vpnDevice

	mu        sync.Mutex
	addresses []netip.Addr
	routes    map[netip.Prefix]bool
	dns       []netip.Addr
	exit      bool
	timer     *time.Timer
	current   VPN
	applying  sync.Mutex
}

func (i *vpnIface) device() tun.Device { return i.dev }
func (i *vpnIface) name() string       { return "" } // not known before it exists

// changed collects changes that come together. The caller holds i.mu.
func (i *vpnIface) changed() {
	if i.timer == nil {
		i.timer = time.AfterFunc(100*time.Millisecond, i.apply)
	} else {
		i.timer.Reset(100 * time.Millisecond)
	}
}

func (i *vpnIface) config() VPN {
	v := VPN{Addresses: slices.Clone(i.addresses), Routes: []netip.Prefix{}, DNS: slices.Clone(i.dns), MTU: mtu, Block6: i.exit}
	for p := range i.routes {
		v.Routes = append(v.Routes, p)
	}
	if i.exit {
		v.Routes = []netip.Prefix{everything}
		if len(v.Addresses) == 0 {
			v.Addresses = []netip.Addr{unused} // blocks the internet until the network is back
		}
	}
	slices.SortFunc(v.Routes, func(a, b netip.Prefix) int { return strings.Compare(a.String(), b.String()) })
	return v
}

// unused is an address for an interface that lets nothing through.
var unused = netip.MustParseAddr("198.19.127.55")

func (v VPN) equal(w VPN) bool {
	return slices.Equal(v.Addresses, w.Addresses) && slices.Equal(v.Routes, w.Routes) && slices.Equal(v.DNS, w.DNS) && v.Block6 == w.Block6
}

func (i *vpnIface) apply() {
	i.applying.Lock()
	defer i.applying.Unlock()
	i.mu.Lock()
	v := i.config()
	same := v.equal(i.current)
	i.current = v
	i.mu.Unlock()
	if same || i.dev.isClosed() {
		return
	}
	fd, err := i.establish(v)
	if err != nil {
		slog.Error("the system did not create the interface", "err", err)
		i.mu.Lock()
		i.current = VPN{}
		i.mu.Unlock()
	}
	if err != nil || fd < 0 {
		i.dev.use(nil)
		return
	}
	f, err := openFD(fd)
	if err != nil {
		slog.Error("cannot use the interface", "err", err)
	}
	i.dev.use(f)
}

func (i *vpnIface) add(self netip.Addr, p netip.Prefix) error {
	i.mu.Lock()
	defer i.mu.Unlock()
	i.addresses = append(slices.DeleteFunc(i.addresses, func(a netip.Addr) bool { return a == self }), self)
	i.routes[p] = true
	i.changed()
	return nil
}

func (i *vpnIface) remove(self netip.Addr, p netip.Prefix) error {
	i.mu.Lock()
	defer i.mu.Unlock()
	i.addresses = slices.DeleteFunc(i.addresses, func(a netip.Addr) bool { return a == self })
	delete(i.routes, p)
	i.changed()
	return nil
}

func (i *vpnIface) addRoute(_ netip.Addr, p netip.Prefix) error {
	i.mu.Lock()
	defer i.mu.Unlock()
	i.routes[p] = true
	i.changed()
	return nil
}

func (i *vpnIface) delRoute(_ netip.Addr, p netip.Prefix) error {
	i.mu.Lock()
	defer i.mu.Unlock()
	delete(i.routes, p)
	i.changed()
	return nil
}

func (i *vpnIface) setDNS(server netip.Addr, domains []string) error {
	i.mu.Lock()
	defer i.mu.Unlock()
	i.dns = nil
	if len(domains) > 0 {
		i.dns = []netip.Addr{server}
	}
	i.changed()
	return nil
}

func (i *vpnIface) checkExit() error { return nil }

func (i *vpnIface) setExit(netip.Addr) error { return i.switchExit(true) }
func (i *vpnIface) clearExit() error         { return i.switchExit(false) }

func (i *vpnIface) switchExit(on bool) error {
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.exit != on {
		i.exit = on
		i.changed()
	}
	return nil
}

func (i *vpnIface) occupied() (out []netip.Prefix, err error) {
	list, err := anet.Interfaces()
	for _, n := range list {
		if n.Flags&(1<<0) == 0 || strings.HasPrefix(n.Name, "tun") || strings.HasPrefix(n.Name, "lo") {
			continue
		}
		addrs, e := anet.InterfaceAddrsByInterface(&n)
		err = errors.Join(err, e)
		for _, a := range addrs {
			if p, e := netip.ParsePrefix(a.String()); e == nil && p.Addr().Is4() {
				out = append(out, p.Masked())
			}
		}
	}
	return out, err
}

// vpnDevice stays the same for the rest of the daemon while the interface under it
// comes and goes.
type vpnDevice struct {
	mu     sync.Mutex
	file   *os.File
	swap   chan struct{} // closed when file changes
	closed bool
	events chan tun.Event
}

func newVPNDevice() *vpnDevice {
	return &vpnDevice{swap: make(chan struct{}), events: make(chan tun.Event)}
}

func (d *vpnDevice) use(f *os.File) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.closed && f != nil {
		f.Close()
		return
	}
	if d.file != nil {
		d.file.Close()
	}
	d.file = f
	close(d.swap)
	d.swap = make(chan struct{})
}

func (d *vpnDevice) current() (*os.File, chan struct{}, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.file, d.swap, d.closed
}

func (d *vpnDevice) isClosed() bool { _, _, closed := d.current(); return closed }

func (d *vpnDevice) Read(bufs [][]byte, sizes []int, offset int) (int, error) {
	for {
		f, swap, closed := d.current()
		if closed {
			return 0, os.ErrClosed
		}
		if f != nil {
			n, err := f.Read(bufs[0][offset:])
			if err == nil {
				sizes[0] = n
				return 1, nil
			}
		}
		<-swap // no interface, or it broke and only a new one helps
	}
}

func (d *vpnDevice) Write(bufs [][]byte, offset int) (int, error) {
	f, _, closed := d.current()
	if closed {
		return 0, os.ErrClosed
	}
	if f != nil {
		for _, b := range bufs {
			f.Write(b[offset:]) // like any network, it may lose packets
		}
	}
	return len(bufs), nil
}

func (d *vpnDevice) Close() error {
	d.use(nil)
	d.mu.Lock()
	defer d.mu.Unlock()
	if !d.closed {
		d.closed = true
		close(d.swap)
		d.swap = make(chan struct{})
	}
	return nil
}

func (d *vpnDevice) File() *os.File           { return nil }
func (d *vpnDevice) MTU() (int, error)        { return mtu, nil }
func (d *vpnDevice) Name() (string, error)    { return "vpn", nil }
func (d *vpnDevice) Events() <-chan tun.Event { return d.events }
func (d *vpnDevice) BatchSize() int           { return 1 }
