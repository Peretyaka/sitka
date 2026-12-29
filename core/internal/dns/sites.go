package dns

import (
	"fmt"
	"net/netip"
	"strings"

	"golang.org/x/net/dns/dnsmessage"
	"golang.org/x/net/idna"
	"golang.org/x/net/publicsuffix"

	"sitka/internal/mux"
)

// Site is a domain, with everything below it, that is reached through a device.
// That device answers queries about it with addresses of its own range.
type Site struct {
	Domain string
	Ask    Dial         // the name server of the device
	Real   netip.Prefix // the range as the device knows it
	Local  netip.Prefix // the same as this host sees it
}

// ParseDomain checks a domain of a site and returns it as DNS writes it. A whole
// zone of the internet, such as com or co.uk, is refused.
func ParseDomain(s string) (string, error) {
	d, err := idna.Lookup.ToASCII(strings.TrimSuffix(strings.TrimPrefix(strings.TrimSpace(s), "*."), "."))
	if err != nil || !strings.Contains(d, ".") || len(d) > 253 || Within(d, root) {
		return "", fmt.Errorf("%q is not a domain", s)
	}
	if _, err := netip.ParseAddr(d); err == nil {
		return "", fmt.Errorf("%q is not a domain", s)
	}
	if suffix, known := publicsuffix.PublicSuffix(d); suffix == d && known {
		return "", fmt.Errorf("%q is too wide", s)
	}
	return d, nil
}

// Within reports whether a name is a domain or something below it.
func Within(name, domain string) bool {
	return name == domain || strings.HasSuffix(name, "."+domain)
}

// SetSites replaces the domains that are looked up through devices.
func (s *Server) SetSites(sites []Site) { s.sites.Store(&sites) }

// site finds the most specific site for a query that is not about our networks.
func (s *Server) site(q dnsmessage.Question) *Site {
	list := s.sites.Load()
	if list == nil {
		return nil
	}
	name := strings.TrimSuffix(strings.ToLower(q.Name.String()), ".")
	var best *Site
	for i, c := range *list {
		if Within(name, c.Domain) && (best == nil || len(c.Domain) > len(best.Domain)) {
			best = &(*list)[i]
		}
	}
	return best
}

// handle answers a query, or returns a function that takes longer to do it.
func (s *Server) handle(network string, q []byte) (answer []byte, later func() []byte) {
	answer = s.Answer(q)
	if len(answer) < 4 || dnsmessage.RCode(answer[3]&15) != dnsmessage.RCodeRefused {
		return answer, nil
	}
	if question, ok := Question(q); ok {
		if site := s.site(question); site != nil {
			return nil, func() []byte { return site.translate(q, question, ask([]Dial{site.Ask}, network, q, siteTimeout)) }
		}
	}
	if s.forwards(answer) {
		return nil, func() []byte { return s.ask(network, q) }
	}
	return answer, nil
}

// translate gives the program an address that works on this host. If the device is
// silent, the site is out of reach: it must not open directly.
func (s *Site) translate(q []byte, question dnsmessage.Question, answer []byte) []byte {
	var m dnsmessage.Message
	if answer == nil || m.Unpack(answer) != nil {
		return Respond(q, dnsmessage.RCodeServerFailure, netip.Addr{})
	}
	if question.Type != dnsmessage.TypeA {
		return answer
	}
	for _, r := range m.Answers {
		if a, ok := r.Body.(*dnsmessage.AResource); ok {
			if ip := netip.AddrFrom4(a.A); s.Real.Contains(ip) {
				return Respond(q, dnsmessage.RCodeSuccess, mux.Translate(ip, s.Real, s.Local))
			}
			return Respond(q, dnsmessage.RCodeServerFailure, netip.Addr{}) // not its address to give
		}
	}
	return Respond(q, m.RCode, netip.Addr{})
}

// Question returns what a query asks about.
func Question(query []byte) (dnsmessage.Question, bool) {
	var p dnsmessage.Parser
	if h, err := p.Start(query); err != nil || h.Response || h.OpCode != 0 {
		return dnsmessage.Question{}, false
	}
	q, err := p.Question()
	return q, err == nil
}
