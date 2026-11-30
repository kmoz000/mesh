package main

import (
	"context"
	"crypto/rand"
	"fmt"
	"net"
	"os"
	"os/exec"
	"strconv"
	"syscall"
	"time"
)

// The 2.4 GHz holder keeps the namespace process as a direct child. The
// kernel destroys both ends of the veth when the private network namespace
// exits. No address or firewall exception is installed on the host bridge.
func startPeerEndpoint(stage string) (*exec.Cmd, error) {
	const port = "ca-c-port"
	const leaf = "ca-c-end"
	mac := make(net.HardwareAddr, 6)
	if _, err := rand.Read(mac); err != nil {
		return nil, err
	}
	mac[0] = (mac[0] & 0xfc) | 2
	lifetime := "60"
	if leafTrial(stage) {
		lifetime = "110"
	}
	ns := exec.Command("/bin/sleep", lifetime)
	ns.SysProcAttr = &syscall.SysProcAttr{Cloneflags: syscall.CLONE_NEWNET, Pdeathsig: syscall.SIGKILL}
	if err := ns.Start(); err != nil {
		return nil, err
	}
	ok := false
	defer func() {
		if !ok {
			ns.Process.Kill()
			ns.Wait()
		}
	}()
	pid := strconv.Itoa(ns.Process.Pid)
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	commands := [][]string{
		{"nsenter", "-t", pid, "-n", "ip", "link", "add", "name", leaf, "address", mac.String(), "type", "veth", "peer", "name", port},
		{"nsenter", "-t", pid, "-n", "ip", "link", "set", port, "netns", strconv.Itoa(os.Getpid())},
		{"nsenter", "-t", pid, "-n", "ip", "link", "set", leaf, "up"},
		{"nsenter", "-t", pid, "-n", "ip", "addr", "add", "198.18.54.1/30", "dev", leaf},
		{"nsenter", "-t", pid, "-n", "ip", "addr", "add", "198.18.55.1/30", "dev", leaf},
		{"ip", "link", "set", port, "master", "br-c24w"},
		{"ip", "link", "set", port, "up"},
	}
	if leafTrial(stage) {
		commands = append(commands, []string{"nsenter", "-t", pid, "-n", "ip", "addr", "add", "198.18.56.1/30", "dev", leaf})
	}
	for _, args := range commands {
		if out, err := exec.CommandContext(ctx, args[0], args[1:]...).CombinedOutput(); err != nil {
			return nil, fmt.Errorf("private WDS endpoint setup: %w (%s)", err, out)
		}
	}
	n, err := os.Readlink("/proc/" + pid + "/ns/net")
	if err != nil {
		return nil, err
	}
	it, err := net.InterfaceByName(port)
	if err != nil {
		return nil, err
	}
	base := stage + "/state/endpoint"
	if err := os.WriteFile(base+".new", []byte(fmt.Sprintf("%s %s %d %s\n", pid, n, it.Index, mac)), 0600); err != nil {
		return nil, err
	}
	if err := os.Rename(base+".new", base); err != nil {
		return nil, err
	}
	ok = true
	return ns, nil
}
