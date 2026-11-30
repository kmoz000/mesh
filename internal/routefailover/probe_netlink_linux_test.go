//go:build linux

package routefailover

import (
	"bufio"
	"encoding/json"
	"errors"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"syscall"
	"testing"
	"time"
)

// Run this opt-in test only in the disposable network namespace made by the
// guest fixture. It uses a private dummy device and documentation addresses.
func labProbeLease(t *testing.T) probeLease {
	t.Helper()
	if os.Getenv("CAMESH_MARKED_PROBE_LAB") != "1" {
		t.Skip("requires isolated probe namespace")
	}
	dev, err := net.InterfaceByName("ca-probe-dummy")
	if err != nil {
		t.Fatal(err)
	}
	return probeLease{0x6725acf1, 0x73008ae9, 12101, 0x49376671, dev.Name, uint32(dev.Index), netip.MustParseAddr("198.18.81.2"), netip.MustParseAddr("198.18.88.1"), netip.MustParseAddr("198.18.81.1")}
}
func labProbeFiles(t *testing.T) ([2]*os.File, [2]int) {
	t.Helper()
	var files [2]*os.File
	var fds [2]int
	for i := range files {
		f, e := probeSocket()
		if e != nil {
			t.Fatal(e)
		}
		files[i] = f
		fds[i] = int(f.Fd())
		t.Cleanup(func() { f.Close() })
	}
	return files, fds
}
func TestPrivateProbeFDReceipt(t *testing.T) {
	l := labProbeLease(t)
	if role := os.Getenv("CAMESH_PROBE_TEST_ROLE"); role != "" {
		switch role {
		case "write":
			count, _ := strconv.Atoi(os.Getenv("CAMESH_PROBE_TEST_COUNT"))
			for i := 0; i < count; i++ {
				if e := l.send(3+i, i == 1); e != nil {
					t.Fatal(e)
				}
			}
			// No user-space bookkeeping or ACK read has occurred.
			os.Stdout.WriteString("submitted\n")
			time.Sleep(20 * time.Second)
		case "guard":
			spec, _ := json.Marshal(l)
			if err := RunMarkedProbeGuard(string(spec), false); err != nil {
				t.Fatal(err)
			}
		case "parent":
			files, _ := labProbeFiles(t)
			cmd := exec.Command(os.Args[0], "-test.run=^TestPrivateProbeFDReceipt$")
			cmd.ExtraFiles = files[:]
			cmd.Env = replaceProbeRole("guard")
			pipe, e := cmd.StdinPipe()
			if e != nil {
				t.Fatal(e)
			}
			// Keep this writer as the sole owner until our deliberate SIGKILL.
			defer pipe.Close()
			out, e := cmd.StdoutPipe()
			if e != nil {
				t.Fatal(e)
			}
			if e = cmd.Start(); e != nil {
				t.Fatal(e)
			}
			if s, _ := bufio.NewReader(out).ReadString('\n'); s != "ready\n" {
				t.Fatalf("guard %q", s)
			}
			os.Stdout.WriteString("submitted\n")
			time.Sleep(20 * time.Second)
		}
		return
	}
	slot := probeSlot{l.Table, l.Mark, l.Priority, l.Metric}
	if err := slot.free(); err != nil {
		t.Fatal(err)
	}
	// A different mask domain may coexist. Only an overlapping mark,
	// referring table, or occupied priority blocks this reservation.
	for _, v := range []struct {
		mask   string
		refuse bool
	}{{"0x73000000/0xff000000", true}, {"0x22000000/0xff000000", false}} {
		args := []string{"pref", "23011", "fwmark", v.mask, "lookup", "31301"}
		if _, e := ip(append([]string{"-4", "rule", "add"}, args...)...); e != nil {
			t.Fatal(e)
		}
		e := slot.free()
		_, clean := ip(append([]string{"-4", "rule", "del"}, args...)...)
		if clean != nil || (e != nil) != v.refuse {
			t.Fatalf("mask %s: preflight=%v cleanup=%v", v.mask, e, clean)
		}
	}
	for _, item := range []struct {
		role  string
		count int
	}{{"write", 1}, {"write", 2}, {"parent", 0}} {
		files, fds := labProbeFiles(t)
		cmd := exec.Command(os.Args[0], "-test.run=^TestPrivateProbeFDReceipt$")
		cmd.Env = append(replaceProbeRole(item.role), "CAMESH_PROBE_TEST_COUNT="+strconv.Itoa(item.count))
		if item.role == "write" {
			cmd.ExtraFiles = files[:]
		}
		out, e := cmd.StdoutPipe()
		if e != nil {
			t.Fatal(e)
		}
		if e = cmd.Start(); e != nil {
			t.Fatal(e)
		}
		if s, _ := bufio.NewReader(out).ReadString('\n'); s != "submitted\n" {
			cmd.Process.Kill()
			cmd.Wait()
			t.Fatalf("%s: %q", item.role, s)
		}
		cmd.Process.Kill()
		cmd.Wait()
		if item.role == "write" {
			for i, fd := range fds {
				ack, e := probeACK(fd)
				if e != nil || ack != (i < item.count) {
					t.Fatalf("writer death count=%d ACK%d=%v error=%v", item.count, i, ack, e)
				}
			}
			if e = l.clean(fds); e != nil {
				t.Fatal(e)
			}
		}
		until := time.Now().Add(5 * time.Second)
		for {
			e = slot.free()
			if e == nil {
				break
			}
			if time.Now().After(until) {
				t.Fatalf("%s residual: %v", item.role, e)
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Logf("%s SIGKILL, %d submitted, private route/rule absent", item.role, item.count)
	}
	// A byte-identical existing route belongs to the first socket. The second
	// socket receives EEXIST; its cleanup must leave that external entry alone.
	_, first := labProbeFiles(t)
	_, second := labProbeFiles(t)
	if err := l.send(first[0], false); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if e := l.clean(first); e != nil {
			t.Error(e)
		}
	}()
	if err := l.send(second[0], false); err != nil {
		t.Fatal(err)
	}
	if ok, e := probeACK(second[0]); ok || !errors.Is(e, syscall.EEXIST) {
		t.Fatalf("conflict ACK=%v err=%v", ok, e)
	}
	if e := l.clean(second); e != nil {
		t.Fatal(e)
	}
	if ok, e := l.present(false); e != nil || !ok {
		t.Fatalf("foreign identical route lost: %v", e)
	}
}
func replaceProbeRole(role string) []string {
	env := slices.DeleteFunc(os.Environ(), func(s string) bool {
		return len(s) >= len("CAMESH_PROBE_TEST_ROLE=") && s[:len("CAMESH_PROBE_TEST_ROLE=")] == "CAMESH_PROBE_TEST_ROLE="
	})
	return append(env, "CAMESH_PROBE_TEST_ROLE="+role)
}
