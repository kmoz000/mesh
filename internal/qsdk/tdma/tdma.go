// Package tdma reads the Qualcomm QSDK radio TDMA debugfs status.
//
// It never writes cfg, group, or entry. QSDK's radio TDMA scheduler is distinct
// from wmeshd's nl80211 per-station airtime-weight planner.
package tdma

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

const DefaultRoot = "/sys/kernel/debug/tdma_radio"

var radioName = regexp.MustCompile(`^wifi[0-9]+$`)
var stationHeader = regexp.MustCompile(`^STA\[([0-9a-fA-F:]{17})\] BSSID\[([0-9a-fA-F:]{17})\]:$`)

// Config is the driver-decoded cfg readback. LimitMbps is the configured TDMA
// scheduler limit, not measured application throughput or PHY bitrate.
type Config struct {
	Enabled     bool   `json:"enabled"`
	GroupPolicy uint8  `json:"group_policy"`
	LimitMbps   uint16 `json:"limit_mbps"`
	SlotMS      uint8  `json:"slot_ms"`
	GuardMS     uint8  `json:"guard_ms"`
	SlotCount   uint16 `json:"slot_count"`
}

type Queue struct {
	Bytes              uint64
	InboundPackets     uint64
	InboundBytes       uint64
	OutboundPackets    uint64
	OutboundBytes      uint64
	HaveOutboundBytes  bool
	DroppedPackets     uint64
	DroppedBytes       uint64
	HaveDroppedPackets bool
	HaveDroppedBytes   bool
}

type Station struct {
	MAC                 string
	BSSID               string
	GroupID             int
	Active              bool
	AllocatedSlotMS     uint64
	HaveAllocatedSlotMS bool
	QuotaBytes          uint64
	HaveQuotaBytes      bool
	LimitMbps           uint32
	HaveLimitMbps       bool
	TX                  Queue
	RX                  Queue
	HaveTXQueue         bool
	HaveRXQueue         bool
}

type Group struct {
	ID            int
	LimitMbps     uint32
	HaveLimitMbps bool
}

type Stats struct {
	Groups     []Group
	VAPCount   uint32
	RoundMS    uint32
	GroupIDMap uint64
	Stations   []Station
}

type Snapshot struct {
	Radio  string
	Config Config
	Stats  Stats
}

// ReadRadio reads only the cfg and stats files for one QSDK radio. root may be
// DefaultRoot or a fixture directory; radio must be a wifiN name.
func ReadRadio(root, radio string) (Snapshot, error) {
	if !radioName.MatchString(radio) {
		return Snapshot{}, fmt.Errorf("qsdk tdma: invalid radio %q", radio)
	}
	if root == "" {
		root = DefaultRoot
	}
	base := filepath.Join(root, radio)
	cfgText, err := readBounded(filepath.Join(base, "cfg"), 16<<10)
	if err != nil {
		return Snapshot{}, err
	}
	config, err := ParseConfig(cfgText)
	if err != nil {
		return Snapshot{}, fmt.Errorf("qsdk tdma: %s cfg: %w", radio, err)
	}
	statsText, err := readBounded(filepath.Join(base, "stats"), 1<<20)
	if err != nil {
		return Snapshot{}, err
	}
	stats, err := ParseStats(statsText)
	if err != nil {
		return Snapshot{}, fmt.Errorf("qsdk tdma: %s stats: %w", radio, err)
	}
	return Snapshot{Radio: radio, Config: config, Stats: stats}, nil
}

func readBounded(path string, limit int64) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", fmt.Errorf("qsdk tdma: read %s: %w", path, err)
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return "", fmt.Errorf("qsdk tdma: read %s: %w", path, err)
	}
	if int64(len(data)) > limit {
		return "", fmt.Errorf("qsdk tdma: %s exceeds %d bytes", path, limit)
	}
	return string(data), nil
}

func lines(text string) ([]string, error) {
	scanner := bufio.NewScanner(strings.NewReader(text))
	var out []string
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line != "" {
			out = append(out, line)
		}
	}
	return out, scanner.Err()
}

