// Package wmeshgenl is a dependency-free generic-netlink client for the custom
// WMESH kernel module. It deliberately does not import internal/nl80211.
package wmeshgenl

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

	nlmsgNoop    = 1
	nlmsgError   = 2
	nlmsgDone    = 3
	nlmsgOverrun = 4

	genlIDCtrl           = 0x10
	ctrlCmdGetFamily     = 3
	ctrlAttrFamilyID     = 1
	ctrlAttrFamilyName   = 2
	ctrlAttrMcastGroups  = 7
	ctrlAttrMcastGrpName = 1
	ctrlAttrMcastGrpID   = 2

	nlaTypeMask = 0x3fff
)

// WMESH command IDs — must match kernel/wmesh_genl/wmesh_genl.c
const (
	CmdGetTopo    = 1
	CmdFrameRX    = 2
	CmdFrameTX    = 3
	CmdIfaceEvent = 4
)

// WMESH attribute IDs
const (
	AttrIfindex   = 1 // u32
	AttrMAC       = 2 // 6 bytes
	AttrFrame     = 3 // binary: frame payload
	AttrFrameLen  = 4 // u16
	AttrEventType = 5 // u8
)

// Event type values for CmdIfaceEvent
const (
	EvIfUp         uint8 = 1
	EvIfDown       uint8 = 2
	EvIfRegister   uint8 = 3
	EvIfUnregister uint8 = 4
)

var (
	ErrClosed    = errors.New("wmeshgenl: client closed")
	ErrShort     = errors.New("wmeshgenl: short netlink message")
	ErrMalformed = errors.New("wmeshgenl: malformed netlink message")
	ErrOverflow  = errors.New("wmeshgenl: message buffer full")
	ErrNoFamily  = errors.New("wmeshgenl: generic-netlink family not found")
	ErrNoGroup   = errors.New("wmeshgenl: multicast group not found")
	ErrInvalid   = errors.New("wmeshgenl: invalid argument")
)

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

type mcastGroup struct {
	name string
	id   uint32
}

func align4(n int) int { return (n + 3) &^ 3 }

func u32attr(typ uint16, value uint32) attribute {
	var b [4]byte
	binary.NativeEndian.PutUint32(b[:], value)
	return attribute{typ: typ, data: b[:]}
}

func u16attr(typ uint16, value uint16) attribute {
	var b [2]byte
	binary.NativeEndian.PutUint16(b[:], value)
	return attribute{typ: typ, data: b[:]}
}

func u8attr(typ uint16, value uint8) attribute {
	return attribute{typ: typ, data: []byte{value}}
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
	walkAttrs(attrs, func(typ uint16, payload []byte) error {
		switch typ {
		case AttrIfindex:
			if len(payload) >= 4 {
				e.Ifindex = int(binary.NativeEndian.Uint32(payload))
			}
		case AttrMAC:
			if len(payload) >= 6 {
				copy(e.MAC[:], payload[:6])
			}
		case AttrFrame:
			e.Frame = append([]byte(nil), payload...)
		case AttrEventType:
			if len(payload) >= 1 {
				e.EvType = payload[0]
			}
		}
		return nil
	})
	return e
}
