package daemon

import (
	"net/netip"
	"os"
	"path/filepath"
	"runtime"
	"testing"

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
		{"conflict", real, netip.Prefix{}, []netip.Prefix{p("10.0.0.0/8")}, "198.19.0.0/24"},
		{"next block", real, netip.Prefix{}, []netip.Prefix{real, p("198.19.0.0/23")}, "198.19.2.0/24"},
		{"stable", real, p("198.19.9.0/24"), []netip.Prefix{real}, "198.19.9.0/24"},
		{"previous is taken", real, p("198.19.0.0/24"), []netip.Prefix{real, p("198.19.0.0/24")}, "198.19.1.0/24"},
		{"large", p("172.16.0.0/12"), netip.Prefix{}, []netip.Prefix{p("172.17.0.0/16")}, "10.112.0.0/12"},
		{"large next to all of 10.0.0.0/8", p("10.7.0.0/16"), netip.Prefix{}, []netip.Prefix{p("10.0.0.0/8")}, "100.64.0.0/16"},
		{"nothing is left", p("10.7.0.0/16"), netip.Prefix{}, []netip.Prefix{p("10.0.0.0/8"), shared}, ""},
		{"too large", p("10.0.0.0/8"), netip.Prefix{}, []netip.Prefix{real}, ""},
	} {
		got, err := chooseLocal(c.real, c.prev, c.used)
		if (err != nil) != (c.want == "") || err == nil && got.String() != c.want {
			t.Errorf("%s: got %v, %v", c.name, got, err)
		}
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
	if fi, _ := os.Stat(path); fi.Mode().Perm() != 0o600 && runtime.GOOS != "windows" { // there the directory is closed
		t.Fatalf("mode %v", fi.Mode())
	}
}
