package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"

	"strconv"
	"strings"
	"syscall"
	"time"

	"wantasticmesh/internal/iproute"
	"wantasticmesh/internal/rpsplan"
)

// The parent keeps the lock and pinned queue descriptors until the worker has
// exited and restoration is verified. The worker can restore independently if
// the controller dies; the controller can restore if the worker dies.
type rpsLease struct {
	Interface string
	Index     int
	Online    []int
	Mask      string
	Names     []string
}

func queueMask(f *os.File) (string, error) {
	var buf [4096]byte
	n, err := f.ReadAt(buf[:], 0)
	if err != nil && err != io.EOF {
		return "", err
	}
	raw := strings.ReplaceAll(strings.TrimSpace(string(buf[:n])), ",", "")
	mask, ok := new(big.Int).SetString(raw, 16)
	if !ok || mask.Sign() < 0 || n == len(buf) {
		return "", errors.New("invalid queue mask")
	}
	return mask.Text(16), nil
}
func setQueue(f *os.File, before, value string) error {
	old, err := queueMask(f)
	if err != nil {
		return err
	}
	if old != before {
		return fmt.Errorf("%s now has foreign mask %s", f.Name(), old)
	}
	_, writeErr := f.WriteAt([]byte(value+"\n"), 0)
	got, err := queueMask(f)
	want := strings.TrimLeft(strings.ReplaceAll(value, ",", ""), "0")
	if want == "" {
		want = "0"
	}
	if err != nil || got != want {
		return errors.Join(fmt.Errorf("%s readback %q, wanted %s", f.Name(), got, want), writeErr, err)
	}
	return nil
}
func (l rpsLease) restore(files []*os.File, attempted []bool) error {
	var result error
	mask := strings.TrimLeft(strings.ReplaceAll(l.Mask, ",", ""), "0")
	for i, f := range files {
		if !attempted[i] {
			continue
		}
		got, err := queueMask(f)
		if err == nil && got != "0" {
			err = setQueue(f, mask, "0")
		}
		result = errors.Join(result, err)
	}
	return result
}
func (l rpsLease) validate(files []*os.File) error {
	dev, err := net.InterfaceByName(l.Interface)
	if err != nil || dev.Index != l.Index || dev.Flags&net.FlagUp == 0 {
		return errors.New("wireless interface changed")
	}
	base := filepath.Join("/sys/class/net", dev.Name)
	if _, err := os.Stat(filepath.Join(base, "phy80211")); err != nil {
		return errors.New("wireless data interface required")
	}
	snap, err := rpsplan.Collect(dev.Name)
	if err != nil {
		return err
	}
	if snap.Ifindex != l.Index || !slices.Equal(snap.Online, l.Online) || len(snap.Queues) != len(files) || len(files) != len(l.Names) {
		return errors.New("queue set or CPU topology changed")
	}
	for i, name := range l.Names {
		if _, ok := snap.Queues[name]; !ok {
			return errors.New("queue removed")
		}
		dir := filepath.Join(base, "queues", name)
		flow, err := os.ReadFile(filepath.Join(dir, "rps_flow_cnt"))
		if err != nil || strings.TrimSpace(string(flow)) != "0" {
			return errors.New("queue has unavailable or configured RFS")
		}
		live, err := os.Stat(filepath.Join(dir, "rps_cpus"))
		if err != nil {
			return err
		}
		pinned, err := files[i].Stat()
		if err != nil || !os.SameFile(live, pinned) {
			return errors.New("queue instance changed")
		}
	}
	return nil
}

// Private subprocess entry. File descriptors 3.. are the inherited Linux
// queue files. Stdin is a liveness pipe; stdout records each attempted write.
func rpsWorker(args []string) (result error) {
	signal.Ignore(syscall.SIGPIPE) // retain the rollback defer if the parent goes away
	if len(args) != 2 || os.Geteuid() != 0 {
		return errors.New("invalid queue worker invocation")
	}
	var l rpsLease
	if err := json.Unmarshal([]byte(args[0]), &l); err != nil {
		return err
	}
	duration, err := time.ParseDuration(args[1])
	if err != nil || duration < time.Second || duration > 2*time.Minute || len(l.Names) == 0 {
		return errors.New("invalid queue lease")
	}
	files := make([]*os.File, len(l.Names))
	attempted := make([]bool, len(files))
	for i := range files {
		files[i] = os.NewFile(uintptr(3+i), l.Names[i])
		if files[i] == nil {
			return errors.New("missing queue descriptor")
		}
	}
	if err = l.validate(files); err != nil {
		return err
	}
	defer func() { result = errors.Join(result, l.restore(files, attempted)) }()
	done := make(chan struct{})
	go func() { _, _ = io.Copy(io.Discard, os.Stdin); close(done) }()
	timer := time.NewTimer(duration)
	defer timer.Stop()
	for i, f := range files {
		select {
		case <-done:
			return nil
		case <-timer.C:
			return nil
		default:
		}
		current, err := queueMask(f)
		if err != nil || current != "0" {
			return errors.New("queue is no longer at its unconfigured baseline")
		}
		if _, err = fmt.Fprintln(os.Stdout, "attempt", i); err != nil {
			return err
		}
		attempted[i] = true
		if err = setQueue(f, "0", l.Mask); err != nil {
			return err
		}
	}
	if _, err = fmt.Fprintln(os.Stdout, "active"); err != nil {
		return err
	}
	select {
	case <-done:
	case <-timer.C:
	}
	return nil
}

