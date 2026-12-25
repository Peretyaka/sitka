package daemon

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/netip"
	"strings"
	"sync"
	"time"

	"sitka/internal/client"
)

// Forward publishes a TCP service to the networks. The rule PORT=HOST:PORT
// listens on this device's addresses in its networks only.
func (d *Daemon) Forward(ctx context.Context, rule string) error {
	port, target, ok := strings.Cut(rule, "=")
	if _, _, err := net.SplitHostPort(target); !ok || err != nil {
		return fmt.Errorf("invalid rule %q, expected PORT=HOST:PORT", rule)
	}
	ln, err := net.Listen("tcp4", ":"+port)
	if err != nil {
		return err
	}
	context.AfterFunc(ctx, func() { ln.Close() })
	go serveForward(ctx, ln, target, d.inVPN)
	return nil
}

func serveForward(ctx context.Context, ln net.Listener, target string, allowed func(netip.Addr) bool) {
	for {
		in, err := ln.Accept()
		if errors.Is(err, net.ErrClosed) {
			return
		}
		if err != nil {
			slog.Warn("forward", "err", err)
			time.Sleep(100 * time.Millisecond) // e.g. out of file descriptors
			continue
		}
		// Addresses in networks come and go, so listen everywhere and check here.
		if local := in.LocalAddr().(*net.TCPAddr).AddrPort().Addr().Unmap(); !allowed(local) {
			in.Close()
			continue
		}
		go func() {
			defer in.Close()
			dialer := net.Dialer{Timeout: 10 * time.Second}
			out, err := dialer.DialContext(ctx, "tcp", target)
			if err != nil {
				slog.Warn("forward", "target", target, "err", err)
				return
			}
			defer out.Close()
			defer context.AfterFunc(ctx, func() { in.Close(); out.Close() })()
			var wg sync.WaitGroup
			pipe := func(dst, src net.Conn) {
				io.Copy(dst, src)
				dst.(*net.TCPConn).CloseWrite() // the other direction may still be busy
			}
			wg.Go(func() { pipe(out, in) })
			wg.Go(func() { pipe(in, out) })
			wg.Wait()
		}()
	}
}

// Enroll adds an account that belongs to an enrollment key rather than a person.
func (d *Daemon) Enroll(ctx context.Context, server, key string) (client.Account, error) {
	server, err := client.NormalizeServer(server, d.insecure)
	if err != nil {
		return client.Account{}, err
	}
	a, err := client.Enroll(ctx, server, key)
	if err != nil {
		return client.Account{}, err
	}
	return d.addAccount(a)
}

// KeepEnrolled connects an unattended device to the network of its key, retrying
// until it succeeds. After that the network restores itself.
func (d *Daemon) KeepEnrolled(ctx context.Context, server, key string, shares []string) {
	for {
		err := d.enrollAndUp(ctx, server, key, shares)
		if err == nil || ctx.Err() != nil {
			return
		}
		slog.Warn("cannot connect with the enrollment key", "server", server, "err", err)
		select {
		case <-ctx.Done():
		case <-time.After(5 * time.Second):
		}
	}
}

func (d *Daemon) enrollAndUp(ctx context.Context, server, key string, shares []string) error {
	a, err := d.Enroll(ctx, server, key)
	if err != nil {
		return err
	}
	networks, problems := d.Networks(ctx)
	for _, n := range networks {
		if n.Server == a.Server && n.Email == a.Email {
			if !n.Up {
				if _, err := d.Up(ctx, n.ID, n.Email); err != nil {
					return err
				}
			}
			for _, subnet := range shares {
				if err := d.Share(n.ID, n.Email, subnet, true); err != nil {
					return err
				}
			}
			return nil
		}
	}
	return errors.New(strings.Join(append([]string{"the key gives no network"}, problems...), "; "))
}
