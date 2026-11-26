//go:build linux

package transport

import (
	"syscall"
	"testing"
	"time"
)

func TestLoopCanReplaceReadSetDuringRun(t *testing.T) {
	var pipe [2]int
	if err := syscall.Pipe(pipe[:]); err != nil {
		t.Fatal(err)
	}
	defer syscall.Close(pipe[0])
	defer syscall.Close(pipe[1])

	loop := NewLoop(5 * time.Millisecond)
	reads, ticks := 0, 0
	err := loop.Run(time.Now, time.Now().Add(time.Second), func(time.Time) {
		ticks++
		switch ticks {
		case 1:
			loop.Add(pipe[0], func() {
				var buf [1]byte
				_, _ = syscall.Read(pipe[0], buf[:])
				reads++
				if !loop.Remove(pipe[0]) {
					t.Error("registered fd was not removed")
				}
			})
			_, _ = syscall.Write(pipe[1], []byte{1})
		case 2:
			_, _ = syscall.Write(pipe[1], []byte{2})
		case 3:
			loop.Stop()
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	if reads != 1 || ticks != 3 {
		t.Fatalf("reads=%d ticks=%d, want 1 and 3", reads, ticks)
	}
}

func TestLoopRetiresFaultedDescriptor(t *testing.T) {
	var pipe [2]int
	if err := syscall.Pipe(pipe[:]); err != nil {
		t.Fatal(err)
	}
	defer syscall.Close(pipe[0])
	loop := NewLoop(5 * time.Millisecond)
	faults := 0
	loop.AddWithFault(pipe[0], func() { t.Error("read handler ran on closed pipe") }, func() {
		faults++
		if !loop.Remove(pipe[0]) {
			t.Error("faulted descriptor was not registered")
		}
		loop.Stop()
	})
	if err := syscall.Close(pipe[1]); err != nil {
		t.Fatal(err)
	}
	if err := loop.Run(time.Now, time.Now().Add(time.Second), func(time.Time) {}); err != nil {
		t.Fatal(err)
	}
	if faults != 1 {
		t.Fatalf("faults=%d, want 1", faults)
	}
}
