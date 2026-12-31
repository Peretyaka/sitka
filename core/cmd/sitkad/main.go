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
	"strings"
	"syscall"

	"sitka/internal/daemon"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	start := run
	if asService() {
		start = runService
	}
	if err := start(ctx); err != nil {
		fmt.Fprintln(os.Stderr, "sitkad:", err)
		os.Exit(1)
	}
}

// run works until ctx ends.
func run(ctx context.Context) error {
	socket := flag.String("socket", daemon.DefaultSocket, "control socket")
	dir := flag.String("state", daemon.DefaultState, "state directory")
	insecure := flag.Bool("insecure-http", false, "allow servers without TLS (tests only)")
	debug := flag.Bool("debug", false, "log connection details")
	var forwards []string
	flag.Func("forward", "publish a TCP service to the networks, PORT=HOST:PORT; may be repeated", func(rule string) error {
		forwards = append(forwards, rule)
		return nil
	})
	var sites []string
	flag.Func("https", "publish a web service to the networks over HTTPS, PORT=HOST:PORT; may be repeated", func(rule string) error {
		sites = append(sites, rule)
		return nil
	})
	distrust := flag.Bool("distrust", false, "take the certificates of all organizations off this system and exit; for the uninstaller")
	flag.Parse()
	if *distrust {
		return daemon.DistrustAll(*dir)
	}
	if *debug {
		slog.SetLogLoggerLevel(slog.LevelDebug)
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
	for _, rule := range forwards {
		if err := d.Forward(ctx, rule); err != nil {
			ln.Close()
			return errors.Join(err, d.Close())
		}
	}
	for _, rule := range sites {
		if err := d.ServeHTTPS(ctx, rule); err != nil {
			ln.Close()
			return errors.Join(err, d.Close())
		}
	}
	// For containers and other unattended devices.
	if server, key := os.Getenv("SITKA_SERVER"), os.Getenv("SITKA_KEY"); server != "" && key != "" {
		shares := strings.FieldsFunc(os.Getenv("SITKA_SHARE"), func(r rune) bool { return r == ',' || r == ' ' })
		go d.KeepEnrolled(ctx, server, key, shares)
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
