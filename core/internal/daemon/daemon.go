// Package daemon keeps WireGuard networks of several accounts up at once.
package daemon

import (
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"

	pb "sitka/gen/sitka/v1"
	"sitka/internal/client"
	"sitka/internal/direct"
	"sitka/internal/dns"
	"sitka/internal/inet"
	"sitka/internal/mux"
)

type Daemon struct {
	path     string
	insecure bool
	hostname string
	iface    iface
	mux      *mux.Mux
	dns      *dns.Server

	names    sync.Mutex  // orders changes to names
	domains  []string    // guarded by names
	exitErr  error       // guarded by names
	resolves atomic.Bool // the system asks us about domains

	ops   sync.Mutex // serialises user operations
	trust sync.Mutex // orders changes to what the system trusts

	mu      sync.Mutex // guards the fields below; never held during network calls
	state   state
	tunnels map[*link]*tunnel
	used    map[*link][]netip.Prefix // local prefixes reserved by links; the network comes first
	// Of this device, for its sites.
	certificates map[*link]*siteCertificate
}

// Open creates the interface and restores networks that were up. insecure
// permits plain HTTP servers and exists for tests.
func Open(dir string, insecure bool) (*Daemon, error) {
	hostname, err := os.Hostname()
	if err != nil {
		return nil, err
	}
	return open(dir, hostname, insecure, openIface)
}

func open(dir, hostname string, insecure bool, openIface func() (iface, error)) (*Daemon, error) {
	if err := stateDir(dir); err != nil {
		return nil, err
	}
	d := &Daemon{
		path: filepath.Join(dir, "state.json"), insecure: insecure, hostname: hostname,
		tunnels: map[*link]*tunnel{}, used: map[*link][]netip.Prefix{},
	}
	var err error
	if d.state, err = loadState(d.path); err != nil {
		return nil, fmt.Errorf("read state: %w", err)
	}
	if d.iface, err = openIface(); err != nil {
		return nil, err
	}
	d.mux = mux.New(d.iface.device())
	d.dns, err = dns.NewServer(mtu, func(b []byte) { d.mux.Reply(b) })
	if err != nil {
		d.iface.device().Close()
		return nil, err
	}
	d.mux.Serve(dns.Address, d.dns.Deliver)
	direct.Remember(d.state.Addresses, func(a map[string]netip.Addr) {
		d.mu.Lock()
		defer d.mu.Unlock()
		d.state.Addresses = a
		if err := d.state.save(d.path); err != nil {
			slog.Error("save state", "err", err)
		}
	})
	d.updateNames() // blocks the internet at once if it must go through an exit
	for _, l := range d.state.Links {
		if l.Up {
			if _, err := d.start(l); err != nil {
				slog.Error("cannot restore network", "network", l.Label, "err", err)
			}
		}
	}
	return d, nil
}

// Close stops all networks and removes the interface.
func (d *Daemon) Close() error {
	d.ops.Lock()
	defer d.ops.Unlock()
	d.mu.Lock()
	links := slices.Clone(d.state.Links)
	d.mu.Unlock()
	for _, l := range links {
		d.stop(l)
	}
	direct.Remember(nil, nil)
	if err := d.iface.clearExit(); err != nil {
		slog.Error("restore internet access", "err", err)
	}
	d.dns.Close()
	return d.iface.device().Close()
}

func (d *Daemon) start(l *link) (*tunnel, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if t := d.tunnels[l]; t != nil {
		return nil, errors.New("network is already up")
	}
	a, ok := d.state.account(l.Server, l.Email)
	if !ok {
		return nil, errors.New("not signed in")
	}
	ctx, cancel := context.WithCancel(context.Background())
	t := &tunnel{d: d, link: l, account: a, cancel: cancel, first: make(chan error, 1), stopped: make(chan struct{}), out: make(chan *pb.ConnectRequest, sendQueue)}
	d.tunnels[l] = t
	go t.run(ctx)
	return t, nil
}

