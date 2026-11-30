//go:build linux

package main

import (
	"flag"
	"io"
	"testing"
)

func TestControlInterfaceScope(t *testing.T) {
	for _, args := range [][]string{{}, {"-control-interface", "lo"}, {"-control-interface", "ca-absent-vif"}, {"-control-interface="}, {"-control-interface", "a", "-control-interface", "b"}} {
		fs := flag.NewFlagSet("test", flag.ContinueOnError)
		fs.SetOutput(io.Discard)
		name := controlInterfaceFlag(fs)
		err := fs.Parse(args)
		if err == nil {
			_, err = controlIfindex(*name)
		}
		if (err == nil) != (len(args) == 0) {
			t.Fatalf("args=%v err=%v", args, err)
		}
	}
}

func TestForeignUplinkSharedPHY(t *testing.T) {
	mac := [6]byte{2, 0, 2, 0, 2, 0}
	owned := []measuredPeer{{LocalRadio: 2, StaIfName: "sta-b", MAC: mac, Backhaul: true}}
	if !foreignUplink(owned, 2, "sta-a", mac) || foreignUplink(owned, 2, "sta-b", mac) ||
		foreignUplink(owned, 1, "sta-a", mac) || foreignUplink(owned, 2, "sta-a", [6]byte{2, 1}) ||
		foreignUplink(nil, 2, "sta-a", mac) {
		t.Fatal("incorrect ownership for shared PHY station dump")
	}
	owned = append(owned, measuredPeer{LocalRadio: 2, StaIfName: "sta-a", MAC: mac, Backhaul: true})
	if foreignUplink(owned, 2, "sta-a", mac) {
		t.Fatal("excluded explicitly owned station")
	}
}
