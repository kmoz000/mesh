// Package calibration selects observed operating points within a matched service campaign.
package calibration

import (
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"
)

type Point struct {
	Profile    string  `json:"profile"`
	OfferedBPS *uint64 `json:"offered_bps"`
	Unpaced    bool    `json:"unpaced,omitempty"`
	QdiscBPS   uint64  `json:"qdisc_bps,omitempty"`
}

type TCPCounters struct {
	ReceiverBytes *uint64 `json:"receiver_bytes,omitempty"`
	Retransmits   *uint64 `json:"sender_tcp_retransmits,omitempty"`
}

type TCPObservation struct {
	RunID string `json:"run_id"`
	Flow  string `json:"flow,omitempty"`
	TCPCounters
	PerGiB *float64 `json:"sender_tcp_retransmits_per_gib"`
}

// Counterflow records the reverse sender and receiver during the same transfer.
type Counterflow struct {
	Receiver *uint64 `json:"receiver_bps"`
	TCPCounters
}

type Window struct {
	Application *ApplicationWindow `json:"application_probe,omitempty"`
	Point
	TCPCounters
	Counterflow    *Counterflow `json:"counterflow,omitempty"`
	QdiscSentBytes *uint64      `json:"qdisc_sent_bytes,omitempty"`
	ID             string       `json:"run_id"`
	Condition      string       `json:"condition"`
	Receiver       *uint64      `json:"receiver_bps"`
	P95            *float64     `json:"loaded_p95_ms"`
	Sent           int          `json:"probes_sent"`
	Received       *int         `json:"probes_received"`
}

type Limits struct {
	MinOfferedDeliveryPct float64            `json:"min_offered_delivery_pct,omitempty"`
	Application           *ApplicationBudget `json:"application_probe,omitempty"`
	RetransPerGiB         *float64           `json:"max_tcp_retransmits_per_gib,omitempty"`
	P95                   float64            `json:"max_p95_ms"`
	Loss                  *float64           `json:"max_loss_pct"`
	Samples               int                `json:"min_probes"`
	Repeats               int                `json:"min_repeats"`
	Floor                 uint64             `json:"min_receiver_bps"`
	Gain                  float64            `json:"min_gain_pct"`
}

type Search struct {
	Profile    string  `json:"profile"`
	Start      *uint64 `json:"initial_offered_bps,omitempty"`
	Min        uint64  `json:"min_offered_bps"`
	Max        uint64  `json:"max_offered_bps"`
	Resolution uint64  `json:"resolution_bps"`
	MaxRuns    int     `json:"max_runs_per_direction"`
}

type QueueSearch struct {
	Profile    string `json:"profile"`
	Min        uint64 `json:"min_qdisc_bps"`
	Max        uint64 `json:"max_qdisc_bps"`
	Resolution uint64 `json:"resolution_bps"`
	MaxRuns    int    `json:"max_runs_per_direction"`
}

type Direction struct {
	Baseline Point    `json:"baseline"`
	Runs     []Window `json:"runs"`
}

type Campaign struct {
	Condition   string               `json:"condition"`
	Limits      Limits               `json:"limits"`
	QueueSearch *QueueSearch         `json:"queue_search,omitempty"`
	Search      *Search              `json:"search,omitempty"`
	Directions  map[string]Direction `json:"directions"`
}

type Measured struct {
	QualificationTier string             `json:"qualification_tier,omitempty"`
	Application       *applicationCounts `json:"application_outcomes,omitempty"`
	Point
	TCP        []TCPObservation `json:"tcp_windows,omitempty"`
	Runs       int              `json:"runs"`
	Pass       int              `json:"passing_runs"`
	Fail       int              `json:"failing_runs"`
	Incomplete int              `json:"insufficient_runs"`
	MinGoodput uint64           `json:"min_receiver_bps"`
	MaxGoodput uint64           `json:"max_receiver_bps"`
	Qualified  bool             `json:"qualified"`
	WorstP95   *float64         `json:"worst_observed_p95_ms"`
	WorstLoss  float64          `json:"worst_probe_loss_pct"`

	safe       int
	overBudget int
}

