// Package coordinator keeps connected nodes informed about their networks and
// passes signals between them. The api decides about access; the hub only leaves out of a
// view what does not concern the node.
package coordinator

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	pb "sitka/gen/sitka/v1"
	"sitka/gen/sitka/v1/sitkav1connect"
)

const (
	helloTimeout = 10 * time.Second
	idleTimeout  = time.Minute // clients send a keepalive every 20 seconds
	watchTimeout = 45 * time.Second
	maxSignal    = 16 << 10
	signalQueue  = 256
)

var (
	errOld      = connect.NewError(connect.CodePermissionDenied, errors.New("this network has access rules, which this version of Sitka does not know: update it"))
	errRevoked  = connect.NewError(connect.CodePermissionDenied, errors.New("no access to this network"))
	errSession  = connect.NewError(connect.CodeUnauthenticated, errors.New("session is closed"))
	errReplaced = connect.NewError(connect.CodeAborted, errors.New("the node connected again"))
	errIdle     = connect.NewError(connect.CodeDeadlineExceeded, errors.New("connection is idle"))
	errHello    = connect.NewError(connect.CodeInvalidArgument, errors.New("expected hello"))
)

type Hub struct {
	access sitkav1connect.AccessServiceClient
	relay  func(nodeID string) (*pb.Relay, error)
	// Proxies is how many proxies in front add X-Forwarded-For.
	Proxies int

	mu       sync.Mutex
	networks map[string]*network
}

type network struct {
	id      string
	refresh sync.Mutex // orders snapshot requests, so an older one cannot win

	// Guarded by Hub.mu.
	snapshot *pb.NetworkSnapshot
	conns    map[string]*peerConn // by node id
}

// peerConn is one connected node.
type peerConn struct {
	node, session, token string
	rules                bool // applies them
	net                  *network
	changed              chan struct{} // a new snapshot is available
	signals              chan *pb.Signal
	kicked               chan error
}

// kick ends the connection; only the first reason counts.
func (c *peerConn) kick(err error) {
	select {
	case c.kicked <- err:
	default:
	}
}

func NewHub(access sitkav1connect.AccessServiceClient, relay func(string) (*pb.Relay, error)) *Hub {
	return &Hub{access: access, relay: relay, networks: map[string]*network{}}
}

// clientAddress finds where a client connects from. Only the entries of X-Forwarded-For that
// our own proxies have added can be trusted.
func clientAddress(header http.Header, peer string, proxies int) string {
	if host, _, err := net.SplitHostPort(peer); err == nil {
		peer = host
	}
	var hops []string
	for _, v := range strings.Split(strings.Join(header.Values("X-Forwarded-For"), ","), ",") {
		if v = strings.TrimSpace(v); v != "" {
			hops = append(hops, v)
		}
	}
	hops = append(hops, peer)
	ip, err := netip.ParseAddr(hops[max(0, len(hops)-1-proxies)])
	if err != nil {
		return peer
	}
	return ip.Unmap().WithZone("").String()
}

// Connect implements CoordinatorService.
func (h *Hub) Connect(ctx context.Context, stream *connect.BidiStream[pb.ConnectRequest, pb.ConnectResponse]) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	incoming, ended := make(chan *pb.ConnectRequest), make(chan error, 1)
	go func() {
		for {
			m, err := stream.Receive()
			if err != nil {
				ended <- err
				return
			}
			select {
			case incoming <- m:
			case <-ctx.Done():
				return
			}
		}
	}()

	var hello *pb.Hello
	select {
	case m := <-incoming:
		hello = m.GetHello()
	case err := <-ended:
		return err
	case <-time.After(helloTimeout):
	}
	if hello == nil {
		return errHello
	}
	auth, err := h.access.Authenticate(ctx, connect.NewRequest(&pb.AuthenticateRequest{
		Token: hello.Token, NodeId: hello.NodeId, Address: clientAddress(stream.RequestHeader(), stream.Peer().Addr, h.Proxies),
	}))
	if err != nil {
		return public(err)
	}
	relay, err := h.relay(hello.NodeId)
	if err != nil {
		return err
	}
	if err := stream.Send(&pb.ConnectResponse{Message: &pb.ConnectResponse_Relay{Relay: relay}}); err != nil {
		return err
	}

	c := &peerConn{
		node: hello.NodeId, session: auth.Msg.SessionId, token: hello.Token, rules: hello.AppliesRules,
		changed: make(chan struct{}, 1), signals: make(chan *pb.Signal, signalQueue), kicked: make(chan error, 1),
	}
	h.join(auth.Msg.NetworkId, c)
	defer h.leave(c)
	if err := h.update(ctx, c.net); err != nil {
		return public(err)
	}

	idle := time.NewTimer(idleTimeout)
	defer idle.Stop()
	expired := time.NewTimer(time.Until(auth.Msg.ExpiresAt.AsTime()))
	defer expired.Stop()
	for {
		var out *pb.ConnectResponse
		select {
		case <-ctx.Done():
			return ctx.Err()
		case err := <-ended:
			return err
		case err := <-c.kicked:
			return err
		case <-expired.C:
			return errSession
		case <-idle.C:
			return errIdle
		case m := <-incoming:
			idle.Reset(idleTimeout)
			if s := m.GetSignal(); s != nil {
				h.forward(c, s)
			}
			continue
		case <-c.changed:
			out = &pb.ConnectResponse{Message: &pb.ConnectResponse_Snapshot{Snapshot: h.view(c)}}
		case s := <-c.signals:
			out = &pb.ConnectResponse{Message: &pb.ConnectResponse_Signal{Signal: s}}
		}
		if err := stream.Send(out); err != nil {
			return err
		}
	}
}

