// t2-probe records high-rate ICMP reachability across the T2 radio backhaul.
// Build for the router with: CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -ldflags='-s -w' -o build/t2-probe-arm64 ./tools/t2-probe
package main

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

type sample struct {
	Sequence      int        `json:"sequence"`
	SentAt        time.Time  `json:"sent_at"`
	SentUptimeMS  float64    `json:"sent_uptime_ms"`
	ReplyAt       *time.Time `json:"reply_at,omitempty"`
	ReplyUptimeMS *float64   `json:"reply_uptime_ms,omitempty"`
	RTTMs         *float64   `json:"rtt_ms,omitempty"`
	Error         string     `json:"error,omitempty"`
}

type report struct {
	EvidenceMode           string    `json:"evidence_mode,omitempty"`
	EvidenceComplete       bool      `json:"evidence_complete,omitempty"`
	RouteVerifiedStart     bool      `json:"route_verified_start,omitempty"`
	RouteVerifiedEnd       bool      `json:"route_verified_end,omitempty"`
	BootIDEnd              string    `json:"boot_id_end,omitempty"`
	RunSequence            uint64    `json:"run_sequence,omitempty"`
	Target                 string    `json:"target"`
	Source                 string    `json:"source"`
	Interface              string    `json:"interface,omitempty"`
	StartedAt              time.Time `json:"started_at"`
	BootID                 string    `json:"boot_id"`
	StartedUptimeMS        float64   `json:"started_uptime_ms"`
	UptimeAnchorErrorMS    float64   `json:"uptime_anchor_error_ms"`
	IntervalMs             float64   `json:"interval_ms"`
	ReplyWaitMs            float64   `json:"reply_wait_ms"`
	Sent                   int       `json:"sent"`
	Transmitted            int       `json:"transmitted"`
	Received               int       `json:"received"`
	Lost                   int       `json:"lost"`
	LossPercent            float64   `json:"loss_percent"`
	LongestNoReplyRun      int       `json:"longest_no_reply_run"`
	LongestNoReplyStartSeq int       `json:"longest_no_reply_start_seq,omitempty"`
	LongestNoReplyEndSeq   int       `json:"longest_no_reply_end_seq,omitempty"`
	LongestNoReplyMs       float64   `json:"longest_no_reply_ms"`
	MaxSendLatenessMs      float64   `json:"max_send_lateness_ms"`
	TimingValid            bool      `json:"timing_valid"`
	SchedulerMisses        int       `json:"scheduler_misses"`
	LateReplies            int       `json:"late_replies"`
	Samples                []sample  `json:"samples"`
}

// The kernel prints uptime to centisecond precision. Bracket the Go
// monotonic-clock anchor so event markers from /proc/uptime can be compared
// on the same boot with an explicit uncertainty bound.
func uptimeMS() (float64, error) {
	b, err := os.ReadFile("/proc/uptime")
	if err != nil {
		return 0, err
	}
	fields := strings.Fields(string(b))
	if len(fields) == 0 {
		return 0, errors.New("empty /proc/uptime")
	}
	seconds, err := strconv.ParseFloat(fields[0], 64)
	if err != nil || seconds < 0 {
		return 0, errors.New("invalid /proc/uptime")
	}
	return seconds * 1000, nil
}

func checksum(b []byte) uint16 {
	var sum uint32
	for len(b) >= 2 {
		sum += uint32(b[0])<<8 | uint32(b[1])
		b = b[2:]
	}
	if len(b) == 1 {
		sum += uint32(b[0]) << 8
	}
	for sum>>16 != 0 {
		sum = (sum & 0xffff) + (sum >> 16)
	}
	return ^uint16(sum)
}

func echo(id, seq uint16, nonce [8]byte) []byte {
	b := make([]byte, 24)
	b[0] = 8 // ICMPv4 echo request
	b[4], b[5] = byte(id>>8), byte(id)
	b[6], b[7] = byte(seq>>8), byte(seq)
	copy(b[8:], "wmeshT2!")
	copy(b[16:], nonce[:])
	c := checksum(b)
	b[2], b[3] = byte(c>>8), byte(c)
	return b
}

func parseReply(packet []byte, addr net.Addr, target net.IP, id uint16, nonce [8]byte) (int, bool) {
	ipaddr, ok := addr.(*net.IPAddr)
	if !ok || !ipaddr.IP.Equal(target) {
		return 0, false
	}
	p := packet
	if len(p) >= 20 && p[0]>>4 == 4 { // Raw IPv4 sockets may include the IP header.
		h := int(p[0]&15) * 4
		if h < 20 || h > len(p) {
			return 0, false
		}
		p = p[h:]
	}
	if len(p) < 24 || p[0] != 0 || p[1] != 0 ||
		uint16(p[4])<<8|uint16(p[5]) != id ||
		string(p[8:16]) != "wmeshT2!" || string(p[16:24]) != string(nonce[:]) {
		return 0, false
	}
	return int(uint16(p[6])<<8 | uint16(p[7])), true
}