func field(line string) (string, string, bool) {
	left, right, ok := strings.Cut(line, ":")
	if !ok {
		return "", "", false
	}
	key := strings.TrimSpace(strings.SplitN(left, "[", 2)[0])
	return key, strings.TrimSpace(right), true
}

func number(value, unit string, max uint64) (uint64, error) {
	parts := strings.Fields(value)
	if len(parts) == 0 || len(parts) > 2 || (unit != "" && (len(parts) != 2 || parts[1] != unit)) || (unit == "" && len(parts) != 1) {
		return 0, fmt.Errorf("invalid value %q", value)
	}
	n, err := strconv.ParseUint(parts[0], 10, 64)
	if err != nil || n > max {
		return 0, fmt.Errorf("invalid value %q", value)
	}
	return n, nil
}

// ParseConfig accepts the decoded six-line QSDK cfg format. Unknown fields
// are ignored so driver additions do not hide the fields needed for status.
func ParseConfig(text string) (Config, error) {
	var c Config
	rows, err := lines(text)
	if err != nil {
		return c, err
	}
	seen := make(map[string]bool, 6)
	for _, row := range rows {
		key, value, ok := field(row)
		if !ok {
			continue
		}
		unit, max := "", uint64(0)
		switch key {
		case "tdma switch":
			max = 1
		case "group policy":
			max = 1
		case "limit speed":
			unit, max = "Mbps", 10240
		case "time slot":
			unit, max = "ms", 64
		case "guard":
			unit, max = "ms", 10
		case "time slot cnt":
			max = 1000
		default:
			continue
		}
		if seen[key] {
			return c, fmt.Errorf("duplicate %s", key)
		}
		n, err := number(value, unit, max)
		if err != nil || ((key == "limit speed" || key == "time slot" || key == "time slot cnt") && n == 0) {
			return c, fmt.Errorf("invalid %s: %q", key, value)
		}
		seen[key] = true
		switch key {
		case "tdma switch":
			c.Enabled = n == 1
		case "group policy":
			c.GroupPolicy = uint8(n)
		case "limit speed":
			c.LimitMbps = uint16(n)
		case "time slot":
			c.SlotMS = uint8(n)
		case "guard":
			c.GuardMS = uint8(n)
		case "time slot cnt":
			c.SlotCount = uint16(n)
		}
	}
	for _, key := range []string{"tdma switch", "group policy", "limit speed", "time slot", "guard", "time slot cnt"} {
		if !seen[key] {
			return c, fmt.Errorf("missing %s", key)
		}
	}
	return c, nil
}

