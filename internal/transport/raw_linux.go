//go:build linux

package transport

import (
	"encoding/binary"
	"fmt"
	"syscall"
	"time"
	"unsafe"
)

// Socket option constants that may be absent from older syscall packages.
// Values are from asm-generic (used by arm64, mips64, riscv64, etc.).
const (
	soTimestampNS  = 35 // SO_TIMESTAMPNS
	scmTimestampNS = 35 // SCM_TIMESTAMPNS (same value as the sockopt)
	soBusyPoll     = 46 // SO_BUSY_POLL
	soPriority     = 12 // SO_PRIORITY

	// 802.11e WMM: socket priority 262 (256+6) maps to UP 6 → AC_VO in
	// mac80211's cfg80211_classify8021d. A bare 6 only works when skb->priority
	// is in 0..7 AND the driver honours that path, which most wifi drivers do
	// not for non-IP EtherTypes. 256+UP is the kernel convention documented in
	// net/wireless/util.c; it needs CAP_NET_RAW (we're root).
	wmmVoicePriority = 256 + 6
)

// Raw is a non-blocking AF_PACKET SOCK_DGRAM socket bound to EtherType. With
// SOCK_DGRAM the kernel builds the Ethernet header on send and strips it on
// receive; the daemon sees only the payload and the source/dest in sockaddr_ll.
type Raw struct {
	fd       int
	protocol uint16 // network byte order
	feat     Features

	// recvmsg scratch: iovec(16) + sockaddr_ll(20) + control(128) + msghdr(56)
	iov  [2]uintptr // iovec: base, len
	sa   [sockaddrLLLen]byte
	ctrl [128]byte
}

// RawOptions controls optional socket tuning. All fields are opt-in; zero
// values leave the socket at its default.
type RawOptions struct {
	IfIndex int // zero for all interfaces, otherwise binds both reception and transmission
	// BusyPollUS enables SO_BUSY_POLL with the given microsecond budget. The
	// kernel busy-polls the NIC driver for this long before sleeping in poll,
	// trading CPU for latency. Requires CONFIG_NET_RX_BUSY_POLL in the kernel
	// and a NAPI-aware driver; often a no-op on wifi. Default 0 (disabled).
	BusyPollUS int
}

