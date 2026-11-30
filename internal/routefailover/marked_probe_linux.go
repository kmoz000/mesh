//go:build linux

package routefailover

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	"wantasticmesh/internal/iproute"
)

// A forwarding observation, held in memory only. A restart on a failed
// primary cannot infer the former path from configuration or a default.
type wiredProbePath struct {
	device   wiredDevice
	iface    string
	subnet   netip.Prefix
	gateway  netip.Addr
	endpoint netip.AddrPort
}

func probeGateway(dump, iface string, src, dst netip.Addr) (netip.Addr, error) {
	if !iproute.MatchesLookup(dump, iface, src.String(), dst.String()) {
		return netip.Addr{}, errors.New("unverified wired lookup")
	}
	fields := strings.Fields(strings.SplitN(strings.TrimSpace(dump), "\n", 2)[0])
	var gateway netip.Addr
	for i := 1; i < len(fields); i += 2 {
		if i+1 >= len(fields) {
			return netip.Addr{}, errors.New("incomplete wired lookup")
		}
		switch fields[i] {
		case "from", "src", "dev", "table", "uid":
		case "via":
			var err error
			if gateway.IsValid() {
				return netip.Addr{}, errors.New("ambiguous wired gateway")
			}
			gateway, err = netip.ParseAddr(fields[i+1])
			if err != nil {
				return netip.Addr{}, err
			}
		default:
			return netip.Addr{}, fmt.Errorf("unsupported wired lookup field %q", fields[i])
		}
	}
	if !gateway.Is4() || !gateway.IsGlobalUnicast() || gateway == src {
		return netip.Addr{}, errors.New("missing directly reachable wired gateway")
	}
	return gateway, nil
}

func pinWiredProbe(ctx context.Context, m *Manager, p ServicePolicy) (wiredProbePath, error) {
	var path wiredProbePath
	if err := m.owned(m.cfg.MLO); err != nil {
		return path, err
	}
	iface := m.cfg.MLO
	src := p.PrimarySource
	dst := p.Endpoint
	dump, err := ip("-4", "route", "get", dst.Addr().String(), "from", src.String())
	if err != nil {
		return path, err
	}
	gw, err := probeGateway(dump, iface, src, dst.Addr())
	if err != nil {
		return path, err
	}
	dev, err := net.InterfaceByName(iface)
	if err != nil {
		return path, err
	}
	addrs, err := dev.Addrs()
	if err != nil {
		return path, err
	}
	var subnet netip.Prefix
	for _, a := range addrs {
		v, e := netip.ParsePrefix(a.String())
		if e == nil && v.Addr() == src && v.Contains(gw) {
			if subnet.IsValid() {
				return path, errors.New("ambiguous wired source prefix")
			}
			subnet = v
		}
	}
	if !subnet.IsValid() {
		return path, errors.New("gateway outside retained wired source prefix")
	}
	id, err := readWiredDevice(iface)
	if err != nil {
		return path, err
	}
	path = wiredProbePath{id, iface, subnet, gw, dst}
	if err = path.verify(); err != nil {
		return path, err
	}
	if ok, e := tcpService(ctx, iface, src, dst); e != nil || !ok {
		return path, errors.Join(errors.New("no healthy pre-fault wired service proof"), e)
	}
	again, err := ip("-4", "route", "get", dst.Addr().String(), "from", src.String())
	if err != nil {
		return path, err
	}
	g, err := probeGateway(again, iface, src, dst.Addr())
	if err != nil || g != gw {
		return path, errors.New("wired next hop changed during pin")
	}
	return path, nil
}
func (p wiredProbePath) verify() error {
	d, err := readWiredDevice(p.iface)
	if err != nil || d != p.device {
		return errors.New("pinned wired device changed")
	}
	c, err := os.ReadFile("/sys/class/net/" + p.iface + "/carrier")
	if err != nil || strings.TrimSpace(string(c)) != "1" {
		return errors.New("wired carrier unavailable")
	}
	ops := LinuxOps{}
	owners, err := ops.AddressOwners(p.subnet.Addr().String())
	if err != nil || len(owners) != 1 || owners[0] != p.iface {
		return errors.New("pinned source ownership changed")
	}
	if ok, e := ops.HasAddress(p.iface, p.subnet.String()); e != nil || !ok {
		return errors.New("pinned source prefix changed")
	}
	return nil
}

