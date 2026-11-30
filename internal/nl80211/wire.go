// Package nl80211 is a small, dependency-free generic-netlink client for the
// standard Linux nl80211 ABI. It deliberately implements only the operations
// WantasticMesh needs and contains no vendor commands.
package nl80211

import (
	"encoding/binary"
	"errors"
)

const (
	nlHeaderLen   = 16
	genlHeaderLen = 4
	attrHeaderLen = 4

	nlmFRequest = 0x01
	nlmFAck     = 0x04
	nlmFDump    = 0x300

	nlmsgNoop    = 1
	nlmsgError   = 2
	nlmsgDone    = 3
	nlmsgOverrun = 4

	genlIDCtrl              = 0x10
	ctrlCmdGetFamily        = 3
	ctrlAttrFamilyID        = 1
	ctrlAttrFamilyName      = 2
	ctrlAttrMcastGroups     = 7
	ctrlAttrMcastGrpName    = 1
	ctrlAttrMcastGrpID      = 2
	nl80211CmdGetIf         = 5
	nl80211CmdSetIf         = 6
	nl80211CmdNewIf         = 7
	nl80211CmdDelIf         = 8
	nl80211CmdSetSta        = 18
	nl80211CmdGetSta        = 17
	nl80211CmdGetSurvey     = 50
	nl80211CmdRegisterFrame = 58 // NL80211_CMD_REGISTER_FRAME (56 is CANCEL_REMAIN_ON_CHANNEL)
	nl80211CmdSetPS         = 61

	nl80211AttrWiphy         = 1
	nl80211AttrIfindex       = 3
	nl80211AttrIfname        = 4
	nl80211AttrIftype        = 5
	nl80211AttrMAC           = 6
	nl80211AttrStaInfo       = 21
	nl80211AttrWiphyFreq     = 38
	nl80211AttrFrame         = 51
	nl80211Attr4Addr         = 83
	nl80211AttrSurveyInfo    = 84
	nl80211AttrDuration      = 87
	nl80211AttrCookie        = 88
	nl80211AttrFrameMatch    = 91 // NL80211_ATTR_FRAME_MATCH (75 is WPA_VERSIONS)
	nl80211AttrPSState       = 93
	nl80211AttrFrameType     = 101
	nl80211AttrDontWaitAck   = 142 // NL80211_ATTR_DONT_WAIT_FOR_ACK
	nl80211AttrChannelWidth  = 159
	nl80211AttrAirtimeWeight = 274 // NL80211_ATTR_AIRTIME_WEIGHT (273 is PEER_MEASUREMENTS)

	nl80211IftypeStation   = 2
	nl80211IftypeAP        = 3
	nl80211IftypeMeshPoint = 7

	CmdVendor               = 103
	nl80211AttrVendorID     = 195
	nl80211AttrVendorSubcmd = 196
	nl80211AttrVendorData   = 197

	QCAVendorID = 0x001374

	QCASubcmdGeneric     = 0x4a // station info, channel info, stats
	QCASubcmdGetSetParam = 0xc8 // frequency, channel width, ACS state
	QCASubcmdSpecial     = 0xce // special-case generic

	staInfoAssocAtBootTime = 42
	staInfoConnectedTime   = 16
	staInfoInactive        = 1
	staInfoRXBytes32       = 2
	staInfoTXBytes32       = 3
	staInfoRXPackets       = 9
	staInfoTXPackets       = 10
	staInfoTXRetries       = 11
	staInfoTXFailed        = 12
	staInfoSignal          = 7
	staInfoTxRate          = 8
	staInfoRxRate          = 14
	staInfoRXBytes64       = 23
	staInfoTXBytes64       = 24
	staInfoRXDuration      = 32
	staInfoTXDuration      = 39
	staInfoAirtimeWeight   = 40

	rateInfoBitrate   = 1
	rateInfoBitrate32 = 5

	surveyFrequency = 1
	surveyNoise     = 2
	surveyInUse     = 3
	surveyTime      = 4
	surveyTimeBusy  = 5

	nlaTypeMask = 0x3fff
)

const (
	StationHasSignal uint16 = 1 << iota
	StationHasRXBitrate
	StationHasTXBitrate
	StationHasRXPackets
	StationHasTXPackets
	StationHasTXRetries
	StationHasTXFailed
	StationHasRXBytes
	StationHasTXBytes
	StationHasRXDuration
	StationHasTXDuration
	StationHasAirtimeWeight
	StationHasInactive
)