type Probe struct {
	Action     string `json:"action"`
	Profile    string `json:"profile,omitempty"`
	OfferedBPS uint64 `json:"offered_bps,omitempty"`
	QdiscBPS   uint64 `json:"qdisc_bps,omitempty"`
	Reason     string `json:"reason"`
}

type Result struct {
	Application        *ApplicationBudget `json:"application_probe,omitempty"`
	QualificationBasis string             `json:"qualification_basis"`
	Selected           Point              `json:"selected"`
	Decision           string             `json:"decision"`
	Fastest            *Measured          `json:"fastest_qualified,omitempty"`
	Points             []*Measured        `json:"measured"`
	Next               *Probe             `json:"next_probe,omitempty"`
	Ceiling            string             `json:"capacity_ceiling"`
}

func validPoint(p Point) bool {
	return strings.TrimSpace(p.Profile) != "" && ((p.Unpaced && p.OfferedBPS == nil) || (!p.Unpaced && p.QdiscBPS == 0 && p.OfferedBPS != nil && *p.OfferedBPS > 0))
}

type key struct {
	profile string
	offer   uint64
	queue   uint64
}

func (p Point) key() key {
	k := key{profile: p.Profile, queue: p.QdiscBPS}
	if p.OfferedBPS != nil {
		k.offer = *p.OfferedBPS
	}
	return k
}

func (c TCPCounters) perGiB() *float64 {
	if c.ReceiverBytes == nil || *c.ReceiverBytes == 0 || c.Retransmits == nil {
		return nil
	}
	value := float64(*c.Retransmits) * (1 << 30) / float64(*c.ReceiverBytes)
	return &value
}

// Every submitted window participates. A missing or undersampled window cannot make a point qualify.
func (m *Measured) observe(r Window, l Limits) error {
	if r.Receiver == nil {
		return errors.New("missing receiver rate")
	}
	// In legacy campaigns these remain the sole loaded-probe inputs. When
	// both kinds are present, an explicit application budget selects its own
	// denominator; validate the network summary without mixing the two.
	legacyPresent := r.Sent != 0 || r.Received != nil || r.P95 != nil
	if l.Application == nil || legacyPresent {
		if r.Received == nil || r.Sent <= 0 || *r.Received < 0 || *r.Received > r.Sent ||
			(r.P95 != nil && (*r.P95 <= 0 || math.IsInf(*r.P95, 0) || math.IsNaN(*r.P95))) ||
			(*r.Received == 0 && r.P95 != nil) {
			return errors.New("invalid or missing RTT or probe counts")
		}
	}
	if l.Application == nil && r.Application != nil {
		return errors.New("application measurements require a matching campaign application budget")
	}
	missingApplication := l.Application != nil && r.Application == nil
	if r.Application != nil {
		observed, counts, err := r.Application.measure(*l.Application)
		if err != nil {
			return err
		}
		r.Sent, r.Received, r.P95 = counts.Scheduled, &counts.OnTime, observed
		if m.Application == nil {
			m.Application = &applicationCounts{}
		}
		m.Application.Scheduled += counts.Scheduled
		m.Application.OnTime += counts.OnTime
		m.Application.TimeoutOrFailure += counts.TimeoutOrFailure
		m.Application.Late += counts.Late
		m.Application.P95BeyondDeadlineRuns += counts.P95BeyondDeadlineRuns
	}

	goodput := *r.Receiver
	if r.Counterflow != nil {
		if r.Counterflow.Receiver == nil {
			return errors.New("missing simultaneous reverse receiver rate")
		}
		goodput = min(goodput, *r.Counterflow.Receiver)
	}
	if m.Runs == 0 || goodput < m.MinGoodput {
		m.MinGoodput = goodput
	}
	m.MaxGoodput = max(m.MaxGoodput, goodput)
	m.Runs++
	var loss float64
	if !missingApplication {
		loss = 100 * float64(r.Sent-*r.Received) / float64(r.Sent)
	}
	m.WorstLoss = max(m.WorstLoss, loss)
	if !missingApplication && r.P95 != nil && (m.WorstP95 == nil || *r.P95 > *m.WorstP95) {
		m.WorstP95 = r.P95
	}
	overTCP, missingTCP := false, false
	recordTCP := func(flow string, counters TCPCounters) {
		rate := counters.perGiB()
		if counters.ReceiverBytes != nil || counters.Retransmits != nil {
			m.TCP = append(m.TCP, TCPObservation{RunID: r.ID, Flow: flow, TCPCounters: counters, PerGiB: rate})
		}
		if l.RetransPerGiB != nil {
			missingTCP = missingTCP || rate == nil
			overTCP = overTCP || (rate != nil && *rate > *l.RetransPerGiB)
		}
	}
	if r.Counterflow == nil {
		recordTCP("", r.TCPCounters)
	} else {
		recordTCP("forward", r.TCPCounters)
		recordTCP("reverse", r.Counterflow.TCPCounters)
	}
	switch {
	case r.QdiscBPS > 0 && (r.QdiscSentBytes == nil || r.ReceiverBytes == nil || *r.QdiscSentBytes < *r.ReceiverBytes || *r.QdiscSentBytes == 0):
		m.Incomplete++
	case missingApplication || r.Sent < l.Samples:
		m.Incomplete++
	case overTCP || loss > *l.Loss || (l.Application != nil && r.P95 == nil) ||
		(r.P95 != nil && (l.Application != nil || *r.Received >= l.Samples) && *r.P95 > l.P95):
		m.overBudget++
		m.Fail++
	case r.P95 == nil || (l.Application == nil && *r.Received < l.Samples) || missingTCP:
		m.Incomplete++
	default:
		m.safe++
		belowOffer := r.OfferedBPS != nil && float64(goodput)/float64(*r.OfferedBPS)*100 < l.MinOfferedDeliveryPct
		if goodput == 0 || goodput < l.Floor || belowOffer {
			m.Fail++
		} else {
			m.Pass++
		}
	}
	m.Qualified = m.Runs >= l.Repeats && m.Pass == m.Runs
	m.QualificationTier = ""
	if m.Qualified {
		m.QualificationTier = "probe_only"
		if l.Application != nil {
			m.QualificationTier = "application_deadline_proven"
		}
	}
	return nil
}

