package tdma

import (
	"errors"
	"math"
	"testing"
	"time"
)

func testSnapshot(t *testing.T) Snapshot {
	t.Helper()
	cfg, err := ParseConfig(rootConfig)
	if err != nil {
		t.Fatal(err)
	}
	stats, err := ParseStats(rootStats)
	if err != nil {
		t.Fatal(err)
	}
	return Snapshot{Radio: "wifi2", Config: cfg, Stats: stats}
}

func TestDiffStableStation(t *testing.T) {
	before := testSnapshot(t)
	after := before
	after.Stats.Stations = append([]Station(nil), before.Stats.Stations...)
	s := &after.Stats.Stations[0]
	s.TX.OutboundBytes += 125_000_000
	s.RX.OutboundBytes += 50_000_000
	s.TX.DroppedPackets += 2
	s.RX.DroppedPackets += 3
	s.AllocatedSlotMS += 1_000
	w, err := Diff(before, after, time.Second)
	if err != nil || len(w.Stations) != 1 {
		t.Fatalf("diff: %+v, %v", w, err)
	}
	d := w.Stations[0]
	if !d.BytesValid || !d.DropsValid || !d.QuotaValid || d.TXDriverBytes != 125_000_000 || d.RXDriverBytes != 50_000_000 ||
		d.TXDroppedPackets != 2 || d.RXDroppedPackets != 3 || d.AllocatedSlotMS != 1_000 || d.TXDriverMbps != 1000 || d.RXDriverMbps != 400 ||
		math.Abs(d.QuotaUsePct-19.073486328125) > 0.001 {
		t.Fatalf("unexpected delta: %+v", d)
	}
}

func TestDiffRejectsChurnResetAndConfigChange(t *testing.T) {
	before := testSnapshot(t)
	modify := func() Snapshot {
		s := before
		s.Stats.Stations = append([]Station(nil), before.Stats.Stations...)
		return s
	}
	changed := modify()
	changed.Stats.Stations[0].MAC = "00:03:7f:12:1b:1c"
	if _, err := Diff(before, changed, time.Second); !errors.Is(err, ErrStationChanged) {
		t.Fatalf("station change: %v", err)
	}
	activeChanged := modify()
	activeChanged.Stats.Stations[0].Active = false
	if _, err := Diff(before, activeChanged, time.Second); !errors.Is(err, ErrStationChanged) {
		t.Fatalf("association state change: %v", err)
	}
	reset := modify()
	reset.Stats.Stations[0].TX.OutboundBytes--
	if _, err := Diff(before, reset, time.Second); !errors.Is(err, ErrCounterReset) {
		t.Fatalf("counter reset: %v", err)
	}
	newConfig := modify()
	newConfig.Config.SlotMS++
	if _, err := Diff(before, newConfig, time.Second); err == nil {
		t.Fatal("changed config accepted")
	}
	if _, err := Diff(before, before, 0); err == nil {
		t.Fatal("zero duration accepted")
	}
}

func TestDiffUnavailableCountersRemainUnknown(t *testing.T) {
	before := testSnapshot(t)
	after := before
	after.Stats.Stations = append([]Station(nil), before.Stats.Stations...)
	after.Stats.Stations[0].TX.HaveOutboundBytes = false
	after.Stats.Stations[0].RX.HaveDroppedPackets = false
	w, err := Diff(before, after, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	d := w.Stations[0]
	if d.BytesValid || d.DropsValid || d.QuotaValid || d.TXDriverMbps != 0 || d.QuotaUsePct != 0 {
		t.Fatalf("missing counters misreported: %+v", d)
	}
}
