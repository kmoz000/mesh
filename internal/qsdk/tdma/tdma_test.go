package tdma

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const rootConfig = `tdma switch[0/1]: 1
group policy[0-1]: 0
limit speed[1~10240]: 5000 Mbps
time slot[1~64]: 10 ms
guard[0~10]: 0 ms
time slot cnt[1~1000]: 10
`

const rootStats = `vap count: 2
round ms: 10
group id map: 0x1
--------------group 0----------------
diaglogue token: 53094
limit_mbps: 5000 Mbps
slot ms: 10
guard ms: 0
slot cnt: 10

STA[00:03:7f:12:1b:1b] BSSID[02:03:7f:12:dd:df]:
active: 1
allocated slot time: 14293500 ms
quota bytes: 6553600
limit_mbps: 5000 Mbps
tx queue:
	queue bytes: 0
	inbound pkts: 566370
	inbound bytes: 561342913
	outbound pkts: 566370
	outbound bytes: 561342913
	drop pkts: 0
	drop bytes: 0
rx queue:
	queue bytes: 0
	inbound pkts: 533863
	inbound bytes: 578569298
	outbound pkts: 533863
	outbound bytes: 578569298
	drop pkts: 0
	drop bytes: 0
`

func TestParseConfig(t *testing.T) {
	c, err := ParseConfig(rootConfig)
	if err != nil {
		t.Fatal(err)
	}
	if !c.Enabled || c.GroupPolicy != 0 || c.LimitMbps != 5000 || c.SlotMS != 10 || c.GuardMS != 0 || c.SlotCount != 10 {
		t.Fatalf("unexpected config: %+v", c)
	}
	for _, test := range []struct{ name, text string }{
		{"missing", strings.Replace(rootConfig, "time slot cnt[1~1000]: 10\n", "", 1)},
		{"bad unit", strings.Replace(rootConfig, "5000 Mbps", "5000 ms", 1)},
		{"out of range", strings.Replace(rootConfig, "10 ms", "65 ms", 1)},
		{"duplicate", rootConfig + "tdma switch[0/1]: 0\n"},
	} {
		t.Run(test.name, func(t *testing.T) {
			if _, err := ParseConfig(test.text); err == nil {
				t.Fatal("expected error")
			}
		})
	}
}

func TestParseStats(t *testing.T) {
	s, err := ParseStats(rootStats)
	if err != nil {
		t.Fatal(err)
	}
	if s.VAPCount != 2 || s.RoundMS != 10 || s.GroupIDMap != 1 || len(s.Stations) != 1 {
		t.Fatalf("unexpected summary: %+v", s)
	}
	st := s.Stations[0]
	if st.MAC != "00:03:7f:12:1b:1b" || st.BSSID != "02:03:7f:12:dd:df" || st.GroupID != 0 || !st.Active || st.AllocatedSlotMS != 14293500 || st.QuotaBytes != 6553600 || st.LimitMbps != 5000 {
		t.Fatalf("unexpected station: %+v", st)
	}
	if st.TX.InboundPackets != 566370 || st.RX.InboundPackets != 533863 || st.TX.DroppedPackets != 0 || st.RX.DroppedBytes != 0 ||
		!st.HaveTXQueue || !st.HaveRXQueue || !st.TX.HaveDroppedPackets || !st.TX.HaveDroppedBytes || !st.RX.HaveDroppedPackets || !st.RX.HaveDroppedBytes {
		t.Fatalf("unexpected queue counters: %+v", st)
	}
	noStations, err := ParseStats("vap count: 0\nround ms: 0\ngroup id map: 0x0\n")
	if err != nil || len(noStations.Stations) != 0 || noStations.VAPCount != 0 {
		t.Fatalf("empty AP snapshot: %+v, %v", noStations, err)
	}
	if _, err := ParseStats(strings.Replace(rootStats, "drop pkts: 0", "drop pkts: -1", 1)); err == nil {
		t.Fatal("negative counter accepted")
	}
	if _, err := ParseStats(strings.Replace(rootStats, "STA[00:03:7f:12:1b:1b]", "STA[invalid]", 1)); err == nil {
		t.Fatal("invalid station header accepted")
	}
	withoutDrops, err := ParseStats(strings.Replace(rootStats, "\tdrop pkts: 0\n\tdrop bytes: 0\n", "", 1))
	if err != nil || withoutDrops.Stations[0].TX.HaveDroppedPackets || withoutDrops.Stations[0].TX.HaveDroppedBytes {
		t.Fatalf("missing drop fields treated as zero observations: %+v, %v", withoutDrops, err)
	}
	if _, err := ParseStats("vap count: 0\nround ms: 0\n"); err == nil {
		t.Fatal("missing group id map accepted")
	}
}

func TestReadRadio(t *testing.T) {
	root := t.TempDir()
	base := filepath.Join(root, "wifi2")
	if err := os.Mkdir(base, 0700); err != nil {
		t.Fatal(err)
	}
	for name, content := range map[string]string{"cfg": rootConfig, "stats": rootStats} {
		if err := os.WriteFile(filepath.Join(base, name), []byte(content), 0400); err != nil {
			t.Fatal(err)
		}
	}
	s, err := ReadRadio(root, "wifi2")
	if err != nil || s.Radio != "wifi2" || !s.Config.Enabled || len(s.Stats.Stations) != 1 {
		t.Fatalf("read snapshot: %+v, %v", s, err)
	}
	if _, err := ReadRadio(root, "../wifi2"); err == nil {
		t.Fatal("path traversal accepted")
	}
	if _, err := ReadRadio(root, "wifi3"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing radio: %v", err)
	}
	if err := os.Chmod(filepath.Join(base, "stats"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(base, "stats"), []byte(strings.Repeat("x", 1<<20+1)), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadRadio(root, "wifi2"); err == nil {
		t.Fatal("oversize stats accepted")
	}
}
