//go:build linux

package rpsplan

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// These reduced snapshots preserve exact bracket counters from the bilateral
// T2 campaign (6094083, bench/A1 and B windows). Each pair proves only its
// full measured interval; it cannot establish two independent hot intervals.
func campaignSnapshot(t *testing.T, name string) Snapshot {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	uptime, err := strconv.ParseFloat(lines[0], 64)
	if err != nil {
		t.Fatal(err)
	}
	s := Snapshot{UptimeMS: uptime * 1000, Ifindex: 2, Online: []int{0, 1, 2, 3}, Queues: map[string]string{}, CPUs: map[int]CPUCounters{}}
	var stat, softnet, netrx []string
	section := ""
	for _, line := range lines[1:] {
		switch {
		case line == "softnet_cpu_order":
			section = "softnet"
		case strings.HasPrefix(line, "cpu"):
			stat = append(stat, line)
		case strings.Contains(line, "NET_RX:"):
			netrx = append(netrx, line)
			section = ""
		case strings.HasPrefix(line, "/sys/class/net/wmbh0/queues/"):
			var queue, mask string
			if _, err := fmt.Sscanf(line, "/sys/class/net/wmbh0/queues/%s mask=%s", &queue, &mask); err != nil {
				t.Fatal(err)
			}
			s.Queues[queue] = mask
		case strings.HasPrefix(line, "wmbh0 tx="):
			if _, err := fmt.Sscanf(line, "wmbh0 tx=%d rx=%d", &s.TXBytes, &s.RXBytes); err != nil {
				t.Fatal(err)
			}
		case section == "softnet":
			softnet = append(softnet, line)
		}
	}
	if err := parseCounters(&s, strings.Join(stat, "\n"), "CPU0 CPU1 CPU2 CPU3\n"+strings.Join(netrx, "\n"), strings.Join(softnet, "\n")); err != nil {
		t.Fatal(err)
	}
	return s
}

// Explicit synthetic counters exercise the two-interval decision. They are
// not presented as a replay of the two-point T2 campaign brackets.
func syntheticSample(step int) Snapshot {
	s := Snapshot{UptimeMS: float64(step * 3000), Ifindex: 2, Online: []int{0, 1, 2, 3},
		Queues:  map[string]string{"rx-0": "0", "rx-1": "0", "rx-2": "0", "rx-3": "0"},
		RXBytes: uint64(step) * 300000000, TXBytes: uint64(step) * 10000000, CPUs: map[int]CPUCounters{}}
	stat := map[int][]uint64{
		0: {40, 0, 0, 240, 0, 0, 20, 0}, 1: {20, 0, 0, 270, 0, 0, 10, 0},
		2: {5, 0, 0, 10, 0, 0, 285, 0}, 3: {25, 0, 0, 260, 0, 0, 15, 0},
	}
	for id, delta := range stat {
		c := CPUCounters{Stat: make([]uint64, 8), NetRX: uint64(step) * 1000, Processed: uint64(step) * 100}
		if id == 2 {
			c.Processed = uint64(step) * 100000
		}
		for i, v := range delta {
			c.Stat[i] = uint64(step) * v
		}
		s.CPUs[id] = c
	}
	return s
}

func TestRecordedT2CPUWindows(t *testing.T) {
	for _, phase := range []string{"A1-down", "A2-down"} {
		a, b := campaignSnapshot(t, phase+".before"), campaignSnapshot(t, phase+".after")
		d, spare, reason := assessInterval(a, b)
		if reason != "" || d.HotCPU != 2 || len(spare) != 3 || !spare[0] || !spare[1] || !spare[3] {
			t.Fatalf("%s hot/spare mismatch: hot=%d spare=%v reason=%s", phase, d.HotCPU, spare, reason)
		}
	}
	a, b := campaignSnapshot(t, "A1-up.before"), campaignSnapshot(t, "A1-up.after")
	if _, _, reason := assessInterval(a, b); reason != "idle_or_not_receive_dominant" {
		t.Fatalf("TX-dominant load proposed RX steering: %s", reason)
	}
}

