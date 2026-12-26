package client

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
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
		if body, _ := io.ReadAll(r.Body); !strings.Contains(string(body), `"name":"laptop"`) {
			t.Errorf("the device is not named: %s", body)
		}
		w.Write([]byte(`{"token":"t","user":{"email":"me@example.com"}}`))
	})
	a, err := Login(t.Context(), srv.Server, "me@example.com", "password", "laptop")
	if err != nil || a.Token != "t" || a.Email != "me@example.com" {
		t.Fatalf("got %+v, %v", a, err)
	}
}

func TestSignInWaitsForApproval(t *testing.T) {
	pollInterval = time.Millisecond
	polls := 0
	srv := serve(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/device" {
			w.Write([]byte(`{"url":"https://vpn.example/?code=A","code":"A","secret":"s","expires_in":600}`))
			return
		}
		switch polls++; polls {
		case 1:
			w.Write([]byte(`{"pending":true}`))
		case 2:
			w.WriteHeader(502) // a proxy restart must not end the sign-in
		case 3:
			w.Write([]byte(`{"token":"t","user":{"email":"me@example.com"}}`))
		default:
			w.WriteHeader(404)
			w.Write([]byte(`{"error":"the sign-in request has expired"}`))
		}
	})
	s, err := StartSignIn(t.Context(), srv.Server, "laptop")
	if err != nil || s.Code != "A" {
		t.Fatalf("got %+v, %v", s, err)
	}
	if a, err := s.Wait(t.Context()); err != nil || a.Token != "t" || a.Email != "me@example.com" || a.Server != srv.Server {
		t.Fatalf("got %+v, %v", a, err)
	}
	if _, err := s.Wait(t.Context()); !Denied(err) {
		t.Fatalf("expired sign-in: %v", err)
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
		if _, err := a.Networks(t.Context()); err == nil || Denied(err) != c.denied {
			t.Errorf("%d %s: %v", c.code, c.body, err)
		}
	}
	if Denied(errors.New("connection refused")) {
		t.Error("a connection problem counted as a denial")
	}
}
