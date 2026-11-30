//go:build linux

package nl80211

import (
	"encoding/binary"
	"errors"
	"fmt"
	"strings"
	"syscall"
	"time"
)

const (
	afNetlink            = 16
	netlinkGeneric       = 16
	maxStations          = 512
	maxInterfaces        = 256
	solNetlink           = 270
	netlinkAddMembership = 1
)

// Client owns one resolved NETLINK_GENERIC socket. It is not safe for
// concurrent use; callers that need concurrency should open one per goroutine.
type Client struct {
	fd     int
	pid    uint32
	seq    uint32
	family uint16
	groups []mcastGroup
	open   bool
}

// Open connects to generic netlink and resolves the nl80211 family by name.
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
	family, err := c.resolveFamily("nl80211")
	if err != nil {
		return fail(err)
	}
	c.family = family
	return c, nil
}

// Close releases the socket. It is safe to call more than once.
func (c *Client) Close() error {
	if c == nil || !c.open {
		return nil
	}
	err := syscall.Close(c.fd)
	c.fd = -1
	c.open = false
	return err
}

func (c *Client) nextSeq() uint32 {
	c.seq++
	if c.seq == 0 {
		c.seq = 1
	}
	return c.seq
}

func (c *Client) resolveFamily(name string) (uint16, error) {
	var family uint16
	err := c.execute(genlIDCtrl, ctrlCmdGetFamily, 1, nlmFRequest, false, false,
		[]attribute{stringAttr(ctrlAttrFamilyName, name)},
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
				groups, err := parseMcastGroups(g)
				if err != nil {
					return err
				}
				c.groups = groups
			}
			return nil
		})
	if err != nil {
		return 0, err
	}
	if family == 0 {
		return 0, ErrNoFamily
	}
	return family, nil
}

func (c *Client) execute(family uint16, cmd, version uint8, flags uint16, dump, wantAck bool, attrs []attribute, visit func(cmd uint8, attrs []byte) error) error {
	if c == nil || !c.open {
		return ErrClosed
	}
	seq := c.nextSeq()
	var scratch [1024]byte
	req, err := buildRequest(scratch[:], family, flags, seq, c.pid, cmd, version, attrs...)
	if err != nil {
		return err
	}
	if err := syscall.Sendto(c.fd, req, 0, &syscall.SockaddrNetlink{Family: afNetlink}); err != nil {
		return err
	}
	buf := make([]byte, 32*1024)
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
		if done || (!dump && replied && !wantAck) {
			return nil
		}
	}
}

// Stations returns at most 512 associated stations for ifindex.
func (c *Client) Stations(ifindex int) ([]Station, error) {
	if ifindex <= 0 {
		return nil, ErrInvalid
	}
	stations := make([]Station, 0, 16)
	err := c.execute(c.family, nl80211CmdGetSta, 0, nlmFRequest|nlmFDump, true, false,
		[]attribute{u32attr(nl80211AttrIfindex, uint32(ifindex))},
		func(_ uint8, attrs []byte) error {
			if len(stations) >= maxStations {
				return nil
			}
			s, ok, err := parseStation(attrs)
			if err != nil {
				return err
			}
			if ok {
				stations = append(stations, s)
			}
			return nil
		})
	return stations, err
}

// Interfaces is a read-only nl80211 snapshot. It rejects a truncated dump
// because missing an AP would make a channel-compatibility guard unsafe.
func (c *Client) Interfaces() ([]Interface, error) {
	interfaces := make([]Interface, 0, 16)
	err := c.execute(c.family, nl80211CmdGetIf, 0, nlmFRequest|nlmFDump, true, false,
		nil, func(_ uint8, attrs []byte) error {
			iface, ok, err := parseInterface(attrs)
			if err != nil {
				return err
			}
			if !ok {
				return ErrMalformed
			}
			if len(interfaces) >= maxInterfaces {
				return ErrOverflow
			}
			interfaces = append(interfaces, iface)
			return nil
		})
	return interfaces, err
}

