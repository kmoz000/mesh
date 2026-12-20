//go:build linux

package backhaul

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"wantasticmesh/internal/nl80211"
)

func stationReceiptFixture() StationTrialReceipt {
	return StationTrialReceipt{Boot: "boot", SSID: "test-multiple", Parent: TrialNetdev{Name: "mld0", Index: 13, MAC: "02:00:00:00:00:01"},
		Members:  []TrialMember{{TrialNetdev: TrialNetdev{"s5", 14, "02:00:00:00:00:02"}, PHY: 2, Frequency: 5745, BSSID: "02:00:00:00:00:12"}, {TrialNetdev: TrialNetdev{"s6", 15, "02:00:00:00:00:03"}, PHY: 4, Frequency: 5955, BSSID: "02:00:00:00:00:13"}},
		Fallback: TrialMember{TrialNetdev: TrialNetdev{"prod", 16, "02:00:00:00:00:04"}, PHY: 3, Frequency: 6595, BSSID: "02:00:00:00:00:14"}, FallbackSSID: "production-bh", FallbackSource: "10.98.98.2", FallbackPeer: "10.98.98.1", EndpointCIDR: "198.18.87.2/30"}
}
func TestStationTrialIsolation(t *testing.T) {
	r := stationReceiptFixture()
	if err := r.validate(); err != nil {
		t.Fatal(err)
	}
	change := []func(*StationTrialReceipt){
		func(r *StationTrialReceipt) { r.Members[1].PHY = r.Fallback.PHY },
		func(r *StationTrialReceipt) { r.Parent.Index = r.Fallback.Index },
		func(r *StationTrialReceipt) { r.SSID = "test\"\nupdate_config=1" },
		func(r *StationTrialReceipt) { r.EndpointCIDR = "10.98.98.2/30" },
		func(r *StationTrialReceipt) { r.Members[1].BSSID = r.Members[0].BSSID },
		func(r *StationTrialReceipt) { r.Members[1].Name = "../sta" },
	}
	for i, mutate := range change {
		r := stationReceiptFixture()
		mutate(&r)
		if r.validate() == nil {
			t.Fatalf("accepted invalid receipt %d", i)
		}
	}
	var radios []nl80211.Interface
	for _, m := range append([]TrialMember{r.Fallback}, r.Members...) {
		radios = append(radios, nl80211.Interface{Name: m.Name, Ifindex: m.Index, Wiphy: m.PHY, Type: nl80211.InterfaceTypeStation})
	}
	if err := r.checkRadios(radios); err != nil {
		t.Fatal(err)
	}
	for _, extra := range []nl80211.Interface{
		{Name: "foreign", Ifindex: 18, Wiphy: 2, Type: nl80211.InterfaceTypeStation},
		{Name: "stock", Ifindex: 18, Wiphy: 4, Type: nl80211.InterfaceTypeAP, FreqMHz: 6595, HaveFreq: true},
		{Name: "unknown_chan", Ifindex: 18, Wiphy: 4, Type: nl80211.InterfaceTypeAP},
	} {
		if err := r.checkRadios(append(radios, extra)); err == nil {
			t.Fatalf("accepted foreign radio use %+v", extra)
		}
	}
	radios[1].Ifindex += 19
	if r.checkRadios(radios) == nil {
		t.Fatal("accepted replaced member")
	}
}

func TestStationTrialRequiresTwoExactSecuredMembers(t *testing.T) {
	r := stationReceiptFixture()
	c, conf, err := r.configs("/tmp/private", strings.Repeat("5", 64))
	if err != nil {
		t.Fatal(err)
	}
	for i, v := range conf {
		if !strings.Contains(v, "bssid="+r.Members[i].BSSID) || !strings.Contains(v, "ieee80211w=2") || !strings.Contains(v, "allow_non_ml_assoc=0") || strings.Contains(v, r.Fallback.BSSID) {
			t.Fatal("wrong private association restrictions")
		}
	}
	pr := "wpa_state=COMPLETED\nbssid=02:00:00:00:00:12\nssid=test-multiple\naddress=02:00:00:00:00:02\nfreq=5745\nkey_mgmt=SAE\npairwise_cipher=CCMP"
	se := "wpa_state=ASSOCIATED\nbssid=02:00:00:00:00:13\naddress=02:00:00:00:00:03\nfreq=5955"
	if !r.secured(c, map[string]string{"s5": pr, "s6": se}) {
		t.Fatal("refused correct secured pair")
	}
	for _, pair := range [][2]string{{pr, ""}, {strings.Replace(pr, "SAE", "WPA-PSK", 1), se}, {pr, strings.Replace(se, "5955", "0", 1)}, {pr, strings.Replace(se, "00:13", "00:33", 1)}, {pr, strings.Replace(se, "00:03", "00:33", 1)}} {
		if r.secured(c, map[string]string{"s5": pair[0], "s6": pair[1]}) {
			t.Fatal("accepted incomplete or untrusted pair")
		}
	}
}