func listen(conn net.PacketConn, target net.IP, id uint16, nonce [8]byte, record func(int, time.Time), done chan<- struct{}) {
	defer close(done)
	b := make([]byte, 512)
	for {
		n, addr, err := conn.ReadFrom(b)
		at := time.Now()
		if err != nil {
			return
		}
		if sequence, ok := parseReply(b[:n], addr, target, id, nonce); ok {
			record(sequence, at)
		}
	}
}

func slotLateness(start time.Time, interval time.Duration, index int, now time.Time) (time.Duration, bool) {
	late := now.Sub(start.Add(time.Duration(index) * interval))
	if late < 0 {
		late = 0
	}
	return late, late >= interval
}

func run() error {
	targetText := flag.String("target", "10.98.98.2", "relay backhaul IPv4 address")
	sourceText := flag.String("source", "10.98.98.1", "root backhaul IPv4 address to bind")
	interfaceName := flag.String("interface", "", "optional device to bind raw ICMP socket (Linux)")
	interval := flag.Duration("interval", 100*time.Millisecond, "time between ICMP requests")
	duration := flag.Duration("duration", 60*time.Second, "probe duration")
	wait := flag.Duration("wait", time.Second, "maximum reply age and final collection time")
	output := flag.String("output", "", "JSON output file (default stdout)")
	adaptation := flag.Bool("adaptation-evidence", false, "strict 100ms source/device-bound outcome evidence; never trains a model")
	flag.Parse()
	target, source := net.ParseIP(*targetText).To4(), net.ParseIP(*sourceText).To4()
	if target == nil || source == nil {
		return errors.New("target and source must be IPv4 addresses")
	}
	if *interfaceName != "" && !regexp.MustCompile(`^[A-Za-z0-9_.-]{1,15}$`).MatchString(*interfaceName) {
		return errors.New("invalid interface name")
	}
	if *interval <= 0 || *duration <= 0 || *wait <= 0 {
		return errors.New("interval, duration, and wait must be positive")
	}
	if *adaptation {
		if *interfaceName == "" || validateEvidenceOutputPath(*output) != nil ||
			*interval != 100*time.Millisecond || *duration < 15*time.Second || *duration > 60*time.Second ||
			*wait > time.Second {
			return errors.New("adaptation evidence requires exact interface, absolute new output, 100ms interval, 15–60s duration and <=1s wait")
		}
		if err := verifyProbePath(*interfaceName, source.String(), target.String()); err != nil {
			return err
		}
	}
	count := int((*duration-1)/(*interval)) + 1
	if count > 65535 {
		return fmt.Errorf("%d probes exceed 65535-sequence ICMP limit; shorten duration", count)
	}
	conn, err := net.ListenPacket("ip4:icmp", source.String())
	if err != nil {
		return fmt.Errorf("open raw ICMP socket (requires root or CAP_NET_RAW): %w", err)
	}
	defer conn.Close()
	if *interfaceName != "" {
		if err := bindProbeInterface(conn, *interfaceName); err != nil {
			return fmt.Errorf("bind raw ICMP socket to %s: %w", *interfaceName, err)
		}
	}
	var token [10]byte
	if _, err := rand.Read(token[:]); err != nil {
		return fmt.Errorf("create per-run ICMP token: %w", err)
	}
	id := uint16(token[0])<<8 | uint16(token[1])
	var nonce [8]byte
	copy(nonce[:], token[2:])
	boot, err := os.ReadFile("/proc/sys/kernel/random/boot_id")
	if err != nil {
		return fmt.Errorf("read boot ID: %w", err)
	}
	before, err := uptimeMS()
	if err != nil {
		return fmt.Errorf("read uptime before start: %w", err)
	}
	start := time.Now()
	after, err := uptimeMS()
	if err != nil {
		return fmt.Errorf("read uptime after start: %w", err)
	}
	if after < before {
		return errors.New("uptime decreased across probe start")
	}
	anchor := (before + after) / 2
	r := report{Target: target.String(), Source: source.String(), Interface: *interfaceName, StartedAt: start,
		BootID: strings.TrimSpace(string(boot)), StartedUptimeMS: anchor,
		UptimeAnchorErrorMS: (after-before)/2 + 10, // /proc/uptime is centisecond-rounded
		IntervalMs:          float64(*interval) / float64(time.Millisecond),
		ReplyWaitMs:         float64(*wait) / float64(time.Millisecond),
		TimingValid:         true, Samples: make([]sample, count)}
	if r.BootID == "" {
		return errors.New("empty boot ID")
	}
	if *adaptation {
		r.EvidenceMode = "adaptation_v1"
		r.RouteVerifiedStart = true
		r.RunSequence = uint64(anchor)
		if r.RunSequence == 0 {
			return errors.New("zero kernel uptime sequence")
		}
	}
	var mu sync.Mutex
	done := make(chan struct{})
	go listen(conn, target, id, nonce, func(sequence int, at time.Time) {
		if sequence < 1 || sequence > count {
			return
		}
		mu.Lock()
		defer mu.Unlock()
		s := &r.Samples[sequence-1]
		if s.Sequence != sequence || s.ReplyAt != nil || s.Error != "" || at.Before(s.SentAt) {
			return
		}
		if at.Sub(s.SentAt) > *wait {
			r.LateReplies++
			return
		}
		s.ReplyAt = &at
		up := anchor + float64(at.Sub(start))/float64(time.Millisecond)
		s.ReplyUptimeMS = &up
		ms := float64(at.Sub(s.SentAt)) / float64(time.Millisecond)
		s.RTTMs = &ms
	}, done)
	for i := 0; i < count; i++ {
		scheduled := start.Add(time.Duration(i) * *interval)
		if delay := time.Until(scheduled); delay > 0 {
			time.Sleep(delay)
		}
		sent := time.Now()
		lateness, missed := slotLateness(start, *interval, i, sent)
		if ms := float64(lateness) / float64(time.Millisecond); ms > r.MaxSendLatenessMs {
			r.MaxSendLatenessMs = ms
		}
		if missed {
			// Preserve the scheduled slot, but do not burst packets to catch up.
			// This trace is invalid for a release timing gate.
			mu.Lock()
			r.Samples[i] = sample{Sequence: i + 1, SentAt: scheduled,
				SentUptimeMS: anchor + float64(scheduled.Sub(start))/float64(time.Millisecond),
				Error:        "scheduler_missed_deadline"}
			mu.Unlock()
			r.SchedulerMisses++
			r.TimingValid = false
			continue
		}
		mu.Lock()
		r.Samples[i] = sample{Sequence: i + 1, SentAt: sent,
			SentUptimeMS: anchor + float64(sent.Sub(start))/float64(time.Millisecond)}
		mu.Unlock()
		_, err := conn.WriteTo(echo(id, uint16(i+1), nonce), &net.IPAddr{IP: target})
		if err != nil {
			mu.Lock()
			r.Samples[i].Error = err.Error()
			mu.Unlock()
		} else {
			r.Transmitted++
		}
	}
	time.Sleep(*wait)
	conn.Close()
	<-done
	r.Sent = count
	run, startSeq := 0, 0
	for i, s := range r.Samples {
		if s.ReplyAt != nil {
			r.Received++
			run = 0
			continue
		}
		if run == 0 {
			startSeq = i + 1
		}
		run++
		if run > r.LongestNoReplyRun {
			r.LongestNoReplyRun = run
			r.LongestNoReplyStartSeq = startSeq
			r.LongestNoReplyEndSeq = i + 1
		}
	}
	r.Lost = count - r.Received
	r.LossPercent = 100 * float64(r.Lost) / float64(count)
	r.LongestNoReplyMs = float64(r.LongestNoReplyRun) * r.IntervalMs
	if *adaptation {
		endBoot, readErr := os.ReadFile("/proc/sys/kernel/random/boot_id")
		if readErr == nil {
			r.BootIDEnd = strings.TrimSpace(string(endBoot))
		}
		r.RouteVerifiedEnd = verifyProbePath(*interfaceName, source.String(), target.String()) == nil
		r.EvidenceComplete = r.BootIDEnd == r.BootID && r.RouteVerifiedEnd && r.TimingValid &&
			r.SchedulerMisses == 0 && r.LateReplies == 0 && r.Transmitted == r.Sent &&
			r.UptimeAnchorErrorMS > 0 && r.UptimeAnchorErrorMS <= 1000
	}
	if *adaptation {
		return writeAdaptationReport(*output, r)
	}
	var f *os.File
	if *output == "" {
		f = os.Stdout
	} else {
		f, err = os.Create(*output)
		if err != nil {
			return err
		}
		defer f.Close()
	}
	e := json.NewEncoder(f)
	e.SetIndent("", "  ")
	return e.Encode(r)
}

