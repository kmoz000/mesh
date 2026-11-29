package steering

import (
	"encoding/binary"
	"encoding/hex"
	"strings"
	"testing"
	"time"
)

func TestConfiguredNeighborFromProtectedT2(t *testing.T) {
	const ssid = "same"
	dest := [6]byte{0x0a, 3, 0x7f, 0x12, 0x15, 0x15}
	const report = "0a037f121515af49000051020706030002000301ff"
	row := "0a:03:7f:12:15:15 ssid=73616d65 nr=" + report
	target, err := ConfiguredNeighbor(row, ssid, dest)
	if err != nil || target.BSSIDInfo != 0x49af || target.Preference != 255 || target.OperClass != 81 || target.Channel != 2 || target.PhyType != 7 {
		t.Fatalf("%+v %v", target, err)
	}
	req := Request{StaMAC: [6]byte{2, 0, 0, 0, 0, 5}, Targets: []Target{target}, Abridged: true, Preferred: true}
	if got := req.Command(); got != "BSS_TM_REQ 02:00:00:00:00:05 neighbor=0a:03:7f:12:15:15,0x49af,81,2,7,0301ff pref=1 abridged=1" {
		t.Fatal(got)
	}
	for _, invalid := range []string{row + "\n" + row, row + " nr=" + report, strings.Replace(row, "73616d65", "00", 1), strings.Replace(row, "af49", "a349", 1), strings.Replace(row, "af49", "ac49", 1), strings.Replace(row, "nr=0a", "nr=08", 1), row + "ff", row + "0301ff", strings.TrimSuffix(row, "ff") + "00"} {
		if _, err := ConfiguredNeighbor(invalid, ssid, dest); err == nil {
			t.Fatal("accepted", invalid)
		}
	}
}

type beaconFixture struct{ request, response, event string }

func (c *beaconFixture) Request(cmd string, _ time.Duration) (string, error) {
	c.request = cmd
	return c.response, nil
}
func (c *beaconFixture) WaitEvent(_ string, _ time.Duration) (string, error) { return c.event, nil }
func TestFreshBeaconReport(t *testing.T) {
	sta := [6]byte{2, 0, 0, 0, 2, 0}
	ap := Target{BSSID: [6]byte{2, 0, 0, 0, 1, 0}, OperClass: 81, Channel: 1, PhyType: 7}
	report := make([]byte, 26)
	report[0], report[1], report[13] = 81, 1, 151
	binary.LittleEndian.PutUint16(report[10:], 120)
	copy(report[15:21], ap.BSSID[:])
	const prefix = "<3>BEACON-RESP-RX 02:00:00:00:02:00 27 00 "
	ev := prefix + hex.EncodeToString(report)
	c := beaconFixture{response: "27\n", event: ev}
	got, err := MeasureClientRCPI(&c, sta, ap)
	if err != nil || got != 151 || c.request != "REQ_BEACON 02:00:00:00:02:00 51010000780000020000000100" {
		t.Fatalf("%d %s %v", got, c.request, err)
	}
	badRCPI := append([]byte(nil), report...)
	badRCPI[13] = 255
	for _, e := range []string{strings.Replace(ev, " 27 ", " 26 ", 1), strings.Replace(ev, " 00 ", " 04 ", 1), strings.Replace(ev, "02:00:00:00:02:00", "02:00:00:00:04:00", 1), prefix + "00", prefix + hex.EncodeToString(badRCPI), strings.Replace(ev, "5101", "5102", 1)} {
		c.event = e
		if _, err := MeasureClientRCPI(&c, sta, ap); err == nil {
			t.Fatal("accepted", e)
		}
	}
}
