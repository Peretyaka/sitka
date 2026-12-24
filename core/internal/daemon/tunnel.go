package daemon

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"log/slog"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.zx2c4.com/wireguard/conn"
	"golang.zx2c4.com/wireguard/device"

	"sitka/internal/client"
	"sitka/internal/mux"
)

const (
	syncInterval = 5 * time.Second
	// WireGuard renews sessions every two minutes while keepalives flow.
	handshakeTTL = 3 * time.Minute
	maxEndpoints = 16 // server limit
)

type peer struct {
	node client.Node
	next int // endpoint to try next
}

// tunnel runs one network until its context is cancelled.
type tunnel struct {
	d       *Daemon
	link    *link
	account client.Account
	cancel  context.CancelFunc
	first   chan error    // result of the first connection attempt
	stopped chan struct{} // closed when run returns

	// Used only by the run goroutine.
	node      client.Node
	published []string

	mu    sync.Mutex // guards the fields below, which status reads
	port  *mux.Port
	dev   *device.Device
	real  netip.Prefix
	local netip.Prefix
	peers map[string]*peer // by public key
	err   error
}

func (t *tunnel) run(ctx context.Context) {
	defer close(t.stopped)
	defer t.disconnect()
	tick := time.NewTicker(syncInterval)
	defer tick.Stop()
	for first := true; ; first = false {
		var err error
		if t.dev == nil {
			err = t.connect(ctx)
		}
		if err == nil {
			err = t.sync(ctx)
		}
		if client.Denied(err) {
			t.disconnect() // access is gone: stop carrying traffic at once
		}
		if ctx.Err() != nil {
			return
		}
		t.mu.Lock()
		if err != nil && (t.err == nil || t.err.Error() != err.Error()) {
			slog.Warn("network problem", "network", t.link.Label, "err", err)
		}
		t.err = err
		t.mu.Unlock()
		if first {
			t.first <- err
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

func (t *tunnel) connect(ctx context.Context) error {
	private, public, err := decodeKey(t.link.PrivateKey)
	if err != nil {
		return err
	}
	node, err := t.account.Join(ctx, t.link.NetworkID, t.d.hostname, public)
	if err != nil {
		return err
	}
	m, err := t.account.Netmap(ctx, t.link.NetworkID)
	if err != nil {
		return err
	}
	port, local, err := t.d.attach(t.link, node.IP, m.Network.CIDR)
	if err != nil {
		return err
	}
	dev := device.NewDevice(port, conn.NewDefaultBind(), device.NewLogger(device.LogLevelError, t.link.Label+": "))
	if err := dev.IpcSet("private_key=" + hex.EncodeToString(private) + "\n"); err != nil {
		dev.Close()
		return err
	}
	if err := dev.Up(); err != nil {
		dev.Close()
		return err
	}
	if err := t.d.iface.add(port.Self(), local); err != nil {
		dev.Close()
		return err
	}
	t.node, t.published = node, nil
	t.mu.Lock()
	defer t.mu.Unlock()
	t.port, t.dev, t.real, t.local, t.peers = port, dev, m.Network.CIDR, local, map[string]*peer{}
	slog.Info("network up", "network", t.link.Label, "ip", port.Self(), "prefix", local)
	return nil
}

func (t *tunnel) disconnect() {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.dev == nil {
		return
	}
	if err := t.d.iface.remove(t.port.Self(), t.local); err != nil {
		slog.Warn("cleanup", "network", t.link.Label, "err", err)
	}
	t.dev.Close() // also closes the port
	t.dev, t.port, t.peers = nil, nil, nil
	slog.Info("network down", "network", t.link.Label)
}

// sync applies the current list of nodes. If the server cannot be reached, the
// last known configuration stays in place.
func (t *tunnel) sync(ctx context.Context) error {
	stats, listenPort, err := t.stats()
	if err != nil {
		return err
	}
	if err := t.publish(ctx, listenPort); err != nil {
		return err
	}
	m, err := t.account.Netmap(ctx, t.link.NetworkID)
	if err != nil {
		return err
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	conf, peers, err := reconcile(t.peers, m.Nodes, t.node.PublicKey, stats, time.Now())
	if err != nil {
		return err
	}
	if conf != "" {
		if err := t.dev.IpcSet(conf); err != nil {
			return err
		}
	}
	t.peers = peers
	return nil
}

func (t *tunnel) publish(ctx context.Context, port int) error {
	addrs, err := t.d.iface.addresses()
	if err != nil {
		return err
	}
	endpoints := []string{}
	for _, a := range addrs {
		if len(endpoints) < maxEndpoints {
			endpoints = append(endpoints, netip.AddrPortFrom(a, uint16(port)).String())
		}
	}
	if t.published != nil && slices.Equal(endpoints, t.published) {
		return nil
	}
	if err := t.account.SetEndpoints(ctx, t.node.ID, endpoints); err != nil {
		return err
	}
	t.published = endpoints
	return nil
}

// reconcile returns the WireGuard changes that turn the old peers into nodes.
func reconcile(old map[string]*peer, nodes []client.Node, self string, stats map[string]peerStats, now time.Time) (string, map[string]*peer, error) {
	var conf strings.Builder
	peers := map[string]*peer{}
	for _, n := range nodes {
		if n.PublicKey == self {
			continue
		}
		key, err := base64.StdEncoding.DecodeString(n.PublicKey)
		if err != nil || len(key) != 32 || !n.IP.Is4() {
			return "", nil, fmt.Errorf("server sent an invalid node %q", n.Name)
		}
		p := &peer{node: n}
		prev, known := old[n.PublicKey]
		if known {
			p.next = prev.next
			if !slices.Equal(prev.node.Endpoints, n.Endpoints) {
				p.next = 0
			}
		}
		peers[n.PublicKey] = p

		var changes strings.Builder
		if !known || prev.node.IP != n.IP {
			fmt.Fprintf(&changes, "replace_allowed_ips=true\nallowed_ip=%s/32\npersistent_keepalive_interval=25\n", n.IP)
		}
		// Without a live session, walk through the published endpoints.
		if len(n.Endpoints) > 0 && now.Sub(stats[n.PublicKey].Handshake) > handshakeTTL {
			ep, err := netip.ParseAddrPort(n.Endpoints[p.next%len(n.Endpoints)])
			if err != nil {
				return "", nil, fmt.Errorf("server sent an invalid endpoint for %q", n.Name)
			}
			p.next++
			fmt.Fprintf(&changes, "endpoint=%s\n", ep)
		}
		if changes.Len() > 0 {
			fmt.Fprintf(&conf, "public_key=%x\n%s", key, changes.String())
		}
	}
	for k := range old {
		if peers[k] == nil {
			key, _ := base64.StdEncoding.DecodeString(k) // validated when added
			fmt.Fprintf(&conf, "public_key=%x\nremove=true\n", key)
		}
	}
	return conf.String(), peers, nil
}

type peerStats struct {
	Handshake time.Time
	Endpoint  string
	Rx, Tx    int64
}

// stats reads live counters from WireGuard, keyed by public key.
func (t *tunnel) stats() (map[string]peerStats, int, error) {
	text, err := t.dev.IpcGet()
	if err != nil {
		return nil, 0, err
	}
	out, listenPort, key := map[string]peerStats{}, 0, ""
	for sc := bufio.NewScanner(strings.NewReader(text)); sc.Scan(); {
		k, v, _ := strings.Cut(sc.Text(), "=")
		s := out[key]
		switch k {
		case "listen_port":
			listenPort, _ = strconv.Atoi(v)
		case "public_key":
			b, _ := hex.DecodeString(v)
			key = base64.StdEncoding.EncodeToString(b)
			s = peerStats{}
		case "endpoint":
			s.Endpoint = v
		case "last_handshake_time_sec":
			if sec, _ := strconv.ParseInt(v, 10, 64); sec > 0 {
				s.Handshake = time.Unix(sec, 0)
			}
		case "rx_bytes":
			s.Rx, _ = strconv.ParseInt(v, 10, 64)
		case "tx_bytes":
			s.Tx, _ = strconv.ParseInt(v, 10, 64)
		}
		if key != "" {
			out[key] = s
		}
	}
	return out, listenPort, nil
}
