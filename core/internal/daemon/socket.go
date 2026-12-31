package daemon

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"os"

	"sitka/internal/client"
)

// Request is the body of every local API call; unused fields stay empty.
type Request struct {
	Server   string `json:"server,omitempty"`
	Email    string `json:"email,omitempty"`
	Password string `json:"password,omitempty"`
	Network  string `json:"network,omitempty"`
	Secret   string `json:"secret,omitempty"`
	Subnet   string `json:"subnet,omitempty"`
	Device   string `json:"device,omitempty"`
	Site     string `json:"site,omitempty"`
}

type NetworkList struct {
	Networks []Available `json:"networks"`
	Problems []string    `json:"problems"`
}

// Calls is the local API used by all interfaces.
func (d *Daemon) Calls() map[string]func(context.Context, Request) (any, error) {
	calls := map[string]func(context.Context, Request) (any, error){}
	handle := func(name string, f func(context.Context, Request) (any, error)) { calls[name] = f }
	handle("login", func(ctx context.Context, r Request) (any, error) { return d.Login(ctx, r.Server, r.Email, r.Password) })
	handle("signin", func(ctx context.Context, r Request) (any, error) { return d.StartSignIn(ctx, r.Server) })
	handle("signin-wait", func(ctx context.Context, r Request) (any, error) { return d.FinishSignIn(ctx, r.Server, r.Secret) })
	handle("enroll", func(ctx context.Context, r Request) (any, error) { return d.Enroll(ctx, r.Server, r.Secret) })
	handle("logout", func(ctx context.Context, r Request) (any, error) { return nil, d.Logout(ctx, r.Server, r.Email) })
	handle("accounts", func(context.Context, Request) (any, error) { return d.Accounts(), nil })
	handle("networks", func(ctx context.Context, _ Request) (any, error) {
		n, p := d.Networks(ctx)
		return NetworkList{n, p}, nil
	})
	handle("up", func(ctx context.Context, r Request) (any, error) { return d.Up(ctx, r.Network, r.Email) })
	handle("down", func(_ context.Context, r Request) (any, error) { return nil, d.Down(r.Network, r.Email) })
	for name, on := range map[string]bool{"share": true, "unshare": false} {
		handle(name, func(_ context.Context, r Request) (any, error) { return nil, d.Share(r.Network, r.Email, r.Subnet, on) })
	}
	for name, on := range map[string]bool{"use": true, "unuse": false} {
		handle(name, func(_ context.Context, r Request) (any, error) { return nil, d.Use(r.Network, r.Email, r.Site, on) })
	}
	handle("exit", func(ctx context.Context, r Request) (any, error) {
		if r.Network == "" {
			return nil, d.LeaveExit()
		}
		return nil, d.Exit(ctx, r.Network, r.Email, r.Device)
	})
	for name, on := range map[string]bool{"trust": true, "untrust": false} {
		handle(name, func(ctx context.Context, r Request) (any, error) { return nil, d.Trust(ctx, r.Network, r.Email, on) })
	}
	handle("authorities", func(context.Context, Request) (any, error) { return d.Authorities(), nil })
	handle("certificate", func(_ context.Context, r Request) (any, error) { return d.Certificate(r.Network, r.Email) })
	handle("status", func(context.Context, Request) (any, error) { return d.Status(), nil })
	return calls
}

// Handler offers Calls to the CLI and the desktop app.
func (d *Daemon) Handler() http.Handler {
	mux := http.NewServeMux()
	for name, f := range d.Calls() {
		mux.HandleFunc("POST /"+name, func(w http.ResponseWriter, r *http.Request) {
			var in Request
			var out any
			err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&in)
			if err == nil {
				out, err = f(r.Context(), in)
			}
			if err != nil {
				w.WriteHeader(http.StatusBadRequest)
				out = map[string]string{"error": err.Error()}
			}
			json.NewEncoder(w).Encode(out)
		})
	}
	return mux
}

// Call performs a local API request.
func Call(ctx context.Context, socket, name string, in Request, out any) error {
	body, err := json.Marshal(in)
	if err != nil {
		return err
	}
	c := http.Client{Transport: &http.Transport{DisableKeepAlives: true, DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return dialSocket(ctx, socket)
	}}}
	req, err := http.NewRequestWithContext(ctx, "POST", "http://sitkad/"+name, bytes.NewReader(body))
	if err != nil {
		return err
	}
	res, err := c.Do(req)
	switch {
	case errors.Is(err, os.ErrPermission):
		return errors.New("no permission to control sitkad: " + permissionHint)
	case err != nil:
		return errors.New("sitkad is not running")
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		var e struct{ Error string }
		json.NewDecoder(res.Body).Decode(&e)
		return &client.StatusError{Code: res.StatusCode, Message: e.Error}
	}
	if out == nil {
		return nil
	}
	return json.NewDecoder(res.Body).Decode(out)
}
