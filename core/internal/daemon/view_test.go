package daemon

import (
	"bytes"
	"fmt"
	"net/netip"
	"strings"
	"testing"

	pb "sitka/gen/sitka/v1"
	"sitka/internal/client"
	"sitka/internal/mux"
)

func TestSites(t *testing.T) {
	cidr := netip.MustParsePrefix("10.7.0.0/24")
	node := func(i byte, id, sites string, domains ...string) *pb.Node {
		return &pb.Node{Id: id, Name: id, Ip: fmt.Sprintf("10.7.0.%d", i), PublicKey: bytes.Repeat([]byte{i}, 32), Domains: domains, DomainsCidr: sites}
	}
	s := &pb.NetworkSnapshot{Nodes: []*pb.Node{
		node(1, "laptop", ""),
		node(2, "office", "198.19.128.0/22", "crm.example.com", "co.uk", "Example.com"), // the last two are not usable
		node(3, "same", "198.19.128.0/22", "example.org"),
		node(4, "wide", "198.19.128.0/18", "example.org"),
		node(5, "public", "203.0.112.0/22", "example.org"),
		node(6, "lab", "198.19.132.0/22", "example.com"),
	}}
	v, err := parseSnapshot(s, cidr, "laptop")
	if err != nil {
		t.Fatal(err)
	}
	got := ""
	for _, o := range v.sites {
		got += fmt.Sprintln(o.domain, o.node, o.cidr)
	}
	if got != "crm.example.com office 198.19.128.0/22\nexample.com lab 198.19.132.0/22\n" || v.problems == nil {
		t.Errorf("sites %s, %v", got, v.problems)
	}
	for i, want := range []string{"[10.7.0.2/32 198.19.128.0/22]", "[10.7.0.3/32]", "[10.7.0.4/32]", "[10.7.0.5/32]", "[10.7.0.6/32 198.19.132.0/22]"} {
		if got := fmt.Sprint(v.peers[i].allowed); got != want {
			t.Errorf("%s may send from %s", v.peers[i].node.Name, got)
		}
	}
	if v, _ = parseSnapshot(s, cidr, "lab"); fmt.Sprint(v.asked, v.cidr, len(v.sites)) != "[example.com] 198.19.132.0/22 1" {
		t.Errorf("own sites: %+v", v)
	}
	for _, c := range []struct {
		allowed  []string
		internet bool
		want     string
	}{
		{nil, false, "[] []"},
		{[]string{"example.com", "example.org"}, false, "[crm.example.com] [example.org]"},
		{[]string{"a.crm.example.com"}, false, "[] [a.crm.example.com]"}, // less than what the admin asks for
		{nil, true, "[crm.example.com] []"},
	} {
		shared, offered := split([]string{"crm.example.com"}, c.allowed, c.internet)
		if got := fmt.Sprint(shared, offered); got != c.want {
			t.Errorf("%v: %s", c.allowed, got)
		}
	}
}

func TestParseSnapshot(t *testing.T) {
	cidr := netip.MustParsePrefix("10.7.0.0/24")
	node := func(i byte, id, gateway string, routes ...string) *pb.Node {
		return &pb.Node{Id: id, Name: id, Ip: fmt.Sprintf("10.7.0.%d", i), PublicKey: bytes.Repeat([]byte{i}, 32), GatewayNodeId: gateway, Routes: routes}
	}
	gate := node(2, "gate", "", "192.168.2.0/24")
	gate.GatewayPort = 51820
	s := &pb.NetworkSnapshot{Nodes: []*pb.Node{
		node(1, "laptop", ""), gate, node(3, "router", "gate", "192.168.3.0/24"),
		// Never usable: public, the network itself, taken, not a prefix.
		node(4, "bad", "", "8.8.8.0/24", "10.0.0.0/8", "192.168.2.128/25", "x"),
		node(5, "orphan", "gone", "192.168.5.0/24"),
	}}
	allowed := func(v *view) map[string]string {
		out := map[string]string{}
		for _, p := range v.peers {
			out[p.node.Id] = fmt.Sprint(p.allowed, p.attached)
		}
		return out
	}

	v, err := parseSnapshot(s, cidr, "laptop")
	if err != nil {
		t.Fatal(err)
	}
	if got := fmt.Sprint(allowed(v)); got != "map[bad:[10.7.0.4/32] false gate:[10.7.0.2/32 192.168.2.0/24 10.7.0.3/32 192.168.3.0/24] false]" {
		t.Errorf("laptop: %s", got)
	}
	if len(v.via) != 2 || v.port != 0 || len(v.transit) != 0 || v.problems == nil || len(v.behind) != 1 {
		t.Errorf("laptop: %+v", v)
	}

	v, err = parseSnapshot(s, cidr, "gate")
	if err != nil {
		t.Fatal(err)
	}
	if got := fmt.Sprint(allowed(v)); got != "map[bad:[10.7.0.4/32] false laptop:[10.7.0.1/32] false router:[10.7.0.3/32 192.168.3.0/24] true]" {
		t.Errorf("gate: %s", got)
	}
	if fmt.Sprint(v.own, v.transit, v.port) != "[192.168.2.0/24] [10.7.0.3/32 192.168.3.0/24] 51820" {
		t.Errorf("gate: %+v", v)
	}
}

