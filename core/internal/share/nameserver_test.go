package share

import "testing"

func TestNameserver(t *testing.T) {
	a, err := nameserver()
	if err != nil {
		t.Skip(err) // a computer without a network
	}
	if !a.Addr().Is4() || a.Port() != 53 {
		t.Errorf("name server %s", a)
	}
}
