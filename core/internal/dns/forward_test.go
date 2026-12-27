package dns

import (
	"context"
	"net"
	"testing"
	"time"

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

func TestForwardGetsPastSilentServers(t *testing.T) {
	server := func(answers bool) Dial {
		pc, err := net.ListenPacket("udp4", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { pc.Close() })
		go func() {
			b := make([]byte, 100)
			for {
				n, from, err := pc.ReadFrom(b)
				if err != nil {
					return
				}
				if answers {
					pc.WriteTo(append(b[:n], '!'), from)
				}
			}
		}()
		return func(ctx context.Context, network string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, network, pc.LocalAddr().String())
		}
	}
	broken := func(context.Context, string) (net.Conn, error) { return nil, net.ErrClosed }
	s := &Server{}
	s.Forward(broken, server(false), server(true))
	start := time.Now()
	if a := s.ask("udp", []byte("12query")); string(a) != "12query!" {
		t.Errorf("got %q", a)
	}
	if d := time.Since(start); d > 3*time.Second {
		t.Errorf("it took %v", d)
	}
	s.Forward(broken)
	if a := s.ask("udp", []byte("12query")); a != nil {
		t.Errorf("got %q from nobody", a)
	}
}
