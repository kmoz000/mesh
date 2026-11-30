//go:build linux

package routedclient

import (
	"context"
	"errors"
	"fmt"
	"hash/fnv"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

// LinuxOps mutates only the dedicated route and two scoped firewall rules.
// The caller must still supply independent association, DHCP and policy proof.
type LinuxOps struct{}

const routeProtocol = "242"

func routeMetric(owner string) string {
	h := fnv.New32a()
	_, _ = h.Write([]byte(owner))
	return strconv.Itoa(40000 + int(h.Sum32()%20000))
}

func runLinux(name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, name, args...).CombinedOutput()
	if err != nil {
		return string(out), fmt.Errorf("routedclient: %s %v: %w: %s", name, args, err, strings.TrimSpace(string(out)))
	}
	return string(out), nil
}

func routeArgs(p Plan, owner string) []string {
	return []string{p.RootReturnPrefix.String(), "via", p.RootReturnVia.String(),
		"dev", p.RootReturnIf, "proto", routeProtocol, "metric", routeMetric(owner)}
}

func ruleArgs(p Plan, owner string, object Object) []string {
	args := []string{"FORWARD"}
	if object == OutboundRule {
		args = append(args, "-i", p.RelayClientIf, "-o", p.RelayBackhaulIf,
			"-s", p.RelayClientLAN.String())
	} else {
		args = append(args, "-i", p.RelayBackhaulIf, "-o", p.RelayClientIf,
			"-d", p.RelayClientLAN.String())
	}
	return append(args, "-m", "comment", "--comment", ruleTag(owner, object), "-j", "ACCEPT")
}

func ruleTag(owner string, object Object) string {
	if object == OutboundRule {
		return "wmesh-routed:" + owner + ":out"
	}
	return "wmesh-routed:" + owner + ":in"
}

func (LinuxOps) State(p Plan, owner string, object Object) (ObjectState, error) {
	if object == ReturnRoute {
		out, err := runLinux("ip", "-4", "route", "show", "exact", p.RootReturnPrefix.String())
		if err != nil {
			return Absent, err
		}
		lines := strings.Split(strings.TrimSpace(out), "\n")
		if len(lines) == 1 && lines[0] == "" {
			return Absent, nil
		}
		if len(lines) != 1 || !exactRouteLine(lines[0], p, owner) {
			return Foreign, nil
		}
		return Owned, nil
	}
	if object != OutboundRule && object != InboundRule {
		return Absent, errors.New("routedclient: invalid object")
	}
	args := append([]string{"-C"}, ruleArgs(p, owner, object)...)
	_, err := runLinux("iptables", args...)
	exact := err == nil
	var exit *exec.ExitError
	if err != nil && (!errors.As(err, &exit) || exit.ExitCode() != 1) {
		return Absent, err
	}
	// An exact -C can hide a second, broader rule with the same owner tag.
	// A missing -C can hide a drifted rule. Never clear ownership in either
	// case; require manual reconciliation rather than leaving an accept behind.
	listing, err := runLinux("iptables", "-S", "FORWARD")
	if err != nil {
		return Absent, err
	}
	count := ownerRuleCount(listing, ruleTag(owner, object))
	if exact && count == 1 {
		return Owned, nil
	}
	if count != 0 {
		return Foreign, nil
	}
	return Absent, nil
}

func ownerRuleCount(listing, tag string) int {
	count := 0
	for _, line := range strings.Split(listing, "\n") {
		fields := strings.Fields(line)
		for i := 0; i+1 < len(fields); i++ {
			if fields[i] == "--comment" && strings.Trim(fields[i+1], `"`) == tag {
				count++
				break
			}
		}
	}
	return count
}

func exactRouteLine(line string, p Plan, owner string) bool {
	f := strings.Fields(line)
	if len(f) == 0 || f[0] != p.RootReturnPrefix.String() {
		return false
	}
	want := map[string]string{"via": p.RootReturnVia.String(), "dev": p.RootReturnIf,
		"proto": routeProtocol, "metric": routeMetric(owner)}
	for i := 1; i+1 < len(f); i++ {
		if value, ok := want[f[i]]; ok {
			if f[i+1] != value {
				return false
			}
			delete(want, f[i])
			i++
		}
	}
	return len(want) == 0
}

func (o LinuxOps) Add(p Plan, owner string, object Object) error {
	state, err := o.State(p, owner, object)
	if err != nil {
		return err
	}
	if state != Absent {
		return ErrConflict
	}
	if object == ReturnRoute {
		_, err = runLinux("ip", append([]string{"-4", "route", "add"}, routeArgs(p, owner)...)...)
		return err
	}
	args := append([]string{"-I", "FORWARD", "1"}, ruleArgs(p, owner, object)[1:]...)
	_, err = runLinux("iptables", args...)
	return err
}

func (o LinuxOps) Remove(p Plan, owner string, object Object) error {
	state, err := o.State(p, owner, object)
	if err != nil || state == Absent {
		return err
	}
	if state != Owned {
		return ErrConflict
	}
	if object == ReturnRoute {
		_, err = runLinux("ip", append([]string{"-4", "route", "del"}, routeArgs(p, owner)...)...)
		return err
	}
	args := append([]string{"-D"}, ruleArgs(p, owner, object)...)
	_, err = runLinux("iptables", args...)
	return err
}