// listenRaw is the shared socket setup for ListenRaw and ListenRawIface.
func listenRaw(ethertype uint16, ifindex int, opts RawOptions) (*Raw, []string, error) {
	proto := htons(ethertype)
	fd, err := syscall.Socket(syscall.AF_PACKET, syscall.SOCK_DGRAM|syscall.SOCK_CLOEXEC, 0)
	if err != nil {
		return nil, nil, fmt.Errorf("open AF_PACKET socket: %w", err)
	}

	sa := &syscall.SockaddrLinklayer{Protocol: proto, Ifindex: ifindex}
	if err := syscall.Bind(fd, sa); err != nil {
		syscall.Close(fd)
		return nil, nil, fmt.Errorf("bind packet socket: %w", err)
	}
	if err := syscall.SetNonblock(fd, true); err != nil {
		syscall.Close(fd)
		return nil, nil, fmt.Errorf("set nonblocking: %w", err)
	}
	if err := syscall.SetsockoptInt(fd, syscall.SOL_SOCKET, syscall.SO_RCVBUF, 256*1024); err != nil {
		syscall.Close(fd)
		return nil, nil, fmt.Errorf("set receive buffer: %w", err)
	}

	r := &Raw{fd: fd, protocol: proto}
	var warnings []string

	if ifindex != 0 {
		r.feat.BoundIface = ifindex
	}

	// --- best-effort socket options ---

	// SO_TIMESTAMPNS: request nanosecond-resolution kernel RX timestamps. The
	// kernel delivers them as SCM_TIMESTAMPNS ancillary data on recvmsg. This
	// gives the daemon the exact NIC-to-socket arrival time rather than when
	// ppoll returned the fd as readable, removing event-loop jitter from RTT.
	if err := syscall.SetsockoptInt(fd, syscall.SOL_SOCKET, soTimestampNS, 1); err != nil {
		warnings = append(warnings, fmt.Sprintf("SO_TIMESTAMPNS: %v (falling back to userspace timestamps)", err))
	} else {
		r.feat.RxTimestamp = true
	}

	// SO_PRIORITY: map control frames to 802.11e WMM AC_VO (Voice, highest
	// priority). Priority 256+6 tells mac80211 to use UP 6 for non-IP frames
	// carried over AF_PACKET. This ensures control frames are transmitted before
	// bulk data on congested wifi links.
	if err := syscall.SetsockoptInt(fd, syscall.SOL_SOCKET, soPriority, wmmVoicePriority); err != nil {
		warnings = append(warnings, fmt.Sprintf("SO_PRIORITY=%d: %v (control frames use default AC_BE)", wmmVoicePriority, err))
	} else {
		r.feat.Priority = true
	}

	// SO_BUSY_POLL: tell the kernel to busy-poll the NIC driver for the given
	// microseconds before sleeping in poll/ppoll. Trades CPU for latency; only
	// effective on NAPI-capable drivers with CONFIG_NET_RX_BUSY_POLL.
	if opts.BusyPollUS > 0 {
		if err := syscall.SetsockoptInt(fd, syscall.SOL_SOCKET, soBusyPoll, opts.BusyPollUS); err != nil {
			warnings = append(warnings, fmt.Sprintf("SO_BUSY_POLL=%dµs: %v (using normal poll sleep)", opts.BusyPollUS, err))
		} else {
			r.feat.BusyPollUS = opts.BusyPollUS
		}
	}

	return r, warnings, nil
}

// ListenRaw opens a packet socket for the given EtherType on all interfaces.
// Use JoinMulticast to receive multicast frames.
func ListenRaw(ethertype uint16) (*Raw, error) {
	r, warnings, err := listenRaw(ethertype, 0, RawOptions{})
	if err != nil {
		return nil, err
	}
	for _, w := range warnings {
		fmt.Println("transport:", w)
	}
	return r, nil
}

// ListenRawOpts opens a packet socket with explicit options. It returns any
// non-fatal warnings about socket options that could not be applied.
func ListenRawOpts(ethertype uint16, opts RawOptions) (*Raw, []string, error) {
	return listenRaw(ethertype, opts.IfIndex, opts)
}

// ListenRawIface opens a packet socket bound to a SPECIFIC interface (by
// ifindex), so frames from other interfaces are not delivered. This enables
// per-link latency measurement when the daemon opens one socket per radio.
// The event loop already supports multiple fds.
func ListenRawIface(ethertype uint16, ifindex int, opts RawOptions) (*Raw, []string, error) {
	if ifindex <= 0 {
		return nil, nil, fmt.Errorf("ListenRawIface: invalid ifindex %d", ifindex)
	}
	return listenRaw(ethertype, ifindex, opts)
}

// Features returns which best-effort options were successfully applied.
func (r *Raw) Features() Features { return r.feat }

// Fd returns the underlying file descriptor for the event loop.
func (r *Raw) Fd() int { return r.fd }

// Close closes the socket.
func (r *Raw) Close() error { return syscall.Close(r.fd) }

// JoinMulticast joins the multicast group on the given interface index.
func (r *Raw) JoinMulticast(group [6]byte, ifindex int) error {
	// struct packet_mreq: ifindex(4) type(2) alen(2) address(8) = 16 bytes
	var req [16]byte
	if bound := r.feat.BoundIface; bound != 0 && bound != ifindex {
		return fmt.Errorf("multicast interface %d outside bound interface %d", ifindex, bound)
	}
	binary.NativeEndian.PutUint32(req[:4], uint32(ifindex))
	binary.NativeEndian.PutUint16(req[4:6], syscall.PACKET_MR_MULTICAST)
	binary.NativeEndian.PutUint16(req[6:8], 6)
	copy(req[8:14], group[:])
	if err := syscall.SetsockoptString(r.fd, syscall.SOL_PACKET, syscall.PACKET_ADD_MEMBERSHIP, string(req[:])); err != nil {
		return fmt.Errorf("join multicast on ifindex %d: %w", ifindex, err)
	}
	return nil
}

