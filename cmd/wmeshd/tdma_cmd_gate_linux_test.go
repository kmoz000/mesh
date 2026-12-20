//go:build linux

package main

import (
	"strings"
	"testing"
)

func TestTDMAWeightWritesNeedExplicitExperimentalGate(t *testing.T) {
	t.Setenv("WMESH_TDMA_APPLY_EXPERIMENTAL", "")
	for _, action := range []string{"apply", "activate", "reset", "disable"} {
		err := runTDMA([]string{action})
		if err == nil || !strings.Contains(err.Error(), "WMESH_TDMA_APPLY_EXPERIMENTAL") {
			t.Errorf("%s without gate: %v", action, err)
		}
	}
}
