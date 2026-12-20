//go:build linux

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParentCapableRootUsesBootScopedPrivateBindingParser(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("root-owned binding test requires root")
	}
	boot, err := os.ReadFile("/proc/sys/kernel/random/boot_id")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "stations.json")
	valid := fmt.Sprintf(`{"boot_id":%q,"stations":[{"node_id":"%s","station_mac":"02:00:00:00:00:01"}]}`,
		strings.TrimSpace(string(boot)), strings.Repeat("a", 32))
	check := func(content string, mode os.FileMode, want bool) {
		t.Helper()
		if err := os.WriteFile(path, []byte(content), mode); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(path, mode); err != nil {
			t.Fatal(err)
		}
		err := runParentCapable([]string{"root", "-bindings", path})
		if (err == nil) != want {
			t.Fatalf("valid=%v mode=%o: %v", want, mode, err)
		}
	}
	check(valid, 0600, true)
	check("{", 0600, false)
	check(strings.Replace(valid, strings.TrimSpace(string(boot)), "previous-boot", 1), 0600, false)
	check(valid, 0644, false)
}

func TestParentCapableRelayReusesStaticForwardAndMeasureChecks(t *testing.T) {
	base := []string{"relay", "-source-ip", "10.77.0.3", "-root-ip", "10.77.0.1",
		"-station-if", "wmbhsta0"}
	if err := runParentCapable(base); err != nil {
		t.Fatal(err)
	}
	validMeasure := append(append([]string(nil), base...), "-measure-ip", "10.77.0.2",
		"-measure-port", "8191", "-measure-path", "/probe.bin", "-measure-bytes", "1048576")
	if err := runParentCapable(validMeasure); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"relay", "-source-ip", "bad", "-root-ip", "10.77.0.1"},
		{"relay", "-source-ip", "10.77.0.1", "-root-ip", "10.77.0.1"},
		append(append([]string(nil), base...), "-measure-ip", "10.77.0.2", "-measure-bytes", "8"),
		append(append([]string(nil), base...), "-measure-ip", "10.77.0.2", "-measure-port", "65536"),
	} {
		if err := runParentCapable(args); err == nil {
			t.Fatalf("accepted invalid static capability: %v", args)
		}
	}
}
