//go:build linux

package main

import (
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"testing"
	"time"

	"wantasticmesh/internal/transport"
	"wantasticmesh/internal/uplink"
)

// Run only inside a disposable network namespace with ip and CAP_NET_ADMIN.
// The mesh stand-in is a dummy netdev; this measures local link detection and
// the real exclusive bridge handoff, including one IPv4 DAD preflight.
func TestWiredCarrierLinuxHandoff(t *testing.T) {
	if os.Getenv("WMESH_TEST_WIRED_NETNS") != "1" {
		t.Skip("requires disposable network namespace")
	}
	ip := func(args ...string) {
		t.Helper()
		if b, err := exec.Command("ip", args...).CombinedOutput(); err != nil {
			t.Fatalf("ip %q: %v: %s", args, err, b)
		}
	}
	for _, def := range [][2]string{{"wcbridge", "bridge"}, {"wcwired", "veth"}, {"wcmesh", "dummy"}} {
		ip("link", "add", def[0], "type", def[1])
		t.Cleanup(func() { exec.Command("ip", "link", "del", def[0]).Run() })
		ip("link", "set", def[0], "up")
	}
	idxRaw, err := os.ReadFile(filepath.Join("/sys/class/net/wcwired", "iflink"))
	if err != nil {
		t.Fatal(err)
	}
	idx, err := strconv.Atoi(strings.TrimSpace(string(idxRaw)))
	if err != nil {
		t.Fatal(err)
	}
	peer, err := net.InterfaceByIndex(idx)
	if err != nil {
		t.Fatal(err)
	}
	ip("addr", "add", "198.18.90.1/30", "dev", "wcbridge")
	ops := uplink.LinuxOps{}
	for _, driven := range []bool{false, true} {
		if master, err := ops.Master("wcmesh"); err != nil {
			t.Fatal(err)
		} else if master != "" {
			if err := ops.Del("wcbridge", "wcmesh"); err != nil {
				t.Fatal(err)
			}
		}
		ip("link", "set", peer.Name, "up")
		if err := ops.Add("wcbridge", "wcwired"); err != nil {
			t.Fatal(err)
		}
		m, err := uplink.New(uplink.Config{Bridge: "wcbridge", Wired: "wcwired", Mesh: "wcmesh"}, ops)
		if err != nil {
			t.Fatal(err)
		}
		if sel, _, err := m.Reconcile(true); sel != "wcwired" || err != nil {
			t.Fatalf("initial wired selection: %s %v", sel, err)
		}
		loop := transport.NewLoop(ctrlTick)
		defer loop.Close()
		var detected, finished time.Time
		reconcile := func(event bool) {
			up, err := ops.Carrier("wcwired")
			if err != nil {
				t.Fatal(err)
			}
			if up {
				return
			}
			detected = time.Now()
			fn := m.Reconcile
			if event {
				fn = m.CarrierLoss
			}
			if sel, changed, err := fn(true); sel != "wcmesh" || !changed || err != nil {
				t.Fatalf("mesh handoff: %s %v %v", sel, changed, err)
			}
			finished = time.Now()
			loop.Stop()
		}
		if driven {
			done, err := uplink.ListenWiredLoss(loop, "wcwired", func() { reconcile(true) })
			if err != nil {
				t.Fatal(err)
			}
			defer done()
		}
		start := make(chan time.Time, 1)
		lowered := make(chan error, 1)
		go func() {
			time.Sleep(30 * time.Millisecond)
			start <- time.Now()
			lowered <- exec.Command("ip", "link", "set", peer.Name, "down").Run()
		}()
		if err := loop.Run(time.Now, time.Now().Add(3*time.Second), func(_ time.Time) {
			if !driven {
				reconcile(false)
			}
		}); err != nil {
			t.Fatal(err)
		}
		at := <-start
		if err := <-lowered; err != nil {
			t.Fatal(err)
		}
		mesh, em := ops.Master("wcmesh")
		wire, ew := ops.Master("wcwired")
		if finished.IsZero() || em != nil || ew != nil || mesh != "wcbridge" || wire != "" {
			t.Fatalf("end state %s %s, errors %v %v", mesh, wire, em, ew)
		}
		t.Logf("event_driven=%v time from peer down invocation to detection=%s verified exclusive handoff=%s", driven, detected.Sub(at), finished.Sub(at))
		if driven && detected.Sub(at) >= ctrlTick {
			t.Fatalf("carrier event missed polling interval")
		}
	}
}
