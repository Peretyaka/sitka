// Command sitkad is the daemon that owns accounts, keys and tunnels.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	"sitka/internal/daemon"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "sitkad:", err)
		os.Exit(1)
	}
}

func run() error {
	socket := flag.String("socket", daemon.DefaultSocket, "control socket")
	dir := flag.String("state", "/var/lib/sitka", "state directory")
	insecure := flag.Bool("insecure-http", false, "allow servers without TLS (tests only)")
	debug := flag.Bool("debug", false, "log connection details")
	flag.Parse()
	if *debug {
		slog.SetLogLoggerLevel(slog.LevelDebug)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := os.MkdirAll(filepath.Dir(*socket), 0o755); err != nil {
		return err
	}
	ln, err := daemon.Listen(*socket)
	if err != nil {
		return err
	}
	d, err := daemon.Open(*dir, *insecure)
	if err != nil {
		ln.Close()
		return err
	}
	srv := &http.Server{Handler: d.Handler()}
	go func() {
		<-ctx.Done()
		srv.Close()
	}()
	slog.Info("ready", "socket", *socket)
	err = srv.Serve(ln)
	if errors.Is(err, http.ErrServerClosed) {
		err = nil
	}
	return errors.Join(err, d.Close())
}
