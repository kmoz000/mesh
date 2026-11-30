//go:build linux && go1.25

package routefailover

import (
	"context"
	"errors"
	"io"
	"net/netip"
	"testing"
	"testing/synctest"
	"time"
)

func TestServiceProbesUseStartToStartCadence(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := testManager(t, initialOps())
		p := testServicePolicy()
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()

		const interval = 250 * time.Millisecond
		// Exclude the baseline and make the first scheduled TCP probe time out.
		// The next succeeds immediately, so a complete interval must follow it.
		var starts []time.Time
		baseline := true
		check := func(_ context.Context, dev string, _ netip.Addr, _ netip.AddrPort) (bool, error) {
			if dev == m.cfg.Single {
				return true, nil
			}
			if baseline {
				baseline = false
				return true, nil
			}
			starts = append(starts, time.Now())
			switch len(starts) {
			case 1:
				time.Sleep(400 * time.Millisecond)
				return false, nil
			case 3:
				cancel()
			}
			return true, nil
		}
		err := m.recoverService(ctx, p.StandbySource, p.Endpoint, io.Discard, check,
			func(context.Context, Config) error { return nil }, interval, "fallback")
		if !errors.Is(err, context.Canceled) || len(starts) != 3 {
			t.Fatalf("unexpected stop: probes=%d err=%v", len(starts), err)
		}
		if slow, fast := starts[1].Sub(starts[0]), starts[2].Sub(starts[1]); slow != 400*time.Millisecond || fast != interval {
			t.Fatalf("unexpected probe spacing: slow=%s fast=%s", slow, fast)
		}
	})
}
