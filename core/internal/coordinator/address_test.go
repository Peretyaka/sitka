package coordinator

import (
	"net/http"
	"testing"
)

func TestClientAddress(t *testing.T) {
	for _, c := range []struct {
		forwarded []string
		peer      string
		proxies   int
		want      string
	}{
		{nil, "192.0.2.1:5000", 0, "192.0.2.1"},
		{[]string{"198.51.100.9"}, "192.0.2.1:5000", 0, "192.0.2.1"}, // nobody vouches for the header
		{[]string{"203.0.113.7, 198.51.100.9"}, "172.18.0.2:5000", 1, "198.51.100.9"},
		{[]string{"203.0.113.7", "198.51.100.9"}, "172.18.0.2:5000", 2, "203.0.113.7"},
		{nil, "[2001:db8::1]:5000", 1, "2001:db8::1"}, // fewer hops than expected
		{[]string{"::ffff:198.51.100.9"}, "172.18.0.2:5000", 1, "198.51.100.9"},
		{[]string{"nonsense"}, "172.18.0.2:5000", 1, "172.18.0.2"},
	} {
		if got := clientAddress(http.Header{"X-Forwarded-For": c.forwarded}, c.peer, c.proxies); got != c.want {
			t.Errorf("%v from %s behind %d: %s, want %s", c.forwarded, c.peer, c.proxies, got, c.want)
		}
	}
}
