package coordinator

import (
	"context"
	"crypto/rand"
	"log/slog"
	"net"
	"net/http"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
	"github.com/pion/logging"
	"github.com/pion/turn/v5"

	pb "sitka/gen/sitka/v1"
)

const (
	credentialsTTL = 7 * 24 * time.Hour
	// Protects memory and ports of the whole server.
	maxAllocations = 10000
	// Keeps proxies from closing connections that look idle, and finds dead ones.
	webPing = 25 * time.Second
)

// loopback hosts relayed addresses. Two nodes that both use the relay meet
// there, and nothing else is reachable through it: no port range has to be
// published, and the relay cannot be used to probe the server's network.
var loopback = net.IPv4(127, 0, 0, 1)

// Relay is a STUN and TURN server on one port, over UDP and TCP. As an HTTP
// handler it offers the same TURN server over WebSocket.
type Relay struct {
	web         *webListener
	server      *turn.Server
	allocations atomic.Int64
	secret      string
	host        string
	port        uint32
}

// NewRelay listens on addr. host and port are what clients are told to use; an
// empty host means the host of the server itself.
func NewRelay(addr, host string, port uint32) (*Relay, error) {
	udp, err := net.ListenPacket("udp4", addr)
	if err != nil {
		return nil, err
	}
	tcp, err := net.Listen("tcp4", udp.LocalAddr().String())
	if err != nil {
		udp.Close()
		return nil, err
	}
	if port == 0 {
		_, p, _ := net.SplitHostPort(udp.LocalAddr().String())
		n, _ := strconv.ParseUint(p, 10, 16)
		port = uint32(n)
	}
	r := &Relay{web: &webListener{addr: tcp.Addr(), conns: make(chan net.Conn), closed: make(chan struct{})}, secret: rand.Text(), host: host, port: port}
	generator := func() turn.RelayAddressGenerator {
		return &turn.RelayAddressGeneratorStatic{RelayAddress: loopback, Address: loopback.String()}
	}
	permit := func(_ net.Addr, peer net.IP) bool { return peer.Equal(loopback) }
	listen := func(l net.Listener) turn.ListenerConfig {
		return turn.ListenerConfig{Listener: l, RelayAddressGenerator: generator(), PermissionHandler: permit}
	}
	logs := logging.NewDefaultLoggerFactory()
	r.server, err = turn.NewServer(turn.ServerConfig{
		Realm:             "sitka",
		LoggerFactory:     logs,
		AuthHandler:       turn.LongTermTURNRESTAuthHandler(r.secret, logs.NewLogger("turn")),
		PacketConnConfigs: []turn.PacketConnConfig{{PacketConn: udp, RelayAddressGenerator: generator(), PermissionHandler: permit}},
		ListenerConfigs:   []turn.ListenerConfig{listen(tcp), listen(r.web)},
		QuotaHandler:      func(_, _ string, _ net.Addr) bool { return r.allocations.Load() < maxAllocations },
		EventHandler: turn.EventHandler{
			OnAllocationCreated: func(_, _ net.Addr, _, _, _ string, _ net.Addr, _ int) { r.allocations.Add(1) },
			OnAllocationDeleted: func(_, _ net.Addr, _, _, _ string) { r.allocations.Add(-1) },
		},
	})
	if err != nil {
		udp.Close()
		tcp.Close()
		return nil, err
	}
	slog.Info("relay listening", "addr", udp.LocalAddr())
	return r, nil
}

// Credentials returns relay access for one node.
func (r *Relay) Credentials(nodeID string) (*pb.Relay, error) {
	user, password, err := turn.GenerateLongTermTURNRESTCredentials(r.secret, nodeID, credentialsTTL)
	return &pb.Relay{Host: r.host, Port: r.port, Username: user, Password: password}, err
}

func (r *Relay) Close() error { return r.server.Close() }

// ServeHTTP accepts a WebSocket that carries the same bytes as a TCP connection
// to the relay. Access is checked by TURN itself.
func (r *Relay) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	remote, err := net.ResolveTCPAddr("tcp", req.RemoteAddr)
	if err != nil {
		http.Error(w, "unknown address", http.StatusBadRequest)
		return
	}
	c, err := websocket.Accept(w, req, nil)
	if err != nil {
		return // already answered
	}
	ctx, cancel := context.WithCancel(context.Background())
	conn := &webConn{Conn: websocket.NetConn(ctx, c, websocket.MessageBinary), remote: remote, local: r.web.addr, cancel: cancel}
	select {
	case r.web.conns <- conn:
	case <-r.web.closed:
		conn.Close()
		return
	}
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(webPing):
		}
		ping, stop := context.WithTimeout(ctx, webPing)
		err := c.Ping(ping)
		stop()
		if err != nil {
			conn.Close()
			return
		}
	}
}

// webListener hands WebSocket connections over to the TURN server.
type webListener struct {
	addr   net.Addr
	conns  chan net.Conn
	closed chan struct{}
	once   sync.Once
}

func (l *webListener) Accept() (net.Conn, error) {
	select {
	case c := <-l.conns:
		return c, nil
	case <-l.closed:
		return nil, net.ErrClosed
	}
}

func (l *webListener) Close() error {
	l.once.Do(func() { close(l.closed) })
	return nil
}

func (l *webListener) Addr() net.Addr { return l.addr }

// webConn has the addresses of the connection underneath: TURN tells its clients
// apart by them.
type webConn struct {
	net.Conn
	remote, local net.Addr
	cancel        context.CancelFunc
}

func (c *webConn) RemoteAddr() net.Addr { return c.remote }
func (c *webConn) LocalAddr() net.Addr  { return c.local }
func (c *webConn) Close() error {
	defer c.cancel()
	return c.Conn.Close()
}