// Recv reads one frame payload (no Ethernet header) into buf. It returns the
// payload length, the source address (MAC + ifindex), the kernel receive
// timestamp (falls back to time.Now() if unavailable), whether the payload was
// truncated, and a raw errno (0 on success, EAGAIN when empty).
//
// The kernel RX timestamp (from SO_TIMESTAMPNS) is a software timestamp taken
// at netif_receive_skb entry — after the wifi driver/firmware delay but before
// socket queueing and ppoll wakeup. It is NOT the NIC hardware arrival time
// (that would need SOF_TIMESTAMPING_RX_HARDWARE, which wifi drivers do not
// provide). It removes event-loop scheduling jitter from latency measurements
// but includes driver IRQ-to-softirq latency. The timestamp is CLOCK_REALTIME;
// using it in time.Sub with a time.Now() TX timestamp gives wall-clock RTT,
// which is correct at the sub-second cadence of the control plane (NTP drift is
// negligible at this scale).
func (r *Raw) Recv(buf []byte) (n int, from Addr, rxTime time.Time, truncated bool, errno syscall.Errno) {
	if len(buf) == 0 {
		return 0, Addr{}, time.Time{}, false, syscall.EINVAL
	}

	// Set up the iovec for the payload.
	r.iov[0] = uintptr(unsafe.Pointer(&buf[0]))
	r.iov[1] = uintptr(len(buf))

	salen := uint32(sockaddrLLLen)

	// struct msghdr on LP64 (arm64):
	//   msg_name(8) msg_namelen(4) [pad4] msg_iov(8) msg_iovlen(8)
	//   msg_control(8) msg_controllen(8) msg_flags(4) [pad4] = 56 bytes
	var mh [56]byte
	// msg_name = &r.sa
	*(*uintptr)(unsafe.Pointer(&mh[0])) = uintptr(unsafe.Pointer(&r.sa[0]))
	// msg_namelen
	*(*uint32)(unsafe.Pointer(&mh[8])) = salen
	// msg_iov = &r.iov
	*(*uintptr)(unsafe.Pointer(&mh[16])) = uintptr(unsafe.Pointer(&r.iov[0]))
	// msg_iovlen = 1
	*(*uintptr)(unsafe.Pointer(&mh[24])) = 1

	if r.feat.RxTimestamp {
		// msg_control = &r.ctrl
		*(*uintptr)(unsafe.Pointer(&mh[32])) = uintptr(unsafe.Pointer(&r.ctrl[0]))
		// msg_controllen
		*(*uintptr)(unsafe.Pointer(&mh[40])) = uintptr(len(r.ctrl))
	}

	r1, _, e := syscall.Syscall6(
		syscall.SYS_RECVMSG,
		uintptr(r.fd),
		uintptr(unsafe.Pointer(&mh[0])),
		uintptr(syscall.MSG_TRUNC|syscall.MSG_DONTWAIT),
		0, 0, 0,
	)
	if e != 0 {
		return 0, Addr{}, time.Time{}, false, e
	}

	from, _ = parseLL(r.sa[:])

	// Extract kernel timestamp from cmsg, if present.
	rxTime = time.Time{}
	if r.feat.RxTimestamp {
		ctrlLen := *(*uintptr)(unsafe.Pointer(&mh[40]))
		flags := *(*int32)(unsafe.Pointer(&mh[48]))
		if flags&syscall.MSG_CTRUNC == 0 && ctrlLen > 0 {
			rxTime, _ = ParseTimestampNS(r.ctrl[:ctrlLen], syscall.SOL_SOCKET, scmTimestampNS)
		}
	}
	if rxTime.IsZero() {
		rxTime = time.Now()
	}

	size := int(r1)
	if size > len(buf) {
		return len(buf), from, rxTime, true, 0
	}
	return size, from, rxTime, false, 0
}