// denied reports a definite refusal by the api, as opposed to an outage.
func denied(err error) bool {
	code := connect.CodeOf(err)
	return code == connect.CodeUnauthenticated || code == connect.CodePermissionDenied || code == connect.CodeNotFound
}

// errUnavailable hides internal problems. Clients keep their tunnels on it.
var errUnavailable = connect.NewError(connect.CodeUnavailable, errors.New("temporarily unavailable"))

// public turns an api error into one that is safe to show to clients.
func public(err error) error {
	switch connect.CodeOf(err) {
	case connect.CodeUnauthenticated:
		return errSession
	case connect.CodePermissionDenied, connect.CodeNotFound:
		return errRevoked
	}
	slog.Error("api request failed", "err", err)
	return errUnavailable
}

func (h *Hub) join(networkID string, c *peerConn) {
	h.mu.Lock()
	defer h.mu.Unlock()
	n := h.networks[networkID]
	if n == nil {
		n = &network{id: networkID, conns: map[string]*peerConn{}}
		h.networks[networkID] = n
	}
	if old := n.conns[c.node]; old != nil {
		old.kick(errReplaced)
	}
	n.conns[c.node], c.net = c, n
}

func (h *Hub) leave(c *peerConn) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if c.net.conns[c.node] != c {
		return // replaced by a newer connection
	}
	delete(c.net.conns, c.node)
	if len(c.net.conns) == 0 {
		if h.networks[c.net.id] == c.net {
			delete(h.networks, c.net.id)
		}
		return
	}
	c.net.announce()
}

// announce tells every node to fetch the current view. The caller holds Hub.mu.
func (n *network) announce() {
	for _, c := range n.conns {
		select {
		case c.changed <- struct{}{}:
		default:
		}
	}
}