func (d *Daemon) stop(l *link) {
	d.mu.Lock()
	t := d.tunnels[l]
	delete(d.tunnels, l)
	d.mu.Unlock()
	if t != nil {
		t.cancel()
		<-t.stopped
	}
	d.mu.Lock()
	delete(d.used, l)
	d.mu.Unlock()
}

// occupied lists prefixes that networks must not take on this host.
func (d *Daemon) occupied() ([]netip.Prefix, error) {
	taken, err := d.iface.occupied()
	// Tailscale and the like drop packets of the whole range unless they are their own.
	if slices.ContainsFunc(taken, shared.Overlaps) {
		taken = append(taken, shared)
	}
	return append(taken, netip.PrefixFrom(dns.Address, 32), netip.PrefixFrom(inet.ExitDNS, 32)), err
}

// attach reserves a local prefix for a network and connects it to the interface.
func (d *Daemon) attach(l *link, self netip.Addr, real netip.Prefix) (*mux.Port, netip.Prefix, error) {
	taken, err := d.occupied()
	if err != nil {
		return nil, netip.Prefix{}, err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	for other, p := range d.used {
		if other != l {
			taken = append(taken, p...)
		}
	}
	local, err := chooseLocal(real, l.Local, taken)
	if err != nil {
		return nil, local, err
	}
	port, err := d.mux.Attach(self, real, local)
	if err != nil {
		return nil, local, err
	}
	d.used[l] = []netip.Prefix{local}
	if l.Local != local {
		l.Local = local
		if err := d.state.save(d.path); err != nil {
			slog.Error("save state", "err", err)
		}
	}
	return port, local, nil
}

// routable are the ranges a network may route into. Anything wider would let a
// network's admin take over addresses on the internet.
var routable = []netip.Prefix{
	netip.MustParsePrefix("10.0.0.0/8"), netip.MustParsePrefix("172.16.0.0/12"), netip.MustParsePrefix("192.168.0.0/16"),
}

func isRoutable(p netip.Prefix) bool {
	return slices.ContainsFunc(routable, func(r netip.Prefix) bool { return r.Bits() <= p.Bits() && r.Contains(p.Addr()) })
}

// reserveRoutes chooses how this host will see the subnets of a network. Subnets
// that find no place are left out.
func (d *Daemon) reserveRoutes(l *link, network netip.Prefix, subnets []netip.Prefix) (out []mux.Route, err error) {
	taken, err := d.occupied()
	if err != nil {
		return nil, err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	taken = append(taken, network)
	for other, p := range d.used {
		if other != l {
			taken = append(taken, p...)
		}
	}
	reserved, chosen := []netip.Prefix{network}, map[netip.Prefix]netip.Prefix{}
	for _, real := range subnets {
		local, e := chooseLocal(real, l.Routes[real], taken)
		if e != nil {
			err = errors.Join(err, e)
			continue
		}
		taken, reserved = append(taken, local), append(reserved, local)
		chosen[real] = local
		out = append(out, mux.Route{Real: real, Local: local})
	}
	d.used[l] = reserved
	if !maps.Equal(l.Routes, chosen) {
		l.Routes = chosen
		err = errors.Join(err, d.state.save(d.path))
	}
	return out, err
}

// Share lets a network use a subnet next to this device, a site through it, or
// "internet", or stops that. The network's admin must also allow it.
func (d *Daemon) Share(name, email, subnet string, on bool) error {
	p := everything
	site := ""
	if subnet != "internet" && !strings.Contains(subnet, "/") && strings.ContainsFunc(subnet, unicode.IsLetter) {
		var err error
		if site, err = dns.ParseDomain(subnet); err != nil {
			return err
		}
	} else if subnet != "internet" {
		var err error
		p, err = netip.ParsePrefix(subnet)
		if err != nil || !isRoutable(p.Masked()) {
			return fmt.Errorf("%q is not a private IPv4 subnet", subnet)
		}
		p = p.Masked()
	}
	d.ops.Lock()
	defer d.ops.Unlock()
	l, err := d.find(name, email)
	if err != nil {
		return err
	}
	d.mu.Lock()
	if site != "" {
		l.ShareSites = slices.DeleteFunc(slices.Clone(l.ShareSites), func(s string) bool { return s == site })
		if on {
			l.ShareSites = append(l.ShareSites, site)
		}
	} else {
		l.Share = slices.DeleteFunc(slices.Clone(l.Share), func(q netip.Prefix) bool { return p == q })
		if on {
			l.Share = append(l.Share, p)
		}
	}
	err = d.state.save(d.path)
	d.mu.Unlock()
	if err != nil {
		return err
	}
	d.stop(l)
	_, err = d.start(l)
	return err
}

// inVPN reports whether the host routes an address into one of the networks.
func (d *Daemon) inVPN(a netip.Addr) bool { return d.linkAt(a) != nil }

// linkAt returns the network into which the host routes an address, or nil.
func (d *Daemon) linkAt(a netip.Addr) *link {
	d.mu.Lock()
	defer d.mu.Unlock()
	for l, prefixes := range d.used {
		if slices.ContainsFunc(prefixes, func(p netip.Prefix) bool { return p.Contains(a) }) {
			return l
		}
	}
	return nil
}

// Login signs in with a password.
func (d *Daemon) Login(ctx context.Context, server, email, password string) (client.Account, error) {
	server, err := client.NormalizeServer(server, d.insecure)
	if err != nil {
		return client.Account{}, err
	}
	a, err := client.Login(ctx, server, email, password, d.hostname)
	if err != nil {
		return client.Account{}, err
	}
	return d.addAccount(a)
}

// StartSignIn begins a sign-in that is approved in a browser.
func (d *Daemon) StartSignIn(ctx context.Context, server string) (client.SignIn, error) {
	server, err := client.NormalizeServer(server, d.insecure)
	if err != nil {
		return client.SignIn{}, err
	}
	return client.StartSignIn(ctx, server, d.hostname)
}

// FinishSignIn waits for the approval and adds the account.
func (d *Daemon) FinishSignIn(ctx context.Context, server, secret string) (client.Account, error) {
	server, err := client.NormalizeServer(server, d.insecure)
	if err != nil {
		return client.Account{}, err
	}
	a, err := client.SignIn{Server: server, Secret: secret}.Wait(ctx)
	if err != nil {
		return client.Account{}, err
	}
	return d.addAccount(a)
}

// addAccount stores a signed-in account, replacing its previous session.
func (d *Daemon) addAccount(a client.Account) (client.Account, error) {
	d.ops.Lock()
	defer d.ops.Unlock()
	d.mu.Lock()
	d.state.removeAccount(a.Server, a.Email)
	d.state.Accounts = append(d.state.Accounts, a)
	err := d.state.save(d.path)
	links := d.links(a)
	d.mu.Unlock()
	// Running networks still hold the previous session.
	for _, l := range links {
		if l.Up {
			d.stop(l)
			if _, e := d.start(l); e != nil {
				err = errors.Join(err, e)
			}
		}
	}
	a.Token = ""
	return a, err
}

// links returns the networks of an account. The caller holds d.mu.
func (d *Daemon) links(a client.Account) (out []*link) {
	for _, l := range d.state.Links {
		if l.Server == a.Server && l.Email == a.Email {
			out = append(out, l)
		}
	}
	return out
}

// Logout stops the account's networks and forgets its session and keys, even if
// the server cannot be told.
func (d *Daemon) Logout(ctx context.Context, server, email string) error {
	d.ops.Lock()
	defer d.ops.Unlock()
	server, err := client.NormalizeServer(server, d.insecure)
	if err != nil {
		return err
	}
	d.mu.Lock()
	a, ok := d.state.account(server, email)
	links := d.links(a)
	d.mu.Unlock()
	if !ok {
		return errors.New("no such account")
	}
	keys := []string{}
	for _, l := range links {
		d.stop(l)
		if _, public, err := decodeKey(l.PrivateKey); err == nil {
			keys = append(keys, public)
		}
	}
	if err := a.Logout(ctx, keys); err != nil && !client.Denied(err) {
		slog.Warn("the server did not end the session", "server", a.Server, "err", err)
	}
	d.mu.Lock()
	d.state.removeAccount(a.Server, a.Email)
	d.state.Links = slices.DeleteFunc(d.state.Links, func(l *link) bool { return slices.Contains(links, l) })
	for _, l := range links {
		delete(d.certificates, l)
	}
	err = d.state.save(d.path)
	last := !slices.ContainsFunc(d.state.Accounts, func(o client.Account) bool { return o.Server == a.Server })
	trusts := len(d.state.Trusted) > 0
	d.mu.Unlock()
	d.updateNames()
	switch {
	case trusts && last:
		d.forgetAuthorities(map[string]bool{a.Server: true}, nil)
	case trusts:
		d.Networks(ctx) // another account may still be in the organization
	}
	return err
}

func (d *Daemon) Accounts() []client.Account {
	d.mu.Lock()
	defer d.mu.Unlock()
	out := []client.Account{}
	for _, a := range d.state.Accounts {
		a.Token = "" // never leaves the daemon
		out = append(out, a)
	}
	return out
}

// Available is a network that one of the accounts may join.
type Available struct {
	client.Network
	Server string `json:"server"`
	Email  string `json:"email"`
	Up     bool   `json:"up"`
	// This computer trusts sites of the organization in .sitka.
	Trusted bool `json:"trusted"`
}

// Networks lists networks of every account. A server that fails is reported in
// problems and does not hide the others.
func (d *Daemon) Networks(ctx context.Context) (out []Available, problems []string) {
	out, problems, answered := d.ask(ctx, "", "")
	d.forgetAuthorities(answered, out)
	return out, problems
}

// networks asks all servers at once. With a name it leaves out accounts that
// cannot have this network, and does not wait for the others once it is found:
// a server that is down must not hold up networks of another one.
func (d *Daemon) networks(ctx context.Context, name, email string) (out []Available, problems []string) {
	out, problems, _ = d.ask(ctx, name, email)
	return out, problems
}

// ask also tells which servers have answered for all accounts.
func (d *Daemon) ask(ctx context.Context, name, email string) (out []Available, problems []string, answered map[string]bool) {
	d.mu.Lock()
	accounts := slices.DeleteFunc(slices.Clone(d.state.Accounts), func(a client.Account) bool {
		_, host, _ := strings.Cut(a.Server, "://")
		return email != "" && !strings.EqualFold(email, a.Email) ||
			strings.Count(name, "/") == 2 && !strings.HasPrefix(name, host+"/")
	})
	up, trusted := map[[3]string]bool{}, map[[2]string]bool{}
	for _, t := range d.state.Trusted {
		trusted[[2]string{t.Server, t.Certificate}] = true
	}
	for l := range d.tunnels {
		up[[3]string{l.Server, l.Email, l.NetworkID}] = true
	}
	d.mu.Unlock()
	type answer struct {
		i        int
		networks []client.Network
		err      error
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	answers := make(chan answer, len(accounts))
	for i, a := range accounts {
		go func() {
			n, err := a.Networks(ctx)
			answers <- answer{i, n, err}
		}()
	}
	all := make([]answer, len(accounts))
	for range accounts {
		r := <-answers
		all[r.i] = r
		if email != "" && slices.ContainsFunc(r.networks, func(n client.Network) bool { return n.ID == name }) {
			break // an id and an email mean one network
		}
	}
	answered = map[string]bool{}
	for _, a := range accounts {
		answered[a.Server] = true
	}
	for i, a := range accounts { // in the order of accounts
		if err := all[i].err; err != nil {
			answered[a.Server] = false
			problems = append(problems, fmt.Sprintf("%s (%s): %v", a.Server, a.Email, err))
		}
		for _, n := range all[i].networks {
			out = append(out, Available{n, a.Server, a.Email, up[[3]string{a.Server, a.Email, n.ID}], trusted[[2]string{a.Server, n.Authority}]})
		}
	}
	return out, problems, answered
}

// named reports whether a network is what the user asked for: a name,
// organization/name, server/organization/name, or id. email narrows the choice
// when it is not empty.
func (l *link) named(name, email string) bool {
	_, short, _ := strings.Cut(l.Label, "/")
	_, host, _ := strings.Cut(l.Server, "://")
	return (email == "" || strings.EqualFold(email, l.Email)) &&
		(name == short || name == l.Label || name == host+"/"+l.Label || name == l.NetworkID)
}

const ambiguous = " is ambiguous, use organization/name and account, or server/organization/name"

// Up joins a network and brings it up. If the server is temporarily
// unreachable, the daemon keeps trying in the background.
func (d *Daemon) Up(ctx context.Context, name, email string) (Status, error) {
	d.ops.Lock()
	defer d.ops.Unlock()
	all, problems := d.networks(ctx, name, email)
	all = slices.DeleteFunc(all, func(n Available) bool {
		return !(&link{Server: n.Server, Email: n.Email, NetworkID: n.ID, Label: n.Organization + "/" + n.Name}).named(name, email)
	})
	if len(all) == 0 {
		return Status{}, errors.New(strings.Join(append([]string{"no such network: " + name}, problems...), "\n"))
	}
	if len(all) > 1 {
		msg := name + ambiguous + ":"
		for _, n := range all {
			msg += fmt.Sprintf("\n  %s/%s  %s  %s", n.Organization, n.Name, n.Email, n.Server)
		}
		return Status{}, errors.New(msg)
	}
	n := all[0]

	d.mu.Lock()
	i := slices.IndexFunc(d.state.Links, func(l *link) bool {
		return l.Server == n.Server && l.Email == n.Email && l.NetworkID == n.ID
	})
	if i < 0 {
		i = len(d.state.Links)
		d.state.Links = append(d.state.Links, &link{Server: n.Server, Email: n.Email, NetworkID: n.ID, PrivateKey: newKey()})
	}
	l := d.state.Links[i]
	l.Label = n.Organization + "/" + n.Name
	d.mu.Unlock()

	t, err := d.start(l)
	if err != nil {
		return Status{}, err
	}
	err = t.wait(ctx)
	if client.Denied(err) {
		d.stop(l)
		return Status{}, err
	}
	d.mu.Lock()
	l.Up = true
	saveErr := d.state.save(d.path)
	d.mu.Unlock()
	return t.status(), errors.Join(err, saveErr)
}

// wait returns once the network is up, refused or takes too long.
func (t *tunnel) wait(ctx context.Context) error {
	select {
	case err := <-t.first:
		return err
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(20 * time.Second):
		t.mu.Lock()
		defer t.mu.Unlock()
		err := errors.New("still connecting in the background")
		if t.err != nil {
			err = fmt.Errorf("%w: %w", err, t.err)
		}
		return err
	}
}

// find returns the connected network the user means.
func (d *Daemon) find(name, email string) (*link, error) {
	d.mu.Lock()
	var found []*link
	for _, l := range d.state.Links {
		if l.Up && l.named(name, email) {
			found = append(found, l)
		}
	}
	d.mu.Unlock()
	switch len(found) {
	case 0:
		return nil, errors.New("network is not up: " + name)
	case 1:
		return found[0], nil
	}
	return nil, errors.New(name + ambiguous)
}

// Down stops a network. It works without the server.
func (d *Daemon) Down(name, email string) error {
	d.ops.Lock()
	defer d.ops.Unlock()
	l, err := d.find(name, email)
	if err != nil {
		return err
	}
	d.mu.Lock()
	l.Up, l.Exit, l.ExitName = false, "", ""
	err = d.state.save(d.path)
	d.mu.Unlock()
	d.stop(l)
	d.updateNames()
	return err
}

type PeerStatus struct {
	Name      string     `json:"name"`
	User      string     `json:"user"`
	IP        netip.Addr `json:"ip"` // as seen by this host
	Online    bool       `json:"online"`
	Path      string     `json:"path"`          // an address, "relay", or empty
	Via       string     `json:"via,omitempty"` // gateway of an ordinary WireGuard device
	Connected bool       `json:"connected"`
	Rx        int64      `json:"rx"`
	Tx        int64      `json:"tx"`
}

type Status struct {
	ID      string       `json:"id"` // of the network
	Network string       `json:"network"`
	Server  string       `json:"server"`
	Email   string       `json:"email"`
	IP      netip.Addr   `json:"ip"`
	Local   netip.Prefix `json:"local"`
	Real    netip.Prefix `json:"real"` // differs from local if remapped
	Error   string       `json:"error,omitempty"`
	// Names of devices end with Domain. The system may not know them, see DNS.
	Domain string        `json:"domain,omitempty"`
	DNS    bool          `json:"dns"`
	Peers  []PeerStatus  `json:"peers"`
	Routes []RouteStatus `json:"routes"`
	// Shared subnets are in use by the network; Offered ones wait for its admin.
	Shared  []netip.Prefix `json:"shared"`
	Offered []netip.Prefix `json:"offered"`
	// Sites are domains that the network offers. SharedSites are reached through this
	// device; OfferedSites wait for the admin.
	Sites        []SiteStatus `json:"sites"`
	SharedSites  []string     `json:"shared_sites"`
	OfferedSites []string     `json:"offered_sites"`
	// Domains are real ones in which the network has names of its own.
	Domains []DomainStatus `json:"domains"`
	// Exits can carry internet traffic. Exit does so for this host; until it is
	// ready, the traffic is blocked.
	Exits     []string `json:"exits"`
	Exit      string   `json:"exit,omitempty"`
	ExitReady bool     `json:"exit_ready"`
	// Closed networks let only what their rules allow pass, and show only devices from rules.
	Closed bool `json:"closed"`
}

type DomainStatus struct {
	Domain string   `json:"domain"`
	Names  []string `json:"names"` // the full ones; "*." stands for all others
	Used   bool     `json:"used"`  // by this device, as its user chose
}

type RouteStatus struct {
	Real  netip.Prefix `json:"real"`
	Local netip.Prefix `json:"local"`
	Via   string       `json:"via"`
}

func (t *tunnel) status() Status {
	s := Status{ID: t.link.NetworkID, Network: t.link.Label, Server: t.link.Server, Email: t.link.Email, Peers: []PeerStatus{}, Exits: []string{},
		Sites: []SiteStatus{}, SharedSites: []string{}, OfferedSites: []string{}, Domains: []DomainStatus{},
		Routes: []RouteStatus{}, Shared: []netip.Prefix{}, Offered: []netip.Prefix{}}
	t.d.mu.Lock()
	exit := t.link.Exit
	s.Exit = t.link.ExitName
	t.d.mu.Unlock()
	t.mu.Lock()
	defer t.mu.Unlock()
	if err := errors.Join(t.err, t.notice); err != nil {
		s.Error = err.Error()
	}
	if t.dev == nil {
		return s
	}
	s.IP, s.Local, s.Real, s.Closed = t.port.Self(), t.local, t.real, t.closed
	stats, err := t.stats()
	if err != nil {
		s.Error = err.Error()
	}
	for _, r := range t.routes {
		if !inet.Sites.Contains(r.Real.Addr()) {
			s.Routes = append(s.Routes, r)
		}
	}
	s.SharedSites, s.OfferedSites = append(s.SharedSites, t.sharedSites...), append(s.OfferedSites, t.offeredSites...)
	ready := map[string]bool{} // by node
	s.Shared, s.Offered = append(s.Shared, t.shared...), append(s.Offered, t.offered...)
	for _, n := range t.exits {
		s.Exits = append(s.Exits, n.Name)
	}
	if t.gives {
		s.Shared = append(s.Shared, everything)
	}
	if t.zone != nil {
		s.Domain, s.DNS = t.zone.Domain(), t.d.resolves.Load()
	}
	for key, p := range t.peers {
		st := stats[key]
		if p.conn == nil { // attached to this gateway
			up := time.Since(st.Handshake) < handshakeTTL
			s.Peers = append(s.Peers, PeerStatus{Name: p.node.Name, IP: mux.Translate(p.ip, t.real, t.local), Online: up, Connected: up, Path: "WireGuard", Rx: st.Rx, Tx: st.Tx})
			continue
		}
		s.ExitReady = s.ExitReady || t.exiting && p.node.Id == exit && p.conn.Path() != "" && time.Since(st.Handshake) < handshakeTTL
		ready[p.node.Id] = p.conn.Path() != "" && time.Since(st.Handshake) < handshakeTTL
		s.Peers = append(s.Peers, PeerStatus{
			Name: p.node.Name, User: p.node.UserEmail, IP: mux.Translate(p.ip, t.real, t.local), Online: p.node.Online,
			Path: p.conn.Path(), Connected: p.conn.Path() != "" && time.Since(st.Handshake) < handshakeTTL, Rx: st.Rx, Tx: st.Tx,
		})
	}
	for _, o := range t.sites {
		used := slices.ContainsFunc(t.lookups, func(l dns.Site) bool { return l.Domain == o.domain })
		s.Sites = append(s.Sites, SiteStatus{o.domain, o.node, used, ready[o.id]})
	}
	for _, o := range t.domains {
		s.Domains = append(s.Domains, DomainStatus{o.domain, append([]string{}, slices.Sorted(maps.Keys(o.hosts))...), slices.Contains(t.chosen, o.domain)})
	}
	for _, v := range t.behind {
		g := t.peers[v.gateway]
		s.Peers = append(s.Peers, PeerStatus{
			Name: v.node.Name, IP: mux.Translate(v.ip, t.real, t.local), Online: v.node.Online, Via: g.node.Name,
			Connected: g.conn.Path() != "" && time.Since(stats[v.gateway].Handshake) < handshakeTTL,
		})
	}
	slices.SortFunc(s.Peers, func(a, b PeerStatus) int { return a.IP.Compare(b.IP) })
	return s
}

// Status lists networks that are up. One that is being restarted, for example to
// share a subnet, stays in the list as not connected.
func (d *Daemon) Status() []Status {
	d.mu.Lock()
	var tunnels []*tunnel
	for _, l := range d.state.Links {
		if t := d.tunnels[l]; t != nil {
			tunnels = append(tunnels, t)
		} else if l.Up {
			tunnels = append(tunnels, &tunnel{d: d, link: l})
		}
	}
	d.mu.Unlock()
	out := []Status{}
	for _, t := range tunnels {
		out = append(out, t.status())
	}
	return out
}

func newKey() string {
	b := make([]byte, 32)
	rand.Read(b)
	b[0] &= 248 // the usual X25519 clamping, so the key matches `wg genkey`
	b[31] = b[31]&127 | 64
	return base64.StdEncoding.EncodeToString(b)
}

// publicHex converts a public key from the API to WireGuard's own format.
func publicHex(b64 string) string {
	b, _ := base64.StdEncoding.DecodeString(b64)
	return hex.EncodeToString(b)
}

func decodeKey(s string) (private []byte, public string, err error) {
	private, err = base64.StdEncoding.DecodeString(s)
	if err != nil {
		return nil, "", err
	}
	k, err := ecdh.X25519().NewPrivateKey(private)
	if err != nil {
		return nil, "", err
	}
	return private, base64.StdEncoding.EncodeToString(k.PublicKey().Bytes()), nil
}