const (
	SurveyHasFrequency uint8 = 1 << iota
	SurveyHasNoise
	SurveyHasTime
	SurveyHasBusy
)

// nl80211 command values carried by multicast events.
const (
	CmdNewStation     uint8 = 19
	CmdDelStation     uint8 = 20
	CmdDisconnect     uint8 = 48
	CmdFrame          uint8 = 59
	CmdFrameTxStatus  uint8 = 60
	CmdChSwitchNotify uint8 = 88
	CmdRadarDetect    uint8 = 94
)

var (
	ErrUnsupported = errors.New("nl80211: unsupported platform")
	ErrClosed      = errors.New("nl80211: client closed")
	ErrInvalid     = errors.New("nl80211: invalid argument")
	ErrShort       = errors.New("nl80211: short netlink message")
	ErrMalformed   = errors.New("nl80211: malformed netlink message")
	ErrOverflow    = errors.New("nl80211: message buffer full")
	ErrNoFamily    = errors.New("nl80211: generic-netlink family not found")
	ErrNoGroup     = errors.New("nl80211: multicast group not found")
)

// Station is the bounded subset of NL80211_ATTR_STA_INFO used by the control
// plane. Bitrates are expressed in the kernel ABI's units of 100 kbit/s.
type Station struct {
	AssocBootNS      uint64
	ConnectedSeconds uint32
	RXPHY, TXPHY     RateDetails
	MAC              [6]byte
	SignalDBm        int8
	Have             uint16
	InactiveMs       uint32
	RXBitrate100Kbps uint32
	TXBitrate100Kbps uint32
	RXPackets        uint32
	TXPackets        uint32
	TXRetries        uint32
	TXFailed         uint32
	RXBytes          uint64
	TXBytes          uint64
	RXBytesBits      uint8 // 32 or 64; zero when absent
	TXBytesBits      uint8
	RXDurationUS     uint64
	TXDurationUS     uint64
	AirtimeWeight    uint16
}

// Survey is the active-channel subset of NL80211_ATTR_SURVEY_INFO.
type Survey struct {
	FrequencyMHz uint32
	NoiseDBm     int8
	Have         uint8
	TimeMs       uint64
	BusyMs       uint64
}

// Interface is the channel and type snapshot returned by GET_INTERFACE.
// HaveFreq distinguishes an unreported channel from a zero-MHz value.
type Interface struct {
	WidthMHz        uint16 // contiguous operating width from GET_INTERFACE, zero when unknown
	FourAddr        bool   // true only when GET_INTERFACE reports four-address mode enabled
	HaveFourAddr    bool   // attribute present even when disabled
	InvalidFourAddr bool   // attribute present but not a single 0 or 1 byte
	MAC             [6]byte
	HaveMAC         bool
	Ifindex         int
	Name            string
	Wiphy           int
	Type            uint32
	FreqMHz         uint32
	HaveFreq        bool
}

const InterfaceTypeStation = nl80211IftypeStation
const InterfaceTypeAP = nl80211IftypeAP

// Event is a parsed nl80211 multicast notification. Attrs aliases the
// receive buffer and is only valid until the next Recv call. For
// NEW_STATION/DEL_STATION events the full attribute set (including
// NL80211_ATTR_STA_INFO) is available via Attrs and can be fed to
// parseStation.
type Event struct {
	Cmd     uint8
	Ifindex int
	MAC     [6]byte
	FreqMHz uint32
	Attrs   []byte
}

type mcastGroup struct {
	name string
	id   uint32
}

type attribute struct {
	typ  uint16
	data []byte
}

type message struct {
	typ   uint16
	flags uint16
	seq   uint32
	pid   uint32
	cmd   uint8
	body  []byte
}

func align4(n int) int { return (n + 3) &^ 3 }

func u32attr(typ uint16, value uint32) attribute {
	var b [4]byte
	binary.NativeEndian.PutUint32(b[:], value)
	return attribute{typ: typ, data: b[:]}
}

func u8attr(typ uint16, value uint8) attribute {
	return attribute{typ: typ, data: []byte{value}}
}

func u16attr(typ uint16, value uint16) attribute {
	var b [2]byte
	binary.NativeEndian.PutUint16(b[:], value)
	return attribute{typ: typ, data: b[:]}
}