type rpsProbe struct {
	source         netip.Addr
	service        netip.AddrPort
	port, routeDev string
}

func (p rpsProbe) check(ctx context.Context) (time.Duration, error) {
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	run := func(cmd string, args ...string) ([]byte, error) {
		return exec.CommandContext(ctx, cmd, args...).Output()
	}
	src, dst := p.source.String(), p.service.Addr().String()
	route, err := run("ip", "-4", "route", "get", dst, "from", src)
	if err != nil {
		return 0, err
	}
	if !iproute.MatchesLookup(string(route), p.routeDev, src, dst) || (p.routeDev != p.port && !iproute.BridgeEgress(string(route), src, dst, p.routeDev, p.port, run)) {
		return 0, errors.New("source-bound route no longer selects the wireless VAP")
	}
	d := net.Dialer{LocalAddr: &net.TCPAddr{IP: net.IP(p.source.AsSlice())}, Control: func(_, _ string, c syscall.RawConn) error {
		var bindErr error
		if err := c.Control(func(fd uintptr) {
			bindErr = syscall.SetsockoptString(int(fd), syscall.SOL_SOCKET, syscall.SO_BINDTODEVICE, p.routeDev)
		}); err != nil {
			return err
		}
		return bindErr
	}}
	start := time.Now()
	c, err := d.DialContext(ctx, "tcp4", p.service.String())
	elapsed := time.Since(start)
	if err != nil {
		return 0, err
	}
	_ = c.Close()
	return elapsed, nil
}

// Select the local probe address from the live route when the operator has
// supplied only the remote service. The caller still checks the source-bound
// route and the actual wireless bridge port before any queue change.
func resolveRPSProbe(ctx context.Context, port, source, routeDev string, service netip.AddrPort, path parentSourceProbe) (rpsProbe, error) {
	if !validDiscoveryPath(service.Addr(), port) || service.Port() == 0 {
		return rpsProbe{}, errors.New("wireless interface and unicast IPv4 service required")
	}
	if source == "" {
		lookup, cancel := context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
		destination := service.Addr().String()
		route, err := path.run(lookup, "ip", "-4", "route", "get", destination)
		if err != nil {
			return rpsProbe{}, fmt.Errorf("service route lookup: %w", err)
		}
		local, device, err := parentRouteSource(string(route), destination)
		if err != nil {
			return rpsProbe{}, err
		}
		master, err := path.master(port)
		if err != nil {
			return rpsProbe{}, err
		}
		expected := port
		if master != "" {
			expected = master
		}
		if device != expected || (routeDev != "" && routeDev != device) {
			return rpsProbe{}, errors.New("service route differs from the selected wireless interface or bridge")
		}
		addresses, err := path.run(lookup, "ip", "-4", "-o", "addr", "show", "dev", device)
		if err != nil || !parentSourceIsLocal(string(addresses), local) {
			return rpsProbe{}, errors.New("service route source is not assigned on the selected interface")
		}
		source, routeDev = local, device
	}
	src, err := netip.ParseAddr(source)
	if err != nil || !src.Is4() || !src.IsGlobalUnicast() || src == service.Addr() {
		return rpsProbe{}, errors.New("distinct local and remote unicast IPv4 addresses required")
	}
	if routeDev == "" {
		routeDev = port
	}
	return rpsProbe{source: src, service: service, port: port, routeDev: routeDev}, nil
}

