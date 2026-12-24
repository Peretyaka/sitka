package client

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestNormalizeServer(t *testing.T) {
	for in, want := range map[string]string{
		"VPN.example.com":        "https://vpn.example.com",
		"https://vpn.example/x":  "https://vpn.example",
		"http://127.0.0.1:8420":  "http://127.0.0.1:8420",
		"http://vpn.example.com": "",
	} {
		if got, err := NormalizeServer(in, false); got != want || (err != nil) != (want == "") {
			t.Errorf("%s: got %q, %v", in, got, err)
		}
	}
}

func serve(t *testing.T, h http.HandlerFunc) Account {
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return Account{Server: srv.URL}
}

func TestLoginSendsJSON(t *testing.T) {
	srv := serve(t, func(w http.ResponseWriter, r *http.Request) {
		if ct := r.Header.Get("Content-Type"); ct != "application/json" {
			t.Errorf("Content-Type %q", ct)
		}
		w.Write([]byte(`{"token":"t","user":{"email":"me@example.com"}}`))
	})
	a, err := Login(t.Context(), srv.Server, "me@example.com", "password")
	if err != nil || a.Token != "t" || a.Email != "me@example.com" {
		t.Fatalf("got %+v, %v", a, err)
	}
}

func TestRequestsWithoutInputHaveNoBody(t *testing.T) {
	a := serve(t, func(w http.ResponseWriter, r *http.Request) {
		if b, _ := io.ReadAll(r.Body); len(b) != 0 {
			t.Errorf("unexpected body %q", b)
		}
		w.Write([]byte(`[{"id":"1","name":"office","cidr":"10.7.0.0/24","organization":"acme"}]`))
	})
	n, err := a.Networks(t.Context())
	if err != nil || len(n) != 1 || n[0].Organization != "acme" {
		t.Fatalf("got %+v, %v", n, err)
	}
}

func TestOnlyServerRefusalsAreDenials(t *testing.T) {
	for _, c := range []struct {
		code   int
		body   string
		denied bool
	}{
		{404, `{"error":"not found"}`, true},
		{401, `{"error":"not signed in"}`, true},
		{500, `{"error":"internal error"}`, false},
		{404, `<html>proxy</html>`, false},
	} {
		a := serve(t, func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(c.code)
			w.Write([]byte(c.body))
		})
		if _, err := a.Netmap(t.Context(), "x"); err == nil || Denied(err) != c.denied {
			t.Errorf("%d %s: %v", c.code, c.body, err)
		}
	}
	if Denied(errors.New("connection refused")) {
		t.Error("a connection problem counted as a denial")
	}
}
