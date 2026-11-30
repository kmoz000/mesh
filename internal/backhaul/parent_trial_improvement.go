package backhaul

import (
	"context"
	"time"
)

// PathServiceSample is an end-to-end measurement from the same source and
// destination over the active parent. The sampler, not this policy, must
// establish that the traffic used the intended forwarding path.
type PathServiceSample struct {
	UploadBps     uint64        // agent to endpoint, acknowledged after the endpoint reads all bytes
	DownloadBps   uint64        // endpoint to agent
	RTT           time.Duration // TCP connect before the download
	UploadConnect time.Duration // TCP connect before the upload; absent in historical samples
}

type ParentServiceSampler interface {
	Sample(context.Context, ParentAssociation) (PathServiceSample, error)
}

// MeasuredParentImprovement accepts a faster bottleneck or a reproducible
// drop in connection time without a material regression in either direction.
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
	if err != nil || !validServiceSample(s) || regressed(s.UploadBps, m.before.UploadBps) ||
		regressed(s.DownloadBps, m.before.DownloadBps) || latencyRegressed(s.RTT, m.before.RTT) {
		return ErrParentTrialInvalid
	}
	paired := s.UploadConnect > 0 && m.before.UploadConnect > 0
	if (s.UploadConnect > 0) != (m.before.UploadConnect > 0) || paired && latencyRegressed(s.UploadConnect, m.before.UploadConnect) {
		return ErrParentTrialInvalid
	}
	// To select on latency alone, even the slower new connection must beat
	// the faster original one by the margin. Each probe opens two sockets.
	before := min(m.before.RTT, m.before.UploadConnect)
	after := max(s.RTT, s.UploadConnect)
	latencyGain := paired && before-after > before/10
	if !usefulGain(minServiceBps(s), minServiceBps(m.before)) && !latencyGain {
		return ErrParentTrialInvalid
	}
	return nil
}

func validServiceSample(s PathServiceSample) bool {
	return s.UploadBps > 0 && s.DownloadBps > 0 && s.RTT > 0 && s.UploadConnect >= 0
}

func minServiceBps(s PathServiceSample) uint64 {
	if s.UploadBps < s.DownloadBps {
		return s.UploadBps
	}
	return s.DownloadBps
}

func latencyRegressed(after, before time.Duration) bool {
	return after > before && after-before > before/10
}

func usefulGain(after, before uint64) bool {
	return after > before && after-before > before/10
}

func regressed(after, before uint64) bool {
	return after < before && before-after > before/10
}
