package coordinator

import (
	"crypto/rand"
	"log/slog"
	"net"
	"strconv"
	"sync/atomic"
	"time"

	"github.com/pion/logging"
	"github.com/pion/turn/v5"

	pb "sitka/gen/sitka/v1"
)

const (
	credentialsTTL = 7 * 24 * time.Hour
	// Protects memory and ports of the whole server.
	maxAllocations = 10000
)

// loopback hosts relayed addresses. Two nodes that both use the relay meet
// there, and nothing else is reachable through it: no port range has to be
// published, and the relay cannot be used to probe the server's network.
var loopback = net.IPv4(127, 0, 0, 1)

// Relay is a STUN and TURN server on one port, over UDP and TCP.
type Relay struct {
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
	r := &Relay{secret: rand.Text(), host: host, port: port}
	generator := func() turn.RelayAddressGenerator {
		return &turn.RelayAddressGeneratorStatic{RelayAddress: loopback, Address: loopback.String()}
	}
	permit := func(_ net.Addr, peer net.IP) bool { return peer.Equal(loopback) }
	logs := logging.NewDefaultLoggerFactory()
	r.server, err = turn.NewServer(turn.ServerConfig{
		Realm:             "sitka",
		LoggerFactory:     logs,
		AuthHandler:       turn.LongTermTURNRESTAuthHandler(r.secret, logs.NewLogger("turn")),
		PacketConnConfigs: []turn.PacketConnConfig{{PacketConn: udp, RelayAddressGenerator: generator(), PermissionHandler: permit}},
		ListenerConfigs:   []turn.ListenerConfig{{Listener: tcp, RelayAddressGenerator: generator(), PermissionHandler: permit}},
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
