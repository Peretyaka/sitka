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

	"connectrpc.com/connect"
	"github.com/coder/websocket"

	pb "sitka/gen/sitka/v1"
	"sitka/gen/sitka/v1/sitkav1connect"
	"sitka/internal/direct"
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
	// The certificate authority of the organization in PEM, if it has HTTPS for names in .sitka.
	Authority string `json:"authority,omitempty"`
}

type Node struct {
	ID        string     `json:"id"`
	Name      string     `json:"name"`
	PublicKey string     `json:"public_key"`
	IP        netip.Addr `json:"ip"`
}

// StatusError is a refusal by the server, as opposed to a connection problem.
type StatusError struct {
	Code    int
	Message string
}

func (e *StatusError) Error() string { return e.Message }

// Denied reports whether the server says the caller has no access.
func Denied(err error) bool {
	if ce := new(connect.Error); errors.As(err, &ce) && connect.IsWireError(err) {
		return ce.Code() == connect.CodeUnauthenticated || ce.Code() == connect.CodePermissionDenied
	}
	var se *StatusError
	return errors.As(err, &se) &&
		(se.Code == http.StatusUnauthorized || se.Code == http.StatusForbidden || se.Code == http.StatusNotFound)
}

var httpClient = &http.Client{Timeout: 15 * time.Second, Transport: &http.Transport{
	Proxy:               http.ProxyFromEnvironment,
	DialContext:         direct.DialContext,
	TLSHandshakeTimeout: 10 * time.Second,
	IdleConnTimeout:     90 * time.Second,
	ForceAttemptHTTP2:   true,
}}

// streamClient has no overall timeout; pings detect dead connections instead.
var streamClient = &http.Client{Transport: &http.Transport{
	Proxy:               http.ProxyFromEnvironment,
	DialContext:         direct.DialContext,
	TLSHandshakeTimeout: 10 * time.Second,
	Protocols:           http2Only(),
	HTTP2:               &http.HTTP2Config{SendPingTimeout: 15 * time.Second, PingTimeout: 10 * time.Second},
}}

// webSocketClient speaks HTTP/1.1, which every proxy can turn into a WebSocket.
var webSocketClient = &http.Client{Transport: &http.Transport{
	Proxy:               http.ProxyFromEnvironment,
	DialContext:         direct.DialContext,
	TLSHandshakeTimeout: 10 * time.Second,
	Protocols:           http1Only(),
}}

func http1Only() *http.Protocols {
	p := new(http.Protocols)
	p.SetHTTP1(true)
	return p
}

func http2Only() *http.Protocols {
	p := new(http.Protocols)
	p.SetHTTP2(true)
	p.SetUnencryptedHTTP2(true) // used only for http:// servers, see NormalizeServer
	return p
}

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

// signedIn is the server's answer to a completed sign-in.
type signedIn struct {
	Token string
	User  struct{ Email string }
}

func (s signedIn) account(server string) Account {
	return Account{Server: server, Email: s.User.Email, Token: s.Token}
}

// Login signs a device in with a password. The server address must be normalized.
func Login(ctx context.Context, server, email, password, device string) (Account, error) {
	var out signedIn
	err := Account{Server: server}.call(ctx, "POST", "/v1/login", map[string]string{"email": email, "password": password, "name": device}, &out)
	return out.account(server), err
}

// Enroll checks an enrollment key and returns the account that stands for it.
func Enroll(ctx context.Context, server, key string) (Account, error) {
	a := Account{Server: server, Token: key}
	var me struct{ Email string }
	err := a.call(ctx, "GET", "/v1/me", nil, &me)
	a.Email = me.Email
	return a, err
}

// SignIn is a sign-in that a person approves in a browser at URL, where they
// should see the same code.
type SignIn struct {
	Server    string `json:"server"`
	URL       string `json:"url"`
	Code      string `json:"code"`
	Secret    string `json:"secret"`
	ExpiresIn int    `json:"expires_in"` // seconds
}

// StartSignIn begins a sign-in for a device with the given name.
func StartSignIn(ctx context.Context, server, device string) (SignIn, error) {
	var s SignIn
	if err := (Account{Server: server}).call(ctx, "POST", "/v1/device", map[string]string{"name": device}, &s); err != nil {
		return s, err
	}
	s.Server = server
	// The address is shown to the user and may be opened for them.
	if u, err := url.Parse(s.URL); err != nil || u.Scheme != "https" && u.Scheme != "http" {
		return s, errors.New("the server returned an invalid sign-in address")
	}
	return s, nil
}

var pollInterval = 2 * time.Second

// Wait returns the account once the sign-in is approved.
func (s SignIn) Wait(ctx context.Context) (Account, error) {
	for {
		var out signedIn
		err := Account{Server: s.Server}.call(ctx, "POST", "/v1/device/token", map[string]string{"secret": s.Secret}, &out)
		if err == nil && out.Token != "" {
			return out.account(s.Server), nil
		}
		if Denied(err) {
			return Account{}, err // expired; other errors are temporary
		}
		select {
		case <-ctx.Done():
			return Account{}, ctx.Err()
		case <-time.After(pollInterval):
		}
	}
}

// Logout ends the session and removes the nodes with the given public keys.
func (a Account) Logout(ctx context.Context, publicKeys []string) error {
	return a.call(ctx, "POST", "/v1/logout", map[string][]string{"public_keys": publicKeys}, nil)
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

// Certificate asks for a certificate for the sites of a node. The node is told by its
// WireGuard key; the certificate is for another one, a public key in base64 of SPKI.
func (a Account) Certificate(ctx context.Context, network, node, key string) (string, error) {
	var out struct{ Certificate string }
	err := a.call(ctx, "POST", "/v1/networks/"+url.PathEscape(network)+"/certificate",
		map[string]string{"public_key": node, "certificate_key": key}, &out)
	return out.Certificate, err
}

// Coordinate opens the stream that keeps a node informed about its network. The
// caller sends Hello first.
func (a Account) Coordinate(ctx context.Context) *connect.BidiStreamForClient[pb.ConnectRequest, pb.ConnectResponse] {
	return sitkav1connect.NewCoordinatorServiceClient(streamClient, a.Server).Connect(ctx)
}

// Relay opens a connection to the relay through the web address of the server.
func (a Account) Relay(ctx context.Context) (net.Conn, error) {
	c, _, err := websocket.Dial(ctx, a.Server+"/relay", &websocket.DialOptions{HTTPClient: webSocketClient})
	if err != nil {
		return nil, err
	}
	return websocket.NetConn(context.Background(), c, websocket.MessageBinary), nil
}