// GetStation reads one peer by MAC. ok is false when the peer is absent.
func (c *Client) GetStation(ifindex int, mac [6]byte) (Station, bool, error) {
	if ifindex <= 0 || mac == ([6]byte{}) {
		return Station{}, false, ErrInvalid
	}
	var station Station
	var found bool
	err := c.execute(c.family, nl80211CmdGetSta, 0, nlmFRequest, false, false,
		[]attribute{u32attr(nl80211AttrIfindex, uint32(ifindex)), {typ: nl80211AttrMAC, data: mac[:]}},
		func(_ uint8, attrs []byte) error {
			var err error
			station, found, err = parseStation(attrs)
			return err
		})
	if errors.Is(err, syscall.ENOENT) {
		return Station{}, false, nil
	}
	return station, found, err
}

// SetStationAirtimeWeight programs the standard cfg80211/mac80211 station
// scheduler weight. Drivers that do not implement it return EOPNOTSUPP.
func (c *Client) SetStationAirtimeWeight(ifindex int, mac [6]byte, weight uint16) error {
	if ifindex <= 0 || mac == ([6]byte{}) || weight == 0 {
		return ErrInvalid
	}
	return c.execute(c.family, nl80211CmdSetSta, 0, nlmFRequest|nlmFAck, false, true,
		[]attribute{
			u32attr(nl80211AttrIfindex, uint32(ifindex)),
			{typ: nl80211AttrMAC, data: mac[:]},
			u16attr(nl80211AttrAirtimeWeight, weight),
		}, nil)
}

// SetPowerSave turns 802.11 power save on or off for a station interface with
// the standard NL80211_CMD_SET_POWER_SAVE. A backhaul station must not doze:
// with power save on, the access point buffers frames for it until the next
// beacon, which adds up to a beacon interval of delay to everything sent to it.
func (c *Client) SetPowerSave(ifindex int, on bool) error {
	if ifindex <= 0 {
		return ErrInvalid
	}
	state := uint32(0)
	if on {
		state = 1
	}
	return c.execute(c.family, nl80211CmdSetPS, 0, nlmFRequest|nlmFAck, false, true,
		[]attribute{u32attr(nl80211AttrIfindex, uint32(ifindex)), u32attr(nl80211AttrPSState, state)}, nil)
}

// SurveyInUse returns the active-channel survey, if the driver exposes one.
func (c *Client) SurveyInUse(ifindex int) (Survey, bool, error) {
	if ifindex <= 0 {
		return Survey{}, false, ErrInvalid
	}
	var survey Survey
	var found bool
	err := c.execute(c.family, nl80211CmdGetSurvey, 0, nlmFRequest|nlmFDump, true, false,
		[]attribute{u32attr(nl80211AttrIfindex, uint32(ifindex))},
		func(_ uint8, attrs []byte) error {
			if found {
				return nil
			}
			var err error
			survey, found, err = parseSurvey(attrs)
			return err
		})
	return survey, found, err
}

// newInterface creates a standard nl80211 virtual interface on phy.
func (c *Client) newInterface(phy int, ifname string, iftype uint32, fourAddr bool) error {
	if phy < 0 || ifname == "" || len(ifname) > 15 || strings.IndexByte(ifname, 0) >= 0 {
		return ErrInvalid
	}
	attrs := []attribute{
		u32attr(nl80211AttrWiphy, uint32(phy)),
		stringAttr(nl80211AttrIfname, ifname),
		u32attr(nl80211AttrIftype, iftype),
	}
	if fourAddr {
		attrs = append(attrs, u8attr(nl80211Attr4Addr, 1))
	}
	return c.execute(c.family, nl80211CmdNewIf, 0, nlmFRequest|nlmFAck, false, true, attrs, nil)
}

// NewStationInterface creates a managed station vdev on phy.
func (c *Client) NewStationInterface(phy int, ifname string, fourAddr bool) error {
	if fourAddr {
		_, err := c.newPersistentFourAddrStation(phy, ifname)
		return err
	}
	return c.newInterface(phy, ifname, nl80211IftypeStation, false)
}

// EnableStationFourAddr requests four-address operation on an existing VIF.
// Callers own its lifetime and verify effective mode separately with GET_INTERFACE.
func (c *Client) EnableStationFourAddr(ifindex int) error {
	if ifindex <= 0 {
		return ErrInvalid
	}
	return c.execute(c.family, nl80211CmdSetIf, 0, nlmFRequest|nlmFAck, false, true,
		[]attribute{u32attr(nl80211AttrIfindex, uint32(ifindex)), u8attr(nl80211Attr4Addr, 1)}, nil)
}

