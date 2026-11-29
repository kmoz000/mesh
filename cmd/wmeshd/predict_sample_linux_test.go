//go:build linux

package main

import (
	"io"
	"strings"
	"testing"
)

func TestPredictSampleRejectsInvalidArgsBeforeRadioAccess(t *testing.T) {
	for _, args := range [][]string{
		{"-interface", "lo", "-peer", "00:00:00:00:00:00", "-model", "missing"},
		{"-interface", "lo", "-peer", "01:00:00:00:00:01", "-model", "missing"},
		{"-interface", "lo", "-peer", "02:00:00:00:00:01", "-model", "missing", "-samples", "7"},
		{"-interface", "lo", "-peer", "02:00:00:00:00:01", "-model", "missing", "-samples", "1801"},
	} {
		if err := runPredictSample(args, io.Discard); err == nil || !strings.Contains(err.Error(), "need an interface") {
			t.Fatalf("invalid arguments %v reached system access: %v", args, err)
		}
	}
}
