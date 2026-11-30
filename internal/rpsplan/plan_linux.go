//go:build linux

// Package rpsplan makes read-only, workload-bound receive steering proposals.
// It never writes a queue mask or treats a proposal as latency qualification.
package rpsplan

import (
	"context"
	"errors"
	"fmt"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	MinWindow = 4 * time.Second
	MaxWindow = 12 * time.Second
	// Conservative, device-independent gates. These detect a concentrated
	// packet-processing limit; they do not predict a throughput or RTT gain.
	hotBusy               = .85
	hotSoftIRQ            = .75
	spareBusy             = .60
	spareSoftIRQ          = .25
	minRXBytesPerSecond   = 1 << 20
	minProcessedPerSecond = 1000
)

type CPUCounters struct {
	Stat      []uint64
	NetRX     uint64
	Processed uint64
	Dropped   uint64
	Squeezed  uint64
}

type Snapshot struct {
	UptimeMS float64
	Ifindex  int
	Online   []int
	Queues   map[string]string // rx queue name -> current rps_cpus mask
	RXBytes  uint64
	TXBytes  uint64
	CPUs     map[int]CPUCounters
}

type CoreLoad struct {
	CPU       int     `json:"cpu"`
	Busy      float64 `json:"busy_fraction"`
	SoftIRQ   float64 `json:"softirq_fraction"`
	NetRX     uint64  `json:"net_rx_delta"`
	Processed uint64  `json:"softnet_processed_delta"`
	Dropped   uint64  `json:"softnet_dropped_delta"`
	Squeezed  uint64  `json:"softnet_squeezed_delta"`
}

type Interval struct {
	DurationMS float64    `json:"duration_ms"`
	RXBytes    uint64     `json:"interface_rx_bytes"`
	TXBytes    uint64     `json:"interface_tx_bytes"`
	HotCPU     int        `json:"hot_cpu"`
	Cores      []CoreLoad `json:"cores"`
}

type Plan struct {
	Status                     string     `json:"status"` // candidate or hold
	Reason                     string     `json:"reason"`
	Interface                  string     `json:"interface"`
	Ifindex                    int        `json:"ifindex,omitempty"`
	SampleCount                int        `json:"sample_count"`
	Online                     []int      `json:"online_cpus,omitempty"`
	QueueCount                 int        `json:"rx_queue_count,omitempty"`
	HotCPU                     *int       `json:"sustained_hot_cpu,omitempty"`
	SpareCPUs                  []int      `json:"spare_cpus,omitempty"`
	CandidateMask              string     `json:"candidate_mask,omitempty"`
	QueuePaths                 []string   `json:"queue_paths,omitempty"`
	Intervals                  []Interval `json:"intervals,omitempty"`
	EvidenceScope              string     `json:"evidence_scope"`
	ReadOnly                   bool       `json:"read_only"`
	RequiresLoadedLatencyCheck bool       `json:"requires_loaded_latency_check"`
}

// PlanFor samples three times over a bounded interval. All observations are
// same-host and read-only. It returns an error for unavailable telemetry.
func PlanFor(ctx context.Context, iface string, window time.Duration) (Plan, error) {
	if window < MinWindow || window > MaxWindow {
		return Plan{}, fmt.Errorf("window must be %s to %s", MinWindow, MaxWindow)
	}
	if _, err := net.InterfaceByName(iface); err != nil {
		return Plan{}, fmt.Errorf("interface %q: %w", iface, err)
	}
	samples := make([]Snapshot, 0, 3)
	for i := 0; i < 3; i++ {
		if i > 0 {
			timer := time.NewTimer(window / 2)
			select {
			case <-ctx.Done():
				timer.Stop()
				return Plan{}, ctx.Err()
			case <-timer.C:
			}
		}
		s, err := Collect(iface)
		if err != nil {
			return Plan{}, err
		}
		samples = append(samples, s)
	}
	return Evaluate(iface, samples), nil
}

