//go:build linux

package routefailover

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"os"
	"syscall"
	"time"
)

// Use the ordinary static-route origin. Ownership comes from the private
// netlink ACK and full selector receipt, not a reserved routing protocol.
const probeProtocol = syscall.RTPROT_STATIC
const probeSequence = 1

type probeLease struct {
	Table, Mark, Priority, Metric uint32
	IfName                        string
	IfIndex                       uint32
	Source, Destination, Gateway  netip.Addr
}

func (l probeLease) validate() error {
	if l.Table < 0x40000000 || l.Mark < 0x40000000 || l.Metric < 0x40000000 || l.Priority < 10000 || l.Priority >= 20000 || l.IfIndex == 0 || !interfaceName.MatchString(l.IfName) {
		return errors.New("invalid probe lease identity")
	}
	for _, a := range []netip.Addr{l.Source, l.Destination, l.Gateway} {
		if !a.Is4() || !a.IsGlobalUnicast() {
			return errors.New("invalid probe IPv4 address")
		}
	}
	return nil
}
func (l probeLease) attrs(rule bool) ([]byte, map[uint16][]byte) {
	header := make([]byte, syscall.SizeofRtMsg)
	header[0] = syscall.AF_INET
	header[1] = 32
	dst := l.Destination.As4()
	attrs := map[uint16][]byte{1: dst[:], 15: probeU32(l.Table)}
	if rule {
		src := l.Source.As4()
		header[2] = 32
		header[7] = 1 // FR_ACT_TO_TBL
		attrs[2] = src[:]
		attrs[6] = probeU32(l.Priority)
		attrs[10] = probeU32(l.Mark)
		attrs[16] = probeU32(^uint32(0))
		attrs[17] = append([]byte(l.IfName), 0)
		attrs[21] = []byte{probeProtocol} // FRA_PROTOCOL
	} else {
		gw := l.Gateway.As4()
		header[5] = probeProtocol
		header[7] = syscall.RTN_UNICAST
		binary.NativeEndian.PutUint32(header[8:], 4) // RTNH_F_ONLINK
		attrs[4] = probeU32(l.IfIndex)
		attrs[5] = gw[:]
		attrs[6] = probeU32(l.Metric)
	}
	return header, attrs
}
func probeU32(v uint32) []byte { b := make([]byte, 4); binary.NativeEndian.PutUint32(b, v); return b }
func (l probeLease) send(fd int, rule bool) error {
	return l.request(fd, rule, false)
}

func (l probeLease) request(fd int, rule, remove bool) error {
	h, attrs := l.attrs(rule)
	b := make([]byte, syscall.NLMSG_HDRLEN)
	typ := uint16(syscall.RTM_NEWROUTE)
	if rule {
		typ = syscall.RTM_NEWRULE
	}
	flags := uint16(syscall.NLM_F_REQUEST | syscall.NLM_F_ACK)
	if remove {
		typ++
	} else {
		flags |= syscall.NLM_F_CREATE | syscall.NLM_F_EXCL
	}
	binary.NativeEndian.PutUint16(b[4:], typ)
	binary.NativeEndian.PutUint16(b[6:], flags)
	binary.NativeEndian.PutUint32(b[8:], probeSequence)
	b = append(b, h...)
	for t, v := range attrs {
		size := 4 + len(v)
		at := make([]byte, (size+3)&^3)
		binary.NativeEndian.PutUint16(at, uint16(size))
		binary.NativeEndian.PutUint16(at[2:], t)
		copy(at[4:], v)
		b = append(b, at...)
	}
	binary.NativeEndian.PutUint32(b, uint32(len(b)))
	return syscall.Sendto(fd, b, 0, &syscall.SockaddrNetlink{Family: syscall.AF_NETLINK})
}
func probeSocket() (*os.File, error) {
	fd, err := syscall.Socket(syscall.AF_NETLINK, syscall.SOCK_RAW|syscall.SOCK_CLOEXEC, syscall.NETLINK_ROUTE)
	if err != nil {
		return nil, err
	}
	if err = syscall.Bind(fd, &syscall.SockaddrNetlink{Family: syscall.AF_NETLINK}); err != nil {
		syscall.Close(fd)
		return nil, err
	}
	return os.NewFile(uintptr(fd), "return-probe-rtnetlink"), nil
}

// Each FD has one ADD request, one sequence and one kernel ACK. Neither actor
// consumes it. The successful ACK survives SIGKILL of the writer, even between
// sendto and user-space bookkeeping. A kernel EEXIST is never an ownership receipt.
type probeKernelRefusal struct{ errno syscall.Errno }

func (e probeKernelRefusal) Error() string { return e.errno.Error() }
func (e probeKernelRefusal) Unwrap() error { return e.errno }

func probeACK(fd int) (bool, error) {
	b := make([]byte, 4096)
	n, from, err := syscall.Recvfrom(fd, b, syscall.MSG_PEEK|syscall.MSG_DONTWAIT)
	if errors.Is(err, syscall.EAGAIN) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	nl, ok := from.(*syscall.SockaddrNetlink)
	if !ok || nl.Pid != 0 {
		return false, errors.New("unexpected netlink sender")
	}
	m, e := syscall.ParseNetlinkMessage(b[:n])
	if e != nil || len(m) != 1 || m[0].Header.Seq != probeSequence || m[0].Header.Type != syscall.NLMSG_ERROR || len(m[0].Data) < 4 {
		return false, errors.New("unverified route operation ACK")
	}
	rc := int32(binary.NativeEndian.Uint32(m[0].Data))
	if rc < 0 {
		return false, probeKernelRefusal{syscall.Errno(-rc)}
	}
	if rc != 0 {
		return false, errors.New("malformed positive kernel ACK status")
	}
	return true, nil
}

