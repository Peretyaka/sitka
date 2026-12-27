package daemon

import (
	"context"
	"fmt"
	"io"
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

// TestInstalledService connects the installed service to a second device through a
// real server, see test/windows/run.sh. That device is the first in its network.
func TestInstalledService(t *testing.T) {
	server := os.Getenv("SITKA_TEST_SERVER")
	if server == "" {
		t.Skip("SITKA_TEST_SERVER is not set")
	}
	self := netip.MustParseAddr("10.77.0.1")
	dev := newUserDevice(self)
	peer, err := open(filepath.Join(t.TempDir(), "state"), true, func() (iface, error) { return userIface{dev}, nil })
	if err != nil {
		t.Fatal(err)
	}
	defer peer.Close()
	peer.hostname = "peer"
	if _, err := peer.Enroll(t.Context(), server, os.Getenv("SITKA_TEST_PEER_KEY")); err != nil {
		t.Fatal(err)
	}
	st, err := peer.Up(t.Context(), "office", "")
	if err != nil {
		t.Fatal(err)
	}
	if st.IP != self {
		t.Fatalf("the peer is %s, want %s", st.IP, self)
	}
	ln, err := gonet.ListenTCP(dev.stack, tcpip.FullAddress{NIC: 1, Port: 80}, ipv4.ProtocolNumber)
	if err != nil {
		t.Fatal(err)
	}
	big := strings.Repeat("0123456789abcdef", 20<<16) // 20 MB
	go http.Serve(ln, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/big" {
			io.WriteString(w, big)
			return
		}
		fmt.Fprint(w, r.RemoteAddr)
	}))

	call := func(name string, in Request, out any) {
		t.Helper()
		if err := Call(t.Context(), DefaultSocket, name, in, out); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	}
	call("enroll", Request{Server: server, Secret: os.Getenv("SITKA_TEST_KEY")}, nil)
	call("up", Request{Network: "office"}, nil)

	c := http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{DisableKeepAlives: true}}
	get := func(url string) (body string, err error) {
		for range 30 {
			var res *http.Response
			if res, err = c.Get(url); err == nil {
				b, e := io.ReadAll(res.Body)
				res.Body.Close()
				if e == nil {
					return string(b), nil
				}
				err = e
			}
			time.Sleep(time.Second)
		}
		return "", err
	}
	from, err := get("http://10.77.0.1/")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(from, "10.77.0.2:") {
		t.Errorf("the peer sees %s", from)
	}
	c.Timeout = time.Minute
	start := time.Now()
	if got, err := get("http://10.77.0.1/big"); err != nil || got != big {
		t.Errorf("large transfer: %d bytes, %v", len(got), err)
	}
	t.Logf("20 MB in %v", time.Since(start))
	var status []Status
	call("status", Request{}, &status)
	if len(status) != 1 || len(status[0].Peers) != 1 || !status[0].Peers[0].Connected {
		t.Fatalf("status: %+v", status)
	}
	t.Logf("peer: %+v", status[0].Peers[0])
	if !status[0].DNS {
		t.Error("names are not set up")
	}
	c.Timeout = 5 * time.Second
	if _, err := get("http://" + status[0].Peers[0].Name + ".office/"); err != nil {
		t.Errorf("by name: %v", err)
	}
	call("down", Request{Network: "office"}, nil)
	call("up", Request{Network: "office"}, nil) // stays up for the checks after a restart
}
