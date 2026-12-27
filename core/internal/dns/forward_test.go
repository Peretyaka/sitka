package dns

import (
	"context"
	"net"
	"testing"

	"golang.org/x/net/dns/dnsmessage"
)

func TestForward(t *testing.T) {
	pc, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer pc.Close()
	go func() {
		b := make([]byte, 100)
		n, from, _ := pc.ReadFrom(b)
		pc.WriteTo([]byte("xxother"), from) // not the answer to this query
		pc.WriteTo(append(b[:n], '!'), from)
	}()
	s := &Server{}
	refused := []byte{0, 0, 0, byte(dnsmessage.RCodeRefused)}
	if s.forwards(refused) {
		t.Error("forwards to nowhere")
	}
	s.Forward(func(ctx context.Context, network string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, pc.LocalAddr().String())
	})
	if !s.forwards(refused) || s.forwards([]byte{0, 0, 0, 0}) {
		t.Error("only names that are not ours should be forwarded")
	}
	if a := s.ask("udp4", []byte("query")); string(a) != "query!" {
		t.Errorf("got %q", a)
	}
}
