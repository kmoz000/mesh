//go:build linux

package routefailover

import (
	"encoding/binary"
	"errors"
	"fmt"
	"syscall"
)

// Query the kernel's numeric IDs directly. The iproute2 version in QSDK
// renders table aliases and does not support the -N display option.
func eachProbeFIB(request int, visit func([]byte, map[uint16][]byte) error) error {
	raw, err := syscall.NetlinkRIB(request, syscall.AF_INET)
	if err != nil {
		return err
	}
	messages, err := syscall.ParseNetlinkMessage(raw)
	if err != nil {
		return err
	}
	for _, m := range messages {
		if m.Header.Flags&0x10 != 0 {
			return errors.New("interrupted routing dump")
		}
		if m.Header.Type == syscall.NLMSG_DONE {
			continue
		}
		if int(m.Header.Type) != request-2 || len(m.Data) < syscall.SizeofRtMsg {
			return errors.New("unexpected kernel routing record")
		}
		if m.Data[0] != syscall.AF_INET {
			continue
		}
		h := m.Data[:syscall.SizeofRtMsg]
		// fib_rule_hdr and rtmsg both have a 12-byte fixed portion.
		m.Header.Type = syscall.RTM_NEWROUTE
		attrs, e := syscall.ParseNetlinkRouteAttr(&m)
		if e != nil {
			return e
		}
		vals := map[uint16][]byte{}
		for _, a := range attrs {
			if _, dup := vals[a.Attr.Type]; dup {
				return errors.New("duplicate routing attribute")
			}
			vals[a.Attr.Type] = a.Value
		}
		if err := visit(h, vals); err != nil {
			return err
		}
	}
	return nil
}
func attrNumber(a map[uint16][]byte, id uint16, fallback uint32) (uint32, error) {
	v, ok := a[id]
	if !ok {
		return fallback, nil
	}
	if len(v) != 4 {
		return 0, errors.New("malformed numeric routing attribute")
	}
	return binary.NativeEndian.Uint32(v), nil
}

type probeSlot struct{ table, mark, priority, metric uint32 }

func (s probeSlot) free() error {
	err := eachProbeFIB(syscall.RTM_GETRULE, func(h []byte, a map[uint16][]byte) error {
		table, e := attrNumber(a, 15, uint32(h[4]))
		if e != nil {
			return e
		}
		priority, e := attrNumber(a, 6, 0)
		if e != nil {
			return e
		}
		if table == s.table || priority == s.priority {
			return errors.New("private probe table or rule priority in use")
		}
		if _, ok := a[10]; ok {
			mark, e := attrNumber(a, 10, 0)
			if e != nil {
				return e
			}
			mask, e := attrNumber(a, 16, ^uint32(0))
			if e != nil {
				return e
			}
			invert := binary.NativeEndian.Uint32(h[8:])&2 != 0
			if invert || (mark&mask) == (s.mark&mask) {
				return errors.New("probe mark overlaps existing policy")
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	return eachProbeFIB(syscall.RTM_GETROUTE, func(h []byte, a map[uint16][]byte) error {
		table, e := attrNumber(a, 15, uint32(h[4]))
		if e != nil {
			return e
		}
		if table == s.table {
			return fmt.Errorf("probe table %d already contains a route", table)
		}
		return nil
	})
}