// A positively validated lookup must show the reserved mark and table as well
// as the original gateway. Unmarked lookups stay under their own policy.
func (p wiredProbePath) probe(ctx context.Context) (ok bool, err error) {
	if err = p.verify(); err != nil {
		return false, err
	}
	var entropy [16]byte
	if _, err = rand.Read(entropy[:]); err != nil {
		return false, err
	}
	number := func(off int) uint32 { return 0x40000000 | (binary.BigEndian.Uint32(entropy[off:]) & 0x3fffffff) }
	table := strconv.FormatUint(uint64(number(0)), 10)
	mark := number(4)
	markText := fmt.Sprintf("0x%x", mark)
	priority := strconv.Itoa(10000 + int(binary.BigEndian.Uint32(entropy[8:])%10000))
	prio, _ := strconv.ParseUint(priority, 10, 32)
	slot := probeSlot{number(0), mark, uint32(prio), number(12)}
	if err := slot.free(); err != nil {
		return false, err
	}
	lease := probeLease{slot.table, slot.mark, slot.priority, slot.metric, p.iface, uint32(p.device.index), p.subnet.Addr(), p.endpoint.Addr(), p.gateway}
	data, e := json.Marshal(lease)
	if e != nil {
		return false, e
	}
	r, e := probeSocket()
	if e != nil {
		return false, e
	}
	defer r.Close()
	u, e := probeSocket()
	if e != nil {
		return false, e
	}
	defer u.Close()
	fds := [2]int{int(r.Fd()), int(u.Fd())}
	watchRead, writerLife, e := os.Pipe()
	if e != nil {
		return false, e
	}
	defer watchRead.Close()
	defer writerLife.Close()
	// This deadline belongs to the parent. If the parent dies the watcher
	// remains independent and is released by the child-lifetime pipe.
	watchCtx, stopWatcher := context.WithTimeout(context.Background(), 12*time.Second)
	defer stopWatcher()
	watcher := exec.CommandContext(watchCtx, "/proc/self/exe", "_wired-probe-watch", string(data))
	watcher.ExtraFiles = []*os.File{r, u, watchRead}
	watcher.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	watchOut, e := watcher.StdoutPipe()
	if e != nil {
		return false, e
	}
	if e = watcher.Start(); e != nil {
		return false, e
	}
	watchRead.Close()
	defer func() {
		writerLife.Close()
		if e := watcher.Wait(); e != nil {
			ok = false
			err = errors.Join(err, fmt.Errorf("probe cleanup watcher: %w", e))
		}
		// If the watcher was interrupted, the surviving agent has the same
		// kernel receipts. It reaps both other processes before cleaning.
		if e := lease.clean(fds); e != nil {
			ok = false
			err = errors.Join(err, e)
		}
	}()
	if status, e := bufio.NewReader(watchOut).ReadString('\n'); e != nil || status != "watching\n" {
		return false, errors.New("private routing watcher unavailable")
	}
	lifetime, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(lifetime, "/proc/self/exe", "_wired-probe-guard", string(data))
	cmd.ExtraFiles = []*os.File{r, u, writerLife}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Pdeathsig: syscall.SIGKILL}
	stdin, e := cmd.StdinPipe()
	if e != nil {
		return false, e
	}
	stdout, e := cmd.StdoutPipe()
	if e != nil {
		return false, e
	}
	var failure strings.Builder
	cmd.Stderr = &failure
	// Linux ties the parent-death signal to the creating OS thread. Keep it
	// alive until Wait reaps the writer. The independent cleanup watcher
	// survives this process and receives EOF even when the writer was stopped.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if e = cmd.Start(); e != nil {
		return false, e
	}
	writerLife.Close()
	defer func() {
		stdin.Close()
		waitErr := cmd.Wait()
		if waitErr != nil {
			ok = false
			err = errors.Join(err, fmt.Errorf("probe guard: %v: %s", waitErr, strings.TrimSpace(failure.String())))
		}

	}()
	line, e := bufio.NewReader(stdout).ReadString('\n')
	if e != nil || line != "ready\n" {
		return false, errors.New("guard failed to establish private probe path")
	}
	src := p.subnet.Addr()
	lookup := func() error {
		dump, e := ip("-4", "route", "get", p.endpoint.Addr().String(), "from", src.String(), "oif", p.iface, "mark", markText)
		if e != nil || !iproute.MatchesLookup(dump, p.iface, src.String(), p.endpoint.Addr().String()) {
			return errors.New("private probe lookup not verified")
		}
		f := strings.Fields(strings.SplitN(dump, "\n", 2)[0])
		pairs := map[string]string{}
		for i := 1; i < len(f); i += 2 {
			switch f[i] {
			case "via", "dev", "mark", "from", "src", "table", "uid":
			default:
				return errors.New("unsupported marked lookup attribute")
			}
			if i+1 >= len(f) || pairs[f[i]] != "" {
				return errors.New("ambiguous marked probe lookup")
			}
			pairs[f[i]] = f[i+1]
		}
		if pairs["mark"] != markText || pairs["table"] != table || pairs["via"] != p.gateway.String() {
			return errors.New("marked lookup differs from the reserved path")
		}
		return nil
	}
	if err := lookup(); err != nil {
		return false, err
	}
	if err = p.verify(); err != nil {
		return false, err
	}
	d := net.Dialer{Timeout: time.Second, LocalAddr: &net.TCPAddr{IP: net.IP(src.AsSlice())}, Control: func(_, _ string, rc syscall.RawConn) error {
		var setErr error
		if e := rc.Control(func(fd uintptr) {
			setErr = syscall.SetsockoptString(int(fd), syscall.SOL_SOCKET, syscall.SO_BINDTODEVICE, p.iface)
			if setErr == nil {
				setErr = syscall.SetsockoptInt(int(fd), syscall.SOL_SOCKET, syscall.SO_MARK, int(mark))
			}
		}); e != nil {
			return e
		}
		return setErr
	}}
	conn, e := d.DialContext(ctx, "tcp4", p.endpoint.String())
	if e != nil {
		return false, e
	}
	conn.Close()
	if err := p.verify(); err != nil {
		return false, err
	}
	if err := lookup(); err != nil {
		return false, err
	}
	return true, nil
}