// Evaluate refuses to propose unless the same core is independently hot in
// both adjacent intervals and at least two other cores remain spare in both.
func Evaluate(iface string, samples []Snapshot) Plan {
	p := Plan{Status: "hold", Reason: "insufficient_samples", Interface: iface,
		SampleCount: len(samples), EvidenceScope: "host_cpu_and_softnet_plus_interface_bytes",
		ReadOnly: true, RequiresLoadedLatencyCheck: true}
	if len(samples) != 3 {
		return p
	}
	first := samples[0]
	p.Ifindex, p.Online, p.QueueCount = first.Ifindex, slices.Clone(first.Online), len(first.Queues)
	if first.Ifindex <= 0 || len(first.Online) < 3 || len(first.Queues) < 1 {
		p.Reason = "insufficient_cpu_or_rx_queue_capability"
		return p
	}
	for _, s := range samples {
		if s.Ifindex != first.Ifindex || !slices.Equal(s.Online, first.Online) || !sameQueues(s.Queues, first.Queues) {
			p.Reason = "interface_cpu_or_queue_identity_changed"
			return p
		}
		for _, mask := range s.Queues {
			zero, ok := zeroMask(mask)
			if !ok {
				p.Reason = "unknown_queue_mask"
				return p
			}
			if !zero {
				p.Reason = "operator_owned_rps_mask"
				return p
			}
		}
	}
	var commonSpare map[int]bool
	hot := -1
	for i := 0; i < 2; i++ {
		interval, spare, reason := assessInterval(samples[i], samples[i+1])
		p.Intervals = append(p.Intervals, interval)
		if reason != "" {
			p.Reason = reason
			return p
		}
		if hot >= 0 && interval.HotCPU != hot {
			p.Reason = "hot_cpu_not_sustained"
			return p
		}
		hot = interval.HotCPU
		if commonSpare == nil {
			commonSpare = spare
		} else {
			for core := range commonSpare {
				if !spare[core] {
					delete(commonSpare, core)
				}
			}
		}
	}
	for core := range commonSpare {
		p.SpareCPUs = append(p.SpareCPUs, core)
	}
	sort.Ints(p.SpareCPUs)
	if len(p.SpareCPUs) < 2 {
		p.Reason = "fewer_than_two_sustained_spare_cores"
		return p
	}
	// RPS hashes flows within each RX queue and can fan one queue across
	// multiple CPUs. Queue count therefore does not cap the candidate set.
	for queue := range first.Queues {
		p.QueuePaths = append(p.QueuePaths, filepath.Join("/sys/class/net", iface, "queues", queue, "rps_cpus"))
	}
	sort.Strings(p.QueuePaths)
	p.CandidateMask = cpuMask(p.SpareCPUs)
	p.HotCPU = &hot
	p.Status, p.Reason = "candidate", "sustained_receive_softirq_hotspot_with_spare_cores"
	return p
}

func assessInterval(a, b Snapshot) (Interval, map[int]bool, string) {
	d := Interval{DurationMS: b.UptimeMS - a.UptimeMS, HotCPU: -1}
	if d.DurationMS < 1500 || d.DurationMS > 7500 || b.RXBytes < a.RXBytes || b.TXBytes < a.TXBytes {
		return d, nil, "invalid_sample_interval_or_counter_reset"
	}
	d.RXBytes, d.TXBytes = b.RXBytes-a.RXBytes, b.TXBytes-a.TXBytes
	if d.RXBytes <= d.TXBytes || float64(d.RXBytes)*1000/d.DurationMS < minRXBytesPerSecond {
		return d, nil, "idle_or_not_receive_dominant"
	}
	spare := make(map[int]bool)
	var processedTotal uint64
	for _, id := range a.Online {
		x, okX := a.CPUs[id]
		y, okY := b.CPUs[id]
		if !okX || !okY || len(x.Stat) < 8 || len(y.Stat) < 8 {
			return d, nil, "missing_cpu_counters"
		}
		var total uint64
		for j := 0; j < 8; j++ {
			if y.Stat[j] < x.Stat[j] {
				return d, nil, "cpu_counter_reset"
			}
			total += y.Stat[j] - x.Stat[j]
		}
		if total == 0 || y.NetRX < x.NetRX || y.Processed < x.Processed || y.Dropped < x.Dropped || y.Squeezed < x.Squeezed {
			return d, nil, "cpu_or_softnet_counter_reset"
		}
		idle := y.Stat[3] - x.Stat[3] + y.Stat[4] - x.Stat[4]
		if idle > total {
			return d, nil, "invalid_cpu_counters"
		}
		c := CoreLoad{CPU: id, Busy: float64(total-idle) / float64(total),
			SoftIRQ: float64(y.Stat[6]-x.Stat[6]) / float64(total), NetRX: y.NetRX - x.NetRX,
			Processed: y.Processed - x.Processed, Dropped: y.Dropped - x.Dropped, Squeezed: y.Squeezed - x.Squeezed}
		d.Cores = append(d.Cores, c)
		processedTotal += c.Processed
		if c.Busy <= spareBusy && c.SoftIRQ <= spareSoftIRQ {
			spare[id] = true
		}
		if c.Busy >= hotBusy && c.SoftIRQ >= hotSoftIRQ && c.NetRX > 0 &&
			float64(c.Processed)*1000/d.DurationMS >= minProcessedPerSecond &&
			(d.HotCPU < 0 || c.SoftIRQ > d.Cores[indexCore(d.Cores, d.HotCPU)].SoftIRQ) {
			d.HotCPU = id
		}
	}
	if d.HotCPU < 0 {
		return d, nil, "no_receive_softirq_hotspot"
	}
	delete(spare, d.HotCPU)
	hotProcessed := d.Cores[indexCore(d.Cores, d.HotCPU)].Processed
	if processedTotal == 0 || hotProcessed*2 < processedTotal {
		return d, nil, "softnet_work_not_concentrated"
	}
	return d, spare, ""
}

