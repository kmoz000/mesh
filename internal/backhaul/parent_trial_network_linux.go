//go:build linux

package backhaul

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"time"
)

// LinuxParentNetworkGuard captures the daemon-owned STA's address, bridge
// master and default routes. It restores only missing ownership on that
// interface; an unexpected owner or added route fails closed.
type LinuxParentNetworkGuard struct{}

func (LinuxParentNetworkGuard) Capture(ifname string) (ParentNetworkState, error) {
	if ifname == "" || strings.ContainsAny(ifname, "/ \t\n") {
		return ParentNetworkState{}, ErrParentTrialInvalid
	}
	iface, err := net.InterfaceByName(ifname)
	if err != nil {
		return ParentNetworkState{}, err
	}
	state := ParentNetworkState{Interface: ifname}
	state.Addresses, err = interfaceAddresses(iface)
	if err != nil {
		return ParentNetworkState{}, err
	}
	masterPath, err := os.Readlink(filepath.Join("/sys/class/net", ifname, "master"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return ParentNetworkState{}, err
	}
	if err == nil {
		state.BridgeMaster = filepath.Base(masterPath)
		master, err := net.InterfaceByName(state.BridgeMaster)
		if err != nil {
			return ParentNetworkState{}, err
		}
		state.MasterAddresses, err = interfaceAddresses(master)
		if err != nil {
			return ParentNetworkState{}, err
		}
	}
	for _, family := range []string{"-4", "-6"} {
		out, err := parentIP(family, "route", "show", "default")
		if err != nil {
			return ParentNetworkState{}, err
		}
		for _, line := range strings.Split(out, "\n") {
			fields := strings.Fields(line)
			if len(fields) == 0 {
				continue
			}
			if fields[0] != "default" {
				return ParentNetworkState{}, ErrParentTrialInvalid
			}
			for i := 0; i+1 < len(fields); i++ {
				if fields[i] == "dev" && fields[i+1] == ifname {
					state.DefaultRoutes = append(state.DefaultRoutes, family+":"+strings.Join(fields, " "))
					break
				}
			}
		}
	}
	sort.Strings(state.DefaultRoutes)
	return state, nil
}

func interfaceAddresses(iface *net.Interface) ([]string, error) {
	addrs, err := iface.Addrs()
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(addrs))
	for _, addr := range addrs {
		out = append(out, addr.String())
	}
	sort.Strings(out)
	return out, nil
}

func parentIP(args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "ip", args...).CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("backhaul: ip %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(string(out)))
	}
	return string(out), nil
}

func (g LinuxParentNetworkGuard) Verify(want ParentNetworkState) error {
	got, err := g.Capture(want.Interface)
	if err != nil {
		return err
	}
	if !reflect.DeepEqual(got, want) {
		return errors.New("backhaul: forwarding ownership changed during parent trial")
	}
	return nil
}

func (g LinuxParentNetworkGuard) Restore(want ParentNetworkState) error {
	current, err := g.Capture(want.Interface)
	if err != nil {
		return err
	}
	commands, err := planParentNetworkRestore(want, current)
	if err != nil {
		return err
	}
	for _, command := range commands {
		if _, err := parentIP(command...); err != nil {
			return err
		}
	}
	return g.Verify(want)
}

// planParentNetworkRestore checks all conflicts before generating any write.
// It never removes an address, route or bridge port that another actor added.
func planParentNetworkRestore(want, got ParentNetworkState) ([][]string, error) {
	if want.Interface == "" || want.Interface != got.Interface ||
		got.BridgeMaster != want.BridgeMaster && got.BridgeMaster != "" ||
		!sameStrings(want.MasterAddresses, got.MasterAddresses) ||
		hasExtra(got.Addresses, want.Addresses) ||
		hasExtra(got.DefaultRoutes, want.DefaultRoutes) {
		return nil, errors.New("backhaul: foreign forwarding ownership; cannot restore safely")
	}
	var commands [][]string
	if want.BridgeMaster != "" && got.BridgeMaster == "" {
		commands = append(commands, []string{"link", "set", "dev", want.Interface, "master", want.BridgeMaster})
	}
	for _, addr := range missingStrings(want.Addresses, got.Addresses) {
		commands = append(commands, []string{"address", "add", addr, "dev", want.Interface})
	}
	for _, route := range missingStrings(want.DefaultRoutes, got.DefaultRoutes) {
		family, line, ok := strings.Cut(route, ":")
		if !ok || family != "-4" && family != "-6" {
			return nil, ErrParentTrialInvalid
		}
		fields := strings.Fields(line)
		if len(fields) == 0 || fields[0] != "default" {
			return nil, ErrParentTrialInvalid
		}
		command := append([]string{family, "route", "add"}, fields...)
		commands = append(commands, command)
	}
	return commands, nil
}

func sameStrings(a, b []string) bool {
	return !hasExtra(a, b) && !hasExtra(b, a)
}

func hasExtra(a, b []string) bool {
	for _, value := range a {
		found := false
		for _, other := range b {
			found = found || value == other
		}
		if !found {
			return true
		}
	}
	return false
}

func missingStrings(a, b []string) []string {
	var out []string
	for _, value := range a {
		if !containsString(b, value) {
			out = append(out, value)
		}
	}
	return out
}

func containsString(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}