func TestPrivateSupplicantUsesUnlinkedInputsAndBoundedChild(t *testing.T) {
	r := stationReceiptFixture()
	dir := t.TempDir()
	c, configs, e := r.configs(dir, strings.Repeat("a", 64))
	if e != nil {
		t.Fatal(e)
	}
	program := filepath.Join(dir, "wpa")
	// A real child reads the inherited fd paths after its parent releases the
	// config files, signals readiness, then waits for the session deadline.
	script := "#!/bin/sh\nset -eu\n[ \"$1 $2 $3 $4 $5 $6\" = '-Dnl80211 -i s5 -c /proc/self/fd/3 -N' ]\n[ \"$7 $8 $9 ${10} ${11}\" = '-Dnl80211 -i s6 -c /proc/self/fd/4' ]\ngrep -q 'scan_freq=5745' \"$5\"\ngrep -q 'scan_freq=5955' \"${11}\"\ntouch \"$0.ready\"\nexec sleep 30\n"
	if e = os.WriteFile(program, []byte(script), 0700); e != nil {
		t.Fatal(e)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	cmd, e := startPrivateSupplicant(ctx, program, dir, c, configs)
	if e != nil {
		t.Fatal(e)
	}
	for start := time.Now(); ; {
		if _, e := os.Stat(program + ".ready"); e == nil {
			break
		}
		if time.Since(start) > time.Second {
			cancel()
			t.Fatalf("child could not read configs: %v", cmd.Wait())
		}
		time.Sleep(10 * time.Millisecond)
	}
	files, e := filepath.Glob(filepath.Join(dir, "net-*"))
	if e != nil || len(files) != 0 {
		t.Fatalf("named credentials remain: %v %v", files, e)
	}
	cancel()
	if e := cmd.Wait(); e == nil {
		t.Fatal("unexpected successful exit after cancel")
	}
}

func TestPrivateStationExpectedSurvivorLossReturn(t *testing.T) {
	r := stationReceiptFixture()
	cfg, _, err := r.configs("/tmp/private", strings.Repeat("c", 64))
	if err != nil {
		t.Fatal(err)
	}
	const primary = "wpa_state=COMPLETED\nbssid=02:00:00:00:00:12\nssid=test-multiple\naddress=02:00:00:00:00:02\nfreq=5745\nkey_mgmt=SAE\npairwise_cipher=CCMP"
	const second = "wpa_state=ASSOCIATED\nbssid=02:00:00:00:00:13\naddress=02:00:00:00:00:03\nfreq=5955"
	now := time.Now()
	s, err := newStationSurvivor(r, "s5")
	if err != nil {
		t.Fatal(err)
	}
	var events strings.Builder
	sample := func(a, b string, when time.Time) error {
		return s.observe(r, cfg, map[string]string{"s5": a, "s6": b}, when, &events)
	}
	for i, p := range [][2]string{{primary, second}, {primary, "wpa_state=DISCONNECTED"}, {primary, "wpa_state=DISCONNECTED"}, {primary, ""}, {primary, strings.Replace(second, "5955", "0", 1)}, {primary, second}} {
		if err := sample(p[0], p[1], now.Add(time.Duration(i)*time.Second)); err != nil {
			t.Fatal(err)
		}
	}
	e := events.String()
	for marker, count := range map[string]int{"mlo_observation=both_members_reported": 2, "partner_inactive": 1, "partner_status_unavailable": 1, "partner_zero_frequency": 1} {
		if strings.Count(e, marker) != count {
			t.Fatalf("expected %d %s in %s", count, marker, e)
		}
	}
	if err := s.finish(true); err != nil {
		t.Fatal(err)
	}
	if err := s.finish(false); err == nil {
		t.Fatal("partial state allowed without full baseline")
	}
	if _, err := newStationSurvivor(r, "prod"); err == nil {
		t.Fatal("accepted fallback as survivor")
	}
	plain, _ := newStationSurvivor(r, "")
	if plain.observe(r, cfg, map[string]string{"s5": primary}, now, io.Discard) == nil {
		t.Fatal("ordinary trial tolerated loss")
	}

	for _, v := range []string{strings.Replace(second, "00:13", "00:15", 1), strings.Replace(second, "5955", "6595", 1), second + "\nssid=foreign", second + "\nid=2"} {
		if err := sample(primary, v, now); err == nil {
			t.Fatal("accepted foreign partner")
		}
	}
	if err := sample(strings.Replace(primary, "SAE", "WPA-PSK", 1), "", now); err == nil {
		t.Fatal("accepted survivor security downgrade")
	}
	// Losing both status sockets, or seeing only an associated partner, must
	// not extend the previous authenticated sample beyond its grace period.
	for _, state := range []string{"", strings.Replace(primary, "COMPLETED", "ASSOCIATED", 1)} {
		s, _ = newStationSurvivor(r, "s5")
		if err := sample(state, "", now); err != nil {
			t.Fatal(err)
		}
		if err := s.finish(true); err == nil {
			t.Fatal("unconfirmed observation passed at deadline")
		}
		if err := sample(state, "", now.Add(survivorReadbackGrace)); err == nil {
			t.Fatal("missing survivor readback kept trial alive")
		}
	}
	s, _ = newStationSurvivor(r, "s5")
	if err := sample("", "", now); err != nil {
		t.Fatal(err)
	}
	if err := sample(primary, "", now.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	if err := s.finish(true); err != nil {
		t.Fatal("delayed survivor confirmation was ignored")
	}
}
