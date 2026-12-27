package daemon

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.zx2c4.com/wireguard/tun"
	"gvisor.dev/gvisor/pkg/buffer"
	"gvisor.dev/gvisor/pkg/tcpip"
	"gvisor.dev/gvisor/pkg/tcpip/adapters/gonet"
	"gvisor.dev/gvisor/pkg/tcpip/header"
	"gvisor.dev/gvisor/pkg/tcpip/link/channel"
	"gvisor.dev/gvisor/pkg/tcpip/network/ipv4"
	"gvisor.dev/gvisor/pkg/tcpip/stack"
	"gvisor.dev/gvisor/pkg/tcpip/transport/tcp"
)

// userDevice is an interface inside this process: a second device on one computer.
type userDevice struct {
	stack  *stack.Stack
	link   *channel.Endpoint
	ctx    context.Context
	cancel context.CancelFunc
	events chan tun.Event
}

func newUserDevice(self netip.Addr) *userDevice {
	d := &userDevice{link: channel.New(1024, mtu, ""), events: make(chan tun.Event), stack: stack.New(stack.Options{
		NetworkProtocols:   []stack.NetworkProtocolFactory{ipv4.NewProtocol},
		TransportProtocols: []stack.TransportProtocolFactory{tcp.NewProtocol},
	})}
	d.ctx, d.cancel = context.WithCancel(context.Background())
	d.stack.CreateNIC(1, d.link)
	d.stack.AddProtocolAddress(1, tcpip.ProtocolAddress{Protocol: ipv4.ProtocolNumber, AddressWithPrefix: netip.PrefixFrom(self, 32)}, stack.AddressProperties{})
	d.stack.SetRouteTable([]tcpip.Route{{Destination: header.IPv4EmptySubnet, NIC: 1}})
	return d
}

func (d *userDevice) Read(bufs [][]byte, sizes []int, offset int) (int, error) {
	pkt := d.link.ReadContext(d.ctx)
	if pkt == nil {
		return 0, os.ErrClosed
	}
	defer pkt.DecRef()
	v := pkt.ToView()
	defer v.Release()
	sizes[0] = copy(bufs[0][offset:], v.AsSlice())
	return 1, nil
}

func (d *userDevice) Write(bufs [][]byte, offset int) (int, error) {
	for _, b := range bufs {
		pkt := stack.NewPacketBuffer(stack.PacketBufferOptions{Payload: buffer.MakeWithData(b[offset:])})
		d.link.InjectInbound(ipv4.ProtocolNumber, pkt)
		pkt.DecRef()
	}
	return len(bufs), nil
}

func (d *userDevice) Close() error {
	d.cancel()
	d.stack.Close()
	return nil
}

func (d *userDevice) File() *os.File           { return nil }
func (d *userDevice) MTU() (int, error)        { return mtu, nil }
func (d *userDevice) Name() (string, error)    { return "user", nil }
func (d *userDevice) Events() <-chan tun.Event { return d.events }
func (d *userDevice) BatchSize() int           { return 1 }

type userIface struct{ dev tun.Device }

func (i userIface) device() tun.Device                      { return i.dev }
func (i userIface) name() string                            { return "user" }
func (i userIface) add(netip.Addr, netip.Prefix) error      { return nil }
func (i userIface) remove(netip.Addr, netip.Prefix) error   { return nil }
func (i userIface) addRoute(netip.Addr, netip.Prefix) error { return nil }
func (i userIface) delRoute(netip.Addr, netip.Prefix) error { return nil }
func (i userIface) setDNS(netip.Addr, []string) error       { return nil }
func (i userIface) checkExit() error                        { return errNoExit }
func (i userIface) setExit(netip.Addr) error                { return errNoExit }
func (i userIface) clearExit() error                        { return nil }
func (i userIface) occupied() ([]netip.Prefix, error)       { return nil, nil }

