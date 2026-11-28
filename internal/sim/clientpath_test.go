package sim

import (
	"reflect"
	"testing"
)

func TestClientPathOneAndTwoHopLatency(t *testing.T) {
	c := DefaultClientPathConfig()
	c.JitterUS = 0
	c.RoamPauseUS = 0
	r, err := RunClientPath(c)
	if err != nil {
		t.Fatal(err)
	}
	if !r.Synthetic || r.OneHop.Delivered != 100 || r.TwoHop.Delivered != 100 || r.Total.Dropped != 0 {
		t.Fatalf("unexpected path delivery: one=%+v two=%+v total=%+v", r.OneHop, r.TwoHop, r.Total)
	}
	// One 1500-byte packet takes 12 us of service at 1000 Mbit/s,
	// followed by the synthetic 1000 us per-hop delay.
	if r.OneHop.P50US != 1012 || r.OneHop.P95US != 1012 || r.TwoHop.P50US != 2024 || r.TwoHop.P95US != 2024 {
		t.Fatalf("per-hop latency was not additive: one=%+v two=%+v", r.OneHop, r.TwoHop)
	}
}

func TestClientPathRoamingPauseAndFiniteBuffer(t *testing.T) {
	c := DefaultClientPathConfig()
	c.JitterUS = 0
	r, err := RunClientPath(c)
	if err != nil {
		t.Fatal(err)
	}
	if r.Handoff.Generated != 8 || r.Handoff.Delivered != 8 || r.Total.Dropped != 0 {
		t.Fatalf("unexpected buffered handoff: %+v", r.Handoff)
	}
	if r.Handoff.MaxUS <= 80_000 || r.Handoff.P95US <= r.TwoHop.P95US {
		t.Fatalf("roam pause missing from packet latency: handoff=%+v post=%+v", r.Handoff, r.TwoHop)
	}
	c.RoamBufferPackets = 2
	r, err = RunClientPath(c)
	if err != nil {
		t.Fatal(err)
	}
	if r.Handoff.Generated != 8 || r.Handoff.Delivered != 2 || r.Handoff.Dropped != 6 || r.Total.Dropped != 6 {
		t.Fatalf("finite roaming buffer did not drop overflow: %+v", r.Handoff)
	}
	for _, p := range r.Packets {
		if p.DropReason == "roam_buffer_full" && p.Phase != "handoff" {
			t.Fatalf("roaming drop outside pause: %+v", p)
		}
	}
}

func TestClientPathQueueCongestionAndSeedReproducibility(t *testing.T) {
	c := DefaultClientPathConfig()
	c.TrafficDurationUS = 200_000
	c.PacketIntervalUS = 1_000
	c.HandoffAtUS = 100_000
	c.RoamPauseUS = 10_000
	c.CapacityMbps = 1
	c.QueuePackets = 2
	c.JitterUS = 100
	a, err := RunClientPath(c)
	if err != nil {
		t.Fatal(err)
	}
	b, err := RunClientPath(c)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(a, b) {
		t.Fatal("same seed and schedule produced different traces")
	}
	if a.Total.Dropped == 0 || a.Total.Delivered == 0 || a.Total.Generated != 200 {
		t.Fatalf("finite hop queues did not model congestion: %+v", a.Total)
	}
	if a.OneHop.P95US <= a.OneHop.MinUS {
		t.Fatalf("queue did not increase one-hop tail latency: %+v", a.OneHop)
	}
	c.Seed++
	different, err := RunClientPath(c)
	if err != nil {
		t.Fatal(err)
	}
	if reflect.DeepEqual(a.Packets, different.Packets) {
		t.Fatal("different jitter seed produced an identical packet trace")
	}
}

func TestClientPathRejectsInvalidInputs(t *testing.T) {
	base := DefaultClientPathConfig()
	for _, edit := range []func(*ClientPathConfig){
		func(c *ClientPathConfig) { c.PacketIntervalUS = 0 },
		func(c *ClientPathConfig) { c.HandoffAtUS = c.TrafficDurationUS },
		func(c *ClientPathConfig) { c.RoamPauseUS = c.TrafficDurationUS },
		func(c *ClientPathConfig) { c.JitterUS = c.PerHopDelayUS + 1 },
		func(c *ClientPathConfig) { c.QueuePackets = 0 },
		func(c *ClientPathConfig) { c.RoamBufferPackets = -1 },
		func(c *ClientPathConfig) { c.CapacityMbps = 0 },
		func(c *ClientPathConfig) { c.TrafficDurationUS = 1_000_000_000_000 },
	} {
		c := base
		edit(&c)
		if _, err := RunClientPath(c); err == nil {
			t.Fatalf("accepted invalid configuration: %+v", c)
		}
	}
}
