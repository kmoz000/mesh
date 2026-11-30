//go:build linux

package backhaul

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"wantasticmesh/internal/iproute"
)

const (
	MinParentSampleBytes uint32 = 1 << 20
	MaxParentSampleBytes uint32 = 64 << 20
)

// LinuxParentServiceSampler measures acknowledged upload and range download
// transfers against a dedicated LAN endpoint. It is not installed by default.
// Both transfers are source-bound and attributed to an exact association and
// route at each phase boundary.
// RTT is TCP connect time, a proxy for path RTT rather than packet RTT.
type LinuxParentServiceSampler struct {
	source, destination netip.Addr
	ifname, resource    string
	port                uint16
	bytes               uint32
	observe             func(context.Context) (ParentAssociation, error)
	networkState        func(context.Context, string) (ParentNetworkState, error)
	route               func(context.Context) (string, error)
	dial                func(context.Context, netip.Addr, netip.Addr, uint16) (net.Conn, error)
}

var _ ParentServiceSampler = (*LinuxParentServiceSampler)(nil)

// NewLinuxParentServiceSampler prepares a bounded sampler. The caller must
// supply a fresh association readback that respects the caller's context.
// The remote endpoint must acknowledge the upload and serve the byte range; no traffic is
// generated until Sample is called explicitly.
func NewLinuxParentServiceSampler(source, destination, ifname string, port uint16, resource string, sampleBytes uint32,
	observe func(context.Context) (ParentAssociation, error)) (*LinuxParentServiceSampler, error) {
	src, err := netip.ParseAddr(source)
	if err != nil {
		return nil, ErrParentTrialInvalid
	}
	dst, err := netip.ParseAddr(destination)
	if err != nil || !src.IsGlobalUnicast() || src.Is4() != dst.Is4() || src == dst || observe == nil ||
		!ValidParentSampleEndpoint(dst, ifname, port, resource, sampleBytes) {
		return nil, ErrParentTrialInvalid
	}
	return &LinuxParentServiceSampler{source: src, destination: dst, ifname: ifname,
		port: port, resource: resource, bytes: sampleBytes, observe: observe,
		networkState: sampleNetworkState}, nil
}

// ValidParentSampleEndpoint validates the operator's measurement contract before
// a cold-start relay has a local address to bind.
func ValidParentSampleEndpoint(dst netip.Addr, ifname string, port uint16, resource string, sampleBytes uint32) bool {
	return dst.IsGlobalUnicast() && ifname != "" && !strings.ContainsAny(ifname, "/ \t\r\n") && port != 0 &&
		strings.HasPrefix(resource, "/") && !strings.ContainsAny(resource, "?#\r\n") &&
		sampleBytes >= MinParentSampleBytes && sampleBytes <= MaxParentSampleBytes
}