func Evaluate(c Campaign) (map[string]Result, error) {
	l := c.Limits
	if math.IsNaN(l.MinOfferedDeliveryPct) || l.MinOfferedDeliveryPct < 0 || l.MinOfferedDeliveryPct > 100 {
		return nil, errors.New("minimum offered delivery percentage must be between 0 and 100")
	}
	if l.Application != nil && (!l.Application.valid() || l.P95 > l.Application.DeadlineMS) {
		return nil, errors.New("application probe requires a supported transaction and a finite deadline at least as large as the p95 budget")
	}
	if l.RetransPerGiB != nil && (*l.RetransPerGiB < 0 || math.IsNaN(*l.RetransPerGiB) || math.IsInf(*l.RetransPerGiB, 0)) {
		return nil, errors.New("TCP retransmission budget must be finite and nonnegative")
	}
	if strings.TrimSpace(c.Condition) == "" || len(c.Directions) == 0 || l.P95 <= 0 || l.Loss == nil || *l.Loss < 0 || *l.Loss > 100 || l.Samples < 20 || l.Repeats < 2 || l.Gain < 0 {
		return nil, errors.New("require a matched condition, directions, positive p95 budget, loss budget 0..100, at least 20 probes and 2 repeats, and nonnegative gain margin")
	}
	if s := c.Search; s != nil && s.Start != nil && (*s.Start < s.Min || *s.Start > s.Max) {
		return nil, errors.New("initial offered rate must be inside the search bounds")
	}
	if s := c.Search; s != nil && (strings.TrimSpace(s.Profile) == "" || s.Min == 0 || s.Max < s.Min || s.Resolution == 0 || s.MaxRuns <= 0) {
		return nil, errors.New("invalid search profile, offer bounds, resolution or run budget")
	}
	if s := c.QueueSearch; s != nil && (c.Search != nil || strings.TrimSpace(s.Profile) == "" || s.Min == 0 || s.Max < s.Min || s.Resolution == 0 || s.MaxRuns <= 0) {
		return nil, errors.New("queue search needs an exclusive profile, positive bounds, resolution and run budget")
	}
	results := map[string]Result{}
	for name, d := range c.Directions {
		balanced := name == "balanced"
		if balanced && (len(c.Directions) != 1 || c.QueueSearch != nil || d.Baseline.QdiscBPS != 0) {
			return nil, errors.New("a balanced campaign requires one simultaneous workload without queue ceilings")
		}
		if !balanced && name != "up" && name != "down" {
			return nil, fmt.Errorf("unknown direction %q", name)
		}
		for _, run := range d.Runs {
			if balanced != (run.Counterflow != nil) || (balanced && run.QdiscBPS != 0) {
				return nil, errors.New("balanced windows require both receiver rates for the same transfer and no queue ceiling")
			}
		}
		r, err := direction(c, d)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		results[name] = r
	}
	return results, nil
}

