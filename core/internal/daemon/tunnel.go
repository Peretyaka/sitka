package daemon

import (
	"bufio"
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/pion/stun/v4"
	"golang.zx2c4.com/wireguard/device"

	pb "sitka/gen/sitka/v1"
	"sitka/internal/client"
	"sitka/internal/dns"
	"sitka/internal/mux"
	"sitka/internal/p2p"
	"sitka/internal/share"
)

const (
	keepaliveInterval = 20 * time.Second
	maxBackoff        = 30 * time.Second
	// WireGuard renews sessions every two minutes while keepalives flow.
	handshakeTTL = 3 * time.Minute
	sendQueue    = 256
)

type peer struct {
	node   *pb.Node
	ip     netip.Addr
	conn   *p2p.Peer // nil for an ordinary WireGuard device attached to this gateway
	config string    // as last given to WireGuard
}

// indirect is an ordinary WireGuard device behind another node.
type indirect struct {
	node    *pb.Node
	ip      netip.Addr
	gateway string // key in tunnel.peers
}

// tunnel runs one network until its context is cancelled.
type tunnel struct {
	d       *Daemon
	link    *link
	account client.Account
	cancel  context.CancelFunc
	first   chan error    // first success or refusal
	stopped chan struct{} // closed when run returns
	out     chan *pb.ConnectRequest

	// Used only by the run goroutine.
	private   []byte
	node      client.Node
	listening uint16 // open for ordinary WireGuard devices
	share     *share.Share

	mu    sync.Mutex // guards the fields below
	relay *pb.Relay
	port  *mux.Port
	bind  *p2p.Bind
	dev   *device.Device
	real  netip.Prefix
	local netip.Prefix
	peers map[string]*peer // by public key, hex
	err   error
	// Problems that do not stop the network.
	notice  error
	behind  []indirect
	routes  []RouteStatus
	shared  []netip.Prefix
	offered []netip.Prefix
	zone    *dns.Zone
	sites   []offer    // all that the network offers
	lookups []dns.Site // those in use
	domains []ownDomain
	chosen  []string // sites and own domains that the user has turned on
	// Sites that this device leads to, and those its owner allows in vain.
	sharedSites  []string
	offeredSites []string
	exits        []*pb.Node // may carry internet traffic
	exiting      bool       // one of them does so for this host
	gives        bool       // this device does so for others
	closed       bool       // only what rules allow passes
}

func (t *tunnel) run(ctx context.Context) {
	defer close(t.stopped)
	defer t.disconnect()
	backoff := time.Second
	for {
		healthy, err := t.follow(ctx)
		if ctx.Err() != nil {
			return
		}
		if healthy {
			backoff = time.Second
		}
		if client.Denied(err) {
			t.disconnect() // access is gone: stop carrying traffic at once
			backoff = maxBackoff
		}
		t.setError(err)
		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff):
			backoff = min(backoff*2, maxBackoff)
		}
	}
}

// setError records the state of the connection to the server.
func (t *tunnel) setError(err error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if err != nil && (t.err == nil || t.err.Error() != err.Error()) {
		slog.Warn("network problem", "network", t.link.Label, "err", err)
	}
	t.err = err
	if err != nil && !client.Denied(err) {
		return // temporary: keep trying
	}
	select {
	case t.first <- err:
	default: // already reported
	}
}