func stringAttr(typ uint16, value string) attribute {
	b := make([]byte, len(value)+1)
	copy(b, value)
	return attribute{typ: typ, data: b}
}

func buildRequest(dst []byte, family, flags uint16, seq, pid uint32, cmd, version uint8, attrs ...attribute) ([]byte, error) {
	need := nlHeaderLen + genlHeaderLen
	for _, a := range attrs {
		if len(a.data) > 0xffff-attrHeaderLen {
			return nil, ErrOverflow
		}
		need += align4(attrHeaderLen + len(a.data))
	}
	if need > len(dst) {
		return nil, ErrOverflow
	}
	b := dst[:need]
	for i := range b {
		b[i] = 0
	}
	binary.NativeEndian.PutUint32(b[0:4], uint32(need))
	binary.NativeEndian.PutUint16(b[4:6], family)
	binary.NativeEndian.PutUint16(b[6:8], flags)
	binary.NativeEndian.PutUint32(b[8:12], seq)
	binary.NativeEndian.PutUint32(b[12:16], pid)
	b[16], b[17] = cmd, version
	off := nlHeaderLen + genlHeaderLen
	for _, a := range attrs {
		length := attrHeaderLen + len(a.data)
		binary.NativeEndian.PutUint16(b[off:off+2], uint16(length))
		binary.NativeEndian.PutUint16(b[off+2:off+4], a.typ)
		copy(b[off+4:off+length], a.data)
		off += align4(length)
	}
	return b, nil
}

func parseMessages(data []byte, visit func(message) error) error {
	for len(data) > 0 {
		if len(data) < nlHeaderLen {
			return ErrShort
		}
		length := int(binary.NativeEndian.Uint32(data[0:4]))
		if length < nlHeaderLen || length > len(data) {
			return ErrMalformed
		}
		m := message{
			typ:   binary.NativeEndian.Uint16(data[4:6]),
			flags: binary.NativeEndian.Uint16(data[6:8]),
			seq:   binary.NativeEndian.Uint32(data[8:12]),
			pid:   binary.NativeEndian.Uint32(data[12:16]),
		}
		if m.typ == nlmsgError || m.typ == nlmsgDone || m.typ == nlmsgNoop || m.typ == nlmsgOverrun {
			m.body = data[nlHeaderLen:length]
		} else {
			if length < nlHeaderLen+genlHeaderLen {
				return ErrShort
			}
			m.cmd = data[nlHeaderLen]
			m.body = data[nlHeaderLen+genlHeaderLen : length]
		}
		if err := visit(m); err != nil {
			return err
		}
		consumed := align4(length)
		if consumed >= len(data) {
			return nil
		}
		data = data[consumed:]
	}
	return nil
}

func walkAttrs(data []byte, visit func(typ uint16, payload []byte) error) error {
	for len(data) > 0 {
		if len(data) < attrHeaderLen {
			return ErrShort
		}
		length := int(binary.NativeEndian.Uint16(data[0:2]))
		if length < attrHeaderLen || length > len(data) {
			return ErrMalformed
		}
		typ := binary.NativeEndian.Uint16(data[2:4]) & nlaTypeMask
		if err := visit(typ, data[attrHeaderLen:length]); err != nil {
			return err
		}
		consumed := align4(length)
		if consumed >= len(data) {
			return nil
		}
		data = data[consumed:]
	}
	return nil
}

func findAttr(data []byte, wanted uint16) ([]byte, bool, error) {
	var found []byte
	var ok bool
	err := walkAttrs(data, func(typ uint16, payload []byte) error {
		if !ok && typ == wanted {
			found, ok = payload, true
		}
		return nil
	})
	return found, ok, err
}

