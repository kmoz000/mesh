package calibration

import (
	"bytes"
	"encoding/json"
	"testing"
)

func appTrial(n int) *ApplicationWindow {
	window := &ApplicationWindow{ApplicationBudget: ApplicationBudget{Kind: "tcp_echo", DeadlineMS: 80}, Scheduled: n}
	fast := 2.0
	for i := 0; i < n; i++ {
		window.ElapsedMS = append(window.ElapsedMS, &fast)
	}
	return window
}

func TestApplicationDeadlinesControlSelectionAndAdaptiveSearch(t *testing.T) {
	c := fixture(t, "t2-backhaul")
	up := c.Directions["up"]
	delete(c.Directions, "down")
	baseline := Point{Profile: "test", Unpaced: true}
	offer1, offer2 := uint64(2000000000), uint64(2200000000)
	up.Baseline = baseline
	up.Runs = nil
	for i, p := range []Point{baseline, baseline, {Profile: "test", OfferedBPS: &offer1}, {Profile: "test", OfferedBPS: &offer1}, {Profile: "test", OfferedBPS: &offer2}, {Profile: "test", OfferedBPS: &offer2}} {
		goodput := uint64(1700000000)
		if p.OfferedBPS != nil {
			goodput = *p.OfferedBPS
		}
		pop := 20
		p95 := 1.0
		w := Window{ID: string(rune('A' + i)), Condition: c.Condition, Point: p, Receiver: &goodput, Sent: pop, Received: &pop, P95: &p95, Application: appTrial(pop)}
		if i >= 4 {
			w.Application.ElapsedMS[0] = nil
		} // ICMP stays perfect at the higher offer.
		up.Runs = append(up.Runs, w)
	}
	c.Directions["up"] = up
	c.Limits.Application = &ApplicationBudget{Kind: "tcp_echo", DeadlineMS: 80}
	c.Limits.Samples = 20
	c.Search.Profile = "test"
	c.Search.MaxRuns = 10
	var input, output bytes.Buffer
	if err := json.NewEncoder(&input).Encode(c); err != nil {
		t.Fatal(err)
	}
	if err := Run(&input, &output); err != nil {
		t.Fatal(err)
	}
	var report map[string]Result
	if err := json.Unmarshal(output.Bytes(), &report); err != nil {
		t.Fatal(err)
	}
	r := report["up"]
	if r.QualificationBasis != "scheduled_application_deadlines" || r.Fastest == nil || r.Fastest.QualificationTier != "application_deadline_proven" || *r.Selected.OfferedBPS != offer1 || r.Next.OfferedBPS != (offer1+offer2)/2 {
		t.Fatal(r)
	}
	high := r.Points[len(r.Points)-1]
	if high.QualificationTier != "" || high.Fail != 2 || high.WorstLoss != 5 || high.Application.TimeoutOrFailure != 2 || high.Application.OnTime != 38 {
		t.Fatal(high)
	}
	// A missing application receipt never falls back to the perfect ICMP summary.
	up.Runs[3].Application = nil
	r = evaluate(t, c)["up"]
	if r.Points[1].Qualified || r.Points[1].Incomplete != 1 {
		t.Fatal(r.Points)
	}
	// Genuine application-only data needs no fabricated network-probe summary.
	up.Runs[3].Application = appTrial(20)
	for i := range up.Runs {
		up.Runs[i].Received = nil
		up.Runs[i].P95 = nil
		up.Runs[i].Sent = 0
	}
	r = evaluate(t, c)["up"]
	if *r.Selected.OfferedBPS != offer1 {
		t.Fatal(r)
	}
}

func TestApplicationPercentileIncludesTimeoutsAndLateResponses(t *testing.T) {
	// Of 100 scheduled attempts, 94 are fast, one takes 20 ms and five
	// time out. The scheduled 95th rank is 20 ms; successful-only p95 is 2 ms.
	w := appTrial(100)
	slow := 20.0
	w.ElapsedMS[94] = &slow
	for i := 95; i < 100; i++ {
		w.ElapsedMS[i] = nil
	}
	p, counts, err := w.measure(w.ApplicationBudget)
	if err != nil || p == nil || *p != slow || counts.TimeoutOrFailure != 5 {
		t.Fatal(p, counts, err)
	}
	w = appTrial(20)
	w.ElapsedMS[19] = nil
	late := 81.0
	w.ElapsedMS[18] = &late
	p, counts, err = w.measure(w.ApplicationBudget)
	if err != nil || p != nil || counts.TimeoutOrFailure != 1 || counts.Late != 1 || counts.P95BeyondDeadlineRuns != 1 {
		t.Fatal(p, counts, err)
	}
	w.ElapsedMS[18] = &w.DeadlineMS
	p, _, err = w.measure(w.ApplicationBudget)
	if err != nil || p == nil || *p != 80 {
		t.Fatal(p, err)
	}
	w.Scheduled++
	if _, _, err = w.measure(w.ApplicationBudget); err == nil {
		t.Fatal("unaccounted schedule accepted")
	}
}

func TestApplicationBudgetAndLegacyTier(t *testing.T) {
	c := fixture(t, "t2-backhaul")
	if r := evaluate(t, c)["up"]; r.Fastest.QualificationTier != "probe_only" || r.Fastest.Application != nil {
		t.Fatal(r.Fastest)
	}
	for _, b := range []ApplicationBudget{{"icmp", 80}, {"tcp_echo", 5}} {
		c.Limits.Application = &b
		if _, err := Evaluate(c); err == nil {
			t.Fatal("accepted", b)
		}
	}
	c.Limits.Application = &ApplicationBudget{"http", 80}
	c.Directions["up"].Runs[0].Application = appTrial(60)
	if _, err := Evaluate(c); err == nil {
		t.Fatal("pooled distinct transaction kinds")
	}
}

func TestApplicationSearchRelativeFloor(t *testing.T) {
	offer := uint64(10000)
	fast := uint64(9800)
	zero := float64(0)
	l := Limits{Application: &ApplicationBudget{"tcp_echo", 80}, P95: 10, Loss: &zero, Samples: 20, Repeats: 2, MinOfferedDeliveryPct: 98}
	m := Measured{}
	r := Window{Receiver: &fast, Point: Point{Profile: "paced", OfferedBPS: &offer}, Application: appTrial(20)}
	for i := 0; i < 2; i++ {
		if err := m.observe(r, l); err != nil {
			t.Fatal(err)
		}
	}
	if !m.Qualified {
		t.Fatal("exact delivery floor failed")
	}
	fast--
	if err := m.observe(r, l); err != nil || m.Qualified || m.Fail != 1 || m.overBudget != 0 {
		t.Fatalf("goodput shortfall %+v: %v", m, err)
	}
}