// follow applies updates from the coordinator until the stream breaks. Existing
// connections between peers do not depend on it.
func (t *tunnel) follow(ctx context.Context) (healthy bool, err error) {
	private, public, err := decodeKey(t.link.PrivateKey)
	if err != nil {
		return false, err
	}
	if t.node, err = t.account.Join(ctx, t.link.NetworkID, t.d.hostname, public); err != nil {
		return false, err
	}
	t.private = private

	ctx, cancel := context.WithCancel(ctx)
	stream := t.account.Coordinate(ctx)
	var wg sync.WaitGroup
	defer wg.Wait()
	defer cancel()
	err = stream.Send(&pb.ConnectRequest{Message: &pb.ConnectRequest_Hello{Hello: &pb.Hello{Token: t.account.Token, NodeId: t.node.ID, AppliesRules: true}}})
	if err == nil {
		wg.Go(func() {
			// HTTP/2 does not notice a cancelled context while the request is open.
			defer stream.CloseRequest()
			tick := time.NewTicker(keepaliveInterval)
			defer tick.Stop()
			for {
				m := &pb.ConnectRequest{Message: &pb.ConnectRequest_Keepalive{Keepalive: &pb.Keepalive{}}}
				select {
				case <-ctx.Done():
					return
				case m = <-t.out:
				case <-tick.C:
				}
				if stream.Send(m) != nil {
					return // Receive reports the reason
				}
			}
		})
	}
	for {
		m, err := stream.Receive()
		if err != nil {
			return healthy, err
		}
		switch m := m.Message.(type) {
		case *pb.ConnectResponse_Relay:
			t.mu.Lock()
			t.relay = m.Relay
			t.mu.Unlock()
		case *pb.ConnectResponse_Snapshot:
			if err := t.apply(m.Snapshot); err != nil {
				return healthy, err
			}
			healthy = true
			t.setError(nil)
		case *pb.ConnectResponse_Signal:
			t.mu.Lock()
			for _, p := range t.peers {
				if p.conn != nil && p.node.Id == m.Signal.NodeId {
					p.conn.Receive(m.Signal.Payload)
				}
			}
			t.mu.Unlock()
		}
	}
}

// signal queues a message for a peer. Peers retry, so losing one is harmless.
func (t *tunnel) signal(nodeID string, payload []byte) {
	select {
	case t.out <- &pb.ConnectRequest{Message: &pb.ConnectRequest_Signal{Signal: &pb.Signal{NodeId: nodeID, Payload: payload}}}:
	default:
	}
}

