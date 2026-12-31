//go:build !android

package daemon

import (
	"context"
	"crypto/x509"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"sitka/internal/client"
)

func TestTrust(t *testing.T) {
	dir := t.TempDir()
	defer func(old []struct{ dir, command string }) { stores = old }(stores)
	stores = []struct{ dir, command string }{{"/nowhere", "no-such-command"}, {dir, "true"}}
	system := func() int {
		files, _ := os.ReadDir(dir)
		return len(files)
	}

	var networks atomic.Value // what the server answers, or nil if it is down
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n, _ := networks.Load().([]client.Network)
		if n == nil {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		json.NewEncoder(w).Encode(n)
	}))
	defer server.Close()
	acme, other := newAuthority(t, func(*x509.Certificate) {}), newAuthority(t, func(*x509.Certificate) {})
	evil := newAuthority(t, func(c *x509.Certificate) { c.PermittedDNSDomains = nil })
	answer := func(authority string) {
		networks.Store([]client.Network{
			{ID: "1", Name: "office", Organization: "acme", Authority: authority}, {ID: "2", Name: "lab", Organization: "acme", Authority: authority},
			{ID: "3", Name: "home", Organization: "family"},
		})
	}
	path := filepath.Join(t.TempDir(), "state.json")
	d := &Daemon{path: path, insecure: true, state: state{
		Accounts: []client.Account{{Server: server.URL, Email: "me@example.com"}},
		Links:    []*link{{Server: server.URL, Email: "me@example.com", NetworkID: "1", Label: "acme/office"}},
	}}
	trusted := func() (out []string) {
		all, _ := d.Networks(context.Background())
		for _, n := range all {
			if n.Trusted {
				out = append(out, n.Name)
			}
		}
		return out
	}
	trust := func(network string, on bool, problem string) {
		t.Helper()
		err := d.Trust(context.Background(), network, "", on)
		if problem == "" && err != nil || problem != "" && (err == nil || !strings.Contains(err.Error(), problem)) {
			t.Fatalf("%s: %v", network, err)
		}
	}

	answer(evil.pem)
	trust("office", true, "not limited")
	trust("home", true, "no HTTPS")
	trust("none", true, "no such network")
	if system() != 0 {
		t.Fatal("a refused certificate is in the system")
	}
	answer(acme.pem)
	trust("office", true, "")
	trust("lab", true, "") // the same organization
	if got := trusted(); system() != 1 || !slices.Equal(got, []string{"office", "lab"}) {
		t.Fatalf("%d certificates, networks %v", system(), got)
	}
	if s, err := loadState(path); err != nil || len(s.Trusted) != 1 {
		t.Fatalf("%+v, %v", s, err)
	}
	networks.Store([]client.Network(nil))
	if d.Networks(context.Background()); system() != 1 {
		t.Error("a server that is down took the certificate away")
	}
	trust("office", false, "") // works without the server
	if system() != 0 || len(d.Authorities()) != 0 {
		t.Error("the certificate is left")
	}

	answer(acme.pem)
	trust("office", true, "")
	answer(other.pem) // replaced in the panel: the user has to agree again
	if d.Networks(context.Background()); system() != 0 || len(trusted()) != 0 {
		t.Error("the previous certificate is left")
	}
	trust("office", true, "")
	stores[1].command = "false"
	if err := DistrustAll(filepath.Dir(path)); err == nil {
		t.Error("a failure is not reported")
	}
	if s, _ := loadState(path); len(s.Trusted) != 1 {
		t.Error("a certificate that may be left in the system is forgotten")
	}
	stores[1].command = "true"
	if err := DistrustAll(filepath.Dir(path)); err != nil || system() != 0 {
		t.Error("the uninstaller leaves certificates", err)
	}
	if s, _ := loadState(path); len(s.Trusted) != 0 || len(s.Accounts) != 1 {
		t.Errorf("state %+v", s)
	}
}
