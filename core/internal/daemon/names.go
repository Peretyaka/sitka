package daemon

import (
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net/netip"
	"slices"
	"strings"

	pb "sitka/gen/sitka/v1"
	"sitka/internal/dns"
	"sitka/internal/mux"
)

// zone builds the names of a network with addresses as this host sees them.
// Names that lead nowhere are left out.
func zone(s *pb.NetworkSnapshot, network mux.Route, routes []RouteStatus, shared []netip.Prefix) *dns.Zone {
	if s.DnsName == "" {
		return nil
	}
	return &dns.Zone{Network: s.DnsName, Organization: s.OrganizationDnsName, Names: names(s.Records, network, routes, shared)}
}

func names(records []*pb.DnsRecord, network mux.Route, routes []RouteStatus, shared []netip.Prefix) map[string]netip.Addr {
	out := map[string]netip.Addr{}
	for _, r := range records {
		ip, err := netip.ParseAddr(r.Ip)
		if err != nil {
			continue
		}
		if network.Real.Contains(ip) {
			out[r.Name] = mux.Translate(ip, network.Real, network.Local)
			continue
		}
		for _, route := range routes {
			if route.Real.Contains(ip) {
				out[r.Name] = mux.Translate(ip, route.Real, route.Local)
			}
		}
		if slices.ContainsFunc(shared, func(p netip.Prefix) bool { return p.Contains(ip) }) {
			out[r.Name] = ip // next to this device
		}
	}
	return out
}

// ownDomain is a real domain in which a network has names.
type ownDomain struct {
	domain string
	hosts  map[string]netip.Addr // full names
}

// ownDomains reads those of a network. Names that Sitka itself needs are left out.
func (d *Daemon) ownDomains(s *pb.NetworkSnapshot, names func([]*pb.DnsRecord) map[string]netip.Addr) (out []ownDomain, problems error) {
	for _, z := range s.Zones {
		domain, err := dns.ParseDomain(z.Domain)
		if err != nil || domain != z.Domain {
			problems = errors.Join(problems, fmt.Errorf("ignoring the names in %q", z.Domain))
			continue
		}
		o := ownDomain{domain, map[string]netip.Addr{}}
		for name, addr := range names(z.Records) {
			if name == "@" {
				name = domain
			} else {
				name += "." + domain
			}
			own := slices.IndexFunc(d.ownHosts(), func(h string) bool { _, ok := dns.Host(map[string]netip.Addr{name: addr}, h); return ok })
			if own >= 0 {
				problems = errors.Join(problems, fmt.Errorf("ignoring the name %s, because Sitka itself needs %s", name, d.ownHosts()[own]))
				continue
			}
			o.hosts[name] = addr
		}
		out = append(out, o)
	}
	return out, problems
}

// hosts merges names of own domains that are in use. The narrowest domain wins.
func hosts(domains []ownDomain) map[string]netip.Addr {
	slices.SortFunc(domains, func(a, b ownDomain) int { return len(a.domain) - len(b.domain) })
	out := map[string]netip.Addr{}
	for _, o := range domains {
		maps.Copy(out, o.hosts)
	}
	return out
}

// updateNames applies everything that depends on several networks: it gives the resolver the names of all connected networks and tells
// the system which domains to ask it about, and
// directs internet traffic.
func (d *Daemon) updateNames() {
	d.names.Lock()
	defer d.names.Unlock()
	d.mu.Lock()
	var tunnels []*tunnel
	for _, l := range d.state.Links {
		if t := d.tunnels[l]; t != nil {
			tunnels = append(tunnels, t)
		}
	}
	d.mu.Unlock()
	var zones []dns.Zone
	var sites []dns.Site
	var own []ownDomain
	for _, t := range tunnels {
		t.mu.Lock()
		if t.zone != nil {
			zones = append(zones, *t.zone)
		}
		sites = append(sites, t.lookups...)
		own = append(own, t.usedDomains()...)
		t.mu.Unlock()
	}
	d.dns.Set(zones)
	d.dns.SetSites(sites)
	hosts := hosts(own)
	d.dns.SetHosts(hosts)
	domains := dns.Domains(zones)
	for _, s := range sites {
		domains = append(domains, s.Domain)
	}
	for h := range hosts {
		// The system asks us only about names that we know, unless there is a "*".
		domains = append(domains, strings.TrimPrefix(h, "*."))
	}
	slices.Sort(domains)
	domains = slices.Compact(domains)
	if d.updateExit() {
		domains = append(domains, ".") // names of the internet are looked up at the exit
	}
	if len(domains) > 0 {
		// Linux drops all routes of an interface with its last address.
		if err := d.iface.addRoute(netip.Addr{}, netip.PrefixFrom(dns.Address, 32)); err != nil {
			slog.Warn("no route to the name server", "err", err)
		}
	}
	changed := !slices.Equal(domains, d.domains)
	if !changed && (d.resolves.Load() || len(domains) == 0) {
		return
	}
	d.domains = domains
	err := d.iface.setDNS(dns.Address, domains) // tried again later if the system is not ready
	if err != nil && changed {
		slog.Warn("the system will not use names of networks", "server", dns.Address, "err", err)
	}
	d.resolves.Store(err == nil)
}
