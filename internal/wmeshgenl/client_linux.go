//go:build linux

package wmeshgenl

import (
	"encoding/binary"
	"syscall"
	"time"
)

const (
	afNetlink            = 16
	netlinkGeneric       = 16
	solNetlink           = 270
	netlinkAddMembership = 1
	familyName           = "WMESH"
)

// Client owns one resolved NETLINK_GENERIC socket connected to the WMESH
// family. It is not safe for concurrent use.
//
// Use separate Clients for request/reply (SendFrame) and for event
// subscription (SubscribeEvents + RecvEvent). A request waits for the reply
// whose sequence number matches and discards everything else that arrives on
// the socket meanwhile, including multicast events (which carry sequence 0),
// so a SendFrame on a subscribed Client silently loses events.
type Client struct {
	fd       int
	pid      uint32
	family   uint16
	seq      uint32
	buf      [4096]byte
	mcEvents uint32
	open     bool
}

// Event is a parsed WMESH multicast notification.
type Event struct {
	Cmd     uint8
	Ifindex int
	MAC     [6]byte
	Frame   []byte // only for CmdFrameRX
	EvType  uint8  // only for CmdIfaceEvent
}

// Open connects to generic netlink and resolves the WMESH family.
func Open() (*Client, error) {
	fd, err := syscall.Socket(afNetlink, syscall.SOCK_RAW, netlinkGeneric)
	if err != nil {
		return nil, err
	}
	c := &Client{fd: fd, seq: 1, open: true}
	fail := func(err error) (*Client, error) {
		syscall.Close(fd)
		return nil, err
	}
	if err := syscall.Bind(fd, &syscall.SockaddrNetlink{Family: afNetlink}); err != nil {
		return fail(err)
	}
	if sa, err := syscall.Getsockname(fd); err == nil {
		if nl, ok := sa.(*syscall.SockaddrNetlink); ok {
			c.pid = nl.Pid
		}
	}
	tv := syscall.NsecToTimeval((3 * time.Second).Nanoseconds())
	if err := syscall.SetsockoptTimeval(fd, syscall.SOL_SOCKET, syscall.SO_RCVTIMEO, &tv); err != nil {
		return fail(err)
	}
	family, groups, err := c.resolveFamily()
	if err != nil {
		return fail(err)
	}
	c.family = family
	for _, g := range groups {
		if g.name == "events" {
			c.mcEvents = g.id
			break
		}
	}
	return c, nil
}

// Close releases the socket. Safe to call more than once.
func (c *Client) Close() error {
	if c == nil || !c.open {
		return nil
	}
	err := syscall.Close(c.fd)
	c.fd = -1
	c.open = false
	return err
}

// Fd returns the underlying file descriptor for use with ppoll(2).
func (c *Client) Fd() int {
	if c == nil {
		return -1
	}
	return c.fd
}

func (c *Client) nextSeq() uint32 {
	c.seq++
	if c.seq == 0 {
		c.seq = 1
	}
	return c.seq
}

func (c *Client) resolveFamily() (uint16, []mcastGroup, error) {
	var family uint16
	var groups []mcastGroup
	err := c.execute(genlIDCtrl, ctrlCmdGetFamily, 1, nlmFRequest, false,
		[]attribute{stringAttr(ctrlAttrFamilyName, familyName)},
		func(_ uint8, attrs []byte) error {
			p, ok, err := findAttr(attrs, ctrlAttrFamilyID)
			if err != nil {
				return err
			}
			if ok && len(p) >= 2 {
				family = binary.NativeEndian.Uint16(p)
			}
			g, ok, err := findAttr(attrs, ctrlAttrMcastGroups)
			if err != nil {
				return err
			}
			if ok {
				var perr error
				groups, perr = parseMcastGroups(g)
				if perr != nil {
					return perr
				}
			}
			return nil
		})
	if err != nil {
		return 0, nil, err
	}
	if family == 0 {
		return 0, nil, ErrNoFamily
	}
	return family, groups, nil
}

