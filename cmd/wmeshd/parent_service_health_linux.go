//go:build linux

package main

import (
	"context"
	"net/netip"
	"time"

	"wantasticmesh/internal/backhaul"
	"wantasticmesh/internal/pathtelemetry"
)

// This window belongs to the serial leaf readiness worker. It never spans a
// manager link, association, local address or configured service endpoint change.
type parentServicePath struct {
	link        *backhaul.Link
	association backhaul.ParentAssociation
	source      netip.Addr
	destination netip.AddrPort
	bridge      string
}
type slowConnectWindow struct {
	path   parentServicePath
	budget uint16
	count  int
	times  [3]time.Time
	delays [3]uint16
}

func (w *slowConnectWindow) record(path parentServicePath, budget uint16, start time.Time, elapsed time.Duration, err error) {
	if err != nil || budget == 0 || elapsed.Milliseconds() <= int64(budget) || elapsed >= time.Second {
		*w = slowConnectWindow{}
		return
	}
	if w.path != path || w.budget != budget || w.count > 0 && (start.Sub(w.times[w.count-1]) < time.Second || start.Sub(w.times[w.count-1]) > 6*time.Second) {
		*w = slowConnectWindow{}
	}
	w.path, w.budget = path, budget
	if w.count == len(w.times) {
		copy(w.times[:], w.times[1:])
		copy(w.delays[:], w.delays[1:])
		w.count--
	}
	w.times[w.count] = start
	w.delays[w.count] = uint16(elapsed.Milliseconds())
	w.count++
}

func (w slowConnectWindow) evidence(now time.Time) pathtelemetry.SlowServiceEvidence {
	if w.count != len(w.times) || now.Before(w.times[2]) || now.Sub(w.times[0]) > 6*time.Second {
		return pathtelemetry.SlowServiceEvidence{}
	}
	// Round the age up, never making an older measurement appear newer.
	age := (now.Sub(w.times[0]) + time.Millisecond - 1) / time.Millisecond
	return pathtelemetry.SlowServiceEvidence{Samples: 3, BudgetMS: w.budget, MinConnectMS: min(w.delays[0], w.delays[1], w.delays[2]), OldestAgeMS: uint16(age)}
}

func (w *slowConnectWindow) sample(manager *backhaulManager, path parentServicePath, cfg parentTrialMeasureConfig, ifname string) {
	start := time.Now()
	observe := func(ctx context.Context) (backhaul.ParentAssociation, error) {
		if manager.readyParentTrialLink() != path.link {
			return backhaul.ParentAssociation{}, backhaul.ErrParentTrialInvalid
		}
		return path.link.ObserveCurrentParentForService(ctx)
	}
	s, err := backhaul.NewLinuxParentServiceSampler(path.source.String(), cfg.Destination, ifname, cfg.Port, cfg.Resource, cfg.Bytes, observe)
	if err != nil {
		*w = slowConnectWindow{}
		return
	}
	delay, err := s.SampleConnect(context.Background(), path.association, path.bridge)
	w.record(path, uint16(cfg.BudgetMS), start, delay, err)
}
