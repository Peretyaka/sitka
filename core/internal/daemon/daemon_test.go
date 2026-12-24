package daemon

import (
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"sitka/internal/client"
)

func TestChooseLocal(t *testing.T) {
	p := netip.MustParsePrefix
	real := p("10.7.0.0/24")
	for _, c := range []struct {
		name string
		real netip.Prefix
		prev netip.Prefix
		used []netip.Prefix
		want string
	}{
		{"free", real, netip.Prefix{}, nil, "10.7.0.0/24"},
		{"conflict", real, netip.Prefix{}, []netip.Prefix{p("10.0.0.0/8")}, "100.64.0.0/24"},
		{"next block", real, netip.Prefix{}, []netip.Prefix{real, p("100.64.0.0/23")}, "100.64.2.0/24"},
		{"stable", real, p("100.64.9.0/24"), []netip.Prefix{real}, "100.64.9.0/24"},
		{"previous is taken", real, p("100.64.0.0/24"), []netip.Prefix{real, p("100.64.0.0/24")}, "100.64.1.0/24"},
		{"too large", p("10.0.0.0/8"), netip.Prefix{}, []netip.Prefix{real}, ""},
	} {
		got, err := chooseLocal(c.real, c.prev, c.used)
		if (err != nil) != (c.want == "") || err == nil && got.String() != c.want {
			t.Errorf("%s: got %v, %v", c.name, got, err)
		}
	}
}

func TestReconcile(t *testing.T) {
	now := time.Now()
	a := client.Node{Name: "a", PublicKey: strings.Repeat("A", 43) + "=", IP: netip.MustParseAddr("10.7.0.2"), Endpoints: []string{"192.0.2.1:1", "192.0.2.2:2"}}
	self := client.Node{Name: "self", PublicKey: "self"}
	step := func(old map[string]*peer, nodes []client.Node, stats map[string]peerStats, want, not string) map[string]*peer {
		t.Helper()
		conf, peers, err := reconcile(old, nodes, "self", stats, now)
		if err != nil || !strings.Contains(conf, want) || not != "" && strings.Contains(conf, not) {
			t.Fatalf("got %q, %v; want %q without %q", conf, err, want, not)
		}
		return peers
	}
	both := []client.Node{self, a}
	peers := step(nil, both, nil, "allowed_ip=10.7.0.2/32", "192.0.2.2")
	peers = step(peers, both, nil, "endpoint=192.0.2.2:2", "allowed_ip")
	live := map[string]peerStats{a.PublicKey: {Handshake: now}}
	if conf, _, _ := reconcile(peers, both, "self", live, now); conf != "" {
		t.Fatalf("a live peer was changed: %q", conf)
	}
	if peers = step(peers, []client.Node{self}, live, "remove=true", ""); len(peers) != 0 {
		t.Fatal("the peer is still tracked")
	}
}

func TestStateIsPrivate(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	s := state{
		Accounts: []client.Account{{Server: "https://a", Email: "x@a", Token: "1"}, {Server: "https://b", Email: "x@a", Token: "2"}},
		Links:    []*link{{NetworkID: "n", PrivateKey: newKey(), Up: true}},
	}
	if err := s.save(path); err != nil {
		t.Fatal(err)
	}
	got, err := loadState(path)
	if err != nil || len(got.Accounts) != 2 || got.Links[0].PrivateKey != s.Links[0].PrivateKey {
		t.Fatalf("got %+v, %v", got, err)
	}
	if fi, _ := os.Stat(path); fi.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v", fi.Mode())
	}
}
