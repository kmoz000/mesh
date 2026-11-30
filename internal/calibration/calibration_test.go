package calibration

import (
	"bytes"
	"encoding/json"
	"os"
	"strings"
	"testing"
)

func fixture(t *testing.T, name string) Campaign {
	t.Helper()
	b, err := os.ReadFile("testdata/" + name + ".json")
	if err != nil {
		t.Fatal(err)
	}
	var c Campaign
	if err = json.Unmarshal(b, &c); err != nil {
		t.Fatal(err)
	}
	return c
}
func evaluate(t *testing.T, c Campaign) map[string]Result {
	t.Helper()
	out, err := Evaluate(c)
	if err != nil {
		t.Fatal(err)
	}
	return out
}
func TestPairedPhysicalBackhaul(t *testing.T) {
	result := evaluate(t, fixture(t, "t2-backhaul"))
	for _, direction := range []string{"up", "down"} {
		r := result[direction]
		if r.Decision != "repeatable_receiver_gain" || *r.Selected.OfferedBPS != 2040000000 || r.Ceiling != "unknown" ||
			r.Fastest.Runs != 2 || r.Fastest.Pass != 2 || r.Fastest.MinGoodput < 2e9 {
			t.Fatalf("%s: %+v", direction, r)
		}
	}
	if p := result["up"].Next; p.Action != "repeat" || p.OfferedBPS != 2120000000 {
		t.Fatal(p)
	}
	if p := result["down"].Next; p.Action != "measure" || p.OfferedBPS != 2080000000 {
		t.Fatal(p)
	}
}
func TestTwoStreamNoisyRepeat(t *testing.T) {
	r := evaluate(t, fixture(t, "t2-sweep"))
	if r["up"].Fastest != nil || r["up"].Decision != "retain_baseline" || r["up"].Next.Action != "repeat" ||
		r["up"].Next.OfferedBPS != 1532800000 {
		t.Fatal(r["up"])
	}
	if p := r["down"].Fastest; p == nil || *p.OfferedBPS != 1499200000 || *p.WorstP95 != 8.196 {
		t.Fatal(p)
	}
}
func TestBaselineAndServiceGates(t *testing.T) {
	for _, tc := range []struct {
		name     string
		edit     func(*Campaign, []Window)
		decision string
	}{
		{"one baseline window", func(c *Campaign, rs []Window) {
			d := c.Directions["up"]
			d.Runs = rs[:len(rs)-1]
			c.Directions["up"] = d
		}, "retain_baseline"},
		{"overlapping baseline", func(_ *Campaign, rs []Window) { n := uint64(2100000000); rs[0].Receiver = &n }, "retain_baseline"},
		{"repeat loses probe", func(_ *Campaign, rs []Window) { n := 59; rs[4].Received = &n }, "retain_baseline"},
		{"insufficient repeat", func(_ *Campaign, rs []Window) { n := 59; rs[4].Sent = n; rs[4].Received = &n }, "retain_baseline"},
		{"missing repeat latency", func(_ *Campaign, rs []Window) { rs[4].P95 = nil }, "retain_baseline"},
		{"minimum absolute service", func(c *Campaign, _ []Window) { c.Limits.Floor = 2e9 }, "restore_service_budget"},
		{"demand 50 percent gain", func(c *Campaign, _ []Window) { c.Limits.Gain = 50 }, "retain_baseline"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := fixture(t, "t2-backhaul")
			tc.edit(&c, c.Directions["up"].Runs)
			if got := evaluate(t, c)["up"].Decision; got != tc.decision {
				t.Fatalf("got %s, want %s", got, tc.decision)
			}
		})
	}
}
func TestSearchBudgetAndResolution(t *testing.T) {
	c := fixture(t, "t2-backhaul")
	c.Search.Resolution = 80e6
	if p := evaluate(t, c)["down"].Next; p.Reason != "bracket_within_resolution" {
		t.Fatal(p)
	}
	c.Search.MaxRuns = 6
	if p := evaluate(t, c)["up"].Next; p.Reason != "run_budget_exhausted" {
		t.Fatal(p)
	}
	c = fixture(t, "t2-backhaul")
	d := c.Directions["up"]
	d.Runs = d.Runs[:2]
	c.Directions["up"] = d
	p := evaluate(t, c)["up"].Next
	if p.Action != "measure" || p.Reason != "seed_from_unpaced_receiver_rate" || p.OfferedBPS != *d.Runs[1].Receiver {
		t.Fatal(p)
	}
}
func TestCampaignIntegrity(t *testing.T) {
	for _, edit := range []func([]Window){
		func(w []Window) { w[1].Condition = "another route" },
		func(w []Window) { w[1].ID = w[0].ID },
		func(w []Window) { w[0].Unpaced = false },
		func(w []Window) { w[1].Received = nil },
		func(w []Window) { *w[1].Received = w[1].Sent + 1 },
	} {
		c := fixture(t, "t2-backhaul")
		edit(c.Directions["down"].Runs)
		if _, err := Evaluate(c); err == nil {
			t.Fatal("accepted invalid window")
		}
	}
	var out bytes.Buffer
	if err := Run(strings.NewReader(`{"legacy_rate":123}`), &out); err == nil || out.Len() != 0 {
		t.Fatal("accepted unknown fields")
	}
}