// update reloads a network from the api and disconnects nodes that lost access.
func (h *Hub) update(ctx context.Context, n *network) error {
	n.refresh.Lock()
	defer n.refresh.Unlock()
	res, err := h.access.GetNetworkSnapshot(ctx, connect.NewRequest(&pb.GetNetworkSnapshotRequest{NetworkId: n.id}))
	if err != nil && connect.CodeOf(err) != connect.CodeNotFound {
		return err
	}
	snapshot := &pb.NetworkSnapshot{NetworkId: n.id}
	if err == nil {
		snapshot = res.Msg.Snapshot
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	n.snapshot = snapshot
	for id, c := range n.conns {
		if !slices.ContainsFunc(snapshot.Nodes, func(node *pb.Node) bool { return node.Id == id }) {
			c.kick(errRevoked)
		} else if snapshot.Closed && !c.rules {
			c.kick(errOld)
		}
	}
	n.announce()
	return nil
}

// view returns the snapshot for one node, with presence filled in.
func (h *Hub) view(c *peerConn) *pb.NetworkSnapshot {
	h.mu.Lock()
	defer h.mu.Unlock()
	s := proto.CloneOf(c.net.snapshot)
	person := func(n *pb.Node) bool { return n.UserEmail != "" }
	if s.Isolated && slices.ContainsFunc(s.Nodes, func(n *pb.Node) bool { return n.Id == c.node && person(n) }) {
		// Neither side learns the other's key, so they cannot connect.
		hidden := map[string]bool{}
		s.Nodes = slices.DeleteFunc(s.Nodes, func(n *pb.Node) bool {
			hidden[n.Id] = n.Id != c.node && person(n)
			return hidden[n.Id]
		})
		s.Records = slices.DeleteFunc(s.Records, func(r *pb.DnsRecord) bool { return hidden[r.NodeId] })
	}
	if s.Closed {
		related(s, c.node)
	}
	for _, node := range s.Nodes {
		id := node.Id
		if node.GatewayNodeId != "" {
			id = node.GatewayNodeId // only the gateway knows more
		}
		node.Online = c.net.conns[id] != nil
	}
	return s
}

// related leaves in a snapshot what rules connect with one node or with the devices attached
// to it, in either direction. Others do not learn its key, so they cannot even connect.
func related(s *pb.NetworkSnapshot, self string) {
	mine, gateway := map[string]bool{}, map[string]string{}
	for _, n := range s.Nodes {
		mine[n.Id] = n.Id == self || n.GatewayNodeId == self
		gateway[n.Id] = n.GatewayNodeId
	}
	seen := map[string]bool{}
	see := func(id string) { seen[id], seen[gateway[id]] = true, true }
	type target struct {
		node, route string
		internet    bool
	}
	everything, open, sends := false, map[target]bool{}, map[string]bool{} // what this side reaches, and who reaches it
	var rules []*pb.Rule
	for _, r := range s.Rules {
		if r.FromEveryone {
			for _, n := range s.Nodes {
				r.FromNodeIds = append(r.FromNodeIds, n.Id)
			}
		}
		if slices.ContainsFunc(r.FromNodeIds, func(id string) bool { return mine[id] }) {
			if everything = everything || r.ToEverything; !r.ToEverything {
				see(r.ToNodeId)
				open[target{r.ToNodeId, r.ToRoute, r.ToInternet}] = true
			}
		}
		if r.ToEverything || mine[r.ToNodeId] {
			for _, id := range r.FromNodeIds {
				see(id)
				sends[id] = true
			}
			rules = append(rules, r)
		}
		if r.FromEveryone {
			r.FromNodeIds = nil
		}
	}
	s.Rules = rules
	hidden := map[string]bool{}
	s.Nodes = slices.DeleteFunc(s.Nodes, func(n *pb.Node) bool {
		hidden[n.Id] = !mine[n.Id] && !everything && !seen[n.Id]
		return hidden[n.Id]
	})
	s.Records = slices.DeleteFunc(s.Records, func(r *pb.DnsRecord) bool { return hidden[r.NodeId] })
	for _, n := range s.Nodes {
		if mine[n.Id] || everything {
			continue
		}
		if !open[target{n.Id, "", true}] {
			n.Exit, n.Domains, n.DomainsCidr = false, nil, ""
		}
		if !sends[n.Id] { // otherwise its subnets may be senders
			n.Routes = slices.DeleteFunc(n.Routes, func(r string) bool { return !open[target{n.Id, r, false}] })
		}
	}
}

// forward passes a signal to another connected node of the same network.
func (h *Hub) forward(from *peerConn, s *pb.Signal) {
	if len(s.Payload) > maxSignal {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if to := from.net.conns[s.NodeId]; to != nil {
		select {
		case to.signals <- &pb.Signal{NodeId: from.node, Payload: s.Payload}:
		default: // a slow receiver; peers retry
		}
	}
}

// Watch applies changes from the api until ctx is done.
func (h *Hub) Watch(ctx context.Context) {
	for ctx.Err() == nil {
		if err := h.watch(ctx); err != nil && ctx.Err() == nil {
			slog.Error("lost the change stream", "err", err)
		}
		select {
		case <-ctx.Done():
		case <-time.After(time.Second):
		}
	}
}

func (h *Hub) watch(ctx context.Context) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	watchdog := time.AfterFunc(watchTimeout, cancel)
	defer watchdog.Stop()
	stream, err := h.access.WatchChanges(ctx, connect.NewRequest(&pb.WatchChangesRequest{}))
	if err != nil {
		return err
	}
	defer stream.Close()
	for stream.Receive() {
		watchdog.Reset(watchTimeout)
		m := stream.Msg()
		h.closeSessions(m.ClosedSessionIds)
		var wg sync.WaitGroup
		var failed error
		var once sync.Once
		for _, n := range h.affected(m) {
			wg.Go(func() {
				err := h.update(ctx, n)
				if err == nil && m.All {
					err = h.recheck(ctx, n)
				}
				if err != nil {
					once.Do(func() { failed = err })
				}
			})
		}
		wg.Wait()
		if failed != nil {
			return failed // a new stream starts with a full reload
		}
	}
	return stream.Err()
}

func (h *Hub) affected(m *pb.WatchChangesResponse) (out []*network) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if m.All {
		for _, n := range h.networks {
			out = append(out, n)
		}
		return out
	}
	for _, id := range m.NetworkIds {
		if n := h.networks[id]; n != nil {
			out = append(out, n)
		}
	}
	return out
}

func (h *Hub) conns(n *network) (out []*peerConn) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, c := range n.conns {
		out = append(out, c)
	}
	return out
}

func (h *Hub) closeSessions(ids []string) {
	if len(ids) == 0 {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, n := range h.networks {
		for _, c := range n.conns {
			if slices.Contains(ids, c.session) {
				c.kick(errSession)
			}
		}
	}
}

// recheck finds sessions that were closed while changes were not flowing.
func (h *Hub) recheck(ctx context.Context, n *network) error {
	for _, c := range h.conns(n) {
		_, err := h.access.Authenticate(ctx, connect.NewRequest(&pb.AuthenticateRequest{Token: c.token, NodeId: c.node}))
		if err != nil && !denied(err) {
			return err
		}
		if err != nil {
			c.kick(public(err))
		}
	}
	return nil
}
