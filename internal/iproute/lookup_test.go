package iproute

import "testing"

func TestSourceBoundQSDKLookup(t *testing.T) {
	const route = "10.98.98.1 from 10.98.98.2 dev wmbhsta0 uid 0"
	for _, c := range []struct {
		reply string
		ok    bool
	}{
		{route + "\n    cache", true},
		{route + "\n    cache expires 120sec mtu 1492", true},
		{route + " src 10.98.98.2", true},
		{"10.98.98.1 dev wmbhsta0 src 10.98.98.2", true},
		{route + " src 10.98.98.9", false},
		{route + " dev eth0", false},
		{route + " src", false},
		{route + "\n10.98.98.1 dev eth0", false},
		{"10.98.98.9 dev wmbhsta0 src 10.98.98.2", false},
	} {
		if got := MatchesLookup(c.reply, "wmbhsta0", "10.98.98.2", "10.98.98.1"); got != c.ok {
			t.Errorf("%q = %v, want %v", c.reply, got, c.ok)
		}
	}
}