func radioRPSTrial(args []string) error {
	fs := flag.NewFlagSet("radio rps-trial", flag.ContinueOnError)
	window := fs.Duration("window", 6*time.Second, "live CPU sampling window")
	duration := fs.Duration("duration", 20*time.Second, "maximum time with temporary queue steering (1s–2m)")
	budget := fs.Duration("latency-budget", 0, "maximum TCP connection time for the service probe")
	source := fs.String("source", "", "local IPv4 address (default: discover from the service route)")
	endpoint := fs.String("service", "", "peer service IPv4:port for independent TCP probes")
	routeDev := fs.String("route-dev", "", "source interface, or bridge carrying the selected wireless port")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 1 || *budget <= 0 || *budget > time.Second || *duration < time.Second || *duration > 2*time.Minute || os.Geteuid() != 0 {
		return errors.New("supply a valid latency budget, duration, service and wireless interface as root")
	}
	dst, err := netip.ParseAddrPort(*endpoint)
	if err != nil {
		return err
	}
	name := fs.Arg(0)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	probe, err := resolveRPSProbe(ctx, name, *source, *routeDev, dst, liveParentSourceProbe())
	if err != nil {
		return err
	}
	p, err := rpsplan.PlanFor(ctx, name, *window)
	if err != nil {
		return err
	}
	if err = json.NewEncoder(os.Stdout).Encode(p); err != nil {
		return err
	}
	if p.Status != "candidate" {
		return nil
	}
	// A pre-existing service outage cannot authorize an attribution to the VAP.
	for i := 0; i < 3; i++ {
		rtt, err := probe.check(ctx)
		if err != nil {
			return err
		}
		if rtt > *budget {
			return errors.New("baseline already exceeds the connection latency budget")
		}
	}
	return executeRPSTrial(ctx, p, *duration, *budget, probe.check)
}

func executeRPSTrial(ctx context.Context, p rpsplan.Plan, duration, budget time.Duration, probe func(context.Context) (time.Duration, error)) (result error) {
	l := rpsLease{Interface: p.Interface, Index: p.Ifindex, Mask: p.CandidateMask, Online: p.Online}
	base := filepath.Join("/sys/class/net", p.Interface)
	lock, err := os.Open(base)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err = syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return fmt.Errorf("queue trial already owned or lock unavailable: %w", err)
	}
	files := make([]*os.File, 0, len(p.QueuePaths))
	for _, path := range p.QueuePaths {
		f, err := os.OpenFile(path, os.O_RDWR, 0)
		if err != nil {
			return err
		}
		defer f.Close()
		files = append(files, f)
		l.Names = append(l.Names, filepath.Base(filepath.Dir(path)))
	}
	if err = l.validate(files); err != nil {
		return err
	}
	receipt, err := json.Marshal(l)
	if err != nil {
		return err
	}
	cmd := exec.Command("/proc/self/exe", "radio", "_rps-worker", string(receipt), duration.String())
	cmd.ExtraFiles = append(slices.Clone(files), lock) // retain the flock across parent termination
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	cmd.Stderr = os.Stderr
	life, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	defer life.Close()
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err = cmd.Start(); err != nil {
		return err
	}
	attempted := make([]bool, len(files))
	active := make(chan struct{}, 1)
	exit := make(chan error, 1)
	go func() {
		scanner := bufio.NewScanner(out)
		for scanner.Scan() {
			msg := scanner.Text()
			if msg == "active" {
				active <- struct{}{}
				continue
			}
			i, e := strconv.Atoi(strings.TrimPrefix(msg, "attempt "))
			if e == nil && i >= 0 && i < len(files) {
				attempted[i] = true
			}
		}
		exit <- errors.Join(scanner.Err(), cmd.Wait())
	}()
	waited := false
	defer func() {
		_ = life.Close()
		if !waited {
			result = errors.Join(result, <-exit)
		}
		restoreErr := l.restore(files, attempted)
		result = errors.Join(result, restoreErr)
		if restoreErr == nil {
			fmt.Println("rps queues restored")
		}
	}()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case err = <-exit:
		waited = true
		return err
	case <-active:
	}
	fmt.Printf("rps active interface=%s mask=%s\n", p.Interface, p.CandidateMask)
	ticker := time.NewTicker(200 * time.Millisecond)
	defer ticker.Stop()
	var history rpsLatencyWindow
	var nextCheck time.Time
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case err = <-exit:
			waited = true
			return err
		case <-ticker.C:
			rtt, e := probe(ctx)
			if e != nil {
				return fmt.Errorf("service unavailable; restoring: %w", e)
			}
			if history.exceeds(rtt, budget) {
				return fmt.Errorf("two or more of five service connections exceeded %s; restoring", budget)
			}
			if time.Now().After(nextCheck) {
				if e = l.validate(files); e != nil {
					return e
				}
				nextCheck = time.Now().Add(time.Second)
			}
		}
	}
}

// Require two over-budget samples in a full rolling window. A connection
// failure bypasses this filter and releases steering immediately.
type rpsLatencyWindow struct {
	over   [5]bool
	n, pos int
}

func (w *rpsLatencyWindow) exceeds(rtt, budget time.Duration) bool {
	w.over[w.pos] = rtt > budget
	w.pos = (w.pos + 1) % len(w.over)
	if w.n < len(w.over) {
		w.n++
	}
	if w.n < len(w.over) {
		return false
	}
	count := 0
	for _, over := range w.over {
		if over {
			count++
		}
	}
	return count >= 2
}
