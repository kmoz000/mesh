//go:build linux

package main

import (
	"encoding/hex"
	"errors"
	"net"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"wantasticmesh/internal/controller"
	"wantasticmesh/internal/pathtelemetry"
)

func servicePlan(value string) ([16]byte, error) {
	var plan [16]byte
	if len(value) != 32 {
		return plan, errors.New("service-path plan must be 32 hex digits")
	}
	_, err := hex.Decode(plan[:], []byte(value))
	if err != nil || plan == ([16]byte{}) {
		return plan, errors.New("invalid service-path plan")
	}
	return plan, nil
}

func parseServicePathPolicy(value string) (controller.ServicePathPolicy, error) {
	var p controller.ServicePathPolicy
	f := strings.Split(value, ",")
	if len(f) != 7 {
		return p, errors.New("expected peer,plan,source,endpoint,interface,ifindex,mac")
	}
	if err := parseHexInto(p.Peer[:], f[0], "service-path peer"); err != nil {
		return p, err
	}
	var err error
	if p.Plan, err = servicePlan(f[1]); err != nil {
		return p, err
	}
	if p.Source, err = netip.ParseAddr(f[2]); err != nil {
		return p, err
	}
	if p.Endpoint, err = netip.ParseAddrPort(f[3]); err != nil {
		return p, err
	}
	p.Interface = f[4]
	index, err := strconv.ParseUint(f[5], 10, 31)
	if err != nil {
		return p, err
	}
	p.IfIndex = uint32(index)
	mac, err := net.ParseMAC(f[6])
	if err != nil || len(mac) != 6 {
		return p, errors.New("invalid service-path station MAC")
	}
	copy(p.MAC[:], mac)
	return p, nil
}

type serviceProofRecorder struct {
	mu         sync.Mutex
	plan       [16]byte
	generation uint64
	proof      pathtelemetry.ServicePath
	at         time.Time
	pipe       [2]int
}

func newServiceProofRecorder(plan [16]byte) (*serviceProofRecorder, error) {
	r := &serviceProofRecorder{plan: plan}
	if err := syscall.Pipe2(r.pipe[:], syscall.O_NONBLOCK|syscall.O_CLOEXEC); err != nil {
		return nil, err
	}
	return r, nil
}

func (r *serviceProofRecorder) close() {
	r.mu.Lock()
	defer r.mu.Unlock()
	syscall.Close(r.pipe[0])
	syscall.Close(r.pipe[1])
	r.pipe[1] = -1
}
func (r *serviceProofRecorder) clear() {
	r.mu.Lock()
	r.proof = pathtelemetry.ServicePath{}
	r.mu.Unlock()
}
func (r *serviceProofRecorder) begin(iface string, src netip.Addr, ep netip.AddrPort) func() {
	r.mu.Lock()
	r.generation++
	gen := r.generation
	r.proof = pathtelemetry.ServicePath{}
	r.mu.Unlock()
	before, err := net.InterfaceByName(iface)
	if err != nil || len(before.HardwareAddr) != 6 {
		return nil
	}
	p := pathtelemetry.ServicePath{Plan: r.plan, Source: src, Endpoint: ep, Generation: gen, Interface: iface, IfIndex: uint32(before.Index)}
	copy(p.MAC[:], before.HardwareAddr)
	if !p.Valid() {
		return nil
	}
	return func() {
		after, err := net.InterfaceByName(iface)
		if err != nil || before.Index != after.Index || before.HardwareAddr.String() != after.HardwareAddr.String() {
			return
		}
		r.mu.Lock()
		defer r.mu.Unlock()
		if gen != r.generation || r.pipe[1] < 0 {
			return
		}
		r.proof = p
		r.at = time.Now()
		// A full pipe already has a pending wakeup on the sole transport loop.
		_, _ = syscall.Write(r.pipe[1], []byte{1})
	}
}

func (r *serviceProofRecorder) snapshot(now time.Time) pathtelemetry.ServicePath {
	r.mu.Lock()
	defer r.mu.Unlock()
	age := now.Sub(r.at)
	if r.proof.Generation == 0 || age < 0 || age >= pathtelemetry.ServicePathTTL {
		return pathtelemetry.ServicePath{}
	}
	p := r.proof
	p.AgeMS = uint16((age + time.Millisecond - 1) / time.Millisecond)
	if !p.Valid() {
		return pathtelemetry.ServicePath{}
	}
	return p
}