func indexCore(cores []CoreLoad, id int) int {
	for i := range cores {
		if cores[i].CPU == id {
			return i
		}
	}
	return 0
}

func sameQueues(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for q := range a {
		if _, ok := b[q]; !ok {
			return false
		}
	}
	return true
}

func zeroMask(mask string) (bool, bool) {
	mask = strings.ReplaceAll(strings.TrimSpace(mask), ",", "")
	if mask == "" {
		return false, false
	}
	x, ok := new(big.Int).SetString(mask, 16)
	return ok && x.Sign() == 0, ok
}

func cpuMask(cores []int) string {
	x := new(big.Int)
	for _, id := range cores {
		x.SetBit(x, id, 1)
	}
	hex := x.Text(16)
	if len(hex) <= 8 {
		return hex
	}
	var groups []string
	for len(hex) > 8 {
		groups = append(groups, hex[len(hex)-8:])
		hex = hex[:len(hex)-8]
	}
	groups = append(groups, hex)
	slices.Reverse(groups)
	return strings.Join(groups, ",")
}

func Collect(iface string) (Snapshot, error) {
	dev, err := net.InterfaceByName(iface)
	if err != nil {
		return Snapshot{}, err
	}
	base := filepath.Join("/sys/class/net", dev.Name)
	read := func(path string) (string, error) { b, e := os.ReadFile(path); return strings.TrimSpace(string(b)), e }
	up, err := read("/proc/uptime")
	if err != nil {
		return Snapshot{}, err
	}
	upFields := strings.Fields(up)
	if len(upFields) == 0 {
		return Snapshot{}, errors.New("empty kernel uptime")
	}
	uptime, err := strconv.ParseFloat(upFields[0], 64)
	if err != nil {
		return Snapshot{}, err
	}
	onlineRaw, err := read("/sys/devices/system/cpu/online")
	if err != nil {
		return Snapshot{}, err
	}
	online, err := parseCPUList(onlineRaw)
	if err != nil {
		return Snapshot{}, err
	}
	rxRaw, err := read(filepath.Join(base, "statistics/rx_bytes"))
	if err != nil {
		return Snapshot{}, err
	}
	txRaw, err := read(filepath.Join(base, "statistics/tx_bytes"))
	if err != nil {
		return Snapshot{}, err
	}
	rx, err := strconv.ParseUint(rxRaw, 10, 64)
	if err != nil {
		return Snapshot{}, err
	}
	tx, err := strconv.ParseUint(txRaw, 10, 64)
	if err != nil {
		return Snapshot{}, err
	}
	stat, err := read("/proc/stat")
	if err != nil {
		return Snapshot{}, err
	}
	softirqs, err := read("/proc/softirqs")
	if err != nil {
		return Snapshot{}, err
	}
	softnet, err := read("/proc/net/softnet_stat")
	if err != nil {
		return Snapshot{}, err
	}
	queues, err := os.ReadDir(filepath.Join(base, "queues"))
	if err != nil {
		return Snapshot{}, err
	}
	s := Snapshot{UptimeMS: uptime * 1000, Ifindex: dev.Index, Online: online, RXBytes: rx, TXBytes: tx,
		Queues: make(map[string]string), CPUs: make(map[int]CPUCounters)}
	for _, entry := range queues {
		if !entry.IsDir() || !strings.HasPrefix(entry.Name(), "rx-") {
			continue
		}
		if _, err := strconv.Atoi(strings.TrimPrefix(entry.Name(), "rx-")); err != nil {
			continue
		}
		mask, err := read(filepath.Join(base, "queues", entry.Name(), "rps_cpus"))
		if err != nil {
			return Snapshot{}, err
		}
		s.Queues[entry.Name()] = mask
	}
	if err := parseCounters(&s, stat, softirqs, softnet); err != nil {
		return Snapshot{}, err
	}
	return s, nil
}

