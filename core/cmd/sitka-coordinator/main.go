// Command sitka-coordinator connects nodes with each other.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"connectrpc.com/connect"

	"sitka/gen/sitka/v1/sitkav1connect"
	"sitka/internal/coordinator"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "sitka-coordinator:", err)
		os.Exit(1)
	}
}

func env(name, fallback string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	return fallback
}

func run() error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	secret := os.Getenv("INTERNAL_SECRET")
	if secret == "" {
		return errors.New("INTERNAL_SECRET is required")
	}
	port, err := strconv.ParseUint(env("RELAY_PORT", "3478"), 10, 16)
	if err != nil {
		return fmt.Errorf("RELAY_PORT: %w", err)
	}
	relay, err := coordinator.NewRelay(env("RELAY_LISTEN", ":3478"), os.Getenv("RELAY_HOST"), uint32(port))
	if err != nil {
		return err
	}
	defer relay.Close()

	hub := coordinator.NewHub(coordinator.AccessClient(env("API_URL", "http://api-internal:3000"), secret), relay.Credentials)
	if hub.Proxies, err = strconv.Atoi(env("PROXIES", "0")); err != nil {
		return fmt.Errorf("PROXIES: %w", err)
	}
	go hub.Watch(ctx)

	mux := http.NewServeMux()
	mux.Handle(sitkav1connect.NewCoordinatorServiceHandler(hub, connect.WithReadMaxBytes(64<<10)))
	mux.Handle("GET /relay", relay)
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte("{}")) })
	srv := &http.Server{Addr: env("LISTEN", ":8080"), Handler: mux, ReadHeaderTimeout: 10 * time.Second, Protocols: coordinator.Protocols()}
	go func() {
		<-ctx.Done()
		srv.Close() // streams never end by themselves; clients reconnect
	}()
	slog.Info("listening", "addr", srv.Addr)
	if err := srv.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}
