package daemon

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"runtime"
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

func TestNamed(t *testing.T) {
	l := &link{Server: "https://vpn.example.com", Email: "me@example.com", NetworkID: "id", Label: "acme/office"}
	for _, name := range []string{"office", "acme/office", "vpn.example.com/acme/office", "id"} {
		if !l.named(name, "") || !l.named(name, "ME@example.com") || l.named(name, "you@example.com") {
			t.Error(name)
		}
	}
	for _, name := range []string{"", "acme", "other.example.com/acme/office", "vpn.example.com/office"} {
		if l.named(name, "") {
			t.Errorf("%q must not match", name)
		}
	}
}

func TestServersAreAskedTogether(t *testing.T) {
	serve := func(id string, delay time.Duration) string {
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			select {
			case <-r.Context().Done():
			case <-time.After(delay):
			}
			_ = json.NewEncoder(w).Encode([]client.Network{{ID: id, Name: "office", Organization: "acme"}})
		}))
		t.Cleanup(s.Close)
		return s.URL
	}
	slow, fast := serve("a", 10*time.Second), serve("b", 0)
	d := &Daemon{state: state{Accounts: []client.Account{{Server: slow, Email: "me@example.com"}, {Server: fast, Email: "me@example.com"}}}}
	for _, name := range []string{"b", fast[len("http://"):] + "/acme/office"} {
		start := time.Now()
		n, problems := d.networks(context.Background(), name, "me@example.com")
		if len(n) != 1 || n[0].Server != fast || len(problems) != 0 || time.Since(start) > 5*time.Second {
			t.Errorf("%s: %v, %v after %v", name, n, problems, time.Since(start))
		}
	}
	d.state.Accounts[0].Server = serve("a", 100*time.Millisecond)
	if n, _ := d.Networks(context.Background()); len(n) != 2 || n[0].ID != "a" {
		t.Errorf("the order of accounts is lost: %v", n)
	}
}

func TestStatusDuringRestart(t *testing.T) {
	d := &Daemon{state: state{Links: []*link{{NetworkID: "a", Up: true}, {NetworkID: "b"}}}}
	if s := d.Status(); len(s) != 1 || s[0].ID != "a" || s[0].IP.IsValid() {
		t.Errorf("%+v", s)
	}
}
