//go:build linux

package backhaul

import (
	"sync"
	"testing"

	"wantasticmesh/internal/hostapd"
)

// A standby repair can detach a Link while the agent reads its BSSID and
// association state. The zero-value Conn returns ErrClosed without I/O, so
// this exercises the Link's pointer transition under the race detector.
func TestLinkControlReadsConcurrentWithDetach(t *testing.T) {
	l := &Link{cfg: Config{IfName: "wmesh-test"}, ifpfx: "IFNAME=wmesh-test ", g: &hostapd.Conn{}}
	start := make(chan struct{})
	var wg sync.WaitGroup
	for reader := 0; reader < 4; reader++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			for i := 0; i < 250; i++ {
				_ = l.PeerBSSID()
				_, _ = l.Associated()
				_, _ = l.Matches()
				_, _ = l.Observe()
				_, _ = l.Reconnecting()
				_ = l.Scan(nil)
				_, _ = l.SeesFresh("test", nil, 5)
			}
		}()
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		<-start
		l.Detach()
	}()
	close(start)
	wg.Wait()
	if got := l.PeerBSSID(); got != "" {
		t.Fatalf("detached link returned BSSID %q", got)
	}
	if _, err := l.Matches(); err != errDetached {
		t.Fatalf("detached link: got %v, want %v", err, errDetached)
	}
}