func (t *tunnel) connect(cidr netip.Prefix) error {
	port, local, err := t.d.attach(t.link, t.node.IP, cidr)
	if err != nil {
		return err
	}
	bind := p2p.NewBind()
	dev := device.NewDevice(port, bind, device.NewLogger(device.LogLevelError, t.link.Label+": "))
	err = dev.IpcSet("private_key=" + hex.EncodeToString(t.private) + "\n")
	if err == nil {
		err = dev.Up()
	}
	if err == nil {
		err = t.d.iface.add(port.Self(), local)
	}
	if err != nil {
		dev.Close()
		return err
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.port, t.bind, t.dev, t.real, t.local, t.peers = port, bind, dev, cidr, local, map[string]*peer{}
	slog.Info("network up", "network", t.link.Label, "ip", port.Self(), "prefix", local)
	return nil
}

func (t *tunnel) disconnect() {
	t.mu.Lock()
	port, bind, dev, local, routes := t.port, t.bind, t.dev, t.local, t.routes
	t.port, t.bind, t.dev, t.peers, t.behind, t.routes, t.shared, t.offered, t.notice, t.zone = nil, nil, nil, nil, nil, nil, nil, nil, nil, nil
	t.exits, t.exiting, t.gives, t.closed = nil, false, false, false
	t.sites, t.lookups, t.sharedSites, t.offeredSites, t.domains = nil, nil, nil, nil, nil
	t.mu.Unlock()
	if dev == nil {
		return
	}
	for _, r := range routes {
		if err := t.d.iface.delRoute(port.Self(), r.Local); err != nil {
			slog.Warn("cleanup", "network", t.link.Label, "err", err)
		}
	}
	if err := t.d.iface.remove(port.Self(), local); err != nil {
		slog.Warn("cleanup", "network", t.link.Label, "err", err)
	}
	t.d.updateNames()
	dev.Close() // also closes the port
	bind.RemoveAll()
	t.listening = 0
	if t.share != nil {
		t.share.Close()
		t.share = nil
	}
	slog.Info("network down", "network", t.link.Label)
}

// apply makes the set of peers match a snapshot.
func (t *tunnel) apply(s *pb.NetworkSnapshot) error {
	cidr, err := netip.ParsePrefix(s.Cidr)
	if err != nil {
		return fmt.Errorf("server sent an invalid network: %w", err)
	}
	if t.dev != nil && t.real != cidr {
		t.disconnect()
	}
	if t.dev == nil {
		if err := t.connect(cidr); err != nil {
			return err
		}
	}
	v, err := parseSnapshot(s, cidr, t.node.ID)
	if err != nil {
		return err
	}
	t.port.SetFilter(v.filter) // before there are peers
	t.d.mu.Lock()
	exit := t.link.Exit
	t.d.mu.Unlock()
	exiting := false
	seen := map[string]bool{}
	for _, w := range v.peers {
		seen[w.key] = true
		if w.node.Exit && w.node.Id == exit {
			exiting = true
			w.allowed = append(w.allowed, everything)
		}
		t.mu.Lock()
		p := t.peers[w.key]
		t.mu.Unlock()
		if p != nil && (p.conn == nil) != w.attached {
			t.removePeer(w.key)
			p = nil
		}
		if p == nil {
			p = &peer{}
			if !w.attached {
				p.conn = t.bind.Add(w.key, t.peerConfig(w.node.Id))
			}
		}
		config := "public_key=" + w.key + "\n"
		if !w.attached {
			config += "endpoint=" + w.key + "\npersistent_keepalive_interval=25\n"
		}
		config += "replace_allowed_ips=true\n"
		for _, a := range w.allowed {
			config += "allowed_ip=" + a.String() + "\n"
		}
		if p.config != config {
			if err := t.dev.IpcSet(config); err != nil {
				return err
			}
		}
		t.mu.Lock()
		p.node, p.ip, p.config = w.node, w.ip, config
		t.peers[w.key] = p
		t.mu.Unlock()
		if p.conn != nil {
			p.conn.SetOnline(w.node.Online)
		}
	}
	t.mu.Lock()
	t.behind = nil // refers to peers that may go now
	var gone []string
	for key := range t.peers {
		if !seen[key] {
			gone = append(gone, key)
		}
	}
	t.mu.Unlock()
	for _, key := range gone {
		if err := t.removePeer(key); err != nil {
			return err
		}
	}
	notice := v.problems
	if v.port != t.listening {
		err := t.bind.Listen(v.port)
		notice = errors.Join(notice, err)
		if t.listening = v.port; err != nil {
			t.listening = 0 // try again with the next snapshot
		}
	}
	notice = errors.Join(notice, t.applyRoutes(v, exiting))
	t.mu.Lock()
	network, routes, shared := mux.Route{Real: t.real, Local: t.local}, t.routes, t.shared
	t.mu.Unlock()
	domains, err := t.d.ownDomains(s, func(r []*pb.DnsRecord) map[string]netip.Addr { return names(r, network, routes, shared) })
	notice = errors.Join(notice, err)
	t.d.mu.Lock()
	chosen := slices.Clone(t.link.Sites)
	t.d.mu.Unlock()
	t.mu.Lock()
	t.behind, t.notice, t.closed = v.behind, notice, s.Closed
	t.zone, t.domains, t.chosen = zone(s, network, routes, shared), domains, chosen
	t.mu.Unlock()
	t.d.updateNames()
	if notice != nil {
		slog.Warn("network problem", "network", t.link.Label, "err", notice)
	}
	return nil
}

func (t *tunnel) removePeer(key string) error {
	t.mu.Lock()
	delete(t.peers, key)
	t.mu.Unlock()
	err := t.dev.IpcSet("public_key=" + key + "\nremove=true\n")
	t.bind.Remove(key)
	return err
}

// applyRoutes makes subnets of other nodes reachable and serves our own.
func (t *tunnel) applyRoutes(v *view, exiting bool) error {
	t.d.mu.Lock()
	allowed, allowedSites := slices.Clone(t.link.Share), slices.Clone(t.link.ShareSites)
	t.d.mu.Unlock()
	var shared []netip.Prefix
	// Sharing the internet does not include subnets, or the other way round.
	internet := func(p netip.Prefix) bool { return p == everything }
	gives := v.exit && slices.ContainsFunc(allowed, internet)
	offered := slices.Clone(allowed)
	if gives {
		offered = slices.DeleteFunc(offered, internet)
	}
	sharedSites, offeredSites := split(v.asked, allowedSites, slices.ContainsFunc(allowed, internet))
	allowed = slices.DeleteFunc(allowed, internet)
	for _, r := range v.own {
		if slices.ContainsFunc(allowed, func(a netip.Prefix) bool { return a.Bits() <= r.Bits() && a.Contains(r.Addr()) }) {
			shared = append(shared, r)
			offered = slices.DeleteFunc(offered, func(p netip.Prefix) bool { return !internet(p) && p.Overlaps(r) })
		}
	}
	sites, ranges, siteProblems := t.used(v.sites)
	remote, problems := t.d.reserveRoutes(t.link, t.local, append(slices.SortedFunc(maps.Keys(v.via), netip.Prefix.Compare), ranges...))
	problems = errors.Join(problems, siteProblems)
	if (gives || len(shared) > 0 || len(sharedSites) > 0) && t.share == nil {
		t.share = share.New(mtu, t.port.Send)
	}
	served := slices.Clone(shared)
	if len(sharedSites) > 0 {
		served = append(served, v.cidr)
	}
	if t.share != nil {
		t.share.SetSites(share.Sites{Range: v.cidr, Domains: sharedSites, Private: allowed})
	}
	routes := mux.Routes{Remote: remote, Transit: v.transit, Shared: served, Exit: gives, Default: exiting}
	if t.share != nil {
		routes.Deliver = t.share.Deliver
	}
	if err := t.port.SetRoutes(routes); err != nil {
		return errors.Join(problems, err)
	}
	var now []RouteStatus
	for _, r := range remote {
		now = append(now, RouteStatus{r.Real, r.Local, v.via[r.Real]})
	}
	had := func(list []RouteStatus, p netip.Prefix) bool {
		return slices.ContainsFunc(list, func(r RouteStatus) bool { return r.Local == p })
	}
	for _, r := range t.routes {
		if !had(now, r.Local) {
			problems = errors.Join(problems, t.d.iface.delRoute(t.port.Self(), r.Local))
		}
	}
	for _, r := range now {
		if !had(t.routes, r.Local) {
			problems = errors.Join(problems, t.d.iface.addRoute(t.port.Self(), r.Local))
		}
	}
	t.mu.Lock()
	t.routes, t.shared, t.offered = now, shared, offered
	t.exits, t.exiting, t.gives = v.exits, exiting, gives
	t.sites, t.lookups, t.sharedSites, t.offeredSites = v.sites, lookups(sites, remote), sharedSites, offeredSites
	t.mu.Unlock()
	return problems
}

func (t *tunnel) peerConfig(nodeID string) p2p.Config {
	return p2p.Config{
		Self:      publicHex(t.node.PublicKey),
		Servers:   t.servers,
		Web:       t.account.Relay,
		Interface: t.d.iface.name(),
		Avoid:     t.d.inVPN,
		Send:      func(_ string, payload []byte) { t.signal(nodeID, payload) },
	}
}

func (t *tunnel) servers() []*stun.URI {
	t.mu.Lock()
	r := t.relay
	t.mu.Unlock()
	if r == nil {
		return nil
	}
	host := r.Host
	if host == "" {
		if u, err := url.Parse(t.account.Server); err == nil {
			host = u.Hostname()
		}
	}
	turn := func(proto stun.ProtoType) *stun.URI {
		return &stun.URI{Scheme: stun.SchemeTypeTURN, Host: host, Port: int(r.Port), Username: r.Username, Password: r.Password, Proto: proto}
	}
	return []*stun.URI{
		{Scheme: stun.SchemeTypeSTUN, Host: host, Port: int(r.Port), Proto: stun.ProtoTypeUDP},
		turn(stun.ProtoTypeUDP), turn(stun.ProtoTypeTCP),
	}
}

type peerStats struct {
	Handshake time.Time
	Rx, Tx    int64
}

// stats reads live counters from WireGuard, keyed by public key.
func (t *tunnel) stats() (map[string]peerStats, error) {
	if t.dev == nil {
		return nil, errors.New("not connected")
	}
	text, err := t.dev.IpcGet()
	if err != nil {
		return nil, err
	}
	out, key := map[string]peerStats{}, ""
	for sc := bufio.NewScanner(strings.NewReader(text)); sc.Scan(); {
		k, v, _ := strings.Cut(sc.Text(), "=")
		if k == "public_key" {
			key = v
		}
		if key == "" {
			continue
		}
		s := out[key]
		n, _ := strconv.ParseInt(v, 10, 64)
		switch k {
		case "last_handshake_time_sec":
			if n > 0 {
				s.Handshake = time.Unix(n, 0)
			}
		case "rx_bytes":
			s.Rx = n
		case "tx_bytes":
			s.Tx = n
		}
		out[key] = s
	}
	return out, nil
}
