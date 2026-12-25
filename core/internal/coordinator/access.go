package coordinator

import (
	"errors"
	"net/http"

	"sitka/gen/sitka/v1/sitkav1connect"
)

// Protocols allows bidirectional streams without TLS behind a proxy.
func Protocols() *http.Protocols {
	p := new(http.Protocols)
	p.SetHTTP1(true)
	p.SetUnencryptedHTTP2(true)
	return p
}

type secretTransport struct{ secret string }

func (t secretTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+t.secret)
	res, err := http.DefaultTransport.RoundTrip(r)
	if err == nil && res.StatusCode == http.StatusUnauthorized && res.Header.Get("Sitka-Secret") == "rejected" {
		// Our own misconfiguration; it must not look like a refused client.
		res.Body.Close()
		return nil, errors.New("the api rejected INTERNAL_SECRET")
	}
	return res, err
}

// AccessClient talks to the internal api.
func AccessClient(url, secret string) sitkav1connect.AccessServiceClient {
	return sitkav1connect.NewAccessServiceClient(&http.Client{Transport: secretTransport{secret}}, url)
}
