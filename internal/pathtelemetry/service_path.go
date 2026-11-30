package pathtelemetry

import (
	"encoding/binary"
	"net/netip"
	"time"
)

// ServicePath is the reporting agent's successful post-move, dedicated-source
// TCP dial and exclusive local ownership readback. It confers no route authority.
type ServicePath struct {
	Plan       [16]byte
	Source     netip.Addr
	Endpoint   netip.AddrPort
	Interface  string
	MAC        [6]byte
	IfIndex    uint32
	Generation uint64
	AgeMS      uint16
}

const ServicePathTTL = time.Second
const typeServicePath = 13

func (p ServicePath) Valid() bool {
	return p.Plan != ([16]byte{}) && p.Source.Is4() && p.Source.IsGlobalUnicast() &&
		p.Endpoint.Addr().Is4() && p.Endpoint.Addr().IsGlobalUnicast() && p.Endpoint.Port() != 0 &&
		p.Source != p.Endpoint.Addr() && clientIfName.MatchString(p.Interface) && validMAC(p.MAC) &&
		p.IfIndex > 0 && p.IfIndex <= 1<<31-1 && p.Generation != 0 && time.Duration(p.AgeMS)*time.Millisecond < ServicePathTTL
}

func (p ServicePath) appendTo(dst []byte) []byte {
	dst = append(dst, typeServicePath, 0, byte(46+len(p.Interface)))
	dst = append(dst, p.Plan[:]...)
	src, ep := p.Source.As4(), p.Endpoint.Addr().As4()
	dst = append(dst, src[:]...)
	dst = append(dst, ep[:]...)
	dst = binary.BigEndian.AppendUint16(dst, p.Endpoint.Port())
	dst = append(dst, p.MAC[:]...)
	dst = binary.BigEndian.AppendUint32(dst, p.IfIndex)
	dst = binary.BigEndian.AppendUint64(dst, p.Generation)
	dst = binary.BigEndian.AppendUint16(dst, p.AgeMS)
	return append(dst, p.Interface...)
}

func parseServicePath(b []byte) (ServicePath, bool) {
	var p ServicePath
	if len(b) < 47 || len(b) > 61 {
		return p, false
	}
	copy(p.Plan[:], b[:16])
	p.Source = netip.AddrFrom4([4]byte(b[16:20]))
	p.Endpoint = netip.AddrPortFrom(netip.AddrFrom4([4]byte(b[20:24])), binary.BigEndian.Uint16(b[24:26]))
	copy(p.MAC[:], b[26:32])
	p.IfIndex = binary.BigEndian.Uint32(b[32:36])
	p.Generation = binary.BigEndian.Uint64(b[36:44])
	p.AgeMS = binary.BigEndian.Uint16(b[44:46])
	p.Interface = string(b[46:])
	return p, p.Valid()
}
