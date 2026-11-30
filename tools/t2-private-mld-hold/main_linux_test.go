package main

import (
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"syscall"
	"testing"
	"time"

	"wantasticmesh/internal/nl80211"
)

// Run with a dedicated hwsim PHY. No interface is created without a positive
// kernel driver match. QSDK parent binding cannot be emulated by hwsim.
func TestMemberSocketCrashCut(t *testing.T) {
	text := os.Getenv("CAMESH_PRIVATE_MLD_HWSIM")
	if text == "" {
		t.Skip("requires dedicated OpenWrt hwsim")
	}
	phy, e := strconv.Atoi(text)
	if e != nil {
		t.Fatal(e)
	}
	driver, e := filepath.EvalSymlinks(fmt.Sprintf("/sys/class/ieee80211/phy%d/device/driver", phy))
	if e != nil || filepath.Base(driver) != "mac80211_hwsim" {
		t.Fatal("requires hwsim")
	}
	c, e := nl80211.Open()
	if e != nil {
		t.Fatal(e)
	}
	defer c.Close()
	if os.Getenv("CAMESH_MLD_CRASH_CHILD") == "1" {
		var e error
		if os.Getenv("CAMESH_PRIVATE_MLD_EXACT") == "1" {
			_, _, e = c.NewOwnedQSDKMLDStation(phy, "cmcut5", "cmparent")
		} else {
			_, _, e = c.NewOwnedInterface(phy, "cmcut5", nl80211.InterfaceTypeStation)
		}
		if e != nil {
			t.Fatal(e)
		}
		// Stop after kernel NEW and before any durable member receipt.
		if e := syscall.Kill(os.Getpid(), syscall.SIGSTOP); e != nil {
			t.Fatal(e)
		}
		t.Fatal("stopped child unexpectedly continued")
	}
	for _, s := range []string{"cmcut5", "cmparent"} {
		if _, e := net.InterfaceByName(s); e == nil {
			t.Fatalf("occupied %s", s)
		}
	}
	parent, _, e := c.NewOwnedInterface(phy, "cmparent", nl80211.InterfaceTypeStation)
	if e != nil {
		t.Fatal(e)
	}
	// Verify how this upstream kernel interprets the exact vendor NEW.
	// It cannot qualify the QSDK ABI without a true parent/master relation.
	vendor, e := nl80211.Open()
	if e != nil {
		t.Fatal(e)
	}
	member, _, attempt := vendor.NewOwnedQSDKMLDStation(phy, "cmcut5", "cmparent")
	if attempt == nil {
		if _, e := os.Stat("/sys/class/net/cmcut5/master"); !os.IsNotExist(e) {
			t.Fatal("unexpected MLD parent on hwsim", e)
		}
		t.Logf("exact QSDK NEW returned an unbound ifindex %d, parent verification refuses it", member.Ifindex)
	} else {
		t.Logf("upstream kernel refused exact QSDK NEW: %v", attempt)
	}
	vendor.Close()
	for until := time.Now().Add(time.Second); ; {
		_, err := net.InterfaceByName("cmcut5")
		if err != nil {
			break
		}
		if time.Now().After(until) {
			t.Fatal("unqualified test member remained")
		}
		time.Sleep(20 * time.Millisecond)
	}
	for _, replace := range []bool{false, true} {
		func() {
			cmd := exec.Command(os.Args[0], "-test.run", "^TestMemberSocketCrashCut$")
			cmd.Env = append(os.Environ(), "CAMESH_MLD_CRASH_CHILD=1")
			if attempt == nil {
				cmd.Env = append(cmd.Env, "CAMESH_PRIVATE_MLD_EXACT=1")
			}
			cmd.Stderr = os.Stderr
			if e := cmd.Start(); e != nil {
				t.Fatal(e)
			}
			defer func() {
				if cmd.ProcessState == nil {
					_ = cmd.Process.Kill()
					_ = cmd.Wait()
				}
			}()
			deadline := time.Now().Add(3 * time.Second)
			var original *net.Interface
			for time.Now().Before(deadline) {
				original, _ = net.InterfaceByName("cmcut5")
				if original != nil {
					break
				}
				time.Sleep(20 * time.Millisecond)
			}
			if original == nil {
				t.Fatal("no socket-owned member")
			}
			var foreign nl80211.Interface
			other, e := nl80211.Open()
			if e != nil {
				t.Fatal(e)
			}
			defer other.Close()
			if replace {
				if e := c.DeleteInterface(original.Index); e != nil {
					t.Fatal(e)
				}
				foreign, _, e = other.NewOwnedInterface(phy, "cmcut5", nl80211.InterfaceTypeStation)
				if e != nil || foreign.Ifindex == original.Index {
					t.Fatal("replacement setup", e)
				}
			}
			if e := cmd.Process.Kill(); e != nil {
				t.Fatal(e)
			}
			var status *exec.ExitError
			if e := cmd.Wait(); !errors.As(e, &status) {
				t.Fatal("child termination", e)
			}
			for until := time.Now().Add(time.Second); ; {
				got, _ := net.InterfaceByName("cmcut5")
				if !replace && got == nil || replace && got != nil && got.Index == foreign.Ifindex {
					break
				}
				if time.Now().After(until) {
					t.Fatal("socket cleanup changed foreign identity or leaked owned member")
				}
				time.Sleep(20 * time.Millisecond)
			}
			i, e := net.InterfaceByName("cmparent")
			if e != nil || i.Index != parent.Ifindex {
				t.Fatal("independent retained interface lost")
			}
			t.Logf("SIGKILL without receipt: retained ifindex %d survived, foreign replacement preserved=%t", parent.Ifindex, replace)
		}()
	}
}