func TestPlanUsesOnlyZeroMasksAndSustainedHotspot(t *testing.T) {
	a, m, b := syntheticSample(0), syntheticSample(1), syntheticSample(2)
	plan := Evaluate("wmbh0", []Snapshot{a, m, b})
	if plan.Status != "candidate" || plan.CandidateMask != "b" || plan.HotCPU == nil || *plan.HotCPU != 2 || len(plan.QueuePaths) != 4 || !plan.ReadOnly || !plan.RequiresLoadedLatencyCheck {
		t.Fatalf("unexpected plan: %+v", plan)
	}
	for _, row := range []*Snapshot{&a, &m, &b} {
		row.Queues = map[string]string{"rx-0": "0"}
	}
	oneQueue := Evaluate("wlan0", []Snapshot{a, m, b})
	if oneQueue.Status != "candidate" || oneQueue.CandidateMask != "b" || len(oneQueue.QueuePaths) != 1 {
		t.Fatalf("single RX queue cannot fan to spare CPUs: %+v", oneQueue)
	}
	a, m, b = syntheticSample(0), syntheticSample(1), syntheticSample(2)
	bad := syntheticSample(1)
	bad.Queues["rx-0"] = "1"
	if got := Evaluate("wmbh0", []Snapshot{a, bad, b}); got.Status != "hold" || got.Reason != "operator_owned_rps_mask" {
		t.Fatalf("operator mask overwritten: %+v", got)
	}
	changed := syntheticSample(1)
	changed.Ifindex++
	if got := Evaluate("wmbh0", []Snapshot{a, changed, b}); got.Status != "hold" {
		t.Fatalf("VIF replacement proposed: %+v", got)
	}
	ba, bb := campaignSnapshot(t, "B-down.before"), campaignSnapshot(t, "B-down.after")
	if got := Evaluate("wmbh0", []Snapshot{ba, ba, bb}); got.Status != "hold" || got.Reason != "operator_owned_rps_mask" {
		t.Fatalf("recorded treatment proposed over current mask: %+v", got)
	}
}

func TestCPUListAndMask(t *testing.T) {
	ids, err := parseCPUList("0-2,5,7-8")
	if err != nil || !slices.Equal(ids, []int{0, 1, 2, 5, 7, 8}) {
		t.Fatalf("ids=%v err=%v", ids, err)
	}
	if cpuMask([]int{0, 1, 3}) != "b" || cpuMask([]int{0, 33}) != "2,00000001" {
		t.Fatal("invalid cpumask")
	}
	for _, mask := range []string{"", "nope"} {
		if _, ok := zeroMask(mask); ok {
			t.Fatal("accepted malformed mask")
		}
	}
}

func TestSparseOnlineSoftnetMapping(t *testing.T) {
	stat := "cpu0 1 0 0 1 0 0 0 0\ncpu2 1 0 0 1 0 0 0 0\ncpu4 1 0 0 1 0 0 0 0"
	softirq := "CPU0 CPU2 CPU4\nNET_RX: 10 20 30"
	modern := "0000000a 00000000 00000000 0 0 0 0 0 0 0 0 0 00000004\n" +
		"00000014 00000000 00000000 0 0 0 0 0 0 0 0 0 00000000\n" +
		"0000001e 00000000 00000000 0 0 0 0 0 0 0 0 0 00000002"
	s := Snapshot{Online: []int{0, 2, 4}, CPUs: map[int]CPUCounters{}}
	if err := parseCounters(&s, stat, softirq, modern); err != nil {
		t.Fatal(err)
	}
	if s.CPUs[0].Processed != 20 || s.CPUs[2].Processed != 30 || s.CPUs[4].Processed != 10 {
		t.Fatalf("modern CPU IDs ignored: %+v", s.CPUs)
	}
	legacy := "0000000a 00000000 00000000\n00000014 00000000 00000000\n0000001e 00000000 00000000"
	s = Snapshot{Online: []int{0, 2, 4}, CPUs: map[int]CPUCounters{}}
	if err := parseCounters(&s, stat, softirq, legacy); err != nil || s.CPUs[4].Processed != 30 {
		t.Fatalf("legacy online order: %v %+v", err, s.CPUs)
	}
	for _, bad := range []string{modern[:strings.LastIndex(modern, "\n")], legacy[:strings.LastIndex(legacy, "\n")]} {
		s = Snapshot{Online: []int{0, 2, 4}, CPUs: map[int]CPUCounters{}}
		if err := parseCounters(&s, stat, softirq, bad); err == nil {
			t.Fatal("accepted missing softnet CPU")
		}
	}
	s = Snapshot{Online: []int{0, 2, 4}, CPUs: map[int]CPUCounters{}}
	if err := parseCounters(&s, stat, "CPU0 CPU2\nNET_RX: 10 20", legacy); err == nil {
		t.Fatal("accepted missing NET_RX CPU")
	}
}