func parseCPUList(raw string) ([]int, error) {
	seen := map[int]bool{}
	for _, part := range strings.Split(strings.TrimSpace(raw), ",") {
		ends := strings.Split(part, "-")
		if len(ends) < 1 || len(ends) > 2 {
			return nil, errors.New("invalid online CPU list")
		}
		lo, err := strconv.Atoi(ends[0])
		if err != nil {
			return nil, err
		}
		hi := lo
		if len(ends) == 2 {
			hi, err = strconv.Atoi(ends[1])
			if err != nil {
				return nil, err
			}
		}
		if lo < 0 || hi < lo || hi > 4095 {
			return nil, errors.New("invalid online CPU range")
		}
		for i := lo; i <= hi; i++ {
			seen[i] = true
		}
	}
	var result []int
	for i := range seen {
		result = append(result, i)
	}
	sort.Ints(result)
	if len(result) == 0 {
		return nil, errors.New("empty online CPU list")
	}
	return result, nil
}

func parseCounters(s *Snapshot, stat, softirqs, softnet string) error {
	for _, line := range strings.Split(stat, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 9 || !strings.HasPrefix(fields[0], "cpu") || fields[0] == "cpu" {
			continue
		}
		id, err := strconv.Atoi(strings.TrimPrefix(fields[0], "cpu"))
		if err != nil {
			continue
		}
		c := s.CPUs[id]
		for _, value := range fields[1:9] {
			n, err := strconv.ParseUint(value, 10, 64)
			if err != nil {
				return err
			}
			c.Stat = append(c.Stat, n)
		}
		s.CPUs[id] = c
	}
	softRows := strings.Split(strings.TrimSpace(softnet), "\n")
	modern, legacy := false, false
	seenSoftnet := map[int]bool{}
	for row, line := range softRows {
		fields := strings.Fields(line)
		if len(fields) < 3 {
			return errors.New("short softnet row")
		}
		var id int
		if len(fields) >= 13 {
			modern = true
			n, err := strconv.ParseUint(fields[12], 16, 32)
			if err != nil {
				return fmt.Errorf("invalid softnet CPU ID: %w", err)
			}
			id = int(n)
		} else {
			legacy = true
			if len(softRows) != len(s.Online) {
				return errors.New("ambiguous legacy softnet CPU order")
			}
			id = s.Online[row]
		}
		if modern && legacy {
			return errors.New("mixed softnet CPU ID layouts")
		}
		if seenSoftnet[id] {
			return errors.New("duplicate softnet CPU row")
		}
		seenSoftnet[id] = true
		values := make([]uint64, 3)
		for i := range values {
			n, err := strconv.ParseUint(fields[i], 16, 64)
			if err != nil {
				return err
			}
			values[i] = n
		}
		c := s.CPUs[id]
		c.Processed, c.Dropped, c.Squeezed = values[0], values[1], values[2]
		s.CPUs[id] = c
	}
	for _, id := range s.Online {
		if !seenSoftnet[id] {
			return fmt.Errorf("missing softnet CPU %d", id)
		}
	}
	lines := strings.Split(softirqs, "\n")
	if len(lines) == 0 {
		return errors.New("empty softirqs")
	}
	var header []int
	for _, token := range strings.Fields(lines[0]) {
		if !strings.HasPrefix(token, "CPU") {
			continue
		}
		id, err := strconv.Atoi(strings.TrimPrefix(token, "CPU"))
		if err != nil {
			return err
		}
		header = append(header, id)
	}
	if len(header) == 0 {
		return errors.New("missing softirq CPU header")
	}
	headerSeen := map[int]bool{}
	for _, id := range header {
		if headerSeen[id] {
			return errors.New("duplicate softirq CPU header")
		}
		headerSeen[id] = true
	}
	for _, id := range s.Online {
		if !headerSeen[id] {
			return fmt.Errorf("missing NET_RX CPU %d", id)
		}
		if len(s.CPUs[id].Stat) < 8 {
			return fmt.Errorf("missing /proc/stat CPU %d", id)
		}
	}
	for _, line := range lines[1:] {
		fields := strings.Fields(line)
		if len(fields) < len(header)+1 || fields[0] != "NET_RX:" {
			continue
		}
		for i, id := range header {
			n, err := strconv.ParseUint(fields[i+1], 10, 64)
			if err != nil {
				return err
			}
			c := s.CPUs[id]
			c.NetRX = n
			s.CPUs[id] = c
		}
		return nil
	}
	return errors.New("missing NET_RX softirq row")
}
