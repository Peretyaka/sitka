package daemon

import (
	"context"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"path/filepath"
	"slices"
	"strings"
)

// Authority is a certificate authority that the user of this device trusts for
// sites in .sitka.
type Authority struct {
	Server       string `json:"server"`
	Organization string `json:"organization"`
	Certificate  string `json:"certificate"` // as the server gave it, in PEM
}

// parseAuthority reads a certificate that is about to become trusted by the whole
// system. It comes from a server, and any user of this daemon can choose the server,
// so it must be unable to vouch for anything but names in .sitka.
func parseAuthority(text string) (*x509.Certificate, error) {
	block, rest := pem.Decode([]byte(text))
	if block == nil || block.Type != "CERTIFICATE" || len(strings.TrimSpace(string(rest))) > 0 {
		return nil, errors.New("the server sent something that is not a certificate")
	}
	c, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return nil, fmt.Errorf("the certificate of the organization: %w", err)
	}
	all := func(size int) bool { // addresses of this size are excluded
		return slices.ContainsFunc(c.ExcludedIPRanges, func(n *net.IPNet) bool {
			ones, bits := n.Mask.Size()
			return ones == 0 && bits == size
		})
	}
	limited := c.PermittedDNSDomainsCritical && slices.Equal(c.PermittedDNSDomains, []string{"sitka"}) && all(32) && all(128) &&
		len(c.PermittedIPRanges) == 0 && len(c.PermittedEmailAddresses) == 0 && len(c.PermittedURIDomains) == 0 &&
		c.BasicConstraintsValid && c.IsCA && c.MaxPathLen == 0 && c.MaxPathLenZero &&
		slices.Equal(c.ExtKeyUsage, []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}) && len(c.UnknownExtKeyUsage) == 0 &&
		len(c.UnhandledCriticalExtensions) == 0 && strings.HasPrefix(c.Subject.CommonName, "Sitka ")
	if !limited {
		return nil, errors.New("the certificate of the organization is not limited to names in .sitka, so it was refused")
	}
	return c, c.CheckSignatureFrom(c)
}

// AuthorityName returns the name in the certificate of an authority.
func AuthorityName(text string) (string, error) {
	c, err := parseAuthority(text)
	if err != nil {
		return "", err
	}
	return c.Subject.CommonName, nil
}

// rootFile names a certificate among those of the system.
func rootFile(c *x509.Certificate) string {
	sum := sha256.Sum256(c.Raw)
	return "sitka-" + hex.EncodeToString(sum[:8]) + ".crt"
}

// Trust makes this computer trust sites of an organization in .sitka, or stops that.
func (d *Daemon) Trust(ctx context.Context, name, email string, on bool) error {
	all, problems := d.networks(ctx, name, email)
	var found []Authority
	add := func(a Authority) {
		if !slices.ContainsFunc(found, func(f Authority) bool { return f.Server == a.Server && f.Organization == a.Organization }) {
			found = append(found, a)
		}
	}
	for _, n := range all {
		if (&link{Server: n.Server, Email: n.Email, NetworkID: n.ID, Label: n.Organization + "/" + n.Name}).named(name, email) {
			add(Authority{n.Server, n.Organization, n.Authority})
		}
	}
	if !on { // must work without the server
		d.mu.Lock()
		for _, l := range d.state.Links {
			if organization, _, _ := strings.Cut(l.Label, "/"); l.named(name, email) {
				add(Authority{Server: l.Server, Organization: organization})
			}
		}
		d.mu.Unlock()
	}
	switch {
	case len(found) == 0:
		return errors.New(strings.Join(append([]string{"no such network: " + name}, problems...), "\n"))
	case len(found) > 1:
		return errors.New(name + ambiguous)
	}
	a := found[0]
	d.trust.Lock()
	defer d.trust.Unlock()
	if !on {
		return d.distrust(func(t Authority) bool { return t.Server == a.Server && t.Organization == a.Organization })
	}
	if a.Certificate == "" {
		return fmt.Errorf("%s has no HTTPS for names in .sitka: an administrator turns it on in the panel, in DNS", a.Organization)
	}
	c, err := parseAuthority(a.Certificate)
	if err != nil {
		return err
	}
	if err := addRoot(c); err != nil {
		return err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.state.Trusted = append(slices.DeleteFunc(d.state.Trusted, func(t Authority) bool { return t.Certificate == a.Certificate }), a)
	return d.state.save(d.path)
}

// distrust removes authorities from the system. The caller holds d.trust.
func (d *Daemon) distrust(which func(Authority) bool) (err error) {
	d.mu.Lock()
	trusted := slices.Clone(d.state.Trusted)
	d.mu.Unlock()
	var kept []Authority
	for _, a := range trusted {
		if which(a) {
			c, e := parseAuthority(a.Certificate)
			if e == nil {
				e = removeRoot(c)
			}
			if e == nil {
				continue
			}
			err = errors.Join(err, e) // stays in the list, to be tried again
		}
		kept = append(kept, a)
	}
	if len(kept) == len(trusted) {
		return err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.state.Trusted = kept
	return errors.Join(err, d.state.save(d.path))
}

// forgetAuthorities stops trusting what servers that have answered do not show any
// more: the organization has replaced its certificate, or this user has left it.
func (d *Daemon) forgetAuthorities(answered map[string]bool, shown []Available) {
	d.trust.Lock()
	defer d.trust.Unlock()
	err := d.distrust(func(a Authority) bool {
		return answered[a.Server] && !slices.ContainsFunc(shown, func(n Available) bool { return n.Server == a.Server && n.Authority == a.Certificate })
	})
	if err != nil {
		slog.Error("stop trusting a certificate", "err", err)
	}
}

// DistrustAll undoes Trust for all organizations before the program is removed. The
// daemon must not be running.
func DistrustAll(dir string) error {
	d := &Daemon{path: filepath.Join(dir, "state.json")}
	var err error
	if d.state, err = loadState(d.path); err != nil {
		return err
	}
	return d.distrust(func(Authority) bool { return true })
}

// Authorities lists what this computer trusts because of Sitka.
func (d *Daemon) Authorities() []Authority {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]Authority{}, d.state.Trusted...)
}
