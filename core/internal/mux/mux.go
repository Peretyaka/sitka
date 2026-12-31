// Package mux lets several WireGuard devices share one TUN interface.
//
// Mobile systems allow a single VPN interface, so every network gets a virtual
// tun.Device (a Port) and packets are dispatched by destination address. When
// networks overlap, a Port presents its network under a different local prefix
// of the same size and rewrites addresses one to one.
package mux

import (
	"errors"
	"fmt"
	"net/netip"
	"os"
	"slices"
	"sync"
	"sync/atomic"

	"golang.zx2c4.com/wireguard/tun"

	"sitka/internal/inet"
)

const (
	maxPacket = 2048 // larger than any MTU we configure
	queueLen  = 1024
	// Room that platform TUN drivers may need in front of a packet.
	headroom = 16
)

type packet struct {
	n int
	b [maxPacket]byte
}

var packets = sync.Pool{New: func() any { return new(packet) }}

type Mux struct {
	dev   tun.Device
	mu    sync.Mutex // serialises changes to ports
	ports atomic.Pointer[[]*Port]
	local atomic.Pointer[local]
}

// local is a service of the daemon that the host reaches by its own address.
type local struct {
	addr    netip.Addr
	deliver func([]byte)
}

// Serve hands packets for addr to deliver, which must not keep the slice.
func (m *Mux) Serve(addr netip.Addr, deliver func([]byte)) { m.local.Store(&local{addr, deliver}) }

// Reply sends a packet from a local service to the host.
func (m *Mux) Reply(b []byte) error {
	_, err := m.dev.Write([][]byte{append(make([]byte, headroom, headroom+len(b)), b...)}, headroom)
	return err
}

// New starts dispatching packets from dev. Closing dev stops it.
func New(dev tun.Device) *Mux {
	m := &Mux{dev: dev}
	m.ports.Store(&[]*Port{})
	go m.dispatch()
	return m
}

// Attach adds a network. self is this node's address inside real; local is the
// prefix under which the host sees the network, equal to real unless remapped.
func (m *Mux) Attach(self netip.Addr, real, local netip.Prefix) (*Port, error) {
	if !real.Addr().Is4() || !local.Addr().Is4() || real.Bits() != local.Bits() || !real.Contains(self) {
		return nil, fmt.Errorf("invalid mapping of %s (%s) to %s", real, self, local)
	}
	p := &Port{
		mux: m, real: real.Masked(), local: local.Masked(), self: self,
		queue: make(chan *packet, queueLen), done: make(chan struct{}), events: make(chan tun.Event),
	}
	p.selfLocal = Translate(self, p.real, p.local)
	p.table.Store(p.newTable(nil))
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.free(p, p.local); err != nil {
		return nil, err
	}
	ports := append(slices.Clone(*m.ports.Load()), p)
	m.ports.Store(&ports)
	return p, nil
}

// free checks that no port but p uses a local prefix. The caller holds m.mu.
func (m *Mux) free(p *Port, local netip.Prefix) error {
	for _, q := range *m.ports.Load() {
		if q == p {
			continue
		}
		for _, r := range q.table.Load().out {
			if r.from.Overlaps(local) {
				return fmt.Errorf("%s overlaps %s", local, r.from)
			}
		}
	}
	return nil
}

func (m *Mux) detach(p *Port) {
	m.mu.Lock()
	defer m.mu.Unlock()
	ports := slices.DeleteFunc(slices.Clone(*m.ports.Load()), func(q *Port) bool { return p == q })
	m.ports.Store(&ports)
}

func (m *Mux) dispatch() {
	n := m.dev.BatchSize()
	bufs, sizes := make([][]byte, n), make([]int, n)
	for i := range bufs {
		bufs[i] = make([]byte, headroom+65535)
	}
	for {
		n, err := m.dev.Read(bufs, sizes, headroom)
		for i := range n {
			m.send(bufs[i][headroom : headroom+sizes[i]])
		}
		if err != nil && !errors.Is(err, tun.ErrTooManySegments) {
			return
		}
	}
}

