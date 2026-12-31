package daemon

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"slices"
	"strings"

	"sitka/internal/dns"
	"sitka/internal/mux"
)

// offer is a site that an admin lets people reach through a node.
type offer struct {
	domain   string
	id, node string
	cidr     netip.Prefix // of the node, see share.Sites
}

type SiteStatus struct {
	Domain string `json:"domain"` // with everything below it
	Via    string `json:"via"`
	Used   bool   `json:"used"`  // by this device, as its user chose
	Ready  bool   `json:"ready"` // the device it goes through is connected
}

// everySite stands for all sites that a network offers now.
const everySite = "all"

// Use sends connections to a site through the device that a network offers for it,
// or stops that. In the same way it turns on the names that a network has in a real domain.
// An admin cannot turn it on for people, or they would not know who
// sees which sites they open.
func (d *Daemon) Use(name, email, domain string, on bool) error {
	if domain != everySite {
		var err error
		if domain, err = dns.ParseDomain(domain); err != nil {
			return err
		}
	}
	d.ops.Lock()
	defer d.ops.Unlock()
	l, err := d.find(name, email)
	if err != nil {
		return err
	}
	d.mu.Lock()
	t := d.tunnels[l]
	d.mu.Unlock()
	var offered, sites []string
	if t != nil {
		t.mu.Lock()
		for _, o := range t.sites {
			sites = append(sites, o.domain)
		}
		offered = slices.Clone(sites)
		for _, o := range t.domains {
			offered = append(offered, o.domain)
		}
		t.mu.Unlock()
	}
	chosen := []string{domain}
	if domain == everySite {
		if chosen = offered; on && len(offered) == 0 {
			return fmt.Errorf("%s offers no sites", l.Label)
		}
	} else if on && !slices.Contains(offered, domain) {
		return fmt.Errorf("%s does not offer %s, it offers: %s", l.Label, domain, strings.Join(offered, ", "))
	}
	if on {
		for _, c := range chosen {
			if !slices.Contains(sites, c) {
				continue
			}
			if h := d.ownHost(c); h != "" {
				return fmt.Errorf("%s includes %s, which Sitka itself needs; ask the administrator for narrower domains", c, h)
			}
		}
	}

	d.mu.Lock()
	changed := []*link{l}
	for _, other := range d.state.Links {
		// A site goes one way only, so the last choice wins.
		if other == l || on && slices.ContainsFunc(other.Sites, func(s string) bool { return slices.Contains(chosen, s) }) {
			if domain == everySite && !on && other == l {
				other.Sites = nil // also those that are not offered any more
			}
			other.Sites = slices.DeleteFunc(slices.Clone(other.Sites), func(s string) bool { return slices.Contains(chosen, s) })
			if other != l && d.tunnels[other] != nil {
				changed = append(changed, other)
			}
		}
	}
	if on {
		l.Sites = append(l.Sites, chosen...)
	}
	err = d.state.save(d.path)
	d.mu.Unlock()
	for _, l := range changed {
		d.stop(l)
		_, e := d.start(l)
		err = errors.Join(err, e)
	}
	return err
}

// ownHost returns a server of Sitka in a domain. It must be reachable without any
// network, or the network could not start.
func (d *Daemon) ownHost(domain string) string {
	for _, h := range d.ownHosts() {
		if dns.Within(h, domain) {
			return h
		}
	}
	return ""
}

func (d *Daemon) ownHosts() (out []string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, a := range d.state.Accounts {
		if u, err := url.Parse(a.Server); err == nil {
			out = append(out, strings.ToLower(u.Hostname()))
		}
	}
	for _, t := range d.tunnels {
		t.mu.Lock()
		if host := t.relay.GetHost(); host != "" {
			out = append(out, strings.ToLower(host))
		}
		t.mu.Unlock()
	}
	return out
}

// usedDomains returns the own domains that this device's user has turned on. The caller
// holds t.mu.
func (t *tunnel) usedDomains() (out []ownDomain) {
	for _, o := range t.domains {
		if slices.Contains(t.chosen, o.domain) {
			out = append(out, o)
		}
	}
	return out
}

// used returns the sites that go through this network and the ranges they need.
func (t *tunnel) used(offers []offer) (sites []offer, ranges []netip.Prefix, problems error) {
	t.d.mu.Lock()
	chosen := slices.Clone(t.link.Sites)
	t.d.mu.Unlock()
	for _, o := range offers {
		if !slices.Contains(chosen, o.domain) {
			continue
		}
		if h := t.d.ownHost(o.domain); h != "" {
			problems = errors.Join(problems, fmt.Errorf("%s opens directly, because it includes %s, which Sitka itself needs", o.domain, h))
			continue
		}
		sites = append(sites, o)
		if !slices.Contains(ranges, o.cidr) {
			ranges = append(ranges, o.cidr)
		}
	}
	return sites, ranges, problems
}

// lookups tells the name server about sites that go through this network.
func lookups(sites []offer, routes []mux.Route) (out []dns.Site) {
	for _, o := range sites {
		i := slices.IndexFunc(routes, func(r mux.Route) bool { return r.Real == o.cidr })
		if i < 0 {
			continue // there was no place for its addresses
		}
		server := netip.AddrPortFrom(routes[i].Local.Addr().Next(), 53).String()
		out = append(out, dns.Site{Domain: o.domain, Real: o.cidr, Local: routes[i].Local,
			Ask: func(ctx context.Context, network string) (net.Conn, error) {
				return (&net.Dialer{}).DialContext(ctx, network, server)
			}})
	}
	return out
}

// split tells which domains of this node its owner has agreed to, and what the
// owner allows but the admin has not asked for.
func split(asked, allowed []string, internet bool) (shared, offered []string) {
	offered = slices.Clone(allowed)
	for _, a := range asked {
		covers := func(d string) bool { return dns.Within(a, d) }
		// Whoever shares the whole internet shares every site.
		if internet || slices.ContainsFunc(allowed, covers) {
			shared = append(shared, a)
			offered = slices.DeleteFunc(offered, covers)
		}
	}
	return shared, offered
}
