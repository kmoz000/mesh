package iproute

import "strings"

// MatchesLookup checks the destination, interface and bound source in a single
// ip route get reply. QSDK can echo an explicit source as from instead of src.
func MatchesLookup(route, ifname, source, destination string) bool {
	lines := strings.Split(strings.TrimSpace(route), "\n")
	if len(lines) > 2 {
		return false
	}
	if len(lines) == 2 {
		// iproute2 can append cache metadata such as a PMTU and expiry.
		cache := strings.Fields(lines[1])
		if len(cache) == 0 || cache[0] != "cache" {
			return false
		}
	}
	fields := strings.Fields(lines[0])
	if ifname == "" || source == "" || destination == "" || len(fields) == 0 || fields[0] != destination {
		return false
	}
	var device, src, from string
	for i := 1; i < len(fields); i++ {
		switch fields[i] {
		case "dev":
			if i+1 == len(fields) || device != "" {
				return false
			}
			device = fields[i+1]
		case "src":
			if i+1 == len(fields) || src != "" {
				return false
			}
			src = fields[i+1]
		case "from":
			if i+1 == len(fields) || from != "" {
				return false
			}
			from = fields[i+1]
		}
	}
	return device == ifname && (src == source || from == source) &&
		(src == "" || src == source) && (from == "" || from == source)
}