func (s *LinuxParentServiceSampler) Sample(ctx context.Context, association ParentAssociation) (PathServiceSample, error) {
	if s == nil || !validTrialAssociation(association) || !s.source.IsValid() || !s.destination.IsValid() ||
		s.ifname == "" || s.port == 0 || s.bytes < MinParentSampleBytes || s.bytes > MaxParentSampleBytes || s.observe == nil || s.networkState == nil {
		return PathServiceSample{}, ErrParentTrialInvalid
	}
	// The caller's trial deadline is authoritative. This cap also prevents a
	// standalone sample from extending beyond the parent-trial probe budget.
	probeCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	if err := s.attest(probeCtx, association, true, nil); err != nil {
		return PathServiceSample{}, err
	}
	var connectNS atomic.Int64
	transport := &http.Transport{Proxy: nil, DisableKeepAlives: true, DisableCompression: true, MaxConnsPerHost: 1,
		MaxResponseHeaderBytes: 8 << 10,
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			start := time.Now()
			conn, err := s.connect(ctx)
			if err == nil {
				connectNS.Store(time.Since(start).Nanoseconds())
			}
			return conn, err
		},
	}
	defer transport.CloseIdleConnections()
	client := http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return ErrParentTrialInvalid }}
	url := "http://" + net.JoinHostPort(s.destination.String(), strconv.Itoa(int(s.port))) + s.resource
	var nonceBytes [16]byte
	if _, err := rand.Read(nonceBytes[:]); err != nil {
		return PathServiceSample{}, ErrParentTrialInvalid
	}
	nonce := hex.EncodeToString(nonceBytes[:])
	upload, err := http.NewRequestWithContext(probeCtx, http.MethodPost, url,
		io.NopCloser(io.LimitReader(zeroSampleReader{}, int64(s.bytes))))
	if err != nil {
		return PathServiceSample{}, ErrParentTrialInvalid
	}
	upload.ContentLength = int64(s.bytes)
	upload.Header.Set("Cache-Control", "no-store")
	upload.Header.Set("X-Wmesh-Nonce", nonce)
	uploadStart := time.Now()
	ack, err := client.Do(upload)
	if err != nil {
		return PathServiceSample{}, fmt.Errorf("backhaul: upload sample: %w", err)
	}
	ackElapsed := time.Since(uploadStart)
	uploadConnect := time.Duration(connectNS.Swap(0))
	ackBody := make([]byte, 1)
	n, bodyErr := ack.Body.Read(ackBody)
	_ = ack.Body.Close()
	if ack.StatusCode != http.StatusNoContent || len(ack.TransferEncoding) != 0 || ack.ContentLength != 0 ||
		ack.Header.Get("X-Wmesh-Nonce") != nonce ||
		ack.Header.Get("X-Wmesh-Received-Bytes") != strconv.FormatUint(uint64(s.bytes), 10) ||
		n != 0 || bodyErr != io.EOF || ackElapsed <= 0 {
		return PathServiceSample{}, ErrParentTrialInvalid
	}
	if err := s.attest(probeCtx, association, false, nil); err != nil {
		return PathServiceSample{}, err
	}
	req, err := http.NewRequestWithContext(probeCtx, http.MethodGet, url, nil)
	if err != nil {
		return PathServiceSample{}, ErrParentTrialInvalid
	}
	req.Header.Set("Range", fmt.Sprintf("bytes=0-%d", s.bytes-1))
	req.Header.Set("Cache-Control", "no-store")
	req.Header.Set("Accept-Encoding", "identity")
	start := time.Now()
	resp, err := client.Do(req)
	if err != nil {
		return PathServiceSample{}, fmt.Errorf("backhaul: sample request: %w", err)
	}
	defer resp.Body.Close()
	rangePrefix := fmt.Sprintf("bytes 0-%d/", s.bytes-1)
	rangeHeader := resp.Header.Get("Content-Range")
	total, rangeErr := strconv.ParseUint(strings.TrimPrefix(rangeHeader, rangePrefix), 10, 64)
	if resp.StatusCode != http.StatusPartialContent || len(resp.TransferEncoding) != 0 || resp.ContentLength != int64(s.bytes) ||
		!strings.HasPrefix(rangeHeader, rangePrefix) || rangeErr != nil || total < uint64(s.bytes) ||
		resp.Header.Get("Content-Encoding") != "" {
		return PathServiceSample{}, ErrParentTrialInvalid
	}
	if n, err := io.CopyN(io.Discard, resp.Body, int64(s.bytes)); err != nil || n != int64(s.bytes) {
		return PathServiceSample{}, ErrParentTrialInvalid
	}
	elapsed := time.Since(start)
	if err := s.attest(probeCtx, association, false, nil); err != nil {
		return PathServiceSample{}, err
	}
	connectRTT := time.Duration(connectNS.Load())
	if uploadConnect <= 0 || connectRTT <= 0 || elapsed <= 0 {
		return PathServiceSample{}, ErrParentTrialInvalid
	}
	// Including connection and request overhead gives a conservative goodput
	// estimate. Both baseline and target use the same endpoint and byte count.
	uploadBps := uint64(s.bytes) * 8 * uint64(time.Second) / uint64(ackElapsed)
	downloadBps := uint64(s.bytes) * 8 * uint64(time.Second) / uint64(elapsed)
	if uploadBps == 0 || downloadBps == 0 {
		return PathServiceSample{}, ErrParentTrialInvalid
	}
	return PathServiceSample{UploadBps: uploadBps, DownloadBps: downloadBps, RTT: connectRTT, UploadConnect: uploadConnect}, nil
}

func (s *LinuxParentServiceSampler) connect(ctx context.Context) (net.Conn, error) {
	if s.dial != nil {
		return s.dial(ctx, s.source, s.destination, s.port)
	}
	family := "tcp4"
	if s.source.Is6() {
		family = "tcp6"
	}
	d := net.Dialer{LocalAddr: &net.TCPAddr{IP: net.IP(s.source.AsSlice())}}
	return d.DialContext(ctx, family, net.JoinHostPort(s.destination.String(), strconv.Itoa(int(s.port))))
}

