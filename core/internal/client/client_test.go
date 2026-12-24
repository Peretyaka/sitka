package client

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestStoreKeepsSeveralAccounts(t *testing.T) {
	s := Store{filepath.Join(t.TempDir(), "sitka", "accounts.json")}
	for _, a := range []Account{
		{"https://a.example", "me@example.com", "1"},
		{"https://b.example", "me@example.com", "2"},
		{"https://a.example", "work@example.com", "3"},
		{"https://a.example", "me@example.com", "4"},
	} {
		if err := s.Put(a); err != nil {
			t.Fatal(err)
		}
	}
	all, err := s.Load()
	if err != nil || len(all) != 3 || all[2].Token != "4" {
		t.Fatalf("got %+v, %v", all, err)
	}
	if fi, _ := os.Stat(s.Path); fi.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v", fi.Mode())
	}
}

func TestNormalizeServer(t *testing.T) {
	for in, want := range map[string]string{
		"VPN.example.com":        "https://vpn.example.com",
		"https://vpn.example/x":  "https://vpn.example",
		"http://127.0.0.1:8420":  "http://127.0.0.1:8420",
		"http://vpn.example.com": "",
	} {
		if got, err := NormalizeServer(in); got != want || (err != nil) != (want == "") {
			t.Errorf("%s: got %q, %v", in, got, err)
		}
	}
}

func TestLoginSendsJSON(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if ct := r.Header.Get("Content-Type"); ct != "application/json" {
			t.Errorf("Content-Type %q", ct)
		}
		w.Write([]byte(`{"token":"t","user":{"email":"me@example.com"}}`))
	}))
	defer srv.Close()
	a, err := Login(t.Context(), srv.URL, "me@example.com", "password")
	if err != nil || a.Token != "t" || a.Email != "me@example.com" {
		t.Fatalf("got %+v, %v", a, err)
	}
}

func TestRequestsWithoutInputHaveNoBody(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if b, _ := io.ReadAll(r.Body); len(b) != 0 {
			t.Errorf("unexpected body %q", b)
		}
		w.Write([]byte(`[{"id":"1","name":"office","cidr":"10.7.0.0/24","organization":"acme"}]`))
	}))
	defer srv.Close()
	n, err := Account{Server: srv.URL}.Networks(t.Context())
	if err != nil || len(n) != 1 || n[0].Organization != "acme" {
		t.Fatalf("got %+v, %v", n, err)
	}
}
