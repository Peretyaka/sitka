package daemon

import (
	"bytes"
	"fmt"
	"net/netip"
	"testing"

	pb "sitka/gen/sitka/v1"
)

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