// send hands a packet from the host to the network that owns its destination.
func (m *Mux) send(b []byte) {
	if len(b) > maxPacket || !valid(b) {
		return
	}
	src, dst := addrs(b)
	if l := m.local.Load(); l != nil && l.addr == dst {
		l.deliver(b)
		return
	}
	for _, p := range *m.ports.Load() {
		t := p.table.Load()
		if !t.out.covers(dst) {
			continue
		}
		// Never leak an address of one network into another.
		if src != p.selfLocal && !(m.ours(src) && p.flows.leave(b, p.selfLocal)) {
			return
		}
		rewrite(b, t.out)
		p.sendOwn(t, b)
		return
	}
	if !inet.Public(dst) && dst != inet.ExitDNS {
		return
	}
	for _, p := range *m.ports.Load() {
		if t := p.table.Load(); t.Default && (src == p.selfLocal || m.ours(src) && p.flows.leave(b, p.selfLocal)) {
			rewrite(b, t.out)
			p.sendOwn(t, b)
			return
		}
	}
}

// sendOwn sends a packet of the host to peers. Nobody else can check what goes to the
// devices attached to this node.
func (p *Port) sendOwn(t *table, b []byte) {
	if f := p.filter.Load(); f != nil {
		if _, dst := addrs(b); contains(t.Transit, dst) && !p.guard.admits(f, b) {
			return
		}
		p.guard.leaving(b)
	}
	p.enqueue(b)
}

// ours reports whether the host has this address in a network that is up.
func (m *Mux) ours(a netip.Addr) bool {
	return slices.ContainsFunc(*m.ports.Load(), func(p *Port) bool { return p.selfLocal == a })
}

// foreign reports whether a packet from src may come from the internet, that is,
// does not pretend to be from any network.
func (m *Mux) foreign(src netip.Addr) bool {
	return src == inet.ExitDNS || inet.Public(src) &&
		!slices.ContainsFunc(*m.ports.Load(), func(p *Port) bool { return p.table.Load().out.covers(src) })
}

// Port is one network's view of the shared interface. It implements tun.Device.
type Port struct {
	mux             *Mux
	real, local     netip.Prefix
	self, selfLocal netip.Addr
	queue           chan *packet
	events          chan tun.Event
	done            chan struct{}
	once            sync.Once
	table           atomic.Pointer[table]
	flows           flows
	filter          atomic.Pointer[Filter]
	guard           guard
}

// Route is a subnet behind another node. The host sees it as Local.
type Route struct{ Real, Local netip.Prefix }

// Routes lists what is reachable besides the network itself.
type Routes struct {
	Remote []Route
	// Transit holds addresses of peers that reach the network only through this
	// node; their packets are passed on to other peers.
	Transit []netip.Prefix
	// Shared subnets are next to this node. Packets for them go to Deliver, which
	// must not keep the slice.
	Shared  []netip.Prefix
	Deliver func([]byte)
	// Exit makes this node give its peers internet access, also through Deliver.
	Exit bool
	// Default sends internet traffic of the host to this network. At most one
	// network should have it.
	Default bool
}

type table struct {
	Routes
	out, in mapping // host to network and back
}

func (p *Port) newTable(r *Routes) *table {
	t := &table{out: mapping{{p.local, p.real}}, in: mapping{{p.real, p.local}}}
	if r != nil {
		t.Routes = *r
	}
	for _, r := range t.Remote {
		t.out = append(t.out, pair{r.Local, r.Real})
		t.in = append(t.in, pair{r.Real, r.Local})
	}
	return t
}

// SetRoutes replaces the routes of a network.
func (p *Port) SetRoutes(r Routes) error {
	p.mux.mu.Lock()
	defer p.mux.mu.Unlock()
	for i, a := range r.Remote {
		if !a.Real.Addr().Is4() || a.Real.Bits() != a.Local.Bits() || a.Local.Overlaps(p.local) || a.Real.Overlaps(p.real) {
			return fmt.Errorf("invalid route %s as %s", a.Real, a.Local)
		}
		for _, b := range r.Remote[:i] {
			if a.Local.Overlaps(b.Local) || a.Real.Overlaps(b.Real) {
				return fmt.Errorf("route %s overlaps %s", a.Real, b.Real)
			}
		}
		if err := p.mux.free(p, a.Local); err != nil {
			return err
		}
	}
	p.table.Store(p.newTable(&r))
	return nil
}

