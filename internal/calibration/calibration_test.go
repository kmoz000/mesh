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
