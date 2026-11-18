package main

import (
	"os"
	"path/filepath"
	"strings"

	"wantasticmesh/internal/radio"
	"wantasticmesh/internal/wmproto"
)

// radioIdentsFor names each record in recs (by Index) with the interface the
// probe bound to that radio and the MAC it uses there, read from sysfs under
// root ("/" on a device; tests pass a fake tree). The interface MAC (the BSSID
// on an AP vap) wins; the phy's permanent MAC is the fallback when the radio
// has no netdev. Unknown values stay "". Reads only sysfs metadata, never the
// radio itself.
func radioIdentsFor(root string, recs []wmproto.RadioRecord, radios []radio.Radio) []radioIdent {
	if len(recs) == 0 {
		return nil
	}
	out := make([]radioIdent, len(recs))
	for i, rec := range recs {
		for j := range radios {
			r := &radios[j]
			if r.Index != rec.Index {
				continue
			}
			out[i].Iface = r.Netdev
			if r.Netdev != "" {
				out[i].MAC = readSysfsMAC(filepath.Join(root, "sys", "class", "net", r.Netdev, "address"))
			}
			if out[i].MAC == "" && r.Phy != "" {
				out[i].MAC = readSysfsMAC(filepath.Join(root, "sys", "class", "ieee80211", r.Phy, "macaddress"))
			}
			break
		}
	}
	return out
}

func readSysfsMAC(path string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return normalizeMAC(string(b))
}

// normalizeMAC turns "AA:bb:cc:dd:ee:ff" (or dash/no separators) into 12
// lowercase hex digits. Anything else, and the all-zero MAC, yields "".
func normalizeMAC(s string) string {
	s = strings.TrimSpace(s)
	var b [12]byte
	n := 0
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c == ':' || c == '-':
			continue
		case c >= '0' && c <= '9', c >= 'a' && c <= 'f':
		case c >= 'A' && c <= 'F':
			c += 'a' - 'A'
		default:
			return ""
		}
		if n == len(b) {
			return ""
		}
		b[n] = c
		n++
	}
	if n != len(b) || string(b[:]) == "000000000000" {
		return ""
	}
	return string(b[:])
}
