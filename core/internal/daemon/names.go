package daemon

import (
	"log/slog"
	"net/netip"
	"slices"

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
	z := &dns.Zone{Network: s.DnsName, Organization: s.OrganizationDnsName, Names: map[string]netip.Addr{}}
	for _, r := range s.Records {
		ip, err := netip.ParseAddr(r.Ip)
		if err != nil {
			continue
		}
		if network.Real.Contains(ip) {
			z.Names[r.Name] = mux.Translate(ip, network.Real, network.Local)
			continue
		}
		for _, route := range routes {
			if route.Real.Contains(ip) {
				z.Names[r.Name] = mux.Translate(ip, route.Real, route.Local)
			}
		}
		if slices.ContainsFunc(shared, func(p netip.Prefix) bool { return p.Contains(ip) }) {
			z.Names[r.Name] = ip // next to this device
		}
	}
	return z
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
	for _, t := range tunnels {
		t.mu.Lock()
		if t.zone != nil {
			zones = append(zones, *t.zone)
		}
		sites = append(sites, t.lookups...)
		t.mu.Unlock()
	}
	d.dns.Set(zones)
	d.dns.SetSites(sites)
	domains := dns.Domains(zones)
	for _, s := range sites {
		domains = append(domains, s.Domain)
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
