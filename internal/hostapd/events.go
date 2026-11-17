// Event types from hostapd's unsolicited event stream and their parsers.
// No build tag: these are pure string parsing with no OS dependency.
package hostapd

import (
	"strings"
)

// Unsolicited event prefixes emitted by hostapd.
const (
	EventStaConnected    = "AP-STA-CONNECTED"
	EventStaDisconnected = "AP-STA-DISCONNECTED"
	EventCSAFinished     = "AP-CSA-FINISHED"
	EventDFSRadar        = "DFS-RADAR-DETECTED"
	EventDFSFinished     = "DFS-CAC-COMPLETED"
	EventDFSNOP          = "DFS-NOP-FINISHED"
	EventWPS             = "WPS-"
)

// StaEvent is a parsed station connect/disconnect event.
type StaEvent struct {
	MAC   [6]byte
	Iface string
}

// CSAEvent is a parsed channel-switch-announcement-finished event.
type CSAEvent struct {
	Freq    int
	Channel int
	Iface   string
}

// DFSEvent is a parsed DFS radar/CAC/NOP event.
type DFSEvent struct {
	Freq  int
	Iface string
}

// EventHandler receives typed hostapd events from a Listener.
type EventHandler interface {
	OnStaConnect(StaEvent)
	OnStaDisconnect(StaEvent)
	OnCSAFinished(CSAEvent)
	OnDFS(DFSEvent)
}

// stripPriority removes the leading <N> priority prefix if present.
// hostapd event lines look like "<3>AP-STA-CONNECTED aa:bb:cc:dd:ee:ff".
func stripPriority(line string) string {
	if len(line) >= 3 && line[0] == '<' {
		if i := strings.IndexByte(line, '>'); i > 0 && i < 4 {
			return line[i+1:]
		}
	}
	return line
}

// ParseStaEvent parses an AP-STA-CONNECTED or AP-STA-DISCONNECTED line.
// Returns the event and true on success, zero value and false otherwise.
func ParseStaEvent(line string) (StaEvent, bool) {
	body := stripPriority(strings.TrimSpace(line))
	var prefix string
	switch {
	case strings.HasPrefix(body, EventStaConnected+" "):
		prefix = EventStaConnected + " "
	case strings.HasPrefix(body, EventStaDisconnected+" "):
		prefix = EventStaDisconnected + " "
	default:
		return StaEvent{}, false
	}
	rest := body[len(prefix):]
	// MAC is the first token; trailing fields (keyid=, dpp_pkhash=) ignored.
	macStr := rest
	if i := strings.IndexByte(rest, ' '); i > 0 {
		macStr = rest[:i]
	}
	mac, ok := parseMAC(macStr)
	if !ok {
		return StaEvent{}, false
	}
	return StaEvent{MAC: mac}, true
}

// ParseCSAEvent parses an AP-CSA-FINISHED line.
// Upstream format: "freq=5180 dfs=0". chan= is optional.
func ParseCSAEvent(line string) (CSAEvent, bool) {
	body := stripPriority(strings.TrimSpace(line))
	if !strings.HasPrefix(body, EventCSAFinished) {
		return CSAEvent{}, false
	}
	var ev CSAEvent
	gotFreq := false
	for _, tok := range strings.Fields(body) {
		if strings.HasPrefix(tok, "freq=") {
			v, ok := parseUint(tok[5:])
			if !ok {
				return CSAEvent{}, false
			}
			ev.Freq = v
			gotFreq = true
		} else if strings.HasPrefix(tok, "chan=") {
			v, ok := parseUint(tok[len("chan="):])
			if !ok {
				continue
			}
			ev.Channel = v
		}
	}
	if !gotFreq {
		return CSAEvent{}, false
	}
	return ev, true
}

// ParseDFSEvent parses DFS-RADAR-DETECTED, DFS-CAC-COMPLETED, or
// DFS-NOP-FINISHED lines.
func ParseDFSEvent(line string) (DFSEvent, bool) {
	body := stripPriority(strings.TrimSpace(line))
	isDFS := strings.HasPrefix(body, EventDFSRadar) ||
		strings.HasPrefix(body, EventDFSFinished) ||
		strings.HasPrefix(body, EventDFSNOP)
	if !isDFS {
		return DFSEvent{}, false
	}
	var ev DFSEvent
	for _, tok := range strings.Fields(body) {
		if strings.HasPrefix(tok, "freq=") {
			v, ok := parseUint(tok[5:])
			if !ok {
				continue
			}
			ev.Freq = v
			return ev, true
		}
	}
	return DFSEvent{}, false
}

// parseMAC decodes "aa:bb:cc:dd:ee:ff" into a [6]byte. Upper and lower hex
// are accepted. No net.ParseMAC: keep the event hot path allocation-free.
func parseMAC(s string) ([6]byte, bool) {
	if len(s) != 17 {
		return [6]byte{}, false
	}
	var mac [6]byte
	for i := 0; i < 6; i++ {
		off := i * 3
		if i < 5 && s[off+2] != ':' {
			return [6]byte{}, false
		}
		hi, ok := hexVal(s[off])
		if !ok {
			return [6]byte{}, false
		}
		lo, ok := hexVal(s[off+1])
		if !ok {
			return [6]byte{}, false
		}
		mac[i] = hi<<4 | lo
	}
	return mac, true
}

func hexVal(c byte) (byte, bool) {
	switch {
	case c >= '0' && c <= '9':
		return c - '0', true
	case c >= 'a' && c <= 'f':
		return c - 'a' + 10, true
	case c >= 'A' && c <= 'F':
		return c - 'A' + 10, true
	}
	return 0, false
}

// parseUint is a minimal non-negative integer parser.
func parseUint(s string) (int, bool) {
	if len(s) == 0 || len(s) > 10 {
		return 0, false
	}
	v := 0
	for _, c := range []byte(s) {
		if c < '0' || c > '9' {
			return 0, false
		}
		v = v*10 + int(c-'0')
	}
	return v, true
}
