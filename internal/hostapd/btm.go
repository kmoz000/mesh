package hostapd

import "strings"

const EventBTMResponse = "BSS-TM-RESP"

// BTMResponseEvent records what a station replied to a BSS transition
// request. A zero status means it accepted the suggestion, not that it
// actually reassociated or that traffic recovered.
type BTMResponseEvent struct {
	MAC         [6]byte
	StatusCode  uint8
	TargetBSSID [6]byte
	HasTarget   bool
	Iface       string
}

// ParseBTMResponse accepts hostapd's BSS-TM-RESP event with a required
// status_code and optional target_bssid. Unknown fields are ignored.
func ParseBTMResponse(line string) (BTMResponseEvent, bool) {
	fields := strings.Fields(stripPriority(strings.TrimSpace(line)))
	if len(fields) < 3 || fields[0] != EventBTMResponse {
		return BTMResponseEvent{}, false
	}
	mac, ok := parseMAC(fields[1])
	if !ok || mac[0]&1 != 0 {
		return BTMResponseEvent{}, false
	}
	ev := BTMResponseEvent{MAC: mac}
	hasStatus := false
	for _, field := range fields[2:] {
		switch {
		case strings.HasPrefix(field, "status_code="):
			raw := strings.TrimPrefix(field, "status_code=")
			if len(raw) == 0 || len(raw) > 3 {
				return BTMResponseEvent{}, false
			}
			v, valid := parseUint(raw)
			if !valid || v > 255 || hasStatus {
				return BTMResponseEvent{}, false
			}
			ev.StatusCode = uint8(v)
			hasStatus = true
		case strings.HasPrefix(field, "target_bssid="):
			if ev.HasTarget {
				return BTMResponseEvent{}, false
			}
			bssid, valid := parseMAC(strings.TrimPrefix(field, "target_bssid="))
			if !valid || bssid[0]&1 != 0 {
				return BTMResponseEvent{}, false
			}
			ev.TargetBSSID, ev.HasTarget = bssid, true
		}
	}
	return ev, hasStatus
}