// enqueue copies a packet, addressed as inside the network, for sending to peers.
func (p *Port) enqueue(b []byte) {
	pkt := packets.Get().(*packet)
	pkt.n = copy(pkt.b[:], b)
	select {
	case p.queue <- pkt:
	default: // full: drop, as a network interface would
		packets.Put(pkt)
	}
}

// Send passes a packet from a shared subnet to a peer. It copies the packet.
func (p *Port) Send(b []byte) {
	if len(b) <= maxPacket && valid(b) {
		p.enqueue(b)
	}
}

func contains(list []netip.Prefix, a netip.Addr) bool {
	return slices.ContainsFunc(list, func(p netip.Prefix) bool { return p.Contains(a) })
}

// Self is this node's address as seen by the host.
func (p *Port) Self() netip.Addr { return p.selfLocal }

func (p *Port) Read(bufs [][]byte, sizes []int, offset int) (int, error) {
	var pkt *packet
	select {
	case <-p.done:
		return 0, os.ErrClosed
	case pkt = <-p.queue:
	}
	for n := 0; ; {
		sizes[n] = copy(bufs[n][offset:], pkt.b[:pkt.n])
		packets.Put(pkt)
		if n++; n == len(bufs) {
			return n, nil
		}
		select {
		case pkt = <-p.queue:
		default:
			return n, nil
		}
	}
}

// Write takes decrypted packets. WireGuard has checked that the source belongs to
// the peer. The host gets only packets for this node, so a peer cannot reach other
// networks; shared subnets and transit are handled without the host. A filter applies to
// all of them, except that the receiving peer checks what comes from an attached device.
func (p *Port) Write(bufs [][]byte, offset int) (int, error) {
	t, f := p.table.Load(), p.filter.Load()
	keep := make([][]byte, 0, len(bufs))
	for _, buf := range bufs {
		b := buf[offset:]
		if !valid(b) {
			continue
		}
		src, dst := addrs(b)
		if f != nil {
			f := f
			if !t.in.covers(src) {
				f = nobody // the internet may only answer
			}
			attached := contains(t.Transit, src)
			if (!attached || !t.in.covers(dst) || dst == p.self || contains(t.Transit, dst)) && !p.guard.admits(f, b) {
				continue
			}
			if attached {
				p.guard.leaving(b)
			}
		}
		switch {
		case !t.in.covers(src):
			if t.Default && dst == p.self && p.mux.foreign(src) {
				rewrite(b, t.in)
				p.flows.enter(b, p.selfLocal)
				keep = append(keep, buf)
			}
		case dst == p.self:
			rewrite(b, t.in)
			p.flows.enter(b, p.selfLocal)
			keep = append(keep, buf)
		case contains(t.Shared, dst), t.Exit && !t.in.covers(dst) && (inet.Public(dst) || dst == inet.ExitDNS):
			t.Deliver(b)
		case contains(t.Transit, dst), contains(t.Transit, src) && t.in.covers(dst):
			if len(b) <= maxPacket {
				p.enqueue(b)
			}
		}
	}
	if len(keep) > 0 {
		if _, err := p.mux.dev.Write(keep, offset); err != nil {
			return 0, err
		}
	}
	return len(bufs), nil
}

func (p *Port) Close() error {
	p.once.Do(func() {
		p.mux.detach(p)
		close(p.done)
		close(p.events)
	})
	return nil
}

func (p *Port) File() *os.File           { return nil }
func (p *Port) MTU() (int, error)        { return p.mux.dev.MTU() }
func (p *Port) Name() (string, error)    { return p.mux.dev.Name() }
func (p *Port) Events() <-chan tun.Event { return p.events }
func (p *Port) BatchSize() int           { return p.mux.dev.BatchSize() }
