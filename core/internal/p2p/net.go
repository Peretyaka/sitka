package p2p

import (
	"context"
	"errors"
	"io"
	"net"
	"net/netip"
	"strconv"
	"sync"
	"time"

	"github.com/pion/transport/v5"
	"github.com/pion/transport/v5/stdnet"

	"sitka/internal/direct"
)

const (
	dialTimeout = 10 * time.Second
	// The relay's own port gets this head start before the web address is tried.
	webDelay = 700 * time.Millisecond
)

// directNet makes ICE open its sockets outside of any exit node. It serves one
// attempt to connect.
type directNet struct {
	*stdnet.Net
	web     func(context.Context) (net.Conn, error) // may be nil
	relayed *sync.Map                               // ways to the relay that are taken
}

// ICE goes to the relay from every address of the host. The system knows better
// which one leads there, and a second path to the same relay is useless.
var errRelayed = errors.New("already connecting to the relay")

func (n directNet) once(way string) error {
	if _, again := n.relayed.LoadOrStore(way, true); again {
		return errRelayed
	}
	return nil
}

func newNet(web func(context.Context) (net.Conn, error)) (transport.Net, error) {
	n, err := stdnet.NewNet()
	return directNet{n, web, new(sync.Map)}, err
}

// ListenPacket is used by ICE only to reach the relay.
func (n directNet) ListenPacket(network, _ string) (net.PacketConn, error) {
	if err := n.once(network); err != nil {
		return nil, err
	}
	return listenPacket(network, ":0")
}

func listenPacket(network, address string) (net.PacketConn, error) {
	return direct.ListenConfig().ListenPacket(context.Background(), network, address)
}

func (directNet) ListenUDP(network string, local *net.UDPAddr) (transport.UDPConn, error) {
	address := ":0"
	if local != nil {
		address = local.String()
	}
	c, err := listenPacket(network, address)
	if err != nil {
		return nil, err
	}
	return c.(*net.UDPConn), nil
}

func (directNet) Dial(network, address string) (net.Conn, error) {
	return direct.DialContext(context.Background(), network, address)
}

func (n directNet) DialUDP(network string, _, remote *net.UDPAddr) (transport.UDPConn, error) {
	c, err := n.Dial(network, remote.String())
	if err != nil {
		return nil, err
	}
	return c.(*net.UDPConn), nil
}

// DialTCP is used by ICE only to reach the relay. Many networks let nothing but
// the web through, so the same relay is also available there.
func (n directNet) DialTCP(network string, _, remote *net.TCPAddr) (transport.TCPConn, error) {
	if err := n.once(network); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), dialTimeout)
	defer cancel()
	port := func(ctx context.Context) (net.Conn, error) { return direct.DialContext(ctx, network, remote.String()) }
	web := n.web
	if web != nil {
		web = func(ctx context.Context) (net.Conn, error) {
			if err := n.once("web"); err != nil { // IPv4 and IPv6 are tried at the same time
				return nil, err
			}
			return n.web(ctx)
		}
	}
	c, err := first(ctx, webDelay, port, web)
	if err != nil {
		return nil, err
	}
	return relayConn{c, remote}, nil
}

// first returns the connection that is ready first. The second way starts after
// the delay, or at once if the first one fails.
func first(ctx context.Context, delay time.Duration, ways ...func(context.Context) (net.Conn, error)) (net.Conn, error) {
	if ways[len(ways)-1] == nil {
		ways = ways[:len(ways)-1]
	}
	type result struct {
		c   net.Conn
		err error
	}
	results := make(chan result)
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	next, waiting := time.NewTimer(0), 0
	defer next.Stop()
	var errs error
	for len(ways) > 0 || waiting > 0 {
		select {
		case <-ctx.Done():
			return nil, errors.Join(errs, ctx.Err())
		case <-next.C:
			if len(ways) == 0 {
				continue
			}
			way := ways[0]
			ways, waiting = ways[1:], waiting+1
			go func() {
				c, err := way(ctx)
				select {
				case results <- result{c, err}:
				case <-ctx.Done():
					if err == nil {
						c.Close() // the other way was faster
					}
				}
			}()
			next.Reset(delay)
		case r := <-results:
			if r.err == nil {
				return r.c, nil
			}
			errs, waiting = errors.Join(errs, r.err), waiting-1
			next.Reset(0)
		}
	}
	return nil, errs
}

// relayConn lets any connection pass for a TCP one. Only the TURN client uses it,
// as a plain stream.
type relayConn struct {
	net.Conn
	remote *net.TCPAddr
}

// ICE needs TCP addresses, which a WebSocket does not have.
func (c relayConn) RemoteAddr() net.Addr { return c.remote }
func (c relayConn) LocalAddr() net.Addr {
	if a, ok := c.Conn.LocalAddr().(*net.TCPAddr); ok {
		return a
	}
	return &net.TCPAddr{IP: net.IPv4zero}
}

func (c relayConn) ReadFrom(r io.Reader) (int64, error) {
	return io.Copy(struct{ io.Writer }{c.Conn}, r)
}
func (c relayConn) CloseRead() error                       { return nil }
func (c relayConn) CloseWrite() error                      { return nil }
func (c relayConn) SetLinger(int) error                    { return nil }
func (c relayConn) SetKeepAlive(bool) error                { return nil }
func (c relayConn) SetKeepAlivePeriod(time.Duration) error { return nil }
func (c relayConn) SetNoDelay(bool) error                  { return nil }
func (c relayConn) SetReadBuffer(int) error                { return nil }
func (c relayConn) SetWriteBuffer(int) error               { return nil }

func resolve(network, address string) (a netip.AddrPort, err error) {
	host, service, err := net.SplitHostPort(address)
	if err != nil {
		return a, err
	}
	port, err := strconv.ParseUint(service, 10, 16)
	if err != nil {
		return a, err
	}
	kind := "ip"
	if last := network[len(network)-1]; last == '4' || last == '6' {
		kind += string(last)
	}
	ip, err := direct.Resolve(kind, host)
	return netip.AddrPortFrom(ip, uint16(port)), err
}

func (directNet) ResolveUDPAddr(network, address string) (*net.UDPAddr, error) {
	a, err := resolve(network, address)
	if err != nil {
		return nil, err
	}
	return net.UDPAddrFromAddrPort(a), nil
}

func (directNet) ResolveTCPAddr(network, address string) (*net.TCPAddr, error) {
	a, err := resolve(network, address)
	if err != nil {
		return nil, err
	}
	return net.TCPAddrFromAddrPort(a), nil
}
