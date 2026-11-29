package backhaul

import (
	"context"
	"time"
)

// PathServiceSample is an end-to-end measurement from the same source and
// destination over the active parent. The sampler, not this policy, must
// establish that the traffic used the intended forwarding path.
type PathServiceSample struct {
	GoodputBps uint64
	RTT        time.Duration
}

type ParentServiceSampler interface {
	Sample(context.Context, ParentAssociation) (PathServiceSample, error)
}

// MeasuredParentImprovement requires a useful goodput increase without a
// material latency regression. Both samples must be from the same sampler;
// unknown or zero observations fail closed. The 10% goodput margin absorbs
// small test variance and should be raised for noisy measurement equipment.
type MeasuredParentImprovement struct {
	Sampler ParentServiceSampler
	before  PathServiceSample
}

func (m *MeasuredParentImprovement) Baseline(ctx context.Context, a ParentAssociation) error {
	if m == nil || m.Sampler == nil {
		return ErrParentTrialInvalid
	}
	m.before = PathServiceSample{}
	s, err := m.Sampler.Sample(ctx, a)
	if err != nil || !validServiceSample(s) {
		return ErrParentTrialInvalid
	}
	m.before = s
	return nil
}

func (m *MeasuredParentImprovement) Improved(ctx context.Context, a ParentAssociation) error {
	if m == nil || m.Sampler == nil || !validServiceSample(m.before) {
		return ErrParentTrialInvalid
	}
	s, err := m.Sampler.Sample(ctx, a)
	if err != nil || !validServiceSample(s) ||
		s.GoodputBps <= m.before.GoodputBps ||
		s.GoodputBps-m.before.GoodputBps <= m.before.GoodputBps/10 ||
		(s.RTT > m.before.RTT && s.RTT-m.before.RTT > m.before.RTT/10) {
		return ErrParentTrialInvalid
	}
	return nil
}

func validServiceSample(s PathServiceSample) bool {
	return s.GoodputBps > 0 && s.RTT > 0
}
