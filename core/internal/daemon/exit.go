package daemon

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/netip"
	"slices"
	"strings"

	"sitka/internal/direct"
	"sitka/internal/dns"
	"sitka/internal/inet"
)

// everything stands for internet access in lists of shared subnets.
var everything = netip.MustParsePrefix("0.0.0.0/0")

// Exit sends internet traffic of this host through a device of a network. Until
// LeaveExit, traffic is blocked rather than sent directly if the device is gone.
func (d *Daemon) Exit(ctx context.Context, name, email, device string) error {
	d.ops.Lock()
	defer d.ops.Unlock()
	l, err := d.find(name, email)
	if err != nil {
		return err
	}
	d.mu.Lock()
	t := d.tunnels[l]
	d.mu.Unlock()
	if t == nil {
		return errors.New("network is not up: " + name)
	}
	t.mu.Lock()
	exits := slices.Clone(t.exits)
	t.mu.Unlock()
	var names []string
	var id string
	for _, n := range exits {
		names = append(names, n.Name)
		if n.Id == device || n.Ip == device || n.Name == device {
			if id != "" {
				return fmt.Errorf("several devices are called %s, use an address", device)
			}
			id, device = n.Id, n.Name
		}
	}
	if id == "" {
		if len(names) == 0 {
			return fmt.Errorf("no device gives internet access in %s", l.Label)
		}
		return fmt.Errorf("%s does not give internet access in %s, these do: %s", device, l.Label, strings.Join(names, ", "))
	}
	if err := d.iface.checkExit(); err != nil {
		return err
	}
	if err := d.setExit(l, id, device); err != nil {
		return err
	}
	d.mu.Lock()
	t = d.tunnels[l]
	d.mu.Unlock()
	if err := t.wait(ctx); err != nil {
		return fmt.Errorf("internet traffic is blocked until the network is back or you run: sitka exit off: %w", err)
	}
	d.names.Lock()
	defer d.names.Unlock()
	return d.exitErr
}

// LeaveExit sends internet traffic directly again.
func (d *Daemon) LeaveExit() error {
	d.ops.Lock()
	defer d.ops.Unlock()
	return d.setExit(nil, "", "")
}

// setExit records the choice and restarts the networks it touches.
func (d *Daemon) setExit(to *link, id, name string) error {
	d.mu.Lock()
	var changed []*link
	for _, l := range d.state.Links {
		if l.Exit != "" || l == to {
			l.Exit, l.ExitName = "", ""
			if d.tunnels[l] != nil {
				changed = append(changed, l)
			}
		}
	}
	if to != nil {
		to.Exit, to.ExitName = id, name
	}
	err := d.state.save(d.path)
	d.mu.Unlock()
	d.updateNames() // before anything is disconnected
	for _, l := range changed {
		d.stop(l)
		_, e := d.start(l)
		err = errors.Join(err, e)
	}
	return err
}

// updateExit makes the host route internet traffic as chosen and reports whether
// an exit is chosen. The caller holds d.names.
func (d *Daemon) updateExit() bool {
	d.mu.Lock()
	var t *tunnel
	i := slices.IndexFunc(d.state.Links, func(l *link) bool { return l.Exit != "" })
	if i >= 0 {
		t = d.tunnels[d.state.Links[i]]
	}
	d.mu.Unlock()
	var self netip.Addr
	if t != nil {
		t.mu.Lock()
		if t.exiting {
			self = t.port.Self()
		}
		t.mu.Unlock()
	}
	var err error
	if i >= 0 {
		err = d.iface.setExit(self)
	} else {
		err = d.iface.clearExit()
	}
	if err != nil && (d.exitErr == nil || d.exitErr.Error() != err.Error()) {
		slog.Error("cannot change where internet traffic goes", "err", err)
	}
	d.exitErr = err
	var upstream []dns.Dial
	if self.IsValid() {
		upstream = append(upstream, func(ctx context.Context, network string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, network, netip.AddrPortFrom(inet.ExitDNS, 53).String())
		})
	} else if i < 0 { // phones ask us about everything
		for _, a := range direct.Nameservers() {
			upstream = append(upstream, func(ctx context.Context, network string) (net.Conn, error) {
				return direct.DialContext(ctx, network, a.String())
			})
		}
	}
	d.dns.Forward(upstream...)
	return i >= 0
}