func (c *Client) execute(family uint16, cmd, version uint8, flags uint16, wantAck bool, attrs []attribute, visit func(cmd uint8, attrs []byte) error) error {
	if c == nil || !c.open {
		return ErrClosed
	}
	seq := c.nextSeq()
	req, err := buildRequest(c.buf[:], family, flags, seq, c.pid, cmd, version, attrs...)
	if err != nil {
		return err
	}
	if err := syscall.Sendto(c.fd, req, 0, &syscall.SockaddrNetlink{Family: afNetlink}); err != nil {
		return err
	}
	buf := make([]byte, 4096)
	for {
		n, _, err := syscall.Recvfrom(c.fd, buf, 0)
		if err != nil {
			return err
		}
		done, replied := false, false
		err = parseMessages(buf[:n], func(m message) error {
			if m.seq != seq {
				return nil
			}
			switch m.typ {
			case nlmsgError:
				if len(m.body) < 4 {
					return ErrShort
				}
				code := int32(binary.NativeEndian.Uint32(m.body[:4]))
				if code != 0 {
					return syscall.Errno(-code)
				}
				done = true
			case nlmsgDone:
				done = true
			case nlmsgNoop:
			case nlmsgOverrun:
				return syscall.ENOBUFS
			default:
				replied = true
				if visit != nil {
					return visit(m.cmd, m.body)
				}
			}
			return nil
		})
		if err != nil {
			return err
		}
		if done || (replied && !wantAck) {
			return nil
		}
	}
}

// SendFrame injects a frame via the kernel module's FRAME_TX command. The
// payload is at most 1500 bytes (WMESH_MAX_FRAME in the kernel policy). Do not
// call it on a Client that has joined the events group: see the Client doc.
func (c *Client) SendFrame(ifindex int, dstMAC [6]byte, payload []byte) error {
	if ifindex <= 0 || len(payload) == 0 || len(payload) > 1500 {
		return ErrInvalid
	}
	return c.execute(c.family, CmdFrameTX, 1, nlmFRequest|nlmFAck, true,
		[]attribute{
			u32attr(AttrIfindex, uint32(ifindex)),
			{typ: AttrMAC, data: dstMAC[:]},
			{typ: AttrFrame, data: payload},
			u16attr(AttrFrameLen, uint16(len(payload))),
		}, nil)
}

// SubscribeEvents joins the "events" multicast group. A subscribed Client
// should only be used with RecvEvent; see the Client doc.
func (c *Client) SubscribeEvents() error {
	if c == nil || !c.open {
		return ErrClosed
	}
	if c.mcEvents == 0 {
		return ErrNoGroup
	}
	return syscall.SetsockoptInt(c.fd, solNetlink, netlinkAddMembership, int(c.mcEvents))
}

// RecvEvent blocks until a WMESH event arrives. The returned Event.Frame is
// copied and safe to retain. EAGAIN means the receive timeout expired; ENOBUFS
// means the kernel dropped events. Both are recoverable.
//
// buf must hold a whole netlink datagram: 4096 bytes is enough for a FRAME_RX
// event carrying a 1500-byte payload. A smaller buffer makes the kernel
// truncate the datagram, which surfaces as ErrMalformed rather than a clean
// size error.
func (c *Client) RecvEvent(buf []byte) (Event, error) {
	if c == nil || !c.open {
		return Event{}, ErrClosed
	}
	for {
		n, _, err := syscall.Recvfrom(c.fd, buf, 0)
		if err != nil {
			return Event{}, err
		}
		var ev Event
		var found bool
		err = parseMessages(buf[:n], func(m message) error {
			if found {
				return nil
			}
			switch m.typ {
			case nlmsgNoop, nlmsgDone, nlmsgError, nlmsgOverrun:
				return nil
			}
			if m.typ == c.family {
				ev = parseEvent(m.cmd, m.body)
				found = true
			}
			return nil
		})
		if err != nil {
			return Event{}, err
		}
		if found {
			return ev, nil
		}
	}
}