func writeAdaptationReport(path string, r report) error {
	if err := validateEvidenceOutputPath(path); err != nil {
		return err
	}
	if _, err := os.Lstat(path); err == nil {
		return errors.New("adaptation output already exists")
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	dir := filepath.Dir(path)
	f, err := os.CreateTemp(dir, ".probe-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	encoder := json.NewEncoder(f)
	if err := encoder.Encode(r); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if err := os.Link(f.Name(), path); err != nil {
		return err // atomic no-overwrite publish
	}
	parent, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer parent.Close()
	return parent.Sync()
}

func validateEvidenceOutputPath(path string) error {
	if !filepath.IsAbs(path) || !strings.HasPrefix(filepath.Clean(path), "/tmp/") {
		return errors.New("adaptation output must be a new absolute path under /tmp")
	}
	root, err := filepath.EvalSymlinks("/tmp")
	if err != nil {
		return err
	}
	dir, err := filepath.EvalSymlinks(filepath.Dir(path))
	if err != nil {
		return err
	}
	rel, err := filepath.Rel(root, dir)
	if err != nil || rel == ".." || strings.HasPrefix(rel, "../") {
		return errors.New("adaptation output directory escapes /tmp")
	}
	return nil
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "t2-probe:", err)
		os.Exit(1)
	}
}
