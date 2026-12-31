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
	"sitka/internal/mux"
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
	filter   *mux.Filter // nil: the network is open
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
	subnets := map[string][]netip.Prefix{} // by node
	var later []*wanted
	for _, n := range s.Nodes {
		ip, err := netip.ParseAddr(n.Ip)
		if err != nil || !cidr.Contains(ip) || len(n.PublicKey) != 32 {
			return nil, fmt.Errorf("server sent an invalid node %q", n.Name)
		}
		routes := v.routes(n, cidr)
		subnets[n.Id] = routes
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
	if s.Closed {
		v.filter = filter(s, v, subnets, self)
	}
	return v, nil
}

var protocols = map[string]byte{"": 0, "icmp": 1, "tcp": 6, "udp": 17}

// filter turns rules about this node and the devices attached to it into addresses. What it
// does not understand allows nothing.
func filter(s *pb.NetworkSnapshot, v *view, subnets map[string][]netip.Prefix, self string) *mux.Filter {
	own, all := map[string][]netip.Prefix{}, map[string][]netip.Prefix{} // without and with subnets
	mine := map[string]bool{}
	for _, n := range s.Nodes {
		ip, _ := netip.ParseAddr(n.Ip) // checked before
		own[n.Id] = []netip.Prefix{netip.PrefixFrom(ip, 32)}
		all[n.Id] = append(slices.Clone(own[n.Id]), subnets[n.Id]...)
		mine[n.Id] = n.Id == self || n.GatewayNodeId == self
	}
	var rules []mux.Allow
	for _, r := range s.Rules {
		proto, known := protocols[r.Protocol]
		if !known || !r.ToEverything && !mine[r.ToNodeId] {
			continue
		}
		a := mux.Allow{Everyone: r.FromEveryone, Everything: r.ToEverything, Protocol: proto}
		for _, id := range r.FromNodeIds {
			a.From = append(a.From, all[id]...)
		}
		switch {
		case r.ToEverything:
		case r.ToInternet:
			if a.Internet = r.ToNodeId == self; a.Internet && v.cidr.IsValid() {
				a.To = []netip.Prefix{v.cidr}
			}
		case r.ToRoute != "":
			for _, p := range subnets[r.ToNodeId] {
				if p.String() == r.ToRoute {
					a.To = append(a.To, p)
				}
			}
		default:
			a.To = own[r.ToNodeId]
		}
		valid := true
		for _, p := range r.Ports {
			valid = valid && p.First <= p.Last && p.Last <= 65535
			a.Ports = append(a.Ports, [2]uint16{uint16(p.First), uint16(p.Last)})
		}
		if valid {
			rules = append(rules, a)
		}
	}
	return mux.NewFilter(rules)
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
