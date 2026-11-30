//go:build linux

package routedclient

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Run only in a disposable privileged Linux container. It checks iproute2
// and iptables syntax against a real kernel without touching a router.
func TestLinuxOpsDisposable(t *testing.T) {
	if os.Getenv("WMESH_ROUTEDCLIENT_DISPOSABLE") != "1" {
		t.Skip("requires disposable privileged container")
	}
	cmd := func(args ...string) {
		t.Helper()
		out, err := exec.Command("ip", args...).CombinedOutput()
		if err != nil {
			t.Fatalf("ip %v: %v: %s", args, err, out)
		}
	}
	cmd("link", "add", "rcroot", "type", "veth", "peer", "name", "rcrelay")
	t.Cleanup(func() { _ = exec.Command("ip", "link", "del", "rcroot").Run() })
	cmd("link", "add", "rcclient", "type", "dummy")
	t.Cleanup(func() { _ = exec.Command("ip", "link", "del", "rcclient").Run() })
	cmd("addr", "add", "10.98.98.1/30", "dev", "rcroot")
	cmd("addr", "add", "10.98.98.2/30", "dev", "rcrelay")
	cmd("link", "set", "rcroot", "up")
	cmd("link", "set", "rcrelay", "up")
	cmd("link", "set", "rcclient", "up")
	now := time.Now()
	e := fixture(now)
	e.RootBackhaulIf, e.RelayBackhaulIf, e.RelayClientIf = "rcroot", "rcrelay", "rcclient"
	p, err := Build(now, 3*time.Second, e)
	if err != nil {
		t.Fatal(err)
	}
	o := LinuxOps{}
	for _, object := range []Object{ReturnRoute, OutboundRule, InboundRule} {
		if state, err := o.State(p, "labowner", object); err != nil || state != Absent {
			t.Fatalf("initial state %d: %d %v", object, state, err)
		}
		if err := o.Add(p, "labowner", object); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = o.Remove(p, "labowner", object) })
		if state, err := o.State(p, "labowner", object); err != nil || state != Owned {
			out, _ := exec.Command("ip", "-4", "route", "show", "exact", p.RootReturnPrefix.String()).CombinedOutput()
			t.Fatalf("owned state %d: %d %v route=%q", object, state, err, out)
		}
		if object == OutboundRule {
			broad := []string{"FORWARD", "-m", "comment", "--comment", ruleTag("labowner", object), "-j", "ACCEPT"}
			if _, err := runLinux("iptables", append([]string{"-I", "FORWARD", "1"}, broad[1:]...)...); err != nil {
				t.Fatal(err)
			}
			if state, err := o.State(p, "labowner", object); err != nil || state != Foreign {
				t.Fatalf("duplicate tagged broad rule hidden: %d %v", state, err)
			}
			if err := o.Remove(p, "labowner", object); !errors.Is(err, ErrConflict) {
				t.Fatalf("deleted amid tagged drift: %v", err)
			}
			if _, err := runLinux("iptables", append([]string{"-D"}, broad...)...); err != nil {
				t.Fatal(err)
			}
		}
		if err := o.Remove(p, "labowner", object); err != nil {
			t.Fatal(err)
		}
		if state, err := o.State(p, "labowner", object); err != nil || state != Absent {
			t.Fatalf("removed state %d: %d %v", object, state, err)
		}
	}
}

func TestRouteOwnershipLineRequiresAllExactAttributes(t *testing.T) {
	p, err := Build(time.Now(), 3*time.Second, fixture(time.Now()))
	if err != nil {
		t.Fatal(err)
	}
	owner := "node42"
	line := p.RootReturnPrefix.String() + " via " + p.RootReturnVia.String() +
		" dev " + p.RootReturnIf + " proto 242 metric " + routeMetric(owner)
	if !exactRouteLine(line, p, owner) {
		t.Fatal("exact owned route rejected")
	}
	for _, bad := range []string{
		strings.Replace(line, "proto 242", "proto static", 1),
		strings.Replace(line, "metric "+routeMetric(owner), "metric 1", 1),
		strings.Replace(line, "via "+p.RootReturnVia.String(), "via 10.98.98.3", 1),
		strings.Replace(line, "dev "+p.RootReturnIf, "dev eth0", 1),
	} {
		if exactRouteLine(bad, p, owner) {
			t.Fatalf("foreign route accepted: %q", bad)
		}
	}
}

func TestRuleTagCountsExactOwnerAndDirection(t *testing.T) {
	listing := "-A FORWARD -m comment --comment wmesh-routed:node42:out -j ACCEPT\n" +
		"-A FORWARD -m comment --comment \"wmesh-routed:node42:in\" -j ACCEPT\n" +
		"-A FORWARD -m comment --comment wmesh-routed:node420:out -j ACCEPT\n"
	if ownerRuleCount(listing, ruleTag("node42", OutboundRule)) != 1 ||
		ownerRuleCount(listing, ruleTag("node42", InboundRule)) != 1 {
		t.Fatal("owner tag matched another owner or direction")
	}
}

func TestFileStoreRoundTripAndNoOverwrite(t *testing.T) {
	dir := t.TempDir()
	store := FileStore{Path: filepath.Join(dir, "owner.json")}
	now := time.Now()
	p, err := Build(now, 3*time.Second, fixture(now))
	if err != nil {
		t.Fatal(err)
	}
	want := Intent{Role: Root, Owner: "node42", Plan: p}
	if err := store.Save(want); err != nil {
		t.Fatal(err)
	}
	got, exists, err := store.Load()
	if err != nil || !exists || got != want {
		t.Fatalf("intent readback=%+v exists=%v err=%v", got, exists, err)
	}
	if err := store.Save(Intent{Role: Relay, Owner: "other"}); err == nil {
		t.Fatal("overwrote ownership")
	}
	if err := os.Chmod(store.Path, 0644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.Load(); err == nil {
		t.Fatal("accepted world-readable ownership record")
	}
	if err := os.Chmod(store.Path, 0600); err != nil {
		t.Fatal(err)
	}
	if err := store.Clear(); err != nil {
		t.Fatal(err)
	}
	if _, exists, err := store.Load(); err != nil || exists {
		t.Fatalf("ownership persisted after clear: %v %v", exists, err)
	}
}

func TestFileStoreRejectsSymlinkAndWritableDirectory(t *testing.T) {
	dir := t.TempDir()
	store := FileStore{Path: filepath.Join(dir, "owner.json")}
	other := filepath.Join(dir, "other.json")
	if err := os.WriteFile(other, []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(other, store.Path); err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.Load(); err == nil {
		t.Fatal("followed symlink intent")
	}
	if err := store.Clear(); err == nil {
		t.Fatal("cleared symlink intent")
	}
	if err := os.Remove(store.Path); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0777); err != nil {
		t.Fatal(err)
	}
	if err := store.Save(Intent{Role: Root, Owner: "node42"}); err == nil {
		t.Fatal("wrote into untrusted intent directory")
	}
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(t.TempDir(), "alias")
	if err := os.Symlink(dir, alias); err != nil {
		t.Fatal(err)
	}
	if err := (FileStore{Path: filepath.Join(alias, "owner.json")}).Save(Intent{Role: Root, Owner: "node42"}); err == nil {
		t.Fatal("wrote through symlinked directory")
	}
}
