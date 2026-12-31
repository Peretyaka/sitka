// Package dns answers names of devices in connected networks.
package dns

import (
	"net/netip"
	"slices"
	"strings"
	"sync/atomic"

	"golang.org/x/net/dns/dnsmessage"
	"golang.org/x/net/publicsuffix"
)

const (
	root   = "sitka"
	maxUDP = 1232
	ttl    = 10 // seconds; addresses may change when networks come and go
)

// Zone holds the names of one connected network.
type Zone struct {
	Network      string // DNS label
	Organization string // DNS label
	Names        map[string]netip.Addr
}

// reserved are labels that local networks and systems already use.
var reserved = []string{"arpa", "corp", "home", "internal", "intranet", "lan", "local", "localdomain", "localhost", root}

// short reports whether a network may use its label as a top-level domain. It
// must not capture a real one: an admin could otherwise pose as any site in it.
func short(label string) bool {
	if label == "office" {
		return true // a brand domain without public sites, and a very common name here
	}
	_, real := publicsuffix.PublicSuffix(label)
	return !real && !slices.Contains(reserved, label)
}

// Domain is the shortest suffix under which the names of a zone work.
func (z Zone) Domain() string {
	if short(z.Network) {
		return z.Network
	}
	return z.Network + "." + root
}

func (z Zone) has(domain string) bool {
	return domain == z.Network && short(z.Network) || domain == z.Network+"."+root ||
		domain == z.Network+"."+z.Organization+"."+root
}

// Domains lists the top-level domains that zones answer for.
func Domains(zones []Zone) []string {
	if len(zones) == 0 {
		return nil
	}
	out := []string{root}
	for _, z := range zones {
		if short(z.Network) {
			out = append(out, z.Network)
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// Resolver answers queries. The zero value knows no zones.
type Resolver struct {
	zones atomic.Pointer[[]Zone]
	hosts atomic.Pointer[map[string]netip.Addr]
}

// SetHosts replaces names in real domains. "*.example.com" stands for all names below
// example.com that are not there themselves.
func (r *Resolver) SetHosts(hosts map[string]netip.Addr) { r.hosts.Store(&hosts) }

// Host finds a name among hosts, the closest one if there are several with "*".
func Host(hosts map[string]netip.Addr, name string) (netip.Addr, bool) {
	a, ok := hosts[name]
	for rest := name; !ok; {
		if _, rest, ok = strings.Cut(rest, "."); !ok {
			return a, false
		}
		a, ok = hosts["*."+rest]
	}
	return a, true
}

func (r *Resolver) Set(zones []Zone) { r.zones.Store(&zones) }

// lookup finds a name. A name that means different devices in different networks
// is refused, so that one network cannot take over names of another.
func (r *Resolver) lookup(fqdn string) (addr netip.Addr, code dnsmessage.RCode) {
	name, domain, _ := strings.Cut(strings.TrimSuffix(strings.ToLower(fqdn), "."), ".")
	var zones []Zone
	if p := r.zones.Load(); p != nil {
		zones = *p
	}
	for _, z := range zones {
		if !z.has(domain) {
			continue
		}
		if a, ok := z.Names[name]; ok {
			if addr.IsValid() {
				return netip.Addr{}, dnsmessage.RCodeServerFailure
			}
			addr = a
		}
	}
	if addr.IsValid() {
		return addr, dnsmessage.RCodeSuccess
	}
	full := strings.TrimSuffix(strings.ToLower(fqdn), ".")
	if slices.ContainsFunc(Domains(zones), func(d string) bool { return full == d || strings.HasSuffix(full, "."+d) }) {
		return addr, dnsmessage.RCodeNameError
	}
	if hosts := r.hosts.Load(); hosts != nil {
		if a, ok := Host(*hosts, full); ok {
			return a, dnsmessage.RCodeSuccess
		}
	}
	return addr, dnsmessage.RCodeRefused // not ours: the system asks others
}

// hasEDNS reports whether a query, parsed up to its first question, uses EDNS.
// Such queries must get an answer with EDNS too.
func hasEDNS(p *dnsmessage.Parser) bool {
	if p.SkipAllQuestions() != nil || p.SkipAllAnswers() != nil || p.SkipAllAuthorities() != nil {
		return false
	}
	for {
		h, err := p.AdditionalHeader()
		if err != nil {
			return false
		}
		if h.Type == dnsmessage.TypeOPT {
			return true
		}
		if p.SkipAdditional() != nil {
			return false
		}
	}
}

// Answer returns the response to a query, or nil if it is not a valid one.
func (r *Resolver) Answer(query []byte) []byte {
	q, ok := Question(query)
	if !ok {
		return nil
	}
	addr, code := r.lookup(q.Name.String())
	return Respond(query, code, addr)
}

// Respond builds the response to a query. The address, if any, goes only to those
// who ask about addresses.
func Respond(query []byte, code dnsmessage.RCode, addr netip.Addr) []byte {
	var p dnsmessage.Parser
	h, err := p.Start(query)
	if err != nil || h.Response || h.OpCode != 0 {
		return nil
	}
	q, err := p.Question()
	if err != nil {
		return nil
	}
	b := dnsmessage.NewBuilder(nil, dnsmessage.Header{
		ID: h.ID, Response: true, Authoritative: true, RecursionDesired: h.RecursionDesired, RecursionAvailable: true, RCode: code,
	})
	b.StartQuestions()
	b.Question(q)
	if addr.IsValid() && q.Class == dnsmessage.ClassINET && (q.Type == dnsmessage.TypeA || q.Type == dnsmessage.TypeALL) {
		b.StartAnswers()
		b.AResource(dnsmessage.ResourceHeader{Name: q.Name, Class: q.Class, TTL: ttl}, dnsmessage.AResource{A: addr.As4()})
	}
	if hasEDNS(&p) {
		var opt dnsmessage.ResourceHeader
		opt.SetEDNS0(maxUDP, dnsmessage.RCodeSuccess, false)
		b.StartAdditionals()
		b.OPTResource(opt, dnsmessage.OPTResource{})
	}
	out, err := b.Finish()
	if err != nil {
		return nil
	}
	return out
}