func TestRulesOfSnapshot(t *testing.T) {
	cidr := netip.MustParsePrefix("10.7.0.0/24")
	node := func(i byte, id, gateway string, routes ...string) *pb.Node {
		return &pb.Node{Id: id, Name: "same", Ip: fmt.Sprintf("10.7.0.%d", i), PublicKey: bytes.Repeat([]byte{i}, 32), GatewayNodeId: gateway, Routes: routes}
	}
	gate := node(2, "gate", "", "192.168.2.0/24")
	gate.Domains, gate.DomainsCidr = []string{"crm.example.com"}, "198.19.128.0/22"
	s := &pb.NetworkSnapshot{Closed: true, Nodes: []*pb.Node{node(1, "ann", ""), gate, node(3, "router", "gate", "192.168.3.0/24"), node(4, "far", "")}}
	from := []string{"ann"}
	for _, c := range []struct {
		rule *pb.Rule
		want string // what ann reaches
	}{
		{&pb.Rule{FromNodeIds: from}, ""},
		{&pb.Rule{ToNodeId: "gate"}, ""},
		{&pb.Rule{FromNodeIds: from, ToNodeId: "gate"}, "10.7.0.2"},
		{&pb.Rule{FromNodeIds: from, ToNodeId: "router"}, "10.7.0.3"},
		{&pb.Rule{FromNodeIds: from, ToNodeId: "far"}, ""}, // checks itself
		{&pb.Rule{FromNodeIds: from, ToNodeId: "gate", ToRoute: "192.168.2.0/24"}, "192.168.2.9"},
		{&pb.Rule{FromNodeIds: from, ToNodeId: "gate", ToRoute: "192.168.3.0/24"}, ""}, // of another node
		{&pb.Rule{FromNodeIds: from, ToNodeId: "router", ToRoute: "192.168.3.0/24"}, "192.168.3.9"},
		{&pb.Rule{FromNodeIds: from, ToNodeId: "gate", ToInternet: true}, "198.19.128.1 203.0.113.10"},
		{&pb.Rule{FromNodeIds: from, ToNodeId: "gate", Protocol: "tcp", Ports: []*pb.PortRange{{First: 443, Last: 443}}}, ""},
		{&pb.Rule{FromNodeIds: from, ToNodeId: "gate", Protocol: "udp", Ports: []*pb.PortRange{{First: 53, Last: 70000}}}, ""},
		{&pb.Rule{FromNodeIds: from, ToNodeId: "gate", Protocol: "sctp"}, ""},
		{&pb.Rule{FromNodeIds: []string{"router"}, ToNodeId: "gate"}, "routed"},
		{&pb.Rule{FromEveryone: true, ToEverything: true}, "10.7.0.2 10.7.0.3 192.168.2.9 192.168.3.9 198.19.128.1 203.0.113.10 routed"},
	} {
		s.Rules = []*pb.Rule{c.rule}
		v, err := parseSnapshot(s, cidr, "gate")
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, dst := range []string{"10.7.0.2", "10.7.0.3", "192.168.2.9", "192.168.3.9", "198.19.128.1", "203.0.113.10"} {
			if v.filter.Allows(netip.MustParseAddr("10.7.0.1"), netip.MustParseAddr(dst), 17, 53) {
				got = append(got, dst)
			}
		}
		if v.filter.Allows(netip.MustParseAddr("192.168.3.5"), netip.MustParseAddr("10.7.0.2"), 17, 53) {
			got = append(got, "routed")
		}
		if got := strings.Join(got, " "); got != c.want {
			t.Errorf("%v: reaches %q, want %q", c.rule, got, c.want)
		}
	}
	s.Closed = false
	if v, _ := parseSnapshot(s, cidr, "gate"); v.filter != nil {
		t.Error("an open network has a filter")
	}
}

func TestOwnDomains(t *testing.T) {
	d := &Daemon{state: state{Accounts: []client.Account{{Server: "https://VPN.example.com"}}}}
	a := netip.MustParseAddr("10.7.0.1")
	zone := func(domain string, names ...string) *pb.Zone {
		z := &pb.Zone{Domain: domain}
		for _, n := range names {
			z.Records = append(z.Records, &pb.DnsRecord{Name: n, Ip: a.String()})
		}
		return z
	}
	office := mux.Route{Real: netip.MustParsePrefix("10.7.0.0/24"), Local: netip.MustParsePrefix("198.19.0.0/24")}
	got, err := d.ownDomains(&pb.NetworkSnapshot{Zones: []*pb.Zone{
		zone("example.com", "@", "crm", "vpn", "*"), zone("com", "bank"), zone("internal.example.com", "*"),
	}}, func(r []*pb.DnsRecord) map[string]netip.Addr { return names(r, office, nil, nil) })
	if err == nil || strings.Count(err.Error(), "ignoring") != 3 { // vpn, * and com
		t.Errorf("problems: %v", err)
	}
	if len(got) != 2 || fmt.Sprint(got[0].hosts, got[1].hosts) != "map[crm.example.com:198.19.0.1 example.com:198.19.0.1] map[*.internal.example.com:198.19.0.1]" {
		t.Errorf("got %v", got)
	}
	b := netip.MustParseAddr("10.7.0.2")
	merged := hosts([]ownDomain{{"a.example.com", map[string]netip.Addr{"x.a.example.com": a}}, {"example.com", map[string]netip.Addr{"x.a.example.com": b, "y.example.com": b}}})
	if merged["x.a.example.com"] != a || merged["y.example.com"] != b {
		t.Errorf("merged %v", merged)
	}
	tun := &tunnel{domains: got, chosen: []string{"internal.example.com", "other.example"}}
	if used := tun.usedDomains(); len(used) != 1 || used[0].domain != "internal.example.com" {
		t.Errorf("used %v", used)
	}
}