func direction(c Campaign, d Direction) (Result, error) {
	if !validPoint(d.Baseline) || (c.QueueSearch != nil && !d.Baseline.Unpaced) {
		return Result{}, errors.New("invalid baseline")
	}
	r := Result{QualificationBasis: "reported_probe_latency_and_loss", Selected: d.Baseline, Decision: "retain_baseline", Ceiling: "unknown", Points: []*Measured{}}
	if c.Limits.Application != nil {
		r.Application = c.Limits.Application
		r.QualificationBasis = "scheduled_application_deadlines"
	}
	seen := map[string]bool{}
	points := map[key]*Measured{}
	for _, run := range d.Runs {
		if c.QueueSearch != nil && !run.Unpaced {
			return Result{}, errors.New("queue search requires unpaced traffic in every window")
		}
		if run.QdiscBPS == 0 && run.QdiscSentBytes != nil {
			return Result{}, errors.New("queue counter supplied without a queue ceiling")
		}
		if run.Condition != c.Condition || strings.TrimSpace(run.ID) == "" || seen[run.ID] || !validPoint(run.Point) {
			return Result{}, errors.New("unmatched condition, repeated or missing run ID, or invalid operating point")
		}
		seen[run.ID] = true
		k := run.Point.key()
		if points[k] == nil {
			points[k] = &Measured{Point: run.Point}
		}
		if err := points[k].observe(run, c.Limits); err != nil {
			return Result{}, fmt.Errorf("run %s: %w", run.ID, err)
		}
	}
	for _, p := range points {
		r.Points = append(r.Points, p)
	}
	sort.Slice(r.Points, func(i, j int) bool {
		a, b := r.Points[i].key(), r.Points[j].key()
		if a.profile != b.profile {
			return a.profile < b.profile
		}
		if a.offer != b.offer {
			return a.offer < b.offer
		}
		return a.queue < b.queue
	})
	base := points[d.Baseline.key()]
	for _, p := range r.Points {
		if !p.Qualified {
			continue
		}
		if r.Fastest == nil || p.MinGoodput > r.Fastest.MinGoodput || (p.MinGoodput == r.Fastest.MinGoodput && p == base) {
			r.Fastest = p
		}
	}
	// A less-preferred baseline needs comparable evidence too. Where it repeatedly
	// misses service, a compliant point restores the budget even at a lower rate.
	if p := r.Fastest; p != nil && base != nil && p != base && base.Runs >= c.Limits.Repeats && base.Incomplete == 0 {
		if base.Fail == base.Runs {
			r.Selected = p.Point
			r.Decision = "restore_service_budget"
		} else if float64(p.MinGoodput) > float64(base.MaxGoodput)*(1+c.Limits.Gain/100) {
			r.Selected = p.Point
			r.Decision = "repeatable_receiver_gain"
		}
	}
	if c.Search != nil {
		v := nextProbe(*c.Search, c.Limits, r.Points, len(d.Runs))
		r.Next = &v
	}
	if c.QueueSearch != nil {
		next := nextQueueProbe(*c.QueueSearch, c.Limits, r.Points, len(d.Runs))
		r.Next = &next
	}
	return r, nil
}