// testPeer is a second device in one network, the first one there. It serves
// answers on port 80 and shares a subnet.
func testPeer(t *testing.T, server, network, key string, self netip.Addr, share netip.Prefix, handler http.Handler) {
	t.Helper()
	dev := newUserDevice(self)
	d, err := open(filepath.Join(t.TempDir(), "state"), true, func() (iface, error) { return userIface{dev}, nil })
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	d.hostname = "peer-" + network
	if _, err := d.Enroll(t.Context(), server, key); err != nil {
		t.Fatal(err)
	}
	st, err := d.Up(t.Context(), network, "")
	if err != nil {
		t.Fatal(err)
	}
	if st.IP != self {
		t.Fatalf("the peer is %s, want %s", st.IP, self)
	}
	if err := d.Share(network, "", share.String(), true); err != nil {
		t.Fatal(err)
	}
	ln, err := gonet.ListenTCP(dev.stack, tcpip.FullAddress{NIC: 1, Port: 80}, ipv4.ProtocolNumber)
	if err != nil {
		t.Fatal(err)
	}
	go http.Serve(ln, handler)
}

// TestInstalledService connects the installed service to devices in two networks
// through a real server, see test/windows/run.sh.
func TestInstalledService(t *testing.T) {
	server := os.Getenv("SITKA_TEST_SERVER")
	if server == "" {
		t.Skip("SITKA_TEST_SERVER is not set")
	}
	keys := strings.Fields(os.Getenv("SITKA_TEST_KEYS"))
	host := netip.PrefixFrom(netip.MustParseAddr(os.Getenv("SITKA_TEST_HOST")), 32)
	big := strings.Repeat("0123456789abcdef", 20<<16) // 20 MB
	mux := http.NewServeMux()
	mux.HandleFunc("/big", func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, big) })
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, r.RemoteAddr) })
	testPeer(t, server, "office", keys[2], netip.MustParseAddr("10.77.0.1"), host, mux)
	testPeer(t, server, "lab", keys[3], netip.MustParseAddr("10.78.0.1"), host, mux)
	site, err := net.Listen("tcp4", netip.AddrPortFrom(host.Addr(), 0).String())
	if err != nil {
		t.Fatal(err)
	}
	defer site.Close()
	go http.Serve(site, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, "site") }))

	call := func(name string, in Request, out any) {
		t.Helper()
		if err := Call(t.Context(), DefaultSocket, name, in, out); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	}
	for i, network := range []string{"office", "lab"} {
		call("enroll", Request{Server: server, Secret: keys[i]}, nil)
		call("up", Request{Network: network}, nil)
	}

	c := http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{DisableKeepAlives: true}}
	get := func(url string) string {
		t.Helper()
		var err error
		for range 20 {
			var res *http.Response
			if res, err = c.Get(url); err == nil {
				var b []byte
				b, err = io.ReadAll(res.Body)
				res.Body.Close()
				if err == nil {
					return string(b)
				}
			}
			time.Sleep(time.Second)
		}
		t.Errorf("%s: %v", url, err)
		return ""
	}
	for _, network := range []string{"10.77.0", "10.78.0"} {
		if from := get("http://" + network + ".1/"); !strings.HasPrefix(from, network+".2:") {
			t.Errorf("the peer %s.1 sees %s", network, from)
		}
	}

	var status []Status
	for range 30 { // the server announces the subnets
		call("status", Request{}, &status)
		if len(status) == 2 && len(status[0].Routes) == 1 && len(status[1].Routes) == 1 {
			break
		}
		time.Sleep(time.Second)
	}
	for _, s := range status {
		if len(s.Peers) != 1 || !s.Peers[0].Connected || len(s.Routes) != 1 {
			t.Fatalf("status: %+v", s)
		}
		t.Logf("%s: %+v, routes %v", s.Network, s.Peers[0], s.Routes)
		if !s.DNS {
			t.Error("names are not set up")
		}
		get("http://" + s.Peers[0].Name + "." + s.Network + "/")
		// Windows takes the same source address for both, wrong for one of them.
		_, port, _ := net.SplitHostPort(site.Addr().String())
		to := net.JoinHostPort(s.Routes[0].Local.Addr().String(), port)
		if out, err := net.Dial("udp4", to); err == nil {
			t.Logf("Windows sends to %s from %s, the network has %s", to, out.LocalAddr(), s.IP)
			out.Close()
		}
		if got := get("http://" + to + "/"); got != "site" {
			t.Errorf("the subnet of %s: %q", s.Network, got)
		}
	}

	c.Timeout = time.Minute
	start := time.Now()
	if got := get("http://10.77.0.1/big"); got != big {
		t.Errorf("large transfer: %d bytes", len(got))
	}
	t.Logf("20 MB in %v", time.Since(start))
}
