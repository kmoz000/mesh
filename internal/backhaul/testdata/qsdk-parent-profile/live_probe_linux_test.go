//go:build linux

package backhaul

import (
	"os"
	"strings"
	"testing"
	"time"

	"wantasticmesh/internal/hostapd"
)

func TestT2CurrentProfileReadOnly(t *testing.T) {
	iface := os.Getenv("CAMESHD_PROBE_IFACE")
	if iface != "wmbhsta0" { t.Fatal("expected existing T2 station") }
	c, err := hostapd.Open(defaultGlobalCtrl)
	if err != nil { t.Fatal(err) }
	defer c.Close()
	prefix := "IFNAME=" + iface + " "
	status, err := c.Request(prefix+"STATUS", 2*time.Second)
	if err != nil || !statusComplete(status) { t.Fatal("incomplete association", err) }
	id := statusField(status, "id")
	if id == "" || netIDFromReply(id) != id { t.Fatal("invalid network ID") }
	mac, ok := parseMAC(statusField(status,"bssid"))
	if !ok { t.Fatal("invalid BSSID") }
	lock, err := c.Request(prefix+"GET_NETWORK "+id+" bssid",2*time.Second)
	if err != nil || strings.TrimSpace(lock)!="FAIL" { t.Fatal("station has a different lock representation") }
	profile, err := readParentProfile(c.Request, prefix, id)
	if err != nil || profile.BSSID!="any" || !profile.matchesAssociation(ParentAssociation{SSID:statusField(status,"ssid"),BSSID:mac}) { t.Fatal("station profile mismatch",err) }
	status2, err := c.Request(prefix+"STATUS",2*time.Second)
	if err != nil || !statusComplete(status2) || statusField(status2,"id")!=id || statusField(status2,"bssid")!=statusField(status,"bssid") { t.Fatal("association changed") }
	t.Logf("profile_id=%s current_ap=%s akm=%s pmf=%s bssid_policy=%s direct_bssid_query=FAIL",id,formatCandidateMAC(mac),profile.KeyMgmt,profile.PMF,profile.BSSID)
}
