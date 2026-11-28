package routefailover

import (
	"errors"
	"math/rand"
	"testing"
)

var errCampaignInspection = errors.New("injected owner inspection failure")

// This campaign drives the real address/route transaction through long,
// reproducible sequences. The fake kernel injects pre-effect and post-effect
// errors; assertions concern externally visible ownership, not call counts.
func TestDeterministicFaultCampaign(t *testing.T) {
	const (
		episodes = 512
		steps    = 128
	)
	var switches, rejected, injected, ethernetEvents int
	for episode := 0; episode < episodes; episode++ {
		rng := rand.New(rand.NewSource(int64(0x57534d45 + episode*7919)))
		f := initialOps()
		m := testManager(t, f)
		if _, err := m.Reconcile("wmbhmld0"); err != nil {
			t.Fatalf("episode %d: adopt baseline: %v", episode, err)
		}
		for step := 0; step < steps; step++ {
			f.noopDel, f.noopAdd, f.failAdd = "", "", ""
			f.failRoute, f.postRouteFail = false, false
			f.ownersOverride = nil
			current, target := "wmbhmld0", "wmbhsta0"
			if f.addr[target] {
				current, target = target, current
			}
			// Simulate Ethernet default appearing or disappearing independently
			// of the backhaul transaction, as on the live T2 topology.
			if rng.Intn(11) == 0 {
				f.routes = []Route{{Gateway: "192.168.24.1", Device: "eth0", Metric: 0}}
				ethernetEvents++
			} else if len(f.routes) == 1 && f.routes[0].Device == "eth0" && rng.Intn(7) == 0 {
				f.routes = nil
				ethernetEvents++
			}
			mode := rng.Intn(8)
			switch mode {
			case 1:
				f.noopDel = current
			case 2:
				f.noopAdd = target
			case 3:
				f.failAdd = target
			case 4:
				f.failRoute = true
			case 5:
				f.postRouteFail = true
			case 6:
				f.ownersOverride = []string{"foreign0"}
			case 7:
				f.ownersErr = errCampaignInspection
			}
			before := len(f.log)
			changed, err := m.Reconcile(target)
			if mode != 0 {
				injected++
			}
			if err != nil {
				rejected++
			}
			if changed {
				switches++
			}
			if (mode == 6 || mode == 7) && (err == nil || len(f.log) != before) {
				t.Fatalf("episode=%d step=%d: inspection failure mutated state: err=%v log=%v", episode, step, err, f.log[before:])
			}
			f.ownersErr = nil
			if f.addr["wmbhmld0"] == f.addr["wmbhsta0"] {
				t.Fatalf("episode=%d step=%d mode=%d: expected exactly one backhaul address owner: %v err=%v", episode, step, mode, f.addr, err)
			}
			if selected := m.Selected(); selected != "" && !f.addr[selected] {
				t.Fatalf("episode=%d step=%d: selected %s does not own address: %v err=%v", episode, step, selected, f.addr, err)
			}
			for _, route := range f.routes {
				if (route.Device == "wmbhmld0" || route.Device == "wmbhsta0") && !f.addr[route.Device] {
					t.Fatalf("episode=%d step=%d: managed route points at addressless %s: %v err=%v", episode, step, route.Device, f.addr, err)
				}
			}
		}
	}
	t.Logf("seed_family=0x57534d45 episodes=%d steps=%d transitions=%d injected=%d rejected=%d changed=%d ethernet_events=%d", episodes, steps, episodes*steps, injected, rejected, switches, ethernetEvents)
}