// WiphyFeatures returns the standard 32-bit feature mask for one PHY.
func (c *Client) WiphyFeatures(phy int) (uint32, error) {
	const getWiphy, featureFlags = 1, 143
	var flags uint32
	var found bool
	if phy < 0 {
		return 0, ErrInvalid
	}
	err := c.execute(c.family, getWiphy, 0, nlmFRequest, false, false,
		[]attribute{u32attr(nl80211AttrWiphy, uint32(phy))}, func(_ uint8, attrs []byte) error {
			id, ok, err := findAttr(attrs, nl80211AttrWiphy)
			if err != nil || !ok || len(id) != 4 || binary.NativeEndian.Uint32(id) != uint32(phy) {
				return ErrMalformed
			}
			v, ok, err := findAttr(attrs, featureFlags)
			if err != nil || !ok || len(v) != 4 {
				return ErrMalformed
			}
			flags, found = binary.NativeEndian.Uint32(v), true
			return nil
		})
	if err == nil && !found {
		return 0, ErrMalformed
	}
	return flags, err
}

// NewOwnedInterface asks the driver to assign the MAC and binds the VIF
// lifetime to this socket. The kernel's creation reply identifies the VIF.
func (c *Client) NewOwnedInterface(phy int, name string, mode uint32) (Interface, [6]byte, error) {
	return c.createInterfaceReceipt(phy, name, mode, false, true)
}

// NewOwnedFourAddrStation creates a socket-owned managed VIF with four-address mode enabled in the creation request.
func (c *Client) NewOwnedFourAddrStation(phy int, name string) (Interface, [6]byte, error) {
	return c.createInterfaceReceipt(phy, name, nl80211IftypeStation, true, true)
}

// NewOwnedQSDKMLDStation uses the QSDK iw NEW_INTERFACE attribute for
// mld_iface. The caller must qualify the vendor ABI and verify master/lower
// links independently. A socket-owned member vanishes if this client dies.
func (c *Client) NewOwnedQSDKMLDStation(phy int, name, parent string) (Interface, [6]byte, error) {
	if len(parent) == 0 || len(parent) > 15 || strings.IndexByte(parent, 0) >= 0 || parent == name {
		return Interface{}, [6]byte{}, ErrInvalid
	}
	const qsdkMLDInterface = 352
	return c.createInterfaceReceipt(phy, name, nl80211IftypeStation, false, true, stringAttr(qsdkMLDInterface, parent))
}

func (c *Client) createInterfaceReceipt(phy int, name string, mode uint32, fourAddr, socketOwned bool, extra ...attribute) (Interface, [6]byte, error) {
	var it Interface
	var mac [6]byte
	if (mode != nl80211IftypeStation && mode != nl80211IftypeAP) || phy < 0 || len(name) == 0 || len(name) > 15 || strings.IndexByte(name, 0) >= 0 {
		return it, mac, ErrInvalid
	}
	const socketOwner = 204
	createAttrs := []attribute{
		u32attr(nl80211AttrWiphy, uint32(phy)), stringAttr(nl80211AttrIfname, name), u32attr(nl80211AttrIftype, mode),
	}
	createAttrs = append(createAttrs, extra...)
	if socketOwned {
		createAttrs = append(createAttrs, attribute{typ: socketOwner})
	}
	if fourAddr {
		createAttrs = append(createAttrs, u8attr(nl80211Attr4Addr, 1))
	}
	err := c.execute(c.family, nl80211CmdNewIf, 0, nlmFRequest|nlmFAck, false, true, createAttrs, func(cmd uint8, attrs []byte) error {
		ev := parseEvent(cmd, attrs)
		var ok bool
		it, ok = ev.CreatedInterface(mode)
		if !ok || it.Name != name || it.Wiphy != phy {
			return fmt.Errorf("%w: requested %s phy%d, got cmd %d interface %+v MAC %x", ErrMalformed, name, phy, cmd, it, ev.MAC)
		}
		mac = ev.MAC
		return nil
	})
	if err == nil && it.Ifindex <= 0 {
		err = ErrMalformed
	}
	return it, mac, err
}

// NewMeshInterface creates an IEEE 802.11s mesh-point vdev on phy.
func (c *Client) NewMeshInterface(phy int, ifname string) error {
	return c.newInterface(phy, ifname, nl80211IftypeMeshPoint, false)
}