// Only allow deletion of a kernel-acknowledged private entry that still
// matches its complete shape. Foreign references or duplicate entries block
// deletion rather than becoming collateral changes.
func (l probeLease) present(rule bool) (bool, error) {
	wantH, wantA := l.attrs(rule)
	request := syscall.RTM_GETROUTE
	if rule {
		request = syscall.RTM_GETRULE
	}
	found := false
	err := eachProbeFIB(request, func(h []byte, a map[uint16][]byte) error {
		table, e := attrNumber(a, 15, uint32(h[4]))
		if e != nil {
			return e
		}
		if table != l.Table {
			return nil
		}
		// Linux encodes large table IDs in RTA_TABLE and reports the
		// reserved RT_TABLE_COMPAT in the eight-bit rtmsg field.
		if h[4] == 252 && l.Table > 255 {
			h[4] = 0
		}
		// Source policy rules may also return a disabled suppress-prefix-length
		// and interface-group selector, both represented by UINT32_MAX.
		if rule {
			for _, id := range []uint16{13, 14} {
				if bytes.Equal(a[id], probeU32(^uint32(0))) {
					delete(a, id)
				}
			}
		}
		if found || !bytes.Equal(h, wantH) || len(a) != len(wantA) {
			return errors.New("private routing entry no longer has its exact identity")
		}
		for k, v := range wantA {
			if !bytes.Equal(a[k], v) {
				return fmt.Errorf("private routing attribute %d changed", k)
			}
		}
		found = true
		return nil
	})
	return found, err
}
func (l probeLease) clean(fds [2]int) error {
	for _, idx := range []int{1, 0} {
		ack, e := probeACK(fds[idx])
		if !ack {
			if e != nil {
				var kernelErr probeKernelRefusal
				if !errors.As(e, &kernelErr) {
					return e
				}
			}
			continue
		}
		rule := idx == 1
		exists, e := l.present(rule)
		if e != nil {
			return e
		}
		if !exists {
			continue
		}
		if !rule {
			if occupied, e := l.present(true); e != nil || occupied {
				return errors.New("private table still referenced")
			}
		}
		deleter, e := probeSocket()
		if e != nil {
			return e
		}
		fd := int(deleter.Fd())
		e = l.request(fd, rule, true)
		if e == nil {
			var accepted bool
			accepted, e = probeACK(fd)
			if e == nil && !accepted {
				e = errors.New("no kernel deletion ACK")
			}
		}
		deleter.Close()
		if e != nil {
			return e
		}
		if present, e := l.present(rule); e != nil || present {
			return errors.New("private probe entry did not clear cleanly")
		}

	}
	return nil
}

// RunMarkedProbeGuard is internal to the same root-owned agent, with two
// inherited NETLINK_ROUTE FDs and a parent-lifetime pipe. Ordinary CLI
// invocation has no such descriptors or trusted parent.
func RunMarkedProbeGuard(spec string, watch bool) error {
	parent, err := os.Stat(fmt.Sprintf("/proc/%d/exe", os.Getppid()))
	if err != nil {
		return err
	}
	self, err := os.Stat("/proc/self/exe")
	if err != nil || !os.SameFile(parent, self) {
		return errors.New("probe guard requires same-executable parent")
	}
	var l probeLease
	if err := json.Unmarshal([]byte(spec), &l); err != nil {
		return err
	}
	if err := l.validate(); err != nil {
		return err
	}
	fds := [2]int{3, 4}
	for _, fd := range fds {
		v, e := syscall.GetsockoptInt(fd, syscall.SOL_SOCKET, syscall.SO_PROTOCOL)
		if e != nil || v != syscall.NETLINK_ROUTE {
			return errors.New("missing inherited routing socket")
		}
		a, e := syscall.Getsockname(fd)
		if _, ok := a.(*syscall.SockaddrNetlink); e != nil || !ok {
			return errors.New("invalid inherited routing socket")
		}
	}
	if watch {
		// The parent retains the writer until the mutation child has inherited
		// it. EOF proves no future ADD can be submitted, including when
		// both the agent and mutation child are killed together.
		lifetime := os.NewFile(5, "private-probe-writer-lifetime")
		if lifetime == nil {
			return errors.New("missing writer-lifetime pipe")
		}
		defer lifetime.Close()
		info, e := lifetime.Stat()
		if e != nil || info.Mode()&os.ModeNamedPipe == 0 {
			return errors.New("invalid writer-lifetime pipe")
		}
		fmt.Println("watching")
		var b [1]byte
		if n, e := lifetime.Read(b[:]); n != 0 || e != io.EOF {
			return errors.New("invalid writer-lifetime completion")
		}
		return l.clean(fds)
	}
	if err := (probeSlot{l.Table, l.Mark, l.Priority, l.Metric}).free(); err != nil {
		return err
	}
	return l.hold(fds)
}
func (l probeLease) hold(fds [2]int) (err error) {
	defer func() { err = errors.Join(err, l.clean(fds)) }()
	for i, fd := range fds {
		if err := l.send(fd, i == 1); err != nil {
			return err
		}
		ack, e := probeACK(fd)
		if !ack {
			return errors.Join(errors.New("private lease add did not succeed"), e)
		}
		if ok, e := l.present(i == 1); e != nil || !ok {
			return fmt.Errorf("private lease readback failed: %v", e)
		}
	}
	fmt.Println("ready")
	closed := make(chan struct{})
	go func() { var b [1]byte; os.Stdin.Read(b[:]); close(closed) }()
	select {
	case <-closed:
	case <-time.After(3 * time.Second):
		return errors.New("private probe guard deadline elapsed")
	}
	return nil
}
