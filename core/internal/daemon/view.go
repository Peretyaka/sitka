package daemon

import (
	"encoding/hex"
	"errors"
	"fmt"
	"net/netip"
	"slices"

	pb "sitka/gen/sitka/v1"
	"sitka/internal/dns"
	"sitka/internal/inet"
)

// view is a snapshot as one node acts on it.
type view struct {
	peers   []*wanted
	behind  []indirect
	via     map[netip.Prefix]string // subnets of other nodes and the names of those nodes
	own     []netip.Prefix          // subnets routed to this node
	transit []netip.Prefix          // addresses behind devices attached to this node
	exits   []*pb.Node              // may carry internet traffic of this host
	exit    bool                    // this node may carry that of others
	sites   []offer                 // reachable through other nodes
	asked   []string                // sites that this node may lead to
	cidr    netip.Prefix            // for these sites
	port    uint16                  // for ordinary WireGuard devices, 0 if not a gateway
	// Routes that cannot be used do not stop the rest.
	problems error
}

// wanted is a peer as WireGuard should know it.
type wanted struct {
	node     *pb.Node
	key      string
	ip       netip.Addr
	attached bool // an ordinary WireGuard device that connects to this node
	allowed  []netip.Prefix
}

func parseSnapshot(s *pb.NetworkSnapshot, cidr netip.Prefix, self string) (*view, error) {
	v := &view{via: map[netip.Prefix]string{}}
	byID := map[string]*wanted{}
	var later []*wanted
	for _, n := range s.Nodes {
		ip, err := netip.ParseAddr(n.Ip)
		if err != nil || !cidr.Contains(ip) || len(n.PublicKey) != 32 {
			return nil, fmt.Errorf("server sent an invalid node %q", n.Name)
		}
		routes := v.routes(n, cidr)
		domains, sites := v.domains(n)
		if n.Id == self {
			v.own, v.port, v.exit = routes, uint16(n.GatewayPort), n.Exit
			v.asked, v.cidr = domains, sites
			continue
		}
		for _, r := range routes {
			v.via[r] = n.Name
		}
		w := &wanted{node: n, key: hex.EncodeToString(n.PublicKey), ip: ip, allowed: append([]netip.Prefix{netip.PrefixFrom(ip, 32)}, routes...)}
		switch n.GatewayNodeId {
		case "":
			if n.Exit {
				v.exits = append(v.exits, n)
			}
			for _, d := range domains {
				v.sites = append(v.sites, offer{d, n.Id, n.Name, sites})
			}
			if len(domains) > 0 {
				w.allowed = append(w.allowed, sites)
			}
			byID[n.Id] = w
			v.peers = append(v.peers, w)
		case self:
			w.attached = true
			v.transit = append(v.transit, w.allowed...)
			v.peers = append(v.peers, w)
		default:
			later = append(later, w)
		}
	}
	for _, w := range later {
		if g := byID[w.node.GatewayNodeId]; g != nil {
			g.allowed = append(g.allowed, w.allowed...)
			v.behind = append(v.behind, indirect{w.node, w.ip, g.key})
		} else {
			for _, r := range w.allowed[1:] {
				delete(v.via, r)
			}
		}
	}
	return v, nil
}

// domains returns the sites of a node and the range that stands for them.
func (v *view) domains(n *pb.Node) (out []string, cidr netip.Prefix) {
	if len(n.Domains) == 0 || n.GatewayNodeId != "" {
		return nil, cidr
	}
	cidr, err := netip.ParsePrefix(n.DomainsCidr)
	if err != nil || cidr != cidr.Masked() || cidr.Bits() != inet.SitesBits || !inet.Sites.Contains(cidr.Addr()) || cidr == v.cidr ||
		slices.ContainsFunc(v.sites, func(o offer) bool { return o.cidr == cidr }) {
		v.problems = errors.Join(v.problems, fmt.Errorf("ignoring the sites of %s", n.Name))
		return nil, netip.Prefix{}
	}
	for _, s := range n.Domains {
		d, err := dns.ParseDomain(s)
		if err != nil || d != s {
			v.problems = errors.Join(v.problems, fmt.Errorf("ignoring the site %q of %s", s, n.Name))
			continue
		}
		out = append(out, d)
	}
	return out, cidr
}

// routes returns the subnets of a node that are safe to use.
func (v *view) routes(n *pb.Node, cidr netip.Prefix) (out []netip.Prefix) {
	for _, s := range n.Routes {
		p, err := netip.ParsePrefix(s)
		taken := func(q netip.Prefix) bool { return q.Overlaps(p) }
		if err == nil && (p != p.Masked() || !isRoutable(p) || taken(cidr) || slices.ContainsFunc(out, taken) || slices.ContainsFunc(v.own, taken)) {
			err = fmt.Errorf("ignoring the route %s of %s", s, n.Name)
		}
		for q := range v.via {
			if err == nil && taken(q) {
				err = fmt.Errorf("ignoring the route %s of %s: it overlaps %s", s, n.Name, q)
			}
		}
		if err != nil {
			v.problems = errors.Join(v.problems, err)
			continue
		}
		out = append(out, p)
	}
	return out
}
