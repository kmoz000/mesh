package nl80211

import "encoding/binary"

// RateDetails describes one driver-reported transmission or reception.
// Missing attributes stay absent even when a total bitrate was supplied.
type RateDetails struct {
	Mode          string `json:"mode,omitempty"`
	MCS           *uint8 `json:"mcs,omitempty"`
	NSS           uint8  `json:"nss,omitempty"`
	GuardNS       uint16 `json:"guard_interval_ns,omitempty"`
	WidthMHz      uint16 `json:"width_mhz,omitempty"`
	Noncontiguous bool   `json:"noncontiguous,omitempty"`
}

// NL80211_RATE_INFO_* from the Linux nl80211 UAPI.
const (
	rateHTMCS      = 2
	rateWidth40    = 3
	rateShortGI    = 4
	rateVHTMCS     = 6
	rateVHTNSS     = 7
	rateWidth80    = 8
	rateWidth80P80 = 9
	rateWidth160   = 10
	rateWidth10    = 11
	rateWidth5     = 12
	rateHEMCS      = 13
	rateHENSS      = 14
	rateHEGI       = 15
	rateWidth320   = 18
	rateEHTMCS     = 19
	rateEHTNSS     = 20
	rateEHTGI      = 21
)

func parseStationRate(attrs []byte) (uint32, RateDetails) {
	var bits16, bits32 uint32
	var d RateDetails
	var mixed, shortGI bool
	err := walkAttrs(attrs, func(typ uint16, b []byte) error {
		switch {
		case typ == rateInfoBitrate && len(b) == 2:
			bits16 = uint32(binary.NativeEndian.Uint16(b))
		case typ == rateInfoBitrate32 && len(b) == 4:
			bits32 = binary.NativeEndian.Uint32(b)
		case len(b) == 0:
			switch typ {
			case rateWidth5:
				d.WidthMHz = 5
			case rateWidth10:
				d.WidthMHz = 10
			case rateWidth40:
				d.WidthMHz = 40
			case rateWidth80:
				d.WidthMHz = 80
			case rateWidth80P80:
				d.WidthMHz, d.Noncontiguous = 160, true
			case rateWidth160:
				d.WidthMHz = 160
			case rateWidth320:
				d.WidthMHz = 320
			case rateShortGI:
				shortGI = true
			}
		case len(b) == 1:
			var mode string
			switch typ {
			case rateHTMCS:
				mode = "HT"
			case rateVHTMCS, rateVHTNSS:
				mode = "VHT"
			case rateHEMCS, rateHENSS, rateHEGI:
				mode = "HE"
			case rateEHTMCS, rateEHTNSS, rateEHTGI:
				mode = "EHT"
			default:
				return nil
			}
			if d.Mode != "" && d.Mode != mode {
				mixed = true
			}
			d.Mode = mode
			v := b[0]
			switch typ {
			case rateHTMCS, rateVHTMCS, rateHEMCS, rateEHTMCS:
				d.MCS = &v
			case rateVHTNSS, rateHENSS, rateEHTNSS:
				d.NSS = v
			case rateHEGI, rateEHTGI:
				if v <= 2 {
					d.GuardNS = 800 << v
				}
			}
		}
		return nil
	})
	if err != nil {
		return 0, RateDetails{}
	}
	if mixed {
		d = RateDetails{}
	}
	if shortGI && (d.Mode == "HT" || d.Mode == "VHT") {
		d.GuardNS = 400
	}
	if bits32 != 0 {
		return bits32, d
	}
	return bits16, d
}
