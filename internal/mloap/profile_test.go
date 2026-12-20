package mloap

import (
	"reflect"
	"strings"
	"testing"
)

func testProfile() Profile {
	return Profile{MLDAddress: [6]byte{2, 3, 7, 18, 221, 208}, Bridge: "br-lan", SSID: "wmesh-mlo",
		Links: []Link{
			{Interface: "wmml3", Radio: "wifi3", BSSID: [6]byte{2, 3, 7, 18, 67, 68}, ID: 3,
				Band: "6g", Channel: 1, Center: 15, WidthMHz: 160},
			{Interface: "wmml1", Radio: "wifi1", BSSID: [6]byte{10, 3, 7, 18, 65, 65}, ID: 1,
				Band: "5g", Channel: 149, Center: 155, WidthMHz: 80},
		}}
}

func TestRenderCrossbandMLOProfileStableAcrossLinkOrder(t *testing.T) {
	p := testProfile()
	sae := strings.Repeat("a", 64)
	got, err := p.Render(sae)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"wmml1", "wmml3"} {
		body := got[name]
		for _, want := range []string{
			"mld_link_ids=1 3\n", "mld_link_macs=0a:03:07:12:41:41 02:03:07:12:43:44\n",
			"mld_mac_addr=02:03:07:12:dd:d0\n", "ieee80211w=2\n",
			"wpa_key_mgmt=SAE\n", "wds_bridge=br-lan\n",
		} {
			if !strings.Contains(body, want) {
				t.Fatalf("%s missing %q", name, want)
			}
		}
	}
	if !strings.Contains(got["wmml1"], "ht_capab=[HT40+]\n") ||
		!strings.Contains(got["wmml1"], "op_class=128\n") ||
		!strings.Contains(got["wmml3"], "op_class=134\n") {
		t.Fatal("band-specific operating profile changed")
	}
	p.Links[0], p.Links[1] = p.Links[1], p.Links[0]
	reordered, err := p.Render(sae)
	if err != nil || !reflect.DeepEqual(got, reordered) {
		t.Fatalf("input order changed MLD configs: %v", err)
	}
}

func TestRejectConflictingOrUnsupportedMLOProfile(t *testing.T) {
	base := testProfile()
	for name, edit := range map[string]func(*Profile){
		"one link":        func(p *Profile) { p.Links = p.Links[:1] },
		"duplicate id":    func(p *Profile) { p.Links[1].ID = p.Links[0].ID },
		"same radio":      func(p *Profile) { p.Links[1].Radio = p.Links[0].Radio },
		"duplicate bssid": func(p *Profile) { p.Links[1].BSSID = p.Links[0].BSSID },
		"wrong 5g width":  func(p *Profile) { p.Links[1].WidthMHz = 160 },
		"wrong center":    func(p *Profile) { p.Links[0].Center = 31 },
		"ssid injection":  func(p *Profile) { p.SSID = "x\nieee80211w=0" },
		"multicast mld":   func(p *Profile) { p.MLDAddress[0] = 3 },
	} {
		t.Run(name, func(t *testing.T) {
			p := base
			p.Links = append([]Link(nil), base.Links...)
			edit(&p)
			if _, err := p.Render(strings.Repeat("a", 64)); err != ErrProfile {
				t.Fatalf("invalid profile accepted: %v", err)
			}
		})
	}
	if _, err := base.Render("not a secret"); err != ErrProfile {
		t.Fatalf("invalid SAE accepted: %v", err)
	}
}
