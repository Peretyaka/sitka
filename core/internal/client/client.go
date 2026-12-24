// Package client talks to the public API of Sitka servers.
package client

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"time"
)

// Account is one user on one server. A client may hold many of them at once.
type Account struct {
	Server string `json:"server"`
	Email  string `json:"email"`
	Token  string `json:"token,omitempty"`
}

type Network struct {
	ID           string       `json:"id"`
	Name         string       `json:"name"`
	CIDR         netip.Prefix `json:"cidr"`
	Organization string       `json:"organization"`
}

type Node struct {
	ID        string     `json:"id"`
	Name      string     `json:"name"`
	UserEmail string     `json:"user_email"`
	PublicKey string     `json:"public_key"`
	IP        netip.Addr `json:"ip"`
	Endpoints []string   `json:"endpoints"`
}

type Netmap struct {
	Network Network `json:"network"`
	Nodes   []Node  `json:"nodes"`
}

// StatusError is a refusal by the server, as opposed to a connection problem.
type StatusError struct {
	Code    int
	Message string
}

func (e *StatusError) Error() string { return e.Message }

// Denied reports whether the server says the caller has no access.
func Denied(err error) bool {
	var se *StatusError
	return errors.As(err, &se) &&
		(se.Code == http.StatusUnauthorized || se.Code == http.StatusForbidden || se.Code == http.StatusNotFound)
}

var httpClient = &http.Client{Timeout: 15 * time.Second}

// NormalizeServer requires HTTPS, except for loopback addresses or when
// insecure is set.
func NormalizeServer(s string, insecure bool) (string, error) {
	if !strings.Contains(s, "://") {
		s = "https://" + s
	}
	u, err := url.Parse(s)
	if err != nil || u.Host == "" {
		return "", fmt.Errorf("invalid server address %q", s)
	}
	ip := net.ParseIP(u.Hostname())
	loopback := u.Hostname() == "localhost" || ip != nil && ip.IsLoopback()
	if u.Scheme != "https" && !(u.Scheme == "http" && (loopback || insecure)) {
		return "", errors.New("server must use https")
	}
	return u.Scheme + "://" + strings.ToLower(u.Host), nil
}

func (a Account) call(ctx context.Context, method, path string, in, out any) error {
	var body []byte
	if in != nil {
		var err error
		if body, err = json.Marshal(in); err != nil {
			return err
		}
	}
	req, err := http.NewRequestWithContext(ctx, method, a.Server+path, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+a.Token)
	req.Header.Set("Content-Type", "application/json")
	res, err := httpClient.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	data, err := io.ReadAll(io.LimitReader(res.Body, 16<<20))
	if err != nil {
		return err
	}
	if res.StatusCode/100 != 2 {
		var e struct{ Error string }
		if json.Unmarshal(data, &e) != nil || e.Error == "" {
			// Not our API, e.g. a proxy error page: must not count as a denial.
			return fmt.Errorf("unexpected response from server: %s", res.Status)
		}
		return &StatusError{res.StatusCode, e.Error}
	}
	if out == nil {
		return nil
	}
	return json.Unmarshal(data, out)
}

// Login signs in to a server given by its normalized address.
func Login(ctx context.Context, server, email, password string) (Account, error) {
	var out struct {
		Token string
		User  struct{ Email string }
	}
	a := Account{Server: server}
	err := a.call(ctx, "POST", "/v1/login", map[string]string{"email": email, "password": password}, &out)
	a.Email, a.Token = out.User.Email, out.Token
	return a, err
}

func (a Account) Logout(ctx context.Context) error {
	return a.call(ctx, "POST", "/v1/logout", nil, nil)
}

func (a Account) Networks(ctx context.Context) (n []Network, err error) {
	err = a.call(ctx, "GET", "/v1/networks", nil, &n)
	return n, err
}

// Join registers a device key in a network and returns this device's node.
func (a Account) Join(ctx context.Context, network, name, publicKey string) (n Node, err error) {
	err = a.call(ctx, "POST", "/v1/networks/"+url.PathEscape(network)+"/join",
		map[string]string{"name": name, "public_key": publicKey}, &n)
	return n, err
}

func (a Account) Netmap(ctx context.Context, network string) (m Netmap, err error) {
	err = a.call(ctx, "GET", "/v1/networks/"+url.PathEscape(network)+"/netmap", nil, &m)
	return m, err
}

// SetEndpoints publishes the addresses at which peers may reach a node.
func (a Account) SetEndpoints(ctx context.Context, node string, endpoints []string) error {
	return a.call(ctx, "PUT", "/v1/nodes/"+url.PathEscape(node)+"/endpoints", map[string]any{"endpoints": endpoints}, nil)
}