func parseInterface(attrs []byte) (Interface, bool, error) {
	var iface Interface
	var haveIndex, haveWiphy, haveType bool
	err := walkAttrs(attrs, func(typ uint16, payload []byte) error {
		switch typ {
		case nl80211AttrIfindex:
			if len(payload) >= 4 {
				iface.Ifindex = int(binary.NativeEndian.Uint32(payload))
				haveIndex = true
			}
		case nl80211AttrIfname:
			for n, b := range payload {
				if b == 0 {
					payload = payload[:n]
					break
				}
			}
			iface.Name = string(payload)
		case nl80211AttrWiphy:
			if len(payload) >= 4 {
				iface.Wiphy = int(binary.NativeEndian.Uint32(payload))
				haveWiphy = true
			}
		case nl80211AttrIftype:
			if len(payload) >= 4 {
				iface.Type = binary.NativeEndian.Uint32(payload)
				haveType = true
			}
		case nl80211AttrChannelWidth:
			if len(payload) == 4 {
				// nl80211_chan_width. 80+80 is distinct from contiguous 160.
				widths := [...]uint16{20, 20, 40, 80, 0, 160, 5, 10, 1, 2, 4, 8, 16, 320}
				if width := binary.NativeEndian.Uint32(payload); width < uint32(len(widths)) {
					iface.WidthMHz = widths[width]
				}
			}
		case nl80211Attr4Addr:
			iface.HaveFourAddr = true
			iface.InvalidFourAddr = len(payload) != 1 || payload[0] > 1
			iface.FourAddr = len(payload) == 1 && payload[0] == 1
		case nl80211AttrMAC:
			if len(payload) == len(iface.MAC) {
				copy(iface.MAC[:], payload)
				iface.HaveMAC = true
			}
		case nl80211AttrWiphyFreq:
			if len(payload) >= 4 {
				iface.FreqMHz = binary.NativeEndian.Uint32(payload)
				iface.HaveFreq = true
			}
		}
		return nil
	})
	return iface, haveIndex && iface.Ifindex > 0 && iface.Name != "" && haveWiphy && haveType, err
}

func parseStation(attrs []byte) (Station, bool, error) {
	var s Station
	var haveRXBytes64, haveTXBytes64 bool
	mac, ok, err := findAttr(attrs, nl80211AttrMAC)
	if err != nil {
		return s, false, err
	}
	if !ok || len(mac) < len(s.MAC) {
		return s, false, nil
	}
	copy(s.MAC[:], mac[:6])
	info, ok, err := findAttr(attrs, nl80211AttrStaInfo)
	if err != nil || !ok {
		return s, true, err
	}
	err = walkAttrs(info, func(typ uint16, payload []byte) error {
		switch typ {
		case staInfoAssocAtBootTime: // nanoseconds
			if len(payload) == 8 {
				s.AssocBootNS = binary.NativeEndian.Uint64(payload)
			}
		case staInfoConnectedTime: // seconds
			if len(payload) == 4 {
				s.ConnectedSeconds = binary.NativeEndian.Uint32(payload)
			}
		case staInfoInactive:
			if len(payload) == 4 {
				s.InactiveMs = binary.NativeEndian.Uint32(payload)
				s.Have |= StationHasInactive
			}
		case staInfoSignal:
			if len(payload) >= 1 {
				s.SignalDBm = int8(payload[0])
				s.Have |= StationHasSignal
			}
		case staInfoRxRate:
			s.RXBitrate100Kbps, s.RXPHY = parseStationRate(payload)
			if s.RXBitrate100Kbps != 0 {
				s.Have |= StationHasRXBitrate
			}
		case staInfoTxRate:
			s.TXBitrate100Kbps, s.TXPHY = parseStationRate(payload)
			if s.TXBitrate100Kbps != 0 {
				s.Have |= StationHasTXBitrate
			}
		case staInfoRXPackets:
			if len(payload) >= 4 {
				s.RXPackets = binary.NativeEndian.Uint32(payload)
				s.Have |= StationHasRXPackets
			}
		case staInfoTXPackets:
			if len(payload) >= 4 {
				s.TXPackets = binary.NativeEndian.Uint32(payload)
				s.Have |= StationHasTXPackets
			}
		case staInfoTXRetries:
			if len(payload) >= 4 {
				s.TXRetries = binary.NativeEndian.Uint32(payload)
				s.Have |= StationHasTXRetries
			}
		case staInfoTXFailed:
			if len(payload) >= 4 {
				s.TXFailed = binary.NativeEndian.Uint32(payload)
				s.Have |= StationHasTXFailed
			}
		case staInfoRXBytes32:
			if len(payload) >= 4 && !haveRXBytes64 {
				s.RXBytes = uint64(binary.NativeEndian.Uint32(payload))
				s.RXBytesBits = 32
				s.Have |= StationHasRXBytes
			}
		case staInfoTXBytes32:
			if len(payload) >= 4 && !haveTXBytes64 {
				s.TXBytes = uint64(binary.NativeEndian.Uint32(payload))
				s.TXBytesBits = 32
				s.Have |= StationHasTXBytes
			}
		case staInfoRXBytes64:
			if len(payload) >= 8 {
				s.RXBytes = binary.NativeEndian.Uint64(payload)
				s.RXBytesBits = 64
				s.Have |= StationHasRXBytes
				haveRXBytes64 = true
			}
		case staInfoTXBytes64:
			if len(payload) >= 8 {
				s.TXBytes = binary.NativeEndian.Uint64(payload)
				s.TXBytesBits = 64
				s.Have |= StationHasTXBytes
				haveTXBytes64 = true
			}
		case staInfoRXDuration:
			if len(payload) >= 8 {
				s.RXDurationUS = binary.NativeEndian.Uint64(payload)
				s.Have |= StationHasRXDuration
			}
		case staInfoTXDuration:
			if len(payload) >= 8 {
				s.TXDurationUS = binary.NativeEndian.Uint64(payload)
				s.Have |= StationHasTXDuration
			}
		case staInfoAirtimeWeight:
			if len(payload) >= 2 {
				s.AirtimeWeight = binary.NativeEndian.Uint16(payload)
				s.Have |= StationHasAirtimeWeight
			}
		}
		return nil
	})
	return s, true, err
}

