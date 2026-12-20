//go:build linux

package routefailover

import (
	"os"
	"path/filepath"
	"testing"
)

func TestRepairRadioAffiliation(t *testing.T) {
	for _, tc := range []struct {
		name, primary, standby string
		membership             map[string]string
		allow                  bool
	}{
		{"T2 standby on affiliate", "mld-phy0", "phy3", map[string]string{"wifi2": "mld-phy0"}, false},
		{"T2 standalone 2G", "mld-phy0", "phy0", map[string]string{"wifi1": "mld-phy0", "wifi2": "mld-phy0", "wifi0": ""}, true},
		{"missing standby radio membership", "mld-phy0", "phy0", map[string]string{"wifi1": "mld-phy0"}, false},
		{"missing primary group membership", "mld-phy0", "phy0", map[string]string{"wifi0": ""}, false},
		{"uncertain standby group", "mld-phy0", "phy0", map[string]string{"wifi1": "mld-phy0", "wifi0": "mld-phy9"}, false},
		{"conflicting aliases", "mld-phy0", "phy0", map[string]string{"wifi1": "mld-phy0", "wifi0": "", "alias0": "mld-phy1"}, false},
		{"other MLD group", "mld-phy0", "phy0", map[string]string{"wifi1": "mld-phy0", "wifi0": "mld-phy1"}, true},
		{"same ordinary phy", "phy0", "phy0", nil, false},
		{"distinct hwsim hardware", "phy2", "phy0", nil, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			class := t.TempDir()
			write := func(path, data string) {
				t.Helper()
				if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(data), 0644); err != nil {
					t.Fatal(err)
				}
			}
			for phy, idx := range map[string]string{"phy0": "0", "mld-phy0": "1", "phy2": "2", "phy3": "3", "mld-phy1": "4"} {
				base := filepath.Join(class, "ieee80211", phy)
				write(filepath.Join(base, "name"), phy+"\n")
				write(filepath.Join(base, "index"), idx+"\n")
				if phy[:3] == "phy" {
					if err := os.Mkdir(filepath.Join(base, "device"), 0755); err != nil {
						t.Fatal(err)
					}
				}
			}
			for iface, phy := range map[string]string{"mlo": tc.primary, "sta": tc.standby, "wifi0": "phy0", "alias0": "phy0", "wifi1": "phy2", "wifi2": "phy3"} {
				base := filepath.Join(class, "net", iface)
				if err := os.MkdirAll(base, 0755); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(filepath.Join(class, "ieee80211", phy), filepath.Join(base, "phy80211")); err != nil {
					t.Fatal(err)
				}
				if group, present := tc.membership[iface]; present {
					write(filepath.Join(base, "mldphy_name"), group)
				}
			}
			if err := verifyRepairRadiosAt(class, "mlo", "sta"); (err == nil) != tc.allow {
				t.Errorf("allow = %t, got %v", tc.allow, err)
			}
		})
	}
}
