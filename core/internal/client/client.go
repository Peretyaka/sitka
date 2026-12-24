// Package client talks to Sitka servers and stores signed-in accounts.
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
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// Account is one user on one server. A client may hold many of them at once.
type Account struct {
	Server string `json:"server"`
	Email  string `json:"email"`
	Token  string `json:"token"`
}

type Network struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	CIDR         string `json:"cidr"`
	Organization string `json:"organization"`
}

var httpClient = &http.Client{Timeout: 15 * time.Second}

// NormalizeServer requires HTTPS, except for loopback addresses.
func NormalizeServer(s string) (string, error) {
	if !strings.Contains(s, "://") {
		s = "https://" + s
	}
	u, err := url.Parse(s)
	if err != nil || u.Host == "" {
		return "", fmt.Errorf("invalid server address %q", s)
	}
	ip := net.ParseIP(u.Hostname())
	loopback := u.Hostname() == "localhost" || ip != nil && ip.IsLoopback()
	if u.Scheme != "https" && !(u.Scheme == "http" && loopback) {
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
	if res.StatusCode != http.StatusOK {
		var e struct{ Error string }
		if json.Unmarshal(data, &e) != nil || e.Error == "" {
			e.Error = res.Status
		}
		return errors.New(e.Error)
	}
	if out == nil {
		return nil
	}
	return json.Unmarshal(data, out)
}

func Login(ctx context.Context, server, email, password string) (Account, error) {
	server, err := NormalizeServer(server)
	if err != nil {
		return Account{}, err
	}
	var out struct {
		Token string
		User  struct{ Email string }
	}
	a := Account{Server: server}
	err = a.call(ctx, "POST", "/v1/login", map[string]string{"email": email, "password": password}, &out)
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

// Store keeps accounts in a file readable only by its owner.
type Store struct{ Path string }

func DefaultStore() (Store, error) {
	dir, err := os.UserConfigDir()
	return Store{filepath.Join(dir, "sitka", "accounts.json")}, err
}

func (s Store) Load() (accounts []Account, err error) {
	b, err := os.ReadFile(s.Path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return accounts, json.Unmarshal(b, &accounts)
}

func (s Store) save(accounts []Account) error {
	b, err := json.MarshalIndent(accounts, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(s.Path), 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(s.Path), ".accounts-*") // created with mode 0600
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(b)
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	return os.Rename(f.Name(), s.Path)
}

func same(a Account) func(Account) bool {
	return func(b Account) bool { return a.Server == b.Server && a.Email == b.Email }
}

// Put adds an account, replacing an earlier sign-in of the same user on the same server.
func (s Store) Put(a Account) error {
	all, err := s.Load()
	if err != nil {
		return err
	}
	return s.save(append(slices.DeleteFunc(all, same(a)), a))
}

func (s Store) Remove(a Account) error {
	all, err := s.Load()
	if err != nil {
		return err
	}
	return s.save(slices.DeleteFunc(all, same(a)))
}