// SendTo sends b to dst. The kernel builds the Ethernet header from the
// sockaddr_ll fields (dest MAC, ifindex, protocol).
func (r *Raw) SendTo(dst Addr, b []byte) error {
	ifindex := int(dst.Ifindex)
	if bound := r.feat.BoundIface; bound != 0 {
		if ifindex != 0 && ifindex != bound {
			return fmt.Errorf("destination interface %d outside bound interface %d", ifindex, bound)
		}
		// AF_PACKET sendto requires an explicit device even on a bound
		// socket. Refuse to send after the kernel loses that binding.
		addr, err := syscall.Getsockname(r.fd)
		if err != nil {
			return err
		}
		link, ok := addr.(*syscall.SockaddrLinklayer)
		if !ok || link.Ifindex != bound {
			return fmt.Errorf("control interface %d detached", bound)
		}
		ifindex = bound
	}
	sa := &syscall.SockaddrLinklayer{
		Protocol: r.protocol,
		Ifindex:  ifindex,
		Halen:    6,
	}
	copy(sa.Addr[:6], dst.MAC[:])
	if err := syscall.Sendto(r.fd, b, 0, sa); err != nil {
		return fmt.Errorf("sendto: %w", err)
	}
	return nil
}

// GetCoalesce reads the interrupt coalescing parameters for the named interface
// using ETHTOOL_GCOALESCE via ioctl. It uses the Raw socket's fd (any AF fd
// works for ethtool ioctls). Returns a zero EthtoolCoalesce with Supported=false
// and no error when the driver does not support the query (EOPNOTSUPP), which is
// normal for wifi virtual interfaces.
func (r *Raw) GetCoalesce(ifname string) (EthtoolCoalesce, error) {
	return getCoalesce(r.fd, ifname)
}

// getCoalesce performs the SIOCETHTOOL ioctl for ETHTOOL_GCOALESCE.
func getCoalesce(fd int, ifname string) (EthtoolCoalesce, error) {
	const (
		siocEthtool      = 0x8946
		ethtoolGCoalesce = 0x0000000e
	)

	// struct ethtool_coalesce: cmd(4) + 22*u32 = 92 bytes
	var coal [92]byte
	*(*uint32)(unsafe.Pointer(&coal[0])) = ethtoolGCoalesce

	// struct ifreq: name(16) + ifr_data(8) = 40 bytes on LP64 (actual size is
	// IFNAMSIZ(16) + union(24) = 40, but we only need the pointer).
	var ifr [40]byte
	if len(ifname) >= 16 {
		return EthtoolCoalesce{}, fmt.Errorf("interface name %q too long", ifname)
	}
	copy(ifr[:16], ifname)
	*(*uintptr)(unsafe.Pointer(&ifr[16])) = uintptr(unsafe.Pointer(&coal[0]))

	_, _, errno := syscall.Syscall(
		syscall.SYS_IOCTL,
		uintptr(fd),
		siocEthtool,
		uintptr(unsafe.Pointer(&ifr[0])),
	)
	if errno != 0 {
		if errno == syscall.EOPNOTSUPP || errno == syscall.ENOTSUP {
			return EthtoolCoalesce{}, nil // not supported, not an error
		}
		return EthtoolCoalesce{}, fmt.Errorf("ETHTOOL_GCOALESCE %s: %w", ifname, errno)
	}

	c, ok := ParseEthtoolCoalesce(coal[:])
	if !ok {
		return EthtoolCoalesce{}, fmt.Errorf("ETHTOOL_GCOALESCE %s: response too short", ifname)
	}
	return c, nil
}

func htons(v uint16) uint16 { return v<<8 | v>>8 }