// ParseStats reads summary and per-station queue counters. It deliberately
// does not interpret write-only group/entry controls or estimate performance.
func ParseStats(text string) (Stats, error) {
	var stats Stats
	rows, err := lines(text)
	if err != nil {
		return stats, err
	}
	seen := make(map[string]bool, 3)
	groupID := -1
	station := -1
	queue := ""
	for _, row := range rows {
		if match := stationHeader.FindStringSubmatch(row); match != nil {
			if _, err := net.ParseMAC(match[1]); err != nil {
				return stats, fmt.Errorf("invalid station MAC %q", match[1])
			}
			if _, err := net.ParseMAC(match[2]); err != nil {
				return stats, fmt.Errorf("invalid BSSID %q", match[2])
			}
			stats.Stations = append(stats.Stations, Station{MAC: strings.ToLower(match[1]), BSSID: strings.ToLower(match[2]), GroupID: groupID})
			station = len(stats.Stations) - 1
			queue = ""
			continue
		}
		if strings.HasPrefix(row, "STA[") {
			return stats, fmt.Errorf("invalid station header %q", row)
		}
		if strings.HasPrefix(row, "--------------group ") {
			s := strings.Trim(strings.TrimPrefix(row, "--------------group "), "-")
			id, err := strconv.Atoi(s)
			if err != nil || id < 0 {
				return stats, fmt.Errorf("invalid group header %q", row)
			}
			stats.Groups = append(stats.Groups, Group{ID: id})
			groupID, station, queue = id, -1, ""
			continue
		}
		if row == "tx queue:" || row == "rx queue:" {
			if station < 0 {
				return stats, fmt.Errorf("queue without station")
			}
			queue = strings.TrimSuffix(row, " queue:")
			if queue == "tx" {
				stats.Stations[station].HaveTXQueue = true
			} else {
				stats.Stations[station].HaveRXQueue = true
			}
			continue
		}
		key, value, ok := field(row)
		if !ok {
			continue
		}
		if station < 0 {
			switch key {
			case "limit_mbps":
				if groupID >= 0 {
					g := &stats.Groups[len(stats.Groups)-1]
					n, err := number(value, "Mbps", 1<<32-1)
					if err != nil || g.HaveLimitMbps {
						return stats, fmt.Errorf("invalid or duplicate group %d limit %q", groupID, value)
					}
					g.LimitMbps, g.HaveLimitMbps = uint32(n), true
				}
			case "vap count", "round ms":
				if seen[key] {
					return stats, fmt.Errorf("duplicate %s", key)
				}
				n, err := number(value, "", 1<<32-1)
				if err != nil {
					return stats, fmt.Errorf("invalid %s: %w", key, err)
				}
				seen[key] = true
				if key == "vap count" {
					stats.VAPCount = uint32(n)
				} else {
					stats.RoundMS = uint32(n)
				}
			case "group id map":
				if seen[key] {
					return stats, fmt.Errorf("duplicate %s", key)
				}
				n, err := strconv.ParseUint(value, 0, 64)
				if err != nil {
					return stats, fmt.Errorf("invalid group id map %q", value)
				}
				seen[key], stats.GroupIDMap = true, n
			}
			continue
		}
		st := &stats.Stations[station]
		if queue == "" {
			unit := ""
			switch key {
			case "active":
				n, err := number(value, unit, 1)
				if err != nil {
					return stats, err
				}
				st.Active = n == 1
			case "allocated slot time":
				n, err := number(value, "ms", 1<<64-1)
				if err != nil {
					return stats, err
				}
				st.AllocatedSlotMS = n
				st.HaveAllocatedSlotMS = true
			case "quota bytes":
				n, err := number(value, unit, 1<<64-1)
				if err != nil {
					return stats, err
				}
				st.QuotaBytes = n
				st.HaveQuotaBytes = true
			case "limit_mbps":
				n, err := number(value, "Mbps", 1<<32-1)
				if err != nil {
					return stats, err
				}
				if st.HaveLimitMbps {
					return stats, fmt.Errorf("duplicate limit for station %s", st.MAC)
				}
				st.LimitMbps, st.HaveLimitMbps = uint32(n), true
			}
			continue
		}
		var q *Queue
		if queue == "tx" {
			q = &st.TX
		} else {
			q = &st.RX
		}
		switch key {
		case "queue bytes", "inbound pkts", "inbound bytes", "outbound pkts", "outbound bytes", "drop pkts", "drop bytes":
			n, err := number(value, "", 1<<64-1)
			if err != nil {
				return stats, fmt.Errorf("invalid %s: %w", key, err)
			}
			switch key {
			case "queue bytes":
				q.Bytes = n
			case "inbound pkts":
				q.InboundPackets = n
			case "inbound bytes":
				q.InboundBytes = n
			case "outbound pkts":
				q.OutboundPackets = n
			case "outbound bytes":
				q.OutboundBytes = n
				q.HaveOutboundBytes = true
			case "drop pkts":
				q.DroppedPackets = n
				q.HaveDroppedPackets = true
			case "drop bytes":
				q.DroppedBytes = n
				q.HaveDroppedBytes = true
			}
		}
	}
	for _, key := range []string{"vap count", "round ms", "group id map"} {
		if !seen[key] {
			return stats, fmt.Errorf("missing %s", key)
		}
	}
	if stats.VAPCount == 0 && len(stats.Stations) > 0 {
		return stats, errors.New("stations with zero VAP count")
	}
	return stats, nil
}
