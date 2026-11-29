package steering

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"strings"
)

// ConfiguredNeighbor reads hostapd's SHOW_NEIGHBOR table. Only a unique
// same-ESS entry marked reachable with equivalent security can be suggested.
func ConfiguredNeighbor(table, ssid string, target [6]byte) (Target, error) {
	var result Target
	if target == ([6]byte{}) || target[0]&1 != 0 || ssid == "" {
		return result, errors.New("invalid target or SSID")
	}
	for _, line := range strings.Split(table, "\n") {
		fields := strings.Fields(line)
		if len(fields) == 0 || !strings.EqualFold(fields[0], MACString(target)) {
			continue
		}
		var name, report []byte
		for _, field := range fields[1:] {
			key, value, _ := strings.Cut(field, "=")
			if key != "ssid" && key != "nr" {
				continue
			}
			data, err := hex.DecodeString(value)
			if err != nil || len(data) == 0 {
				return Target{}, errors.New("malformed neighbor record")
			}
			if key == "ssid" && name == nil {
				name = data
			} else if key == "nr" && report == nil {
				report = data
			} else {
				return Target{}, errors.New("duplicate neighbor field")
			}
		}
		if result.BSSID != ([6]byte{}) || string(name) != ssid || len(report) < 13 || len(report) > 255 ||
			!bytes.Equal(report[:6], target[:]) {
			return Target{}, errors.New("ambiguous neighbor identity or mismatched ESS")
		}
		info := binary.LittleEndian.Uint32(report[6:10])
		if info&7 != 7 || report[10] == 0 || report[11] == 0 || report[12] == 0 {
			return Target{}, errors.New("neighbor lacks reachable, equal-security or channel evidence")
		}
		preference := uint8(255)
		havePref := false
		for sub := report[13:]; len(sub) != 0; {
			if len(sub) < 2 || int(sub[1])+2 > len(sub) {
				return Target{}, errors.New("truncated neighbor subelement")
			}
			if sub[0] == 3 {
				if havePref || sub[1] != 1 || sub[2] == 0 {
					return Target{}, errors.New("invalid or excluded neighbor preference")
				}
				preference, havePref = sub[2], true
			}
			sub = sub[2+int(sub[1]):]
		}
		result = Target{BSSID: target, BSSIDInfo: info, OperClass: report[10], Channel: report[11], PhyType: report[12], Preference: preference}
	}
	if result.BSSID == ([6]byte{}) {
		return Target{}, errors.New("target absent from configured neighbor database")
	}
	return result, nil
}