// DeleteInterface deletes a virtual interface by ifindex.
func (c *Client) DeleteInterface(ifindex int) error {
	if ifindex <= 0 {
		return ErrInvalid
	}
	return c.execute(c.family, nl80211CmdDelIf, 0, nlmFRequest|nlmFAck, false, true,
		[]attribute{u32attr(nl80211AttrIfindex, uint32(ifindex))}, nil)
}

func withClient(fn func(*Client) error) error {
	c, err := Open()
	if err != nil {
		return err
	}
	defer c.Close()
	return fn(c)
}

func Stations(ifindex int) (out []Station, err error) {
	err = withClient(func(c *Client) error { out, err = c.Stations(ifindex); return err })
	return
}

func Interfaces() (out []Interface, err error) {
	err = withClient(func(c *Client) error { out, err = c.Interfaces(); return err })
	return
}

func GetStation(ifindex int, mac [6]byte) (out Station, ok bool, err error) {
	err = withClient(func(c *Client) error { out, ok, err = c.GetStation(ifindex, mac); return err })
	return
}

func SetStationAirtimeWeight(ifindex int, mac [6]byte, weight uint16) error {
	return withClient(func(c *Client) error { return c.SetStationAirtimeWeight(ifindex, mac, weight) })
}

func SetPowerSave(ifindex int, on bool) error {
	return withClient(func(c *Client) error { return c.SetPowerSave(ifindex, on) })
}

func SurveyInUse(ifindex int) (out Survey, ok bool, err error) {
	err = withClient(func(c *Client) error { out, ok, err = c.SurveyInUse(ifindex); return err })
	return
}

func NewStationInterface(phy int, ifname string, fourAddr bool) error {
	return withClient(func(c *Client) error { return c.NewStationInterface(phy, ifname, fourAddr) })
}

func NewMeshInterface(phy int, ifname string) error {
	return withClient(func(c *Client) error { return c.NewMeshInterface(phy, ifname) })
}

func DeleteInterface(ifindex int) error {
	return withClient(func(c *Client) error { return c.DeleteInterface(ifindex) })
}

// VendorCmd sends an NL80211_CMD_VENDOR command. vendorID is the vendor OUI
// (e.g. QCAVendorID = 0x001374). subcmd is the vendor subcommand. data is the
// vendor-specific payload (may be nil). Returns the response payload.
func (c *Client) VendorCmd(ifindex int, vendorID uint32, subcmd uint32, data []byte) ([]byte, error) {
	if ifindex <= 0 {
		return nil, ErrInvalid
	}
	attrs := []attribute{
		u32attr(nl80211AttrIfindex, uint32(ifindex)),
		u32attr(nl80211AttrVendorID, vendorID),
		u32attr(nl80211AttrVendorSubcmd, subcmd),
	}
	if data != nil {
		attrs = append(attrs, attribute{typ: nl80211AttrVendorData, data: data})
	}
	var resp []byte
	err := c.execute(c.family, CmdVendor, 0, nlmFRequest|nlmFAck, false, true, attrs,
		func(_ uint8, body []byte) error {
			p, ok, perr := findAttr(body, nl80211AttrVendorData)
			if perr != nil {
				return perr
			}
			if ok {
				resp = append([]byte(nil), p...)
			}
			return nil
		})
	return resp, err
}

func VendorCmd(ifindex int, vendorID uint32, subcmd uint32, data []byte) (resp []byte, err error) {
	err = withClient(func(c *Client) error { resp, err = c.VendorCmd(ifindex, vendorID, subcmd, data); return err })
	return
}

