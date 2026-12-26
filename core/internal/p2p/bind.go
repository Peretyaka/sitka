// Package p2p carries WireGuard packets between nodes over ICE: directly when
// NAT allows it, otherwise through the relay.
package p2p

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"sync"
	"sync/atomic"

	"golang.zx2c4.com/wireguard/conn"
	"golang.zx2c4.com/wireguard/device"

	"sitka/internal/direct"
)

const (
	maxPacket = 2048
	queueLen  = 1024
	batch     = 64
)

type packet struct {
	from conn.Endpoint
	n    int
	b    [maxPacket]byte
}

var packets = sync.Pool{New: func() any { return new(packet) }}

// endpoint names a peer by public key; ICE decides the actual address.
type endpoint struct {
	key string // hex
	ip  netip.Addr
}

func newEndpoint(key string) *endpoint {
	// WireGuard rate-limits by address, so give every peer its own.
	h := sha256.Sum256([]byte(key))
	h[0] = 0xfd
	return &endpoint{key, netip.AddrFrom16([16]byte(h[:16]))}
}

func (e *endpoint) ClearSrc()           {}
func (e *endpoint) SrcToString() string { return "" }
func (e *endpoint) SrcIP() netip.Addr   { return netip.Addr{} }
func (e *endpoint) DstToString() string { return e.key }
func (e *endpoint) DstToBytes() []byte  { return e.ip.AsSlice() }
func (e *endpoint) DstIP() netip.Addr   { return e.ip }

// udpEndpoint is an ordinary WireGuard peer, such as a router.
type udpEndpoint struct{ addr netip.AddrPort }

func (e udpEndpoint) ClearSrc()           {}
func (e udpEndpoint) SrcToString() string { return "" }
func (e udpEndpoint) SrcIP() netip.Addr   { return netip.Addr{} }
func (e udpEndpoint) DstToString() string { return e.addr.String() }
func (e udpEndpoint) DstToBytes() []byte  { b, _ := e.addr.MarshalBinary(); return b }
func (e udpEndpoint) DstIP() netip.Addr   { return e.addr.Addr() }

// Bind is the network side of one WireGuard device.
type Bind struct {
	udp atomic.Pointer[net.UDPConn] // nil unless listening

	queue chan *packet

	mu     sync.RWMutex
	closed chan struct{} // nil while not open
	peers  map[string]*Peer
}

func NewBind() *Bind {
	return &Bind{queue: make(chan *packet, queueLen), peers: map[string]*Peer{}}
}

func (b *Bind) Open(port uint16) ([]conn.ReceiveFunc, uint16, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed != nil {
		return nil, 0, conn.ErrBindAlreadyOpen
	}
	closed := make(chan struct{})
	b.closed = closed
	return []conn.ReceiveFunc{func(bufs [][]byte, sizes []int, eps []conn.Endpoint) (int, error) {
		var p *packet
		select {
		case <-closed:
			return 0, net.ErrClosed
		case p = <-b.queue:
		}
		for n := 0; ; {
			sizes[n], eps[n] = copy(bufs[n], p.b[:p.n]), p.from
			packets.Put(p)
			if n++; n == len(bufs) {
				return n, nil
			}
			select {
			case p = <-b.queue:
			default:
				return n, nil
			}
		}
	}}, port, nil
}

func (b *Bind) Close() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed != nil {
		close(b.closed)
		b.closed = nil
	}
	return nil
}

// Send drops packets while the peer is not connected, except for the latest
// handshake.
func (b *Bind) Send(bufs [][]byte, ep conn.Endpoint) error {
	if e, ok := ep.(udpEndpoint); ok {
		if c := b.udp.Load(); c != nil {
			for _, buf := range bufs {
				c.WriteToUDPAddrPort(buf, e.addr)
			}
		}
		return nil
	}
	e, ok := ep.(*endpoint)
	if !ok {
		return conn.ErrWrongEndpointType
	}
	b.mu.RLock()
	p := b.peers[e.key]
	b.mu.RUnlock()
	if p == nil {
		return nil
	}
	c := p.conn.Load()
	for _, buf := range bufs {
		if c != nil {
			c.Write(buf)
		} else if len(buf) > 0 && buf[0] == device.MessageInitiationType {
			b := bytes.Clone(buf)
			p.handshake.Store(&b)
		}
	}
	return nil
}

// Listen accepts ordinary WireGuard peers on a UDP port; zero stops that.
func (b *Bind) Listen(port uint16) error {
	if old := b.udp.Swap(nil); old != nil {
		old.Close()
	}
	if port == 0 {
		return nil
	}
	pc, err := direct.ListenConfig().ListenPacket(context.Background(), "udp", fmt.Sprintf(":%d", port))
	if err != nil {
		return err
	}
	c := pc.(*net.UDPConn)
	b.udp.Store(c)
	go b.pump(func(buf []byte) (int, conn.Endpoint, error) {
		n, from, err := c.ReadFromUDPAddrPort(buf)
		return n, udpEndpoint{netip.AddrPortFrom(from.Addr().Unmap(), from.Port())}, err
	})
	return nil
}

func (b *Bind) receive(p *Peer, c net.Conn) {
	b.pump(func(buf []byte) (int, conn.Endpoint, error) {
		n, err := c.Read(buf)
		if err == nil {
			p.heard.Store(true)
		}
		return n, p.ep, err
	})
}

// pump moves packets to WireGuard until read fails.
func (b *Bind) pump(read func([]byte) (int, conn.Endpoint, error)) {
	for {
		p := packets.Get().(*packet)
		n, from, err := read(p.b[:])
		if err != nil {
			packets.Put(p)
			return
		}
		p.n, p.from = n, from
		select {
		case b.queue <- p:
		default: // full: drop, as a socket would
			packets.Put(p)
		}
	}
}

func (b *Bind) ParseEndpoint(s string) (conn.Endpoint, error) {
	if k, err := hex.DecodeString(s); err != nil || len(k) != 32 {
		return nil, errors.New("endpoint must be a public key")
	}
	return newEndpoint(s), nil
}

func (b *Bind) SetMark(uint32) error { return nil }
func (b *Bind) BatchSize() int       { return batch }
