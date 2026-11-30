package pathtelemetry

import (
	"bytes"
	"net/netip"
	"testing"
)

func TestServicePathTLVMalformedAndUnambiguous(t *testing.T) {
	p := ServicePath{Plan: [16]byte{1}, Source: netip.MustParseAddr("198.18.80.2"), Endpoint: netip.MustParseAddrPort("198.18.88.1:8080"), Interface: "sta-service", MAC: [6]byte{2, 1, 2, 3, 4, 5}, IfIndex: 17, Generation: 1, AgeMS: 997}
	raw, err := Append(nil, Extras{ServicePath: p})
	if err != nil {
		t.Fatal(err)
	}
	var result Extras
	if err := Parse(raw, &result); err != nil || result.ServicePath != p {
		t.Fatal(result, err)
	}
	for _, bad := range [][]byte{append(bytes.Clone(raw), raw...), raw[:len(raw)-1]} {
		if Parse(bad, &result) == nil {
			t.Fatal("malformed accepted")
		}
	}
	old := bytes.Clone(raw)
	old[0] = 0x32
	if err := Parse(old, &result); err != nil || result.ServicePath.Generation != 0 {
		t.Fatal("unknown optional compatibility")
	}
	for _, mutate := range []func(*ServicePath){func(s *ServicePath) { s.AgeMS = 1000 }, func(s *ServicePath) { s.MAC[0] = 1 }, func(s *ServicePath) { s.Interface = "../bad" }, func(s *ServicePath) { s.Endpoint = netip.MustParseAddrPort("[::1]:443") }} {
		q := p
		mutate(&q)
		if _, err := Append(nil, Extras{ServicePath: q}); err == nil {
			t.Fatal("bad proof", q)
		}
	}
}
