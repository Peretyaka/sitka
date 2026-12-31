package daemon

import (
	"encoding/json"
	"errors"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"sitka/internal/client"
)

// link is a network this device has joined. It keeps its own WireGuard key.
type link struct {
	Server     string       `json:"server"`
	Email      string       `json:"email"`
	NetworkID  string       `json:"network_id"`
	Label      string       `json:"label"` // organization/name
	PrivateKey string       `json:"private_key"`
	Local      netip.Prefix `json:"local,omitzero"` // stable across restarts
	Up         bool         `json:"up"`
	// Local prefixes of routed subnets, by real prefix.
	Routes map[netip.Prefix]netip.Prefix `json:"routes,omitempty"`
	// Subnets next to this device that its owner lets the network use.
	Share []netip.Prefix `json:"share,omitempty"`
	// Domains next to this device or on the internet that its owner lets the network use.
	ShareSites []string `json:"share_sites,omitempty"`
	// Domains that the user of this device wants to reach through the network.
	Sites []string `json:"sites,omitempty"`
	// The node that carries internet traffic of this host; set in one link at most.
	Exit     string `json:"exit,omitempty"`
	ExitName string `json:"exit_name,omitempty"`
}

type state struct {
	Accounts []client.Account `json:"accounts"`
	Links    []*link          `json:"links"`
	Trusted  []Authority      `json:"trusted,omitempty"`
	// Where servers were found last, see the package direct.
	Addresses map[string]netip.Addr `json:"addresses,omitempty"`
}

func loadState(path string) (s state, err error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return s, err
	}
	return s, json.Unmarshal(b, &s)
}

// save replaces the file atomically. It holds keys, so only its owner may read it.
func (s *state) save(path string) error {
	b, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".state-*") // created with mode 0600
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(b)
	if err = errors.Join(err, f.Sync(), f.Close()); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

func (s *state) account(server, email string) (client.Account, bool) {
	i := slices.IndexFunc(s.Accounts, func(a client.Account) bool { return a.Server == server && strings.EqualFold(a.Email, email) })
	if i < 0 {
		return client.Account{}, false
	}
	return s.Accounts[i], true
}

func (s *state) removeAccount(server, email string) {
	s.Accounts = slices.DeleteFunc(s.Accounts, func(a client.Account) bool { return a.Server == server && a.Email == email })
}
