//go:build linux

package backhaul

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"syscall"
	"time"
)

func vendorVIFCommand(tool string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	run := func(program string, argv ...string) ([]byte, error) {
		cmd := exec.CommandContext(ctx, program, argv...)
		cmd.Env = []string{"PATH=/usr/sbin:/usr/bin:/sbin:/bin"}
		return cmd.CombinedOutput()
	}
	raw, err := run(tool, args...)
	if errors.Is(err, syscall.ENOEXEC) {
		raw, err = run("/bin/sh", append([]string{tool}, args...)...)
	}
	return strings.TrimSpace(string(raw)), err
}

// ConfigureQSDKMultiAPStation sets and reads back the vendor four-address and
// Multi-AP settings. The caller must have verified ownership of the station VIF.
func ConfigureQSDKMultiAPStation(iface string) error {
	return configureQSDKBackhaulSTA(iface, findTool("cfg80211tool"), findTool("cfg80211tool_mesh"), vendorVIFCommand)
}

func configureQSDKBackhaulSTA(iface, driver, mesh string, run func(string, ...string) (string, error)) error {
	if driver == "" || mesh == "" {
		return errors.New("backhaul: missing QSDK Multi-AP control utility")
	}
	for _, setting := range []struct{ tool, field, value string }{
		{driver, "wds", "1"}, {mesh, "map", "1"}, {mesh, "MapBSSType", "128"},
	} {
		if _, err := run(setting.tool, iface, setting.field, setting.value); err != nil {
			return fmt.Errorf("backhaul: QSDK station %s: %w", setting.field, err)
		}
		read := "get_" + setting.field
		raw, err := run(setting.tool, iface, read)
		matched := false
		for _, line := range strings.Split(raw, "\n") {
			key, value, ok := strings.Cut(line, ":")
			names := strings.Fields(key)
			if !ok || len(names) == 0 || names[len(names)-1] != read {
				continue
			}
			if len(names) > 2 || (len(names) == 2 && names[0] != iface) || matched || strings.TrimSpace(value) != setting.value {
				return fmt.Errorf("backhaul: QSDK station did not confirm %s", setting.field)
			}
			matched = true
		}
		if err != nil || !matched {
			return fmt.Errorf("backhaul: missing QSDK station %s readback", setting.field)
		}
	}
	return nil
}
