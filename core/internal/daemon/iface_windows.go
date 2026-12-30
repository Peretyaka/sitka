package daemon

import (
	"errors"
	"fmt"
	"net/netip"
	"os/exec"
	"syscall"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
	"golang.zx2c4.com/wireguard/tun"
	"golang.zx2c4.com/wireguard/windows/tunnel/winipcfg"
)

const ifaceName = "Sitka"

// ifaceGUID stays the same, so Windows remembers the interface instead of
// collecting a new network profile after every start.
var ifaceGUID = &windows.GUID{Data1: 0x7a1c5e0b, Data2: 0x93d4, Data3: 0x4f6e, Data4: [8]byte{0xb2, 0x18, 0x51, 0x74, 0x6b, 0x61, 0x00, 0x01}}

type windowsIface struct {
	dev  tun.Device
	luid winipcfg.LUID
}

func openIface() (iface, error) {
	dev, err := tun.CreateTUNWithRequestedGUID(ifaceName, ifaceGUID, mtu)
	if err != nil {
		return nil, fmt.Errorf("create interface (an administrator and wintun.dll are required): %w", err)
	}
	i := &windowsIface{dev, winipcfg.LUID(dev.(*tun.NativeTun).LUID())}
	row, err := i.luid.IPInterface(windows.AF_INET)
	if err == nil {
		row.NLMTU, row.DadTransmits = mtu, 0
		row.UseAutomaticMetric, row.Metric = false, 5
		row.SitePrefixLength = 0
		err = row.Set()
	}
	if err != nil {
		dev.Close()
		return nil, fmt.Errorf("set up interface: %w", err)
	}
	i.setDNS(netip.Addr{}, nil) // may be left after a crash
	return i, nil
}

func (i *windowsIface) device() tun.Device { return i.dev }
func (i *windowsIface) name() string       { return ifaceName }

// ignore drops one expected error.
func ignore(err, expected error) error {
	if errors.Is(err, expected) {
		return nil
	}
	return err
}

func (i *windowsIface) add(self netip.Addr, p netip.Prefix) error {
	if err := ignore(i.luid.AddIPAddress(netip.PrefixFrom(self, 32)), windows.ERROR_OBJECT_ALREADY_EXISTS); err != nil {
		return fmt.Errorf("add address %s: %w", self, err)
	}
	if err := i.addRoute(self, p); err != nil {
		i.luid.DeleteIPAddress(netip.PrefixFrom(self, 32))
		return fmt.Errorf("add route %s: %w", p, err)
	}
	return nil
}

func (i *windowsIface) remove(self netip.Addr, p netip.Prefix) error {
	return errors.Join(i.delRoute(self, p), i.luid.DeleteIPAddress(netip.PrefixFrom(self, 32)))
}

// addRoute cannot tell Windows which source address to use: it takes the one of
// this interface that has the most leading bits in common with the destination.
func (i *windowsIface) addRoute(_ netip.Addr, p netip.Prefix) error {
	return ignore(i.luid.AddRoute(p, netip.IPv4Unspecified(), 0), windows.ERROR_OBJECT_ALREADY_EXISTS)
}

func (i *windowsIface) delRoute(_ netip.Addr, p netip.Prefix) error {
	return ignore(i.luid.DeleteRoute(p, netip.IPv4Unspecified()), windows.ERROR_NOT_FOUND)
}

// The Name Resolution Policy Table sends queries about chosen domains to a server
// of ours. It is part of Windows, the rule has our own identifier.
const dnsRule = `SYSTEM\CurrentControlSet\Services\Dnscache\Parameters\DnsPolicyConfig\{7a1c5e0b-93d4-4f6e-b218-51746b610002}`

func (i *windowsIface) setDNS(server netip.Addr, domains []string) error {
	defer flushDNS()
	defer reloadDNS()
	if len(domains) == 0 {
		return ignore(registry.DeleteKey(registry.LOCAL_MACHINE, dnsRule), registry.ErrNotExist)
	}
	key, _, err := registry.CreateKey(registry.LOCAL_MACHINE, dnsRule, registry.SET_VALUE)
	if err != nil {
		return fmt.Errorf("name resolution policy: %w", err)
	}
	defer key.Close()
	var names []string
	for _, d := range domains {
		names = append(names, "."+d) // the domain and everything below it
	}
	return errors.Join(
		key.SetDWordValue("Version", 1),
		key.SetStringsValue("Name", names),
		key.SetStringValue("GenericDNSServers", server.String()),
		key.SetDWordValue("ConfigOptions", 8), // only GenericDNSServers is set
	)
}

// reloadDNS makes the DNS client read the table again. It watches the registry, but
// sometimes misses a change that quickly follows another: with two networks turned on
// at once, names of the second one stayed unknown.
func reloadDNS() {
	m, err := windows.OpenSCManager(nil, nil, windows.SC_MANAGER_CONNECT)
	if err != nil {
		return
	}
	defer windows.CloseServiceHandle(m)
	s, err := windows.OpenService(m, windows.StringToUTF16Ptr("Dnscache"), windows.SERVICE_PAUSE_CONTINUE)
	if err != nil {
		return
	}
	defer windows.CloseServiceHandle(s)
	var status windows.SERVICE_STATUS
	windows.ControlService(s, windows.SERVICE_CONTROL_PARAMCHANGE, &status)
}

func flushDNS() {
	c := exec.Command("ipconfig", "/flushdns")
	c.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	c.Run() // old answers expire by themselves otherwise
}

var errNoExit = errors.New("internet access through another device is not supported on Windows yet")

func (i *windowsIface) checkExit() error         { return errNoExit }
func (i *windowsIface) setExit(netip.Addr) error { return errNoExit }
func (i *windowsIface) clearExit() error         { return nil }

func (i *windowsIface) occupied() ([]netip.Prefix, error) {
	routes, err := winipcfg.GetIPForwardTable2(windows.AF_INET)
	if err != nil {
		return nil, err
	}
	var out []netip.Prefix
	for _, r := range routes {
		p := r.DestinationPrefix.Prefix()
		// Very wide routes are default routes in disguise, not networks. Every
		// interface has routes for multicast and broadcast.
		if r.InterfaceLUID != i.luid && p.Bits() >= 8 && !p.Addr().IsMulticast() && !p.Addr().IsLoopback() && p.Addr() != broadcast {
			out = append(out, p)
		}
	}
	return out, nil
}

var broadcast = netip.AddrFrom4([4]byte{255, 255, 255, 255})