// A restart on the fallback has no healthy primary observation to pin. Keep
// the ordinary route worker alive and abstain from marked probes in that epoch.
func (m *Manager) wiredReturnCheck(ctx context.Context, p ServicePolicy, out io.Writer, verify func(context.Context, Config) error) serviceCheck {
	if !p.MarkedWiredReturn {
		return tcpService
	}
	path, err := pinWiredProbe(ctx, m, p)
	if err != nil {
		fmt.Fprintln(out, "wired_return_probe_unavailable:", err)
		return tcpService
	}
	fmt.Fprintln(out, "wired_return_probe_path_pinned")
	return func(ctx context.Context, iface string, src netip.Addr, dst netip.AddrPort) (bool, error) {
		if m.Selected() != m.cfg.Single || iface != m.cfg.MLO || src != p.PrimarySource || dst != p.Endpoint {
			return tcpService(ctx, iface, src, dst)
		}
		if err := verify(ctx, m.cfg); err != nil {
			return false, err
		}
		ok, err := tcpService(ctx, iface, src, dst)
		if err == nil {
			return ok, nil
		}
		ok, err = path.probe(ctx)
		if ok && err == nil {
			fmt.Fprintln(out, "marked_wired_return_tcp_verified")
		}
		return ok, err
	}
}