// SendFrame sends a raw management frame via NL80211_CMD_FRAME.
// buf is the full 802.11 frame (MAC header + body, no radiotap). cfg80211
// requires the frame's SA (and, for AP/mesh interfaces, its BSSID) to equal
// the interface address; it does not fill them in. freqMHz is the channel
// frequency; 0 omits NL80211_ATTR_WIPHY_FREQ so the driver uses the
// interface's current channel. Returns the cookie for correlating with
// CMD_FRAME_TX_STATUS events.
func (c *Client) SendFrame(ifindex int, freqMHz uint32, buf []byte) (uint64, error) {
	if ifindex <= 0 || len(buf) < 24 {
		return 0, ErrInvalid
	}
	attrs := []attribute{
		u32attr(nl80211AttrIfindex, uint32(ifindex)),
		{typ: nl80211AttrFrame, data: buf},
	}
	if freqMHz != 0 {
		attrs = append(attrs, u32attr(nl80211AttrWiphyFreq, freqMHz))
	}
	var cookie uint64
	err := c.execute(c.family, CmdFrame, 0, nlmFRequest, false, false, attrs,
		func(_ uint8, attrs []byte) error {
			p, ok, perr := findAttr(attrs, nl80211AttrCookie)
			if perr != nil {
				return perr
			}
			if ok && len(p) >= 8 {
				cookie = binary.NativeEndian.Uint64(p)
			}
			return nil
		})
	return cookie, err
}

// RegisterFrame registers interest in receiving specific management frame
// subtypes. frameType is the IEEE 802.11 frame type/subtype field (e.g.
// 0x00d0 for action frames). match is a prefix matched against the frame
// body after the MAC header; it may be empty to match every frame of that
// subtype. The kernel requires NL80211_ATTR_FRAME_MATCH to be present even
// when empty, so it is always sent.
//
// The registration is bound to this client's netlink socket: matching frames
// are delivered to it as unicast NL80211_CMD_FRAME messages, and the
// registration is dropped when the socket closes. The client must therefore
// stay open and be read for as long as frames are wanted; a throw-away client
// (as withClient would create) registers nothing useful.
func (c *Client) RegisterFrame(ifindex int, frameType uint16, match []byte) error {
	if ifindex <= 0 {
		return ErrInvalid
	}
	if match == nil {
		match = []byte{}
	}
	attrs := []attribute{
		u32attr(nl80211AttrIfindex, uint32(ifindex)),
		u16attr(nl80211AttrFrameType, frameType),
		{typ: nl80211AttrFrameMatch, data: match},
	}
	return c.execute(c.family, nl80211CmdRegisterFrame, 0, nlmFRequest|nlmFAck, false, true, attrs, nil)
}

func SendFrame(ifindex int, freqMHz uint32, buf []byte) (cookie uint64, err error) {
	err = withClient(func(c *Client) error { cookie, err = c.SendFrame(ifindex, freqMHz, buf); return err })
	return
}

// EventListener receives nl80211 multicast events on a dedicated netlink
// socket. It is not safe for concurrent use.
type EventListener struct {
	fd     int
	family uint16
	open   bool
}

// OpenEventListener opens a dedicated generic-netlink socket, resolves the
// nl80211 family, and subscribes to the named multicast groups (e.g. "mlme",
// "scan", "regulatory").
func OpenEventListener(groups ...string) (*EventListener, error) {
	c, err := Open()
	if err != nil {
		return nil, err
	}
	for _, name := range groups {
		var id uint32
		for _, g := range c.groups {
			if g.name == name {
				id = g.id
				break
			}
		}
		if id == 0 {
			c.Close()
			return nil, ErrNoGroup
		}
		if err := syscall.SetsockoptInt(c.fd, solNetlink, netlinkAddMembership, int(id)); err != nil {
			c.Close()
			return nil, err
		}
	}
	l := &EventListener{fd: c.fd, family: c.family, open: true}
	c.fd = -1
	c.open = false
	return l, nil
}

// Recv blocks until an nl80211 multicast event arrives and parses it into an
// Event. The returned Event.Attrs aliases buf and is only valid until the
// next call to Recv. EAGAIN means the receive timeout expired with no event;
// ENOBUFS means the kernel dropped events because the socket queue overflowed.
// Both are recoverable.
func (l *EventListener) Recv(buf []byte) (Event, error) {
	if l == nil || !l.open {
		return Event{}, ErrClosed
	}
	for {
		n, _, err := syscall.Recvfrom(l.fd, buf, 0)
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
			if m.typ == l.family {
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

// Fd returns the underlying file descriptor for use with ppoll(2).
func (l *EventListener) Fd() int {
	if l == nil {
		return -1
	}
	return l.fd
}

// Close releases the socket. It is safe to call more than once.
func (l *EventListener) Close() error {
	if l == nil || !l.open {
		return nil
	}
	err := syscall.Close(l.fd)
	l.fd = -1
	l.open = false
	return err
}