func TestFieldTCPQualityBudget(t *testing.T) {
	c := fixture(t, "t2-backhaul")
	limit := 100.0
	c.Limits.RetransPerGiB = &limit
	out := evaluate(t, c)
	for _, name := range []string{"up", "down"} {
		r := out[name]
		if r.Decision != "retain_baseline" || !r.Selected.Unpaced {
			t.Fatal(r)
		}
		var measured *Measured
		for _, p := range r.Points {
			if p.OfferedBPS != nil && *p.OfferedBPS == 2040000000 {
				measured = p
			}
		}
		if measured == nil || measured.Qualified || measured.Pass != 1 || measured.Fail != 1 || len(measured.TCP) != 2 {
			t.Fatal(measured)
		}
		first, repeat := measured.TCP[0], measured.TCP[1]
		if *first.Retransmits != 0 || *first.PerGiB != 0 || *repeat.PerGiB <= limit {
			t.Fatal(measured.TCP)
		}
		want := uint64(288)
		if name == "down" {
			want = 284
		}
		if *repeat.Retransmits != want {
			t.Fatal(repeat)
		}
	}
	// A missing sender count must not be interpreted as a measured zero.
	limit = 200
	rs := c.Directions["up"].Runs
	rs[4].Retransmits = nil
	if r := evaluate(t, c)["up"]; r.Decision != "retain_baseline" {
		t.Fatal(r)
	}
	zero := uint64(0)
	rs[4].Retransmits = &zero
	rs[4].ReceiverBytes = nil
	if r := evaluate(t, c)["up"]; r.Decision != "retain_baseline" {
		t.Fatal(r)
	}
	c.Limits.RetransPerGiB = nil
	if r := evaluate(t, c)["up"]; r.Decision != "repeatable_receiver_gain" {
		t.Fatal(r)
	}
}

func TestDirectionalPhysicalFollowup(t *testing.T) {
	c := fixture(t, "t2-directional")
	r := evaluate(t, c)
	if up, down := r["up"], r["down"]; *up.Fastest.OfferedBPS != 2080000000 || *down.Fastest.OfferedBPS != 2100000000 || up.Decision != "retain_baseline" || down.Decision != "retain_baseline" {
		t.Fatal(r)
	}
	zero := 0.0
	c.Limits.RetransPerGiB = &zero
	r = evaluate(t, c)
	if r["up"].Fastest != nil || *r["down"].Fastest.OfferedBPS != 2100000000 {
		t.Fatal(r)
	}
}

func TestBalancedQualifiedBySlowerSimultaneousFlow(t *testing.T) {
	offer := uint64(1e9)
	point := Point{Profile: "active", OfferedBPS: &offer}
	loss, latency := 0.0, 4.0
	count := 100
	c := Campaign{Condition: "simultaneous", Limits: Limits{P95: 10, Loss: &loss, Samples: 20, Repeats: 2, Floor: 800000000},
		Directions: map[string]Direction{}}
	window := func(id string, forward, reverse uint64) Window {
		return Window{ID: id, Point: point, Condition: c.Condition, Receiver: &forward, Counterflow: &Counterflow{Receiver: &reverse},
			P95: &latency, Sent: count, Received: &count}
	}
	d := Direction{Baseline: point, Runs: []Window{window("one", 990000000, 890000000), window("two", 880000000, 980000000)}}
	c.Directions["balanced"] = d
	p := evaluate(t, c)["balanced"].Fastest
	if p == nil || p.MinGoodput != 880000000 || p.MaxGoodput != 890000000 {
		t.Fatalf("unexpected slower-leg range: %+v", p)
	}
	tooSlow := uint64(700000000)
	d.Runs[1].Counterflow.Receiver = &tooSlow
	if r := evaluate(t, c)["balanced"]; r.Fastest != nil || r.Points[0].Fail != 1 {
		t.Fatalf("a fast forward leg masked a slow return: %+v", r)
	}
	delete(c.Directions, "balanced")
	c.Directions["up"] = d
	if _, err := Evaluate(c); err == nil {
		t.Fatal("accepted simultaneous observations as a one-way experiment")
	}
}

func TestBalancedBothSendersMustMeetTCPBudget(t *testing.T) {
	c := fixture(t, "t2-backhaul")
	d := c.Directions["up"]
	c.Directions = map[string]Direction{"balanced": d}
	zero := 0.0
	c.Limits.RetransPerGiB = &zero
	for i := range d.Runs {
		r := &d.Runs[i]
		r.Counterflow = &Counterflow{Receiver: r.Receiver, TCPCounters: TCPCounters{ReceiverBytes: r.ReceiverBytes}}
	}
	if r := evaluate(t, c)["balanced"]; r.Fastest != nil {
		t.Fatal("qualified with missing reverse sender counters")
	}
	bad := uint64(100000)
	for _, r := range d.Runs {
		r.Counterflow.Retransmits = &bad
	}
	if r := evaluate(t, c)["balanced"]; r.Fastest != nil || r.Points[0].Fail == 0 {
		t.Fatal("qualified with reverse retransmissions above budget")
	}
	d.Runs[0].Counterflow = nil
	if _, err := Evaluate(c); err == nil {
		t.Fatal("accepted an unpaired window")
	}
}

func TestInitialOfferCanBackOffAfterLoss(t *testing.T) {
	c := fixture(t, "t2-backhaul")
	start := uint64(800e6)
	c.Search.Min, c.Search.Max, c.Search.Start = 200e6, 1250e6, &start
	d := c.Directions["up"]
	r := d.Runs[0]
	d.Runs = nil
	c.Directions = map[string]Direction{"up": d}
	if got := evaluate(t, c)["up"].Next; got.OfferedBPS != start {
		t.Fatal(got)
	}
	r.Point = Point{Profile: c.Search.Profile, OfferedBPS: &start}
	received := r.Sent - 1
	r.Received = &received
	d.Runs = []Window{r}
	c.Directions["up"] = d
	if got := evaluate(t, c)["up"].Next; got.OfferedBPS != 500e6 {
		t.Fatal(got)
	}
	start = 10
	if _, err := Evaluate(c); err == nil {
		t.Fatal("accepted initial offer below lower bound")
	}
}
