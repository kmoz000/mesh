package backhaul

import (
	"context"
	"time"
)

// PathServiceSample is an end-to-end measurement from the same source and
// destination over the active parent. The sampler, not this policy, must
// establish that the traffic used the intended forwarding path.
type PathServiceSample struct {
	UploadBps   uint64 // agent to endpoint, acknowledged after the endpoint reads all bytes
	DownloadBps uint64 // endpoint to agent
	RTT         time.Duration
}

type ParentServiceSampler interface {
	Sample(context.Context, ParentAssociation) (PathServiceSample, error)
}

// MeasuredParentImprovement requires a useful increase in the weaker measured
// direction without a material regression in either direction or latency.
// Unknown or zero observations fail closed. The 10% margin absorbs small
// test variance and should be raised for noisy measurement equipment.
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
		!usefulGain(minServiceBps(s), minServiceBps(m.before)) ||
		regressed(s.UploadBps, m.before.UploadBps) ||
		regressed(s.DownloadBps, m.before.DownloadBps) ||
		(s.RTT > m.before.RTT && s.RTT-m.before.RTT > m.before.RTT/10) {
		return ErrParentTrialInvalid
	}
	return nil
}

func validServiceSample(s PathServiceSample) bool {
	return s.UploadBps > 0 && s.DownloadBps > 0 && s.RTT > 0
}

func minServiceBps(s PathServiceSample) uint64 {
	if s.UploadBps < s.DownloadBps {
		return s.UploadBps
	}
	return s.DownloadBps
}

func usefulGain(after, before uint64) bool {
	return after > before && after-before > before/10
}

func regressed(after, before uint64) bool {
	return after < before && before-after > before/10
}