func parseSurvey(attrs []byte) (Survey, bool, error) {
	var s Survey
	info, ok, err := findAttr(attrs, nl80211AttrSurveyInfo)
	if err != nil || !ok {
		return s, false, err
	}
	if _, inUse, ierr := findAttr(info, surveyInUse); ierr != nil || !inUse {
		return s, false, ierr
	}
	err = walkAttrs(info, func(typ uint16, payload []byte) error {
		switch typ {
		case surveyFrequency:
			if len(payload) >= 4 {
				s.FrequencyMHz = binary.NativeEndian.Uint32(payload)
				s.Have |= SurveyHasFrequency
			}
		case surveyNoise:
			if len(payload) >= 1 {
				s.NoiseDBm = int8(payload[0])
				s.Have |= SurveyHasNoise
			}
		case surveyTime:
			if len(payload) >= 8 {
				s.TimeMs = binary.NativeEndian.Uint64(payload)
				s.Have |= SurveyHasTime
			}
		case surveyTimeBusy:
			if len(payload) >= 8 {
				s.BusyMs = binary.NativeEndian.Uint64(payload)
				s.Have |= SurveyHasBusy
			}
		}
		return nil
	})
	return s, true, err
}

func parseMcastGroups(data []byte) ([]mcastGroup, error) {
	var groups []mcastGroup
	err := walkAttrs(data, func(_ uint16, entry []byte) error {
		var g mcastGroup
		if err := walkAttrs(entry, func(typ uint16, payload []byte) error {
			switch typ {
			case ctrlAttrMcastGrpName:
				if len(payload) > 0 && payload[len(payload)-1] == 0 {
					payload = payload[:len(payload)-1]
				}
				g.name = string(payload)
			case ctrlAttrMcastGrpID:
				if len(payload) >= 4 {
					g.id = binary.NativeEndian.Uint32(payload)
				}
			}
			return nil
		}); err != nil {
			return err
		}
		if g.name != "" && g.id != 0 {
			groups = append(groups, g)
		}
		return nil
	})
	return groups, err
}

func parseEvent(cmd uint8, attrs []byte) Event {
	var e Event
	e.Cmd = cmd
	e.Attrs = attrs
	walkAttrs(attrs, func(typ uint16, payload []byte) error {
		switch typ {
		case nl80211AttrIfindex:
			if len(payload) >= 4 {
				e.Ifindex = int(binary.NativeEndian.Uint32(payload))
			}
		case nl80211AttrMAC:
			if len(payload) >= 6 {
				copy(e.MAC[:], payload[:6])
			}
		case nl80211AttrWiphyFreq:
			if len(payload) >= 4 {
				e.FreqMHz = binary.NativeEndian.Uint32(payload)
			}
		}
		return nil
	})
	return e
}

// CreatedInterface decodes the identity in a NEW_INTERFACE event/reply.
func (e Event) CreatedInterface(mode uint32) (Interface, bool) {
	if e.Cmd != nl80211CmdNewIf || e.MAC == ([6]byte{}) || e.MAC[0]&1 != 0 {
		return Interface{}, false
	}
	it, ok, err := parseInterface(e.Attrs)
	return it, ok && err == nil && it.Type == mode && it.Ifindex == e.Ifindex
}
