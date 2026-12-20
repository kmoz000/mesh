//go:build linux

package mloap

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPrivateBridgeTrialAndRollback(t *testing.T) {
	o, p := retainedLeaseFixture(t)
	p.Bridge = "trialbr"
	sys := o.SysRoot
	master := filepath.Join(sys, "wmmld0/master")
	if err := os.Remove(master); err != nil {
		t.Fatal(err)
	}
	base := filepath.Join(sys, p.Bridge)
	for _, dir := range []string{"bridge", "brif"} {
		if err := os.MkdirAll(filepath.Join(base, dir), 0755); err != nil {
			t.Fatal(err)
		}
	}
	writeFixture(t, filepath.Join(base, "ifindex"), "98")
	for _, name := range []string{"wifi2", "wmbh0"} {
		if err := os.MkdirAll(filepath.Join(sys, name), 0755); err != nil {
			t.Fatal(err)
		}
		fixtureLink(t, filepath.Join(sys, name, "phy80211"), filepath.Join(sys, "phy7"))
	}
	var addr = "98: trialbr    inet 198.18.87.1/30 scope global trialbr"
	var route4, route6 string
	var management = "192.168.24.249 dev eth0 src 192.168.24.250"
	f := FallbackProbe{Interface: "wmbh0", Radio: "wifi2", Bridge: "br-lan", SourceIP: "10.98.98.1", PeerIP: "10.98.98.2", SysRoot: sys, Command: func(n string, args ...string) ([]byte, error) {
		switch strings.Join(args, " ") {
		case "-o addr show dev trialbr":
			return []byte(addr), nil
		case "-4 route show table all dev trialbr":
			return []byte(route4), nil
		case "-6 route show table all dev trialbr":
			return []byte(route6), nil
		case "route get 192.168.24.249":
			return []byte(management), nil
		}
		return nil, errors.New("unexpected route read")
	}}
	b := PrivateBridge{BootID: readValue("/proc/sys/kernel/random/boot_id"), IfIndex: 98, MLDInterface: "wmmld0", EndpointCIDR: "198.18.87.1/30", ManagementPeer: "192.168.24.249", ManagementInterface: "eth0"}
	if err := b.Verify(p, f, true); err != nil {
		t.Fatal(err)
	}
	if err := b.Verify(p, f, false); err == nil {
		t.Fatal("accepted detached before BSS")
	}
	fixtureLink(t, master, base)
	fixtureLink(t, filepath.Join(base, "brif", "wmmld0"), filepath.Join(sys, "wmmld0"))
	if err := b.Verify(p, f, false); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name  string
		ptr   *string
		value string
	}{
		{"management_route", &management, "192.168.24.249 dev trialbr src 198.18.87.1"},
		{"v4_default", &route4, "default via 198.18.87.2 dev trialbr table 101"},
		{"v6_default", &route6, "default dev trialbr"},
		{"management_address", &addr, addr + "\n98: trialbr    inet 192.168.24.250/24 scope global trialbr"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			old := *tc.ptr
			*tc.ptr = tc.value
			defer func() { *tc.ptr = old }()
			if b.Verify(p, f, false) == nil {
				t.Fatal("accepted changed ownership")
			}
		})
	}
	foreign := filepath.Join(base, "brif", "eth0")
	fixtureLink(t, foreign, filepath.Join(sys, "eth0"))
	if b.Verify(p, f, false) == nil {
		t.Fatal("accepted foreign port")
	}
	if err := os.Remove(foreign); err != nil {
		t.Fatal(err)
	}
	fake := f
	fake.Radio = p.Links[0].Radio
	fake.Interface = p.Links[0].Interface
	if b.Verify(p, fake, false) == nil {
		t.Fatal("reused fallback physical radio")
	}

	o.PrivateBridgeIndex = 98
	o.Fallback = func() error { return b.Verify(p, f, false) }
	var r bridgeAttachReceipt
	raw, err := os.ReadFile(o.BridgeAttachReceiptPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &r); err != nil {
		t.Fatal(err)
	}
	r.Bridge = p.Bridge
	save := func() {
		raw, err := json.Marshal(r)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(o.BridgeAttachReceiptPath, raw, 0600); err != nil {
			t.Fatal(err)
		}
	}
	save()
	if AcquireRetainedBSSLease(o, p, "wmmld0") == nil {
		t.Fatal("accepted legacy guard for private bridge")
	}
	r.PrivateBridgeIndex = 98
	save()
	if err := AcquireRetainedBSSLease(o, p, "wmmld0"); err != nil {
		t.Fatal(err)
	}
	if err := o.VerifyOwned(p); err != nil {
		t.Fatal(err)
	}
	writeFixture(t, filepath.Join(base, "ifindex"), "99")
	if o.VerifyOwned(p) == nil || o.verifyInterfaces(p) == nil {
		t.Fatal("trusted replaced bridge")
	}
	if err := os.Remove(master); err != nil {
		t.Fatal(err)
	}
	if o.VerifyOwned(p) == nil {
		t.Fatal("authorized ADD after detached rollback")
	}
	if err := o.verifyInterfaces(p); err != nil {
		t.Fatalf("cannot clean exact now-detached BSS: %v", err)
	}
}
