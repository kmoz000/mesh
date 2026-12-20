package main

import (
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestEchoChecksumAndReplyIdentity(t *testing.T) {
	id := uint16(0x1234)
	nonce := [8]byte{1, 2, 3, 4, 5, 6, 7, 8}
	request := echo(id, 42, nonce)
	if len(request) != 24 || checksum(request) != 0 {
		t.Fatalf("invalid echo packet or checksum: %x", request)
	}
	reply := append([]byte(nil), request...)
	reply[0] = 0
	reply[2], reply[3] = 0, 0
	c := checksum(reply)
	reply[2], reply[3] = byte(c>>8), byte(c)
	target := net.IPv4(10, 98, 98, 2)
	addr := &net.IPAddr{IP: target}
	if got, ok := parseReply(reply, addr, target, id, nonce); !ok || got != 42 {
		t.Fatalf("valid reply rejected: sequence=%d ok=%t", got, ok)
	}
	ipHeader := make([]byte, 20)
	ipHeader[0] = 0x45
	if got, ok := parseReply(append(ipHeader, reply...), addr, target, id, nonce); !ok || got != 42 {
		t.Fatalf("reply with IPv4 header rejected: sequence=%d ok=%t", got, ok)
	}
	cases := []struct {
		name   string
		packet []byte
		addr   net.Addr
		id     uint16
		nonce  [8]byte
	}{
		{"wrong source", reply, &net.IPAddr{IP: net.IPv4(10, 98, 98, 3)}, id, nonce},
		{"wrong identifier", reply, addr, id + 1, nonce},
		{"wrong run nonce", reply, addr, id, [8]byte{9}},
		{"short packet", reply[:23], addr, id, nonce},
		{"wrong type", append([]byte{8}, reply[1:]...), addr, id, nonce},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, ok := parseReply(tc.packet, tc.addr, target, tc.id, tc.nonce); ok {
				t.Fatal("foreign or malformed reply accepted")
			}
		})
	}
}

func TestAdaptationEvidenceOutputIsPrivateAndNoOverwrite(t *testing.T) {
	dir, err := os.MkdirTemp("/tmp", "wmesh-probe-test-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "probe.json")
	if err := writeAdaptationReport(path, report{EvidenceMode: "adaptation_v1"}); err != nil {
		t.Fatal(err)
	}
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0600 {
		t.Fatalf("output mode: %v %v", info, err)
	}
	if err := writeAdaptationReport(path, report{}); err == nil {
		t.Fatal("existing evidence overwritten")
	}
	outside, err := os.MkdirTemp("/var/tmp", "wmesh-probe-outside-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(outside)
	link := filepath.Join(dir, "outside")
	if err := os.Symlink(outside, link); err != nil {
		t.Fatal(err)
	}
	if err := validateEvidenceOutputPath(filepath.Join(link, "probe.json")); err == nil {
		t.Fatal("symlink escape accepted")
	}
	if err := validateEvidenceOutputPath("/root/probe.json"); err == nil {
		t.Fatal("overlay output accepted")
	}
}

func TestMissedSchedulerSlotDoesNotCatchUpBurst(t *testing.T) {
	start := time.Unix(0, 0)
	interval := 100 * time.Millisecond
	for _, tc := range []struct {
		name       string
		index      int
		now        time.Duration
		wantLate   time.Duration
		wantMissed bool
	}{
		{"early", 1, 90 * time.Millisecond, 0, false},
		{"on time", 1, 100 * time.Millisecond, 0, false},
		{"jitter", 1, 150 * time.Millisecond, 50 * time.Millisecond, false},
		{"missed", 1, 201 * time.Millisecond, 101 * time.Millisecond, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			late, missed := slotLateness(start, interval, tc.index, start.Add(tc.now))
			if late != tc.wantLate || missed != tc.wantMissed {
				t.Fatalf("lateness=%s missed=%t, want %s %t", late, missed, tc.wantLate, tc.wantMissed)
			}
		})
	}
}
