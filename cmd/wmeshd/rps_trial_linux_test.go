package main

import (
	"os"
	"testing"
	"time"
)

func TestRPSTrialOnlyReleasesOwnedQueueMasks(t *testing.T) {
	var files []*os.File
	for _, mask := range []string{"b", "c", "b", "0"} {
		f, err := os.CreateTemp(t.TempDir(), "rps_cpus")
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if _, err = f.WriteString(mask + "\n"); err != nil {
			t.Fatal(err)
		}
		files = append(files, f)
	}
	lease := rpsLease{Mask: "0000000b"}
	if err := lease.restore(files, []bool{true, true, false, true}); err == nil {
		t.Fatal("foreign mask not reported")
	}
	for i, want := range []string{"0", "c", "b", "0"} {
		if got, err := queueMask(files[i]); got != want || err != nil {
			t.Fatal(i, got, err)
		}
	}
}
func TestRPSTrialLatencyWindow(t *testing.T) {
	var w rpsLatencyWindow
	for i, ms := range []int{15, 3, 4, 3, 3, 4, 20, 4, 21} {
		if got := w.exceeds(time.Duration(ms)*time.Millisecond, 10*time.Millisecond); got != (i == 8) {
			t.Fatal(i, got)
		}
	}
}
