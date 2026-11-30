package calibration

import "testing"

func TestForwardedQueueCampaign(t *testing.T) {
	c := fixture(t, "t2-forwarded")
	r := evaluate(t, c)
	down := r["down"] // relay sends to root
	if down.Decision != "restore_service_budget" || down.Selected.QdiscBPS != 2300000000 ||
		down.Fastest.Pass != 2 || !down.Selected.Unpaced || down.Next.QdiscBPS != 2370000000 || down.Next.OfferedBPS != 0 {
		t.Fatal(down)
	}
	up := r["up"] // root sends to forwarded relay receiver
	if up.Fastest != nil || up.Next.Action != "measure" || up.Next.QdiscBPS != 2370000000 {
		t.Fatal(up)
	}
	// Compare only windows in which the gross queue can account for the payload.
	runs := c.Directions["down"].Runs
	(*runs[1].QdiscSentBytes) = *runs[1].ReceiverBytes - 1
	if got := evaluate(t, c)["down"]; got.Fastest != nil {
		t.Fatal(got)
	}
	c = fixture(t, "t2-forwarded")
	strict := 100.0
	c.Limits.RetransPerGiB = &strict
	if got := evaluate(t, c)["down"]; got.Fastest != nil || got.Next.Action != "stop" {
		t.Fatal(got)
	}
}

func TestQueueSearchDoesNotUseSenderPacing(t *testing.T) {
	c := fixture(t, "t2-forwarded")
	d := c.Directions["down"]
	d.Runs = d.Runs[:2]
	c.Directions["down"] = d
	if r := evaluate(t, c)["down"]; r.Next.Action != "repeat" || r.Next.QdiscBPS != 2300000000 {
		t.Fatal(r)
	}
	rate := uint64(2300000000)
	d.Runs[1].OfferedBPS, d.Runs[1].Unpaced = &rate, false
	if _, err := Evaluate(c); err == nil {
		t.Fatal("accepted a sender-paced queue measurement")
	}
	d.Runs[1].QdiscBPS = 0
	d.Runs[1].QdiscSentBytes = nil
	if _, err := Evaluate(c); err == nil {
		t.Fatal("accepted an application-paced control in the unpaced campaign")
	}
}

func TestQueueProbeRespectsBounds(t *testing.T) {
	c := fixture(t, "t2-forwarded")
	s := *c.QueueSearch
	s.Min, s.Max, s.Resolution = 1800, 2400, 25
	point := func(rate uint64, safe, over int) *Measured {
		return &Measured{Point: Point{Profile: s.Profile, Unpaced: true, QdiscBPS: rate}, Runs: safe + over, Pass: safe, safe: safe, overBudget: over}
	}
	for _, test := range []struct {
		lo, hi, want uint64
	}{{1950, 2250, 2100}, {0, 1820, 1800}, {0, 1800, 0}, {2100, 2125, 0}, {2400, 0, 0}} {
		var points []*Measured
		if test.lo != 0 {
			points = append(points, point(test.lo, 2, 0))
		}
		if test.hi != 0 {
			points = append(points, point(test.hi, 0, 1))
		}
		if p := nextQueueProbe(s, c.Limits, points, 3); p.QdiscBPS != test.want || (test.want == 0 && p.Action != "stop") {
			t.Fatal(test, p)
		}
	}
	if p := nextQueueProbe(s, c.Limits, nil, s.MaxRuns); p.Action != "stop" {
		t.Fatal(p)
	}
}