// SampleConnect times one fresh TCP handshake without writing application
// bytes. Both path checks must succeed without issuing any solicitation.
func (s *LinuxParentServiceSampler) SampleConnect(ctx context.Context, a ParentAssociation, bridge string) (time.Duration, error) {
	probe, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	defer cancel()
	if err := s.attest(probe, a, false, &bridge); err != nil {
		return 0, err
	}
	dial, stop := context.WithTimeout(probe, time.Second)
	start := time.Now()
	conn, err := s.connect(dial)
	elapsed := time.Since(start)
	stop()
	if err != nil {
		return 0, err
	}
	if err := conn.Close(); err != nil {
		return 0, err
	}
	if err := s.attest(probe, a, false, &bridge); err != nil {
		return 0, err
	}
	if err := probe.Err(); err != nil {
		return 0, err
	}
	return elapsed, nil
}

type zeroSampleReader struct{}

func (zeroSampleReader) Read(p []byte) (int, error) {
	clear(p)
	return len(p), nil
}

func (s *LinuxParentServiceSampler) attest(ctx context.Context, association ParentAssociation, allowSolicitation bool, bridge *string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	observed, err := s.observe(ctx)
	if err != nil || !sameTrialAssociation(observed, association) {
		return ErrParentTrialInvalid
	}
	state, err := s.networkState(ctx, s.ifname)
	if err != nil || state.Interface != s.ifname || (bridge != nil && state.BridgeMaster != *bridge) || !sampleSourcePresent(state, s.source) {
		return ErrParentTrialInvalid
	}
	var route string
	if s.route != nil {
		route, err = s.route(ctx)
	} else {
		family := "-4"
		if s.source.Is6() {
			family = "-6"
		}
		var raw []byte
		raw, err = exec.CommandContext(ctx, "ip", family, "route", "get", s.destination.String(), "from", s.source.String()).CombinedOutput()
		route = string(raw)
	}
	if err != nil {
		return ErrParentTrialInvalid
	}
	if state.BridgeMaster != "" {
		run := func(name string, args ...string) ([]byte, error) {
			return exec.CommandContext(ctx, name, args...).CombinedOutput()
		}
		var solicit func()
		if allowSolicitation {
			solicit = func() {
				// Resolve the next-hop neighbor without sending sample bytes.
				warm, stop := context.WithTimeout(ctx, 400*time.Millisecond)
				defer stop()
				d := net.Dialer{LocalAddr: &net.TCPAddr{IP: net.IP(s.source.AsSlice())}}
				if conn, err := d.DialContext(warm, "tcp", net.JoinHostPort(s.destination.String(), strconv.Itoa(int(s.port)))); err == nil {
					conn.Close()
				}
			}
		}
		if !iproute.ResolveBridgeEgress(route, s.source.String(), s.destination.String(), state.BridgeMaster, s.ifname, run, solicit) {
			return ErrParentTrialInvalid
		}
	} else if !iproute.MatchesLookup(route, s.ifname, s.source.String(), s.destination.String()) {
		return ErrParentTrialInvalid
	}
	return nil
}

func sampleSourcePresent(state ParentNetworkState, source netip.Addr) bool {
	for _, raw := range append(append([]string(nil), state.Addresses...), state.MasterAddresses...) {
		prefix, err := netip.ParsePrefix(raw)
		if err == nil && prefix.Addr() == source {
			return true
		}
	}
	return false
}

func sampleNetworkState(ctx context.Context, ifname string) (ParentNetworkState, error) {
	if err := ctx.Err(); err != nil {
		return ParentNetworkState{}, err
	}
	iface, err := net.InterfaceByName(ifname)
	if err != nil {
		return ParentNetworkState{}, err
	}
	addresses, err := interfaceAddresses(iface)
	if err != nil {
		return ParentNetworkState{}, err
	}
	state := ParentNetworkState{Interface: ifname, Addresses: addresses}
	master, err := os.Readlink(filepath.Join("/sys/class/net", ifname, "master"))
	if err == nil {
		state.BridgeMaster = filepath.Base(master)
		bridge, err := net.InterfaceByName(state.BridgeMaster)
		if err != nil {
			return ParentNetworkState{}, err
		}
		state.MasterAddresses, err = interfaceAddresses(bridge)
		if err != nil {
			return ParentNetworkState{}, err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return ParentNetworkState{}, err
	}
	return state, ctx.Err()
}
