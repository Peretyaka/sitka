package dns

import (
	"net/netip"
	"slices"
	"testing"

	"golang.org/x/net/dns/dnsmessage"
)

func TestResolver(t *testing.T) {
	a := netip.MustParseAddr
	zones := []Zone{
		{"office", map[string]netip.Addr{"git": a("10.7.0.1"), "wiki": a("10.7.0.2")}},
		{"office", map[string]netip.Addr{"git": a("100.64.0.1"), "db": a("100.64.0.3")}},
		{"dev", map[string]netip.Addr{"github": a("10.8.0.1")}},
	}
	var r Resolver
	ask := func(name string, kind dnsmessage.Type) (dnsmessage.RCode, string) {
		t.Helper()
		q := dnsmessage.Message{Header: dnsmessage.Header{ID: 7, RecursionDesired: true}, Questions: []dnsmessage.Question{{Name: dnsmessage.MustNewName(name), Type: kind, Class: dnsmessage.ClassINET}}}
		b, err := q.Pack()
		if err != nil {
			t.Fatal(err)
		}
		var m dnsmessage.Message
		if err := m.Unpack(r.Answer(b)); err != nil || m.ID != 7 || !m.Response {
			t.Fatalf("%s: %+v, %v", name, m, err)
		}
		if len(m.Answers) == 0 {
			return m.RCode, ""
		}
		return m.RCode, netip.AddrFrom4(m.Answers[0].Body.(*dnsmessage.AResource).A).String()
	}
	if code, _ := ask("git.office.", dnsmessage.TypeA); code != dnsmessage.RCodeRefused {
		t.Errorf("without zones: %v", code)
	}
	r.Set(zones)
	const ok, none, fail, refused = dnsmessage.RCodeSuccess, dnsmessage.RCodeNameError, dnsmessage.RCodeServerFailure, dnsmessage.RCodeRefused
	for _, c := range []struct {
		name string
		kind dnsmessage.Type
		code dnsmessage.RCode
		addr string
	}{
		{"wiki.office.", dnsmessage.TypeA, ok, "10.7.0.2"},
		{"WIKI.Office.", dnsmessage.TypeA, ok, "10.7.0.2"},
		{"db.office.", dnsmessage.TypeA, ok, "100.64.0.3"},
		{"wiki.office.", dnsmessage.TypeAAAA, ok, ""},
		{"git.office.", dnsmessage.TypeA, fail, ""}, // two different devices
		{"git.office.sitka.", dnsmessage.TypeA, fail, ""},
		{"wiki.office.sitka.", dnsmessage.TypeA, ok, "10.7.0.2"},
		{"wiki.office.acme.sitka.", dnsmessage.TypeA, none, ""}, // the organization is not a part of names
		{"none.office.", dnsmessage.TypeA, none, ""},
		{"github.dev.", dnsmessage.TypeA, refused, ""}, // a real site
		{"github.dev.sitka.", dnsmessage.TypeA, ok, "10.8.0.1"},
		{"example.com.", dnsmessage.TypeA, refused, ""},
	} {
		if code, addr := ask(c.name, c.kind); code != c.code || addr != c.addr {
			t.Errorf("%s %v: got %v %s", c.name, c.kind, code, addr)
		}
	}
	if got := Domains(zones); !slices.Equal(got, []string{"office", "sitka"}) {
		t.Errorf("domains %v", got)
	}
	var opt dnsmessage.ResourceHeader
	opt.Name = dnsmessage.MustNewName(".")
	opt.SetEDNS0(1232, dnsmessage.RCodeSuccess, true)
	q := dnsmessage.Message{
		Questions:   []dnsmessage.Question{{Name: dnsmessage.MustNewName("wiki.office."), Type: dnsmessage.TypeA, Class: dnsmessage.ClassINET}},
		Additionals: []dnsmessage.Resource{{Header: opt, Body: &dnsmessage.OPTResource{}}},
	}
	b, err := q.Pack()
	if err != nil {
		t.Fatal(err)
	}
	var m dnsmessage.Message
	if err := m.Unpack(r.Answer(b)); err != nil || len(m.Answers) != 1 || len(m.Additionals) != 1 || m.Additionals[0].Header.Type != dnsmessage.TypeOPT {
		t.Errorf("EDNS: %+v, %v", m, err)
	}
	if r.Answer([]byte("junk")) != nil {
		t.Error("junk was answered")
	}
}

func TestHosts(t *testing.T) {
	a := netip.MustParseAddr
	hosts := map[string]netip.Addr{
		"crm.internal.example.com": a("10.7.0.1"), "*.dev.example.com": a("10.7.0.2"), "*.deep.dev.example.com": a("10.7.0.3"), "me.dev.example.com": a("10.7.0.4"),
	}
	for name, want := range map[string]string{
		"crm.internal.example.com": "10.7.0.1", "a.crm.internal.example.com": "", "www.internal.example.com": "", "internal.example.com": "", "example.com": "",
		"x.dev.example.com": "10.7.0.2", "x.y.dev.example.com": "10.7.0.2", "x.deep.dev.example.com": "10.7.0.3", "me.dev.example.com": "10.7.0.4", "dev.example.com": "", "": "",
	} {
		got := ""
		if addr, ok := Host(hosts, name); ok {
			got = addr.String()
		}
		if got != want {
			t.Errorf("%q: %s, want %s", name, got, want)
		}
	}
	var r Resolver
	r.SetHosts(hosts)
	for name, want := range map[string]dnsmessage.RCode{"CRM.internal.example.com.": dnsmessage.RCodeSuccess, "www.internal.example.com.": dnsmessage.RCodeRefused} {
		if _, code := r.lookup(name); code != want {
			t.Errorf("%s: %v", name, code)
		}
	}
}
