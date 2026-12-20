package backhaul

import (
	"encoding/binary"
	"encoding/hex"
)

func cachedMobilityDomain(encoded string) (string, bool) {
	ies, err := hex.DecodeString(encoded)
	if err != nil {
		return "", false
	}
	var domain string
	for len(ies) > 0 {
		if len(ies) < 2 || int(ies[1])+2 > len(ies) {
			return "", false
		}
		n := 2 + int(ies[1])
		if ies[0] == 54 {
			if domain != "" || n != 5 {
				return "", false
			}
			domain = hex.EncodeToString(ies[2:4])
		}
		ies = ies[n:]
	}
	return domain, domain != ""
}

// cachedRSN reads the supported AKM suites and PMF bits advertised in the
// RSN information element of a supplicant BSS record. It requires explicit
// capabilities and validates the lengths through the end of the IE stream.
func cachedRSN(encoded string) (string, uint8, bool) {
	ies, err := hex.DecodeString(encoded)
	if err != nil {
		return "", 0, false
	}
	var rsn []byte
	for len(ies) > 0 {
		if len(ies) < 2 || int(ies[1])+2 > len(ies) {
			return "", 0, false
		}
		n := 2 + int(ies[1])
		if ies[0] == 48 {
			if rsn != nil {
				return "", 0, false
			}
			rsn = ies[2:n]
		}
		ies = ies[n:]
	}
	if len(rsn) < 8 || binary.LittleEndian.Uint16(rsn) != 1 {
		return "", 0, false
	}
	// Version (2 bytes), group cipher (4), then two counted suite lists.
	pairwise, rest, ok := countedRSNItems(rsn[6:], 4)
	if !ok || len(pairwise) == 0 {
		return "", 0, false
	}
	suites, rest, ok := countedRSNItems(rest, 4)
	if !ok || len(suites) == 0 || len(rest) < 2 {
		return "", 0, false
	}
	caps := binary.LittleEndian.Uint16(rest)
	if tail := rest[2:]; len(tail) > 0 {
		_, tail, ok = countedRSNItems(tail, 16) // PMKIDs and optional group management cipher
		if !ok || (len(tail) != 0 && len(tail) != 4) {
			return "", 0, false
		}
	}
	var psk, sae, ftSAE, other bool
	for len(suites) > 0 {
		switch binary.BigEndian.Uint32(suites) {
		case 0x000fac02:
			psk = true
		case 0x000fac08:
			sae = true
		case 0x000fac09:
			ftSAE = true
		default:
			other = true
		}
		suites = suites[4:]
	}
	var akm string
	switch {
	case ftSAE && !psk && !sae && !other:
		akm = "FT-SAE"
	case ftSAE:
		return "", 0, false
	case psk && sae:
		akm = "PSK+SAE"
	case psk:
		akm = "PSK"
	case sae:
		akm = "SAE"
	default:
		return "", 0, false
	}
	switch (caps >> 6) & 3 { // IEEE RSN capabilities MFPR (6), MFPC (7)
	case 0:
		return akm, 0, true
	case 2:
		return akm, 1, true
	case 3:
		return akm, 2, true
	default:
		return "", 0, false
	}
}

func countedRSNItems(src []byte, size int) (items, rest []byte, ok bool) {
	if len(src) < 2 {
		return nil, nil, false
	}
	end := 2 + int(binary.LittleEndian.Uint16(src))*size
	if end > len(src) {
		return nil, nil, false
	}
	return src[2:end], src[end:], true
}
