//go:build linux

package main

import (
	"context"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"wantasticmesh/internal/agent"
	"wantasticmesh/internal/backhaul"
	"wantasticmesh/internal/controller"
	"wantasticmesh/internal/coord"
	"wantasticmesh/internal/gnss"
	"wantasticmesh/internal/hostapd"
	"wantasticmesh/internal/ieee1905"
	"wantasticmesh/internal/nl80211"
	"wantasticmesh/internal/nlwifi"
	"wantasticmesh/internal/pathtelemetry"
	"wantasticmesh/internal/predict"
	"wantasticmesh/internal/radio"
	"wantasticmesh/internal/transport"
	"wantasticmesh/internal/uplink"
	"wantasticmesh/internal/vendorie"
	"wantasticmesh/internal/wmproto"
)

// radioRefreshInterval is how often the agent re-probes its radios; capability
// state changes rarely, so this stays well above the announce cadence.
const radioRefreshInterval = 30 * time.Second
const hostapdRefreshInterval = 10 * time.Second

// meshGroup is the locally-administered multicast MAC for WantasticMesh control
// discovery. Bytes 1-4 encode "WMSH" (0x57 0x4d 0x53 0x48); byte 0 is 0x03
// (multicast + locally administered). Announce-based discovery means neither
// role needs a pre-configured peer address: the controller learns an agent's
// MAC from its announce, and the agent learns the controller's from the query.
var meshGroup = [6]byte{0x03, 0x57, 0x4d, 0x53, 0x48, 0x01}

const (
	tickInterval = 2 * time.Second
	// ctrlTick is the controller's scheduling grain: how finely it retries an
	// unanswered Query and how soon after the stale TTL a dead node is flagged.
	ctrlTick      = 500 * time.Millisecond
	neighborTTL   = 90 * time.Second
	approxLinkBit = 0x01 // LinkRecord.Flags: inferred from 1905 observation, not verified
	approxConf    = 32   // low confidence for observation-only links
)

func singleJoinTimeout(firstDedicatedStandby bool) time.Duration {
	if firstDedicatedStandby {
		return mloInitialStandbyJoinWait
	}
	return 20 * time.Second
}

// addrBook maps node ids to their last known transport address, bounded like
// the rest of the daemon's state.
type addrBook struct {
	used  [controller.MaxAgents]bool
	ids   [controller.MaxAgents]wmproto.NodeID
	addrs [controller.MaxAgents]transport.Addr
}

func (a *addrBook) note(id wmproto.NodeID, addr transport.Addr) {
	free := -1
	for i := range a.ids {
		if a.used[i] {
			if a.ids[i] == id {
				a.addrs[i] = addr
				return
			}
		} else if free < 0 {
			free = i
		}
	}
	if free >= 0 {
		a.used[free] = true
		a.ids[free] = id
		a.addrs[free] = addr
	}
}

func (a *addrBook) lookup(id wmproto.NodeID) (transport.Addr, bool) {
	for i := range a.ids {
		if a.used[i] && a.ids[i] == id {
			return a.addrs[i], true
		}
	}
	return transport.Addr{}, false
}

// observedNeighbors turns IEEE 1905 topology observations into approximate
// neighbor links. It is the agent's NeighborSource. A seen AL MAC is an
// advertised neighbor, not a verified bidirectional radio link, so every link
// it emits is flagged approximate with low confidence.
type observedNeighbors struct {
	used     [wmproto.MaxLinks]bool
	al       [wmproto.MaxLinks][6]byte
	lastSeen [wmproto.MaxLinks]time.Time
}

func (o *observedNeighbors) note(al [6]byte, now time.Time) {
	free, oldest := -1, -1
	for i := range o.used {
		if !o.used[i] {
			if free < 0 {
				free = i
			}
			continue
		}
		if o.al[i] == al {
			o.lastSeen[i] = now
			return
		}
		if oldest < 0 || o.lastSeen[i].Before(o.lastSeen[oldest]) {
			oldest = i
		}
	}
	idx := free
	if idx < 0 {
		idx = oldest
	}
	if idx < 0 {
		return
	}
	o.used[idx] = true
	o.al[idx] = al
	o.lastSeen[idx] = now
}

// Links implements agent.NeighborSource. It emits one approximate link per
// non-expired observed neighbor.
func (o *observedNeighbors) Links(dst []wmproto.LinkRecord, now time.Time) int {
	n := 0
	for i := range o.used {
		if !o.used[i] {
			continue
		}
		age := now.Sub(o.lastSeen[i])
		if age >= neighborTTL {
			o.used[i] = false
			continue
		}
		if n >= len(dst) {
			break
		}
		ms := age.Milliseconds()
		if ms > 0xffff {
			ms = 0xffff
		}
		dst[n] = wmproto.LinkRecord{
			LocalRadio: 0,
			Peer:       o.al[i], // the neighbor's observed MAC
			AgeMs:      uint16(ms),
			Confidence: approxConf,
			Flags:      approxLinkBit,
		}
		n++
	}
	return n
}

// measuredNeighbors emits *measured* links from nl80211 station dumps (real
// RSSI per associated peer), read through the nlwifi binding. On an AP/backhaul
// radio the associated peers are the clients and the backhaul STA that joined
// it, so once a backhaul link forms this reports it with a real signal and the
// LinkBackhaul flag — the high-confidence, measured half of the topology that
// the 1905-observed links only approximate.
type measuredNeighbors struct {
	nativeRates nativeRates
	src         *radio.Source
	peers       peerProvider // optional: known peers to read by-MAC (QCA dumps are empty)
	health      *linkHealthTracker
	retries     map[stationCounterKey]stationRetryWindow
}

// measuredPeer is a peer whose metrics must be read by a doit GET_STATION by MAC
// because the QCA station *dump* is empty on AP/STA vaps. The backhaul manager
// supplies its uplink peer (the AP BSSID) this way so the leaf reports a real,
// measured backhaul link into the controller's topology.
type measuredPeer struct {
	LocalRadio uint8   // phy index hosting the local vdev (Radio.Index)
	StaIfName  string  // local vdev whose ifindex is queried, e.g. "wmbhsta0"
	MAC        [6]byte // peer MAC to query (for a STA vdev, the AP BSSID)
	Backhaul   bool
}

// peerProvider yields known peers to measure by MAC.
type peerProvider interface {
	MeasuredPeers() []measuredPeer
}

// A PHY's default netdev may belong to another agent on the same host. When
// that netdev sees the same AP, its station counters describe another link.
func foreignUplink(peers []measuredPeer, radio uint8, name string, mac [6]byte) bool {
	matches := false
	for _, peer := range peers {
		if peer.Backhaul && peer.LocalRadio == radio && peer.MAC == mac {
			if peer.StaIfName == name {
				return false
			}
			matches = true
		}
	}
	return matches
}

func (m *measuredNeighbors) Links(dst []wmproto.LinkRecord, now time.Time) int {
	if m == nil || m.src == nil {
		return 0
	}
	caps := m.src.Snapshot()
	n := 0
	for key, sample := range m.retries {
		if now.Sub(sample.at) > maxRetryWindow {
			delete(m.retries, key)
		}
	}
	// A crowded fronthaul may fill every report slot. Reserve the measured
	// backhaul peers first, then add clients from the station dump.
	reported := make(map[stationCounterKey]bool)
	var seenRulePeers map[linkHealthKey]bool
	if m.health != nil && m.health.learnCurrentRules {
		seenRulePeers = make(map[linkHealthKey]bool)
	}
	// Known peers read by MAC: on QCA the station dump can return nothing for
	// an AP/STA vap, but a doit GET_STATION by MAC succeeds. This is how the
	// backhaul uplink (peer = AP BSSID) becomes a measured link in the report.
	var owned []measuredPeer
	if m.peers != nil {
		owned = m.peers.MeasuredPeers()
		for _, pr := range owned {
			if n >= len(dst) {
				break
			}
			idx, err := nlwifi.IfIndex(pr.StaIfName)
			if err != nil {
				continue
			}
			key := stationCounterKey{ifindex: idx, peer: pr.MAC}
			if reported[key] {
				continue
			}
			st, ok, err := nlwifi.GetStation(idx, pr.MAC)
			if err != nil || !ok || st.MAC != pr.MAC {
				continue
			}
			reported[key] = true
			survey := measuredInUseSurvey(idx)
			flags := wmproto.LinkBidirectional
			if pr.Backhaul {
				if seenRulePeers != nil {
					seenRulePeers[linkHealthKey{pr.LocalRadio, pr.MAC}] = true
				}
				flags |= wmproto.LinkBackhaul
				if m.health != nil {
					flags |= m.health.observeStationGeneration(pr.LocalRadio, st, survey, now, pr.StaIfName, idx)
				}
			}
			dst[n] = m.stationRecord(idx, pr.LocalRadio, st, survey, flags, now)
			n++
		}
	}
	if seenRulePeers != nil {
		for key, state := range m.health.links {
			if !seenRulePeers[key] {
				state.forgetRuleStudent()
			}
		}
	}
	for _, r := range caps.Radios {
		if n >= len(dst) || r.Netdev == "" {
			continue
		}
		idx, err := nlwifi.IfIndex(r.Netdev)
		if err != nil {
			continue
		}
		stas, err := nlwifi.Stations(idx)
		if err != nil {
			continue
		}
		var survey *nlwifi.Survey
		if len(stas) > 0 {
			survey = measuredInUseSurvey(idx)
		}
		for _, s := range stas {
			if n >= len(dst) {
				break
			}
			key := stationCounterKey{ifindex: idx, peer: s.MAC}
			if reported[key] || foreignUplink(owned, r.Index, r.Netdev, s.MAC) {
				continue
			}
			reported[key] = true
			flags := wmproto.LinkBidirectional
			if r.Backhaul {
				flags |= wmproto.LinkBackhaul
			}
			dst[n] = m.stationRecord(idx, r.Index, s, survey, flags, now)
			n++
		}
	}
	return n
}

// Telemetry returns rich per-station counters for every associated peer. It
// mirrors the Links loop but collects the full nlwifi.Station payload. Errors
// are silently skipped so the status write stays best-effort.
func (m *measuredNeighbors) Telemetry() []linkTelemetry {
	if m == nil || m.src == nil {
		return nil
	}
	caps := m.src.Snapshot()
	var out []linkTelemetry
	seen := make(map[stationCounterKey]bool)
	add := func(name string, idx int, radio uint8, s nlwifi.Station) {
		key := stationCounterKey{idx, s.MAC}
		if seen[key] {
			return
		}
		seen[key] = true
		out = append(out, linkTelemetry{
			Interface: name, Ifindex: idx, Peer: s.MAC, LocalRadio: radio, SignalDBm: s.SignalDBm,
			TxMbps: s.TxMbps(), RxMbps: s.RxMbps(), TXPHY: s.TXPHY, RXPHY: s.RXPHY,
			TxBytes: s.TxBytes, RxBytes: s.RxBytes, TxBytesBits: s.TxBytesBits, RxBytesBits: s.RxBytesBits,
			HaveSignal: s.HaveSignal, HaveTxRate: s.HaveTx, HaveRxRate: s.HaveRx,
			HaveTxPackets: s.HaveTxPackets, HaveTxRetries: s.HaveTxRetries, HaveTxFailed: s.HaveTxFailed,
			HaveTxBytes: s.HaveTxBytes, HaveRxBytes: s.HaveRxBytes, HaveTxDuration: s.HaveTxDuration, HaveRxDuration: s.HaveRxDuration,
			TxDurationUs: s.TxDurationUS, RxDurationUs: s.RxDurationUS, ModelSampleComplete: fullModelCounters(s),
			TxPackets: s.TxPackets, RxPackets: s.RxPackets, TxRetries: s.TxRetries, TxFailed: s.TxFailed, InactiveMs: s.InactiveMs,
		})
	}
	var owned []measuredPeer
	if m.peers != nil {
		owned = m.peers.MeasuredPeers()
		for _, pr := range owned {
			idx, err := nlwifi.IfIndex(pr.StaIfName)
			if err != nil {
				continue
			}
			if st, ok, err := nlwifi.GetStation(idx, pr.MAC); err == nil && ok {
				add(pr.StaIfName, idx, pr.LocalRadio, st)
			}
		}
	}
	for _, r := range caps.Radios {
		idx, err := nlwifi.IfIndex(r.Netdev)
		if err != nil {
			continue
		}
		stas, err := nlwifi.Stations(idx)
		if err != nil {
			continue
		}
		for _, st := range stas {
			if foreignUplink(owned, r.Index, r.Netdev, st.MAC) {
				continue
			}
			add(r.Netdev, idx, r.Index, st)
		}
	}
	m.nativeRates.populate(out)
	return out
}

// combinedNeighbors reports measured links first (real RSSI), then fills any
// remaining room with the 1905-observed approximate links.
type combinedNeighbors struct {
	measured *measuredNeighbors
	observed *observedNeighbors
}

func (c *combinedNeighbors) Links(dst []wmproto.LinkRecord, now time.Time) int {
	n := c.measured.Links(dst, now)
	if n < len(dst) {
		n += c.observed.Links(dst[n:], now)
	}
	return n
}

// --- shared config helpers ---

func parseHexInto(dst []byte, s, what string) error {
	s = strings.TrimPrefix(s, "0x")
	if len(s) != len(dst)*2 {
		return fmt.Errorf("%s must be %d hex chars, got %d", what, len(dst)*2, len(s))
	}
	if _, err := hex.Decode(dst, []byte(s)); err != nil {
		return fmt.Errorf("decode %s: %w", what, err)
	}
	return nil
}

// loadKey reads a 32-byte key from -key-file (hex or raw) or the WMESH_KEY env
// (hex). It never returns a default; a missing key is an error.
func loadKey(path string) ([]byte, error) {
	if path != "" {
		return loadKeyFile(path)
	}
	if env := os.Getenv("WMESH_KEY"); env != "" {
		return decodeKey([]byte(env))
	}
	return nil, errors.New("no key provided: set -key-file or WMESH_KEY")
}

func readPrivateFile(path string, limit int64) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() || st.Mode().Perm()&0077 != 0 {
		return nil, fmt.Errorf("%s must be a regular owner-only file (mode 0600)", path)
	}
	b, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(b)) > limit {
		return nil, errors.New("secret file exceeds size limit")
	}
	return b, nil
}

func loadKeyFile(path string) ([]byte, error) {
	raw, err := readPrivateFile(path, 128)
	if err != nil {
		return nil, fmt.Errorf("read key file: %w", err)
	}
	defer clear(raw)
	return decodeKey(raw)
}

func decodeKey(raw []byte) ([]byte, error) {
	key := make([]byte, wmproto.KeySize)
	trimmed := strings.TrimSpace(string(raw))
	if len(trimmed) == wmproto.KeySize*2 {
		if _, err := hex.Decode(key, []byte(trimmed)); err == nil {
			return key, nil
		}
	}
	if len(raw) == wmproto.KeySize {
		copy(key, raw)
		return key, nil
	}
	return nil, fmt.Errorf("key must be %d raw bytes or %d hex chars", wmproto.KeySize, wmproto.KeySize*2)
}

// deriveNodeID builds a node id from the first usable Ethernet MAC when the
// operator does not pass -id. The MAC occupies the first six bytes.
func deriveNodeID() (wmproto.NodeID, error) {
	var id wmproto.NodeID
	entries, err := os.ReadDir("/sys/class/net")
	if err != nil {
		return id, err
	}
	for _, e := range entries {
		name := e.Name()
		if name == "lo" {
			continue
		}
		kind, err := os.ReadFile("/sys/class/net/" + name + "/type")
		if err != nil || stringTrimSpace(kind) != "1" {
			continue
		}
		macRaw, err := os.ReadFile("/sys/class/net/" + name + "/address")
		if err != nil {
			continue
		}
		mac := parseMAC(stringTrimSpace(macRaw))
		if mac == ([6]byte{}) {
			continue
		}
		copy(id[:6], mac[:])
		return id, nil
	}
	return id, errors.New("no usable Ethernet MAC to derive a node id; pass -id")
}

func parseMAC(s string) [6]byte {
	var mac [6]byte
	parts := strings.Split(s, ":")
	if len(parts) != 6 {
		return mac
	}
	for i, p := range parts {
		v, err := strconv.ParseUint(p, 16, 8)
		if err != nil {
			return [6]byte{}
		}
		mac[i] = byte(v)
	}
	return mac
}

// usableIfindexes returns the indexes of Ethernet-type, non-loopback interfaces.
func usableIfindexes() []uint32 {
	var out []uint32
	entries, err := os.ReadDir("/sys/class/net")
	if err != nil {
		return out
	}
	for _, e := range entries {
		name := e.Name()
		if name == "lo" {
			continue
		}
		kind, err := os.ReadFile("/sys/class/net/" + name + "/type")
		if err != nil || stringTrimSpace(kind) != "1" {
			continue
		}
		idxRaw, err := os.ReadFile("/sys/class/net/" + name + "/ifindex")
		if err != nil {
			continue
		}
		idx, err := strconv.Atoi(stringTrimSpace(idxRaw))
		if err != nil || idx <= 0 {
			continue
		}
		out = append(out, uint32(idx))
	}
	return out
}

// multicastInterfaces tracks active interface indices for a raw control
// socket. Backhaul interfaces can disappear and return with a new ifindex;
// keeping the startup list would strand multicast discovery after failover.
type multicastInterfaces struct {
	joined    map[uint32]bool
	attempted map[uint32]bool
}

func (m *multicastInterfaces) refresh(raw *transport.Raw) []uint32 {
	var current []uint32
	if bound := raw.Features().BoundIface; bound > 0 {
		current = []uint32{uint32(bound)}
	} else {
		current = usableIfindexes()
	}
	if m.joined == nil {
		m.joined = make(map[uint32]bool)
		m.attempted = make(map[uint32]bool)
	}
	for _, idx := range current {
		if m.joined[idx] {
			continue
		}
		if err := raw.JoinMulticast(meshGroup, int(idx)); err != nil {
			if !m.attempted[idx] {
				fmt.Fprintln(os.Stderr, "control multicast:", err)
			}
			m.attempted[idx] = true
			continue
		}
		m.joined[idx] = true
	}
	for idx := range m.joined {
		present := false
		for _, currentIdx := range current {
			if currentIdx == idx {
				present = true
				break
			}
		}
		if !present {
			delete(m.joined, idx)
			delete(m.attempted, idx)
		}
	}
	return current
}

// busyPollUS reads the WMESH_BUSY_POLL_US environment variable and returns the
// SO_BUSY_POLL budget in microseconds, or 0 (disabled) if unset. Busy-polling
// tells the kernel to poll the NIC driver for the given duration before sleeping
// in ppoll, trading CPU time for lower wakeup latency. It is effective only on
// NAPI-capable drivers with CONFIG_NET_RX_BUSY_POLL; often a no-op on wifi. It
// is opt-in because embedded routers have limited CPU headroom.
func busyPollUS() int {
	v := os.Getenv("WMESH_BUSY_POLL_US")
	if v == "" {
		return 0
	}
	us, err := strconv.Atoi(v)
	if err != nil || us <= 0 {
		return 0
	}
	return us
}

// usableIfaces returns the name and ifindex of Ethernet-type, non-loopback
// interfaces. It extends usableIfindexes with names for callers that need them
// (e.g. ethtool ioctl requires the name).
func usableIfaces() []transport.IfaceInfo {
	var out []transport.IfaceInfo
	entries, err := os.ReadDir("/sys/class/net")
	if err != nil {
		return out
	}
	for _, e := range entries {
		name := e.Name()
		if name == "lo" {
			continue
		}
		kind, err := os.ReadFile("/sys/class/net/" + name + "/type")
		if err != nil || stringTrimSpace(kind) != "1" {
			continue
		}
		idxRaw, err := os.ReadFile("/sys/class/net/" + name + "/ifindex")
		if err != nil {
			continue
		}
		idx, err := strconv.Atoi(stringTrimSpace(idxRaw))
		if err != nil || idx <= 0 {
			continue
		}
		out = append(out, transport.IfaceInfo{Name: name, Ifindex: idx})
	}
	return out
}

// A host may run more than one logical mesh participant. Bind its control
// socket and passive IEEE 1905 observer to the same selected Ethernet device.
func controlInterfaceFlag(fs *flag.FlagSet) *string {
	var selected string
	fs.Func("control-interface", "bind control traffic and the IEEE 1905 observer to one interface", func(v string) error {
		if v == "" || selected != "" {
			return errors.New("specify one nonempty control interface")
		}
		selected = v
		return nil
	})
	return &selected
}

func controlIfindex(name string) (int, error) {
	if name == "" {
		return 0, nil
	}
	iface, err := net.InterfaceByName(name)
	if err != nil {
		return 0, fmt.Errorf("control interface: %w", err)
	}
	if iface.Flags&net.FlagLoopback != 0 || len(iface.HardwareAddr) != 6 {
		return 0, errors.New("control interface must be an Ethernet-type interface")
	}
	return iface.Index, nil
}

func openPacketObserver(ifindex int) (int, int, error) {
	protocol := htons(ieee1905.EtherType)
	fd, err := syscall.Socket(syscall.AF_PACKET, syscall.SOCK_RAW|syscall.SOCK_CLOEXEC, 0)
	if err != nil {
		return -1, 0, fmt.Errorf("open AF_PACKET socket: %w", err)
	}
	if err := syscall.Bind(fd, &syscall.SockaddrLinklayer{Protocol: protocol, Ifindex: ifindex}); err != nil {
		syscall.Close(fd)
		return -1, 0, fmt.Errorf("bind packet socket: %w", err)
	}
	joined := 1
	if ifindex == 0 {
		joined, _ = join1905Multicast(fd)
	} else if err := join1905On(fd, ifindex); err != nil {
		syscall.Close(fd)
		return -1, 0, fmt.Errorf("join 1905 multicast on selected interface: %w", err)
	}
	if err := syscall.SetNonblock(fd, true); err != nil {
		syscall.Close(fd)
		return -1, 0, fmt.Errorf("set nonblocking: %w", err)
	}
	return fd, joined, nil
}

func parseDeadline(seconds int) time.Time {
	if seconds > 0 {
		return time.Now().Add(time.Duration(seconds) * time.Second)
	}
	return time.Time{}
}

// apMode reads the role selector from the environment. It accepts WMESH_AP_MODE
// first and the bare ap_mode name second, both case-insensitively. "root" means
// the controller role; any other value (including unset) means the relay role.
func apMode() string {
	v := os.Getenv("WMESH_AP_MODE")
	if v == "" {
		v = os.Getenv("ap_mode")
	}
	if strings.EqualFold(strings.TrimSpace(v), "root") {
		return "root"
	}
	return "relay"
}

// applyBackhaul marks radios whose netdev is listed in WMESH_BACKHAUL (comma- or
// space-separated, e.g. "ath2,ath3") as backhaul radios, per the operator's
// manual assignment at install time. The controller's coordination engine then
// never retunes them (the backhaul is respected) while it plans the others.
// Unlisted radios are left exactly as probed.
func applyBackhaul(caps *radio.Capabilities) {
	v := os.Getenv("WMESH_BACKHAUL")
	if v == "" {
		return
	}
	set := make(map[string]bool)
	for _, f := range strings.FieldsFunc(v, func(r rune) bool { return r == ',' || r == ' ' }) {
		if f != "" {
			set[f] = true
		}
	}
	for i := range caps.Radios {
		if set[caps.Radios[i].Netdev] {
			caps.Radios[i].Backhaul = true
		}
	}
}

// backhaulManager forms and keeps wmeshd's own wireless backhaul STA link on a
// leaf, from the agent's own network key — no separate credential. It is driven
// by install-time environment, consistent with WMESH_BACKHAUL / WMESH_AP_MODE:
//
//	WMESH_BACKHAUL_SSID   backhaul SSID to join (its presence enables formation)
//	WMESH_BACKHAUL_RADIO  radio netdev hosting the STA vdev, e.g. wifi2 (for its phy)
//	WMESH_BACKHAUL_STA_IF STA vdev name to create (default wmbhsta0)
//	WMESH_BACKHAUL_BSSID  optional AP BSSID lock
//	WMESH_BACKHAUL_4ADDR  "1" to create the vdev with 4addr (bridged backhaul)
//	WMESH_BACKHAUL_MULTI_AP "1" to send the Multi-AP backhaul STA association element
//	WMESH_BACKHAUL_FREQ   optional scan frequency in MHz, e.g. 6595
//
// reconcile is called on each tick: it forms the link if absent and re-forms it
// if it has dropped, so the backhaul self-heals (the standing goal) without the
// manual `backhaul` subcommand. The SAE password is wmproto.BackhaulPSK(key),
// which both ends derive identically.
type backhaulManager struct {
	cfg backhaul.Config

	mu                   sync.Mutex
	link                 *backhaul.Link
	owned                bool      // true only for a vdev this process created with Form
	profileOwned         bool      // true after proof-backed claim of an adopted profile; never permits vdev teardown
	orphanTakeover       bool      // explicit opt-in to reclaim a stale wmbhsta0
	orphanSince          time.Time // first verified unassociated observation
	orphanScanning       bool      // whether the current grace tracks a stuck scan
	forming              bool
	parentTrialActive    bool // excludes the self-heal worker during a local parent transaction
	lastTry              time.Time
	wait                 time.Duration // before the next attempt; grows while formation keeps failing
	downAt               time.Time     // when the link was first seen down; zero while it is up
	gen                  uint64        // bumped whenever the link comes up or goes away
	standbyRepairing     bool
	standbyDownAt        time.Time
	standbyRetryAt       time.Time
	standbyWait          time.Duration
	standbyConfirmedAt   time.Time      // last successful Matches on this link
	standbyConfirmedLink *backhaul.Link // binds the confirmation to one vdev

	mlo mloManager // multi-link association, preferred over the single link when configured
}

const (
	// backhaulCheck is how often a healthy link is re-verified and how soon a
	// first re-formation is attempted once it is found down.
	backhaulCheck = time.Second
	// backhaulMaxWait caps the backoff between failed formation attempts.
	backhaulMaxWait = 16 * time.Second
	// backhaulGrace is how long a supplicant that is visibly reconnecting is
	// left to it before the interface is torn down and formed from scratch.
	backhaulGrace = 8 * time.Second
	// A supplicant pinned to an obsolete BSSID can report SCANNING forever.
	// Only explicit orphan takeover may interrupt such a scan, after this bound.
	backhaulStuckScan = 60 * time.Second
)

// orphanTakeoverDecision permits reclaiming only the daemon's conventional
// single-link vdev after repeated, successful observations of no association.
// A mismatched active association or any failed status read resets the grace.
func orphanTakeoverDecision(now, since time.Time, wasScanning, optIn bool, ifname string, st backhaul.LinkStatus, statusErr error) (time.Time, bool, bool) {
	if !optIn || ifname != "wmbhsta0" || st.Matches || st.Associated ||
		(st.Reconnecting && !st.Scanning) || statusErr != nil {
		return time.Time{}, false, false
	}
	if since.IsZero() || wasScanning != st.Scanning {
		return now, st.Scanning, false
	}
	grace := backhaulGrace
	if st.Scanning {
		grace = backhaulStuckScan
	}
	return since, st.Scanning, now.Sub(since) >= grace
}

// newBackhaulManagerFromEnv builds a manager from the environment and the
// network key. When WMESH_BACKHAUL_SSID is unset the manager is inert
// (wanted()==false) and reconcile does nothing. key is read here (before the
// caller wipes it) to derive the SAE password once.
func newBackhaulManagerFromEnv() (*backhaulManager, error) {
	m := &backhaulManager{wait: backhaulCheck}
	m.orphanTakeover = os.Getenv("WMESH_BACKHAUL_ORPHAN_TAKEOVER") == "1"
	ssid := os.Getenv("WMESH_BACKHAUL_SSID")
	if ssid == "" {
		return m, nil // backhaul formation not requested
	}
	radioDev := os.Getenv("WMESH_BACKHAUL_RADIO")
	if radioDev == "" {
		return nil, errors.New("WMESH_BACKHAUL_SSID set but WMESH_BACKHAUL_RADIO (radio netdev) is empty")
	}
	phy, err := backhaul.PhyIndexOf(radioDev)
	if err != nil {
		return nil, fmt.Errorf("backhaul radio %q: %w", radioDev, err)
	}
	var psk string
	if path := os.Getenv("WMESH_BACKHAUL_KEY_FILE"); path != "" {
		wirelessKey, keyErr := loadKeyFile(path)
		if keyErr != nil {
			return nil, keyErr
		}
		psk, err = wmproto.BackhaulPSK(wirelessKey)
		clear(wirelessKey)
		if err != nil {
			return nil, fmt.Errorf("derive backhaul key: %w", err)
		}
	}
	staIf := os.Getenv("WMESH_BACKHAUL_STA_IF")
	if staIf == "" {
		staIf = "wmbhsta0"
	}
	freq := 0
	if f := os.Getenv("WMESH_BACKHAUL_FREQ"); f != "" {
		freq, _ = strconv.Atoi(f)
	}
	m.cfg = backhaul.Config{
		Phy: phy, IfName: staIf, SSID: ssid,
		BSSID:           os.Getenv("WMESH_BACKHAUL_BSSID"),
		SAEPassword:     psk,
		FourAddr:        os.Getenv("WMESH_BACKHAUL_4ADDR") == "1",
		MultiAPBackhaul: os.Getenv("WMESH_BACKHAUL_MULTI_AP") == "1",
		ScanFreqMHz:     freq,
	}
	if err := m.mlo.configure(psk); err != nil {
		return nil, err
	}
	return m, nil
}

// wanted reports whether backhaul formation was requested.
func (m *backhaulManager) wanted() bool { return m != nil && m.cfg.SSID != "" }

// reconcile decides, without blocking the agent loop, whether to (re)form the
// link. Forming takes several seconds (vdev create + scan + SAE), so it runs in
// a background goroutine: the single-threaded agent loop must keep servicing
// announces and queries meanwhile, or the controller never learns the node. One
// worker at a time. A healthy link is re-checked every backhaulCheck, so a
// dropped link is noticed within one tick; attempts that fail back off up to
// backhaulMaxWait so a missing AP is not scanned for continuously.
func (m *backhaulManager) reconcile(now time.Time) {
	if !m.wanted() {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.forming || m.parentTrialActive || now.Sub(m.lastTry) < m.wait {
		return
	}
	m.forming = true
	m.lastTry = now
	go m.work()
}

// work runs one (re)formation attempt off the loop goroutine. It verifies an
// existing link, clears a stale/old vdev, forms afresh and records the result.
func (m *backhaulManager) work() {
	up := false
	defer func() {
		m.mu.Lock()
		m.forming = false
		if up {
			m.wait = backhaulCheck
		} else if m.wait *= 2; m.wait > backhaulMaxWait {
			m.wait = backhaulMaxWait
		}
		m.mu.Unlock()
	}()

	if m.mlo.wanted() {
		if handled, ok := m.workMLO(); handled {
			up = ok
			return
		}
	}
	m.mu.Lock()
	firstStandbyJoin := m.mlo.standbyFirstPending
	m.mlo.standbyFirstPending = false
	standbyRepairing := m.standbyRepairing
	m.mu.Unlock()
	if standbyRepairing {
		up = true // the dedicated-radio worker owns the single-link vdev
		return
	}
	m.mu.Lock()
	link := m.link
	m.mu.Unlock()
	if link != nil {
		status, err := link.Observe()
		if err == nil && status.Matches {
			up = true
			m.mu.Lock()
			m.downAt = time.Time{}
			m.mu.Unlock()
			return // still healthy
		}
		gone := false
		if err != nil {
			var down bool
			gone, down = link.CarrierAfterStatusError()
			if !gone && !down {
				// A missing control reply alone cannot revoke a forwarding link.
				up = true // retry at the normal cadence
				return
			}
			status.Reconnecting = down // allow the ordinary reassociation grace
		}
		m.mu.Lock()
		if m.downAt.IsZero() {
			m.downAt = time.Now()
			m.gen++
		}
		owned, since := m.owned, time.Since(m.downAt)
		m.mu.Unlock()
		if status.Reconnecting && since < backhaulGrace {
			up = true // not up, but being handled: look again next tick without backing off
			return
		}
		if owned && !gone {
			_ = link.Teardown()
		} else {
			link.Detach() // an adopted platform vdev is never removed by this daemon
		}
		m.mu.Lock()
		m.link = nil
		m.owned = false
		m.profileOwned = false
		m.downAt = time.Time{}
		m.gen++
		m.wait = backhaulCheck / 2 // the first re-formation follows at once; failures back off from here
		m.mu.Unlock()
		fmt.Printf("agent backhaul down: %s; re-forming\n", m.cfg.IfName)
	}
	// Adopt a matching platform-created station without reconfiguring it. This
	// avoids deleting an active QSDK backhaul during daemon startup.
	if _, e := nlwifi.IfIndex(m.cfg.IfName); e == nil {
		if l, ae := backhaul.Attach(m.cfg); ae == nil {
			st, se := l.Observe()
			if se == nil && st.Matches {
				m.mu.Lock()
				m.link = l
				m.owned = false
				m.profileOwned = false
				m.orphanSince = time.Time{}
				m.orphanScanning = false
				m.gen++
				m.mu.Unlock()
				up = true
				_ = l.KeepAwake()
				fmt.Printf("agent backhaul observed: %s <-> %s\n", m.cfg.IfName, l.PeerBSSID())
				return
			}
			m.mu.Lock()
			reclaim := false
			m.orphanSince, m.orphanScanning, reclaim = orphanTakeoverDecision(time.Now(), m.orphanSince,
				m.orphanScanning, m.orphanTakeover, m.cfg.IfName, st, se)
			grace := backhaulGrace
			if m.orphanScanning {
				grace = backhaulStuckScan
			}
			m.mu.Unlock()
			if reclaim {
				// A fresh, consistent status snapshot immediately precedes the
				// destructive step. A new association or state change restarts grace.
				fresh, err := l.Observe()
				m.mu.Lock()
				m.orphanSince, m.orphanScanning, reclaim = orphanTakeoverDecision(time.Now(), m.orphanSince,
					m.orphanScanning, m.orphanTakeover, m.cfg.IfName, fresh, err)
				m.mu.Unlock()
				if reclaim {
					if err := l.Teardown(); err != nil {
						fmt.Fprintln(os.Stderr, "agent backhaul: orphan teardown:", err)
						return
					}
					m.mu.Lock()
					m.orphanSince = time.Time{}
					m.orphanScanning = false
					m.mu.Unlock()
					fmt.Printf("agent backhaul: reclaimed unassociated orphan %s after %s grace\n", m.cfg.IfName, grace)
					goto formSingle
				}
			}
			l.Detach()
		}
		fmt.Fprintf(os.Stderr, "agent backhaul: %s exists but is not associated with the configured AP; leaving it untouched\n", m.cfg.IfName)
		return
	}
	m.mu.Lock()
	m.orphanSince = time.Time{}
	m.orphanScanning = false
	m.mu.Unlock()
formSingle:
	if m.mlo.wanted() && !singleRadioSharedWithMLO(m.cfg.Phy, m.mlo.cfg.Links) {
		if err := backhaul.CheckAPChannel(m.cfg.Phy, m.cfg.ScanFreqMHz); err != nil {
			fmt.Fprintln(os.Stderr, "agent backhaul:", err)
			return
		}
	}
	formed, err := backhaul.Form(m.cfg, singleJoinTimeout(firstStandbyJoin))
	if err != nil {
		fmt.Fprintln(os.Stderr, "agent backhaul:", err)
		return
	}
	m.mu.Lock()
	m.link = formed
	m.owned = true
	m.profileOwned = true
	m.gen++
	m.mu.Unlock()
	up = true
	if err := formed.KeepAwake(); err != nil {
		fmt.Fprintln(os.Stderr, "agent backhaul: could not turn power save off:", err)
	}
	st, ok, _ := formed.PeerSignal()
	if ok {
		fmt.Printf("agent backhaul up: %s <-> %s signal=%ddBm rx=%.0fMbit/s\n",
			m.cfg.IfName, formed.PeerBSSID(), st.SignalDBm, st.RxMbps())
	} else {
		fmt.Printf("agent backhaul up: %s <-> %s\n", m.cfg.IfName, formed.PeerBSSID())
	}
}

// MeasuredPeers reports the backhaul uplink peer (the AP BSSID) so the agent's
// measured-link pipeline reads it by MAC and includes it, flagged LinkBackhaul,
// in the report to the controller. Empty until the link is up.
func (m *backhaulManager) MeasuredPeers() []measuredPeer {
	if m == nil {
		return nil
	}
	m.mu.Lock()
	link := m.link
	mutating := m.standbyRepairing || m.parentTrialActive
	bssid := m.cfg.BSSID
	if m.mlo.link != nil {
		peers := m.mloPeers()
		m.mu.Unlock()
		return peers
	}
	m.mu.Unlock()
	if link == nil || mutating {
		return nil
	}
	if bssid == "" {
		bssid = link.PeerBSSID()
	}
	if bssid == "" {
		return nil
	}
	return []measuredPeer{{
		LocalRadio: uint8(m.cfg.Phy),
		StaIfName:  m.cfg.IfName,
		MAC:        parseMAC(bssid),
		Backhaul:   true,
	}}
}

// generation changes whenever the backhaul link comes up or goes away, so the
// agent can refresh radio telemetry at once instead of at the next slow probe.
// up reports whether the managed backhaul link is currently associated.
func (m *backhaulManager) up() bool {
	if m == nil {
		return false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return (m.link != nil || m.mlo.link != nil) && m.downAt.IsZero()
}

// iface names the interface that carries backhaul traffic right now.
func (m *backhaulManager) iface() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.mlo.link != nil {
		return m.mlo.cfg.MLDIfName
	}
	return m.cfg.IfName
}

// activeIface takes the association and device name from one state snapshot.
// Route handoff must not choose a device from a later, different association.
func (m *backhaulManager) activeIface() string {
	if m == nil {
		return ""
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.downAt.IsZero() {
		return ""
	}
	if m.mlo.link != nil {
		return m.mlo.cfg.MLDIfName
	}
	if m.link != nil {
		return m.cfg.IfName
	}
	return ""
}

type backhaulStatusSnapshot struct {
	wanted, up, mloConfigured  bool
	ssid, iface, path, primary string
	configuredLinks            int
	activeInterfaces           []string
	standbyConfigured          bool
	standbyReady               bool
	standbyAgeMs               int64 // -1 until a matching association is confirmed
}

// statusSnapshot reads the selected path and MLO membership under one lock.
// The active slice is copied so a concurrent association update cannot change
// it while the JSON writer is running.
func (m *backhaulManager) statusSnapshot() backhaulStatusSnapshot {
	return m.statusSnapshotAt(time.Now())
}

const standbyStatusFreshness = 3 * time.Second

func (m *backhaulManager) statusSnapshotAt(now time.Time) backhaulStatusSnapshot {
	if m == nil {
		return backhaulStatusSnapshot{}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	s := backhaulStatusSnapshot{
		wanted: m.wanted(), ssid: m.cfg.SSID, iface: m.cfg.IfName,
		mloConfigured: m.mlo.wanted(), configuredLinks: len(m.mlo.cfg.Links),
		standbyAgeMs: -1,
	}
	if !s.wanted {
		return s
	}
	s.standbyConfigured = s.mloConfigured && !singleRadioSharedWithMLO(m.cfg.Phy, m.mlo.cfg.Links)
	if s.standbyConfigured && m.link != nil && m.standbyConfirmedLink == m.link && !m.standbyConfirmedAt.IsZero() {
		age := now.Sub(m.standbyConfirmedAt)
		if age >= 0 {
			s.standbyAgeMs = age.Milliseconds()
			s.standbyReady = age <= standbyStatusFreshness && m.mlo.link != nil && m.mlo.state.Primary != "" && m.downAt.IsZero()
		}
	}
	s.up = (m.link != nil || m.mlo.link != nil) && m.downAt.IsZero()
	if m.mlo.link != nil {
		s.iface = m.mlo.cfg.MLDIfName
		if s.up {
			s.path = "mlo"
			s.primary = m.mlo.state.Primary
			s.activeInterfaces = append([]string(nil), m.mlo.state.Active...)
		}
	} else if m.link != nil && s.up {
		s.path = "single"
	}
	return s
}

func (m *backhaulManager) generation() uint64 {
	if m == nil {
		return 0
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.gen
}

// markRadio flags the backhaul host radio (the phy carrying the STA vdev) as a
// backhaul radio in a probed capability snapshot, so the controller's engine
// sees HasBackhaulRadio and expects a backhaul link on it. This ties the
// radio-level backhaul flag to the actual backhaul config rather than a
// separate env list.
func (m *backhaulManager) markRadio(caps *radio.Capabilities) {
	if !m.wanted() {
		return
	}
	for i := range caps.Radios {
		if int(caps.Radios[i].Index) == m.cfg.Phy {
			caps.Radios[i].Backhaul = true
		}
		for _, l := range m.mlo.cfg.Links {
			if int(caps.Radios[i].Index) == l.Phy {
				caps.Radios[i].Backhaul = true
			}
		}
	}
}

// positionSourceOrNil returns g as an agent.PositionSource, or a true nil
// interface when g is nil (so agent sees no position source rather than a
// non-nil interface wrapping a nil pointer).
func positionSourceOrNil(g *gpsPositionSource) agent.PositionSource {
	if g == nil {
		return nil
	}
	return g
}

// gpsPositionSource is the agent's PositionSource (internal/agent) backed by the
// vendor GPS daemon's published fix file. It is installed only when GPS sync is
// enabled (WMESH_GPS); once enabled it always returns a record so the controller
// can tell "GPS present, no lock" (indoors) from "no GPS" (no record at all) —
// the PositionValid flag is set only on an actual satellite fix.
type gpsPositionSource struct{ path string }

func (g *gpsPositionSource) Position(_ time.Time) (wmproto.PositionRecord, bool) {
	var rec wmproto.PositionRecord
	if f, err := gnss.ReadVendorFix(g.path); err == nil && f.Valid {
		rec.Lat = wmproto.EncodeLatLon(f.Lat)
		rec.Lon = wmproto.EncodeLatLon(f.Lon)
		rec.AltM = wmproto.EncodeAltM(f.AltM)
		rec.Flags |= wmproto.PositionValid
	}
	return rec, true
}

// newGPSPositionSource returns a PositionSource when WMESH_GPS enables it, else
// nil (GPS reporting off). WMESH_GPS_FILE overrides the default fix-file path.
func newGPSPositionSource() *gpsPositionSource {
	v := os.Getenv("WMESH_GPS")
	if v != "1" && !strings.EqualFold(v, "true") && !strings.EqualFold(v, "on") {
		return nil
	}
	path := os.Getenv("WMESH_GPS_FILE")
	if path == "" {
		path = "/tmp/gps_info.txt"
	}
	return &gpsPositionSource{path: path}
}

// runByMode dispatches to the controller or agent role based on ap_mode. It
// returns the resolved role name alongside any error so the caller can report
// which role failed.
func runByMode(args []string) (string, error) {
	switch apMode() {
	case "root":
		fmt.Fprintln(os.Stderr, "wmeshd: ap_mode=root -> controller role")
		return "controller", runController(args)
	default:
		fmt.Fprintln(os.Stderr, "wmeshd: ap_mode!=root -> relay (agent) role")
		return "relay", runAgent(args)
	}
}

// --- controller role ---

// sentQuery retains a pending challenge and permits at most two one-shot
// alternate destinations for a replayed Announce. The primary destination
// remains fixed until a fresh Query is built.
type sentQuery struct {
	buf        [wmproto.MaxDatagram]byte
	n          int
	to         transport.Addr
	sentAt     time.Time
	alternates [2]transport.Addr
	altCount   uint8
}

func (q *sentQuery) allowRepeat(from transport.Addr) bool {
	if q == nil || q.n == 0 || q.to == from || int(q.altCount) >= len(q.alternates) {
		return false
	}
	for _, used := range q.alternates[:q.altCount] {
		if used == from {
			return false
		}
	}
	q.alternates[q.altCount] = from
	q.altCount++
	return true
}

func runController(args []string) error {
	fs := flag.NewFlagSet("controller", flag.ContinueOnError)
	controlInterface := controlInterfaceFlag(fs)
	netHex := fs.String("net", "", "network id, 16 hex chars (8 bytes)")
	idHex := fs.String("id", "", "controller node id, 32 hex chars (16 bytes); derived from a MAC if empty")
	agentsPath := fs.String("agents", "", "agent keystore file: lines of 'nodeid-hex keyid key-hex'")
	statePath := fs.String("state", "", "optional file to write the current graph for 'status'")
	statusPath := fs.String("status", "", "optional file to write the machine-readable status (JSON) for a management agent")
	staleTTL := fs.Int("stale-ttl", 0, "seconds of silence before a node is flagged stale (0 = default 30s); the self-heal engine emits a rejoin for a stale node")
	servicePathPolicy := fs.String("service-path-peer", "", "observe one enrolled post-move TCP proof: peer,plan,source,endpoint,interface,ifindex,mac (requires v3)")
	protocolV3 := fs.Bool("protocol-v3-experimental", false, "opt in to authenticated v3 capability exchange (path directives need separate opt-in)")
	autoParent := fs.Bool("auto-parent-experimental", false, "opt in to guarded v3 parent trials with root AP station proof")
	degradedExplore := fs.Bool("auto-parent-degraded-explore-experimental", false, "opt in to guarded trials of exact alternates when the current parent link is freshly degraded")
	remoteParentProof := fs.Bool("remote-parent-proof-experimental", false, "opt in to challenged remote parent AP proof for guarded v3 trials")
	parentStationsFile := fs.String("parent-stations-file", "", "root-owned boot-scoped NodeID-to-STA-MAC binding for experimental parent trials")
	parentAdminStationsFile := fs.String("parent-admin-stations-file", "", "root-owned persistent administrative NodeID-to-STA-MAC binding for experimental parent trials")
	seconds := fs.Int("duration", 0, "stop after this many seconds (0 runs until terminated)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	controlIndex, err := controlIfindex(*controlInterface)
	if err != nil {
		return err
	}
	airtime, err := newTDMAManagerFromEnv()
	if err != nil {
		return err
	}
	defer airtime.close()
	if os.Geteuid() != 0 {
		return errors.New("need root or CAP_NET_RAW for the packet socket")
	}
	var network wmproto.NetworkID
	if err := parseHexInto(network[:], *netHex, "-net"); err != nil {
		return err
	}
	self, err := resolveID(*idHex)
	if err != nil {
		return err
	}
	ctrl, err := controller.New(network, self, nil)
	if err != nil {
		return err
	}
	if *agentsPath == "" {
		return errors.New("-agents keystore is required")
	}
	if err := loadAgents(ctrl, *agentsPath); err != nil {
		return err
	}
	if *protocolV3 {
		ctrl.EnableProtocolV3()
	}
	var lastServiceExpiry time.Time
	if *servicePathPolicy != "" {
		if !*protocolV3 {
			return errors.New("service-path verification requires authenticated v3")
		}
		policy, e := parseServicePathPolicy(*servicePathPolicy)
		if e != nil {
			return e
		}
		if e = ctrl.EnableServicePathVerifier(policy); e != nil {
			return e
		}
	}
	var pathActor *controllerPathActor
	var rootEvidence *rootPathEvidence
	var stationBindings map[wmproto.NodeID][6]byte
	if *remoteParentProof && !*autoParent {
		return errors.New("remote parent proof requires -auto-parent-experimental")
	}
	if *degradedExplore && !*autoParent {
		return errors.New("degraded parent exploration requires -auto-parent-experimental")
	}
	if *autoParent {
		if !*protocolV3 || (*parentStationsFile == "") == (*parentAdminStationsFile == "") {
			return errors.New("experimental automatic parent trials require v3 and exactly one station binding source")
		}
		var bindings map[wmproto.NodeID][6]byte
		if *parentStationsFile != "" {
			bindings, err = loadRootStationBindings(*parentStationsFile)
		} else {
			bindings, err = loadAdminRootStationBindings(*parentAdminStationsFile, network, self, ctrl)
		}
		if err != nil {
			return err
		}
		stationBindings = bindings
		ctrl.EnablePathDirectivesExperimental()
		var stopRootEvidence func()
		rootEvidence, stopRootEvidence = startRootPathEvidence(self, bindings)
		defer stopRootEvidence()
		pathActor = newControllerPathActor(self, ctrl, rootEvidence.proof,
			coord.SwitchSchedulePolicy{MaxAge: 10 * time.Second, HoldDown: 30 * time.Second,
				TrialTimeout: 15 * time.Second, ExploreDegraded: *degradedExplore})
		if pathActor == nil {
			return errors.New("experimental automatic parent actor unavailable")
		}
	}
	if *staleTTL > 0 {
		ctrl.SetStaleTTL(time.Duration(*staleTTL) * time.Second)
	}
	rawOpts := transport.RawOptions{BusyPollUS: busyPollUS(), IfIndex: controlIndex}
	raw, rawWarnings, err := transport.ListenRawOpts(transport.EtherType, rawOpts)
	if err != nil {
		return err
	}
	defer raw.Close()
	for _, w := range rawWarnings {
		fmt.Fprintln(os.Stderr, "controller transport:", w)
	}
	var multicast multicastInterfaces
	ifindexes := multicast.refresh(raw)
	pktFd, joined, err := openPacketObserver(controlIndex)
	if err != nil {
		return err
	}
	defer syscall.Close(pktFd)
	feat := raw.Features()
	fmt.Printf("wmeshd controller started ether=0x%04x multicast-joins=%d observer-joins=%d agents=%d rx_timestamp=%v wmm_vo=%v busy_poll=%dµs\n",
		transport.EtherType, len(ifindexes), joined, agentCount(ctrl),
		feat.RxTimestamp, feat.Priority, feat.BusyPollUS)

	var book addrBook
	var frame [maxFrame]byte
	var rawBuf [wmproto.MaxDatagram]byte
	var ackBuf [wmproto.MaxDatagram]byte
	var agentIDs [controller.MaxAgents]wmproto.NodeID
	started := time.Now()
	met := &ctrlMetrics{StartedAt: started}
	exchangeStartNs := map[wmproto.NodeID]int64{} // Announce recv ns → for full round-trip
	nodeRTTs := map[wmproto.NodeID]*nodeRTTBuf{}
	var stateAt time.Time   // last time the state file was written
	var stateChanges uint64 // ctrl.Changes() at that write
	var logChanges uint64   // ctrl.Changes() when membership was last logged
	wasStale := map[wmproto.NodeID]bool{}
	oldTelemetry := map[wmproto.NodeID]bool{}
	nodeBuf := make([]controller.Node, controller.MaxAgents)
	pathApplied := make(map[wmproto.NodeID]coord.AppliedParent)
	var pathTickAt time.Time
	var pathReportArrived bool

	// reach is where a boot was when it proved itself; it is the place to
	// query until that boot's first Report puts an address on file.
	var reach addrBook
	target := func(id wmproto.NodeID) (transport.Addr, bool) {
		if addr, ok := book.lookup(id); ok {
			return addr, true
		}
		return reach.lookup(id)
	}
	if *remoteParentProof {
		if err := enableChallengedParentProof(pathActor, ctrl,
			func(parent wmproto.NodeID, packet []byte) error {
				addr, ok := target(parent)
				if !ok {
					return errors.New("remote parent proof: parent address unavailable")
				}
				if err := raw.SendTo(addr, packet); err != nil {
					return err
				}
				met.TxFrames++
				met.TxBytes += uint64(len(packet))
				met.QueriesSent++
				met.ExchangesStarted++
				met.LastTxAt = time.Now()
				return nil
			}, stationBindings); err != nil {
			return err
		}
	}
	// The newest Query sent to each agent, kept so that a bounded replay can
	// reach an alternate source. sentAt is the original userspace TX time for
	// the matched Report's RTT.
	lastQ := map[wmproto.NodeID]*sentQuery{}
	// rttUS tracks the most recent control-plane RTT per agent (microseconds).
	// RTT = rx_time(Report) - tx_time(Query), where rx_time is the kernel
	// SO_TIMESTAMPNS software timestamp (or time.Now() fallback) and tx_time
	// is a time.Now() taken immediately before sendto. Both are
	// CLOCK_REALTIME; at the sub-second control cadence, NTP drift is
	// negligible. An NTP step can produce a negative or absurdly large value,
	// so samples outside (0, 10s) are discarded.
	rttUS := map[wmproto.NodeID]int64{}
	query := func(id wmproto.NodeID, to transport.Addr, now time.Time) {
		q := lastQ[id]
		if q == nil {
			q = &sentQuery{}
			lastQ[id] = q
		}
		n, err := ctrl.BuildPinned(id, q.buf[:], now)
		if err != nil {
			q.n = 0
			return
		}
		q.n, q.to, q.altCount = n, to, 0
		q.sentAt = time.Now() // userspace TX timestamp, taken as close to sendto as possible
		_ = raw.SendTo(to, q.buf[:n])
		met.TxFrames++
		met.TxBytes += uint64(n)
		met.QueriesSent++
		met.ExchangesStarted++
		met.LastTxAt = q.sentAt
	}

	loop := transport.NewLoop(ctrlTick)
	loop.Add(pktFd, func() {
		for {
			n, trunc, e := recvPacket(pktFd, frame[:])
			if e != 0 {
				return
			}
			if trunc {
				continue
			}
			if msg, err := ieee1905.ParseEthernet(frame[:n]); err == nil && !msg.Fragmented && validTopology(msg) {
				_ = msg // controller currently only needs agent reports; observer runs for parity
			}
		}
	})
	loop.Add(raw.Fd(), func() {
		for {
			n, from, rxTime, trunc, e := raw.Recv(rawBuf[:])
			if e != 0 {
				return
			}
			met.RxFrames++
			met.RxBytes += uint64(n)
			if trunc {
				met.Truncated++
				continue
			}
			// Per-type recv counter (peek the wire type byte before decode).
			if n >= 6 {
				switch wmproto.MessageType(rawBuf[5]) {
				case wmproto.Announce:
					met.AnnouncesRecv++
				case wmproto.Report:
					met.ReportsRecv++
				}
			}
			now := time.Now()
			met.LastRxAt = now
			nowNs := now.UnixNano()
			qBefore := met.QueriesSent // snapshot to detect announce→query
			sender, verdict, ack, herr := ctrl.HandleInbound(rawBuf[:n], ackBuf[:], now)
			switch verdict {
			case wmproto.VerdictFresh, wmproto.VerdictNudge:
				if ack != nil {
					if *servicePathPolicy != "" {
						if proof, expiry, ok := ctrl.VerifiedServicePath(now); ok && !expiry.Equal(lastServiceExpiry) {
							lastServiceExpiry = expiry
							fmt.Printf("service_path_peer_proof observed=%s peer=%x plan=%x source=%s endpoint=%s interface=%s ifindex=%d mac=%x generation=%d age_ms=%d expires=%s\n", now.UTC().Format(time.RFC3339Nano), sender, proof.Plan, proof.Source, proof.Endpoint, proof.Interface, proof.IfIndex, proof.MAC, proof.Generation, proof.AgeMS, expiry.UTC().Format(time.RFC3339Nano))
						}
					}
					pathReportArrived = true
					book.note(sender, from)
					// RTT: a Report (verdict Fresh with an ack) answers the
					// Query whose Exchange it echoes. Match by Exchange bytes
					// [40:56] in the inbound datagram vs the sent Query.
					// Only the first match per Query is recorded; retransmits
					// under VerdictRepeat do not reset sentAt, so this is an
					// upper bound from the original send.
					if q := lastQ[sender]; q != nil && q.n >= 56 && n >= 56 && !q.sentAt.IsZero() {
						if string(rawBuf[40:56]) == string(q.buf[40:56]) {
							rtt := rxTime.Sub(q.sentAt)
							if rtt > 0 && rtt < 10*time.Second {
								rttUS[sender] = rtt.Microseconds()
								// Push into the per-node ring buffer.
								nr := nodeRTTs[sender]
								if nr == nil {
									nr = &nodeRTTBuf{}
									nodeRTTs[sender] = nr
								}
								nr.add(uint64(rtt.Nanoseconds()))
							}
							q.sentAt = time.Time{} // consume: a later retransmit must not overwrite
						}
					}
					break
				}
				// Announce received — record for round-trip tracking.
				exchangeStartNs[sender] = nowNs
				addr, known := target(sender)
				switch elsewhere := !known || addr != from; {
				case elsewhere && (verdict == wmproto.VerdictNudge || ctrl.Unanswered(sender)):
					query(sender, from, now)
				case verdict == wmproto.VerdictNudge:
					query(sender, addr, now)
				case known && ctrl.NeedsQuery(sender, now):
					query(sender, addr, now)
				}
			case wmproto.VerdictRepeat:
				// A verified copy of the newest Announce can arrive on another
				// interface. Keep the legacy replay/error total and expose this
				// verdict separately so operators can account for those copies.
				met.RepeatedAnnounces++
				if q := lastQ[sender]; q != nil && ctrl.Unanswered(sender) && q.allowRepeat(from) {
					_ = raw.SendTo(from, q.buf[:q.n])
					met.TxFrames++
					met.TxBytes += uint64(q.n)
					met.QueriesSent++ // retransmit
					met.LastTxAt = time.Now()
				}
			case wmproto.VerdictPinned:
				exchangeStartNs[sender] = nowNs
				reach.note(sender, from)
				query(sender, from, now)
			}
			// Announce→Query latency: if a query was sent during this iteration.
			if met.QueriesSent > qBefore {
				met.recordAnnToQuery(time.Now().UnixNano() - nowNs)
			}
			if herr != nil {
				if herr == wmproto.ErrAuth {
					met.AuthFailures++
				} else {
					met.DecodeErrors++
				}
				continue
			}
			if ack != nil {
				_ = raw.SendTo(from, ack)
				ackT := time.Now()
				met.TxFrames++
				met.TxBytes += uint64(len(ack))
				met.LastTxAt = ackT
				// Classify outbound by its type byte.
				if len(ack) >= 6 && ack[5] == byte(wmproto.Ack) {
					met.AcksSent++
					// Full round-trip: Announce recv → Ack send.
					completeControllerExchange(met, exchangeStartNs, sender, ackT)
				} else if len(ack) >= 6 && ack[5] == byte(wmproto.Query) {
					met.QueriesSent++ // probe query
				}
			}
		}
	})
	// Open event listeners for nl80211 multicast and hostapd events.
	kmet := &kstackMetrics{}
	hubState := &eventHubState{}
	stopClientRoaming, err := startClientRoaming(kmet, hubState)
	if err != nil {
		return err
	}
	defer stopClientRoaming()

	// HealRelocate is an advisory weak-link signal. It has no destination BSS,
	// station security, or comparable target score. The separate parent-trial
	// actor is the only runtime path that can issue a backhaul parent change;
	// its exact-BSSID and independent readback gates must not be bypassed by a
	// targetless BTM request.

	hub, hubErr := openEventHub()
	if hubErr != nil {
		fmt.Fprintf(os.Stderr, "events: %v (continuing without)\n", hubErr)
	}
	if hub != nil {
		defer hub.close()
		hubState.NL80211Open = hub.nl != nil
		if hub.nl != nil {
			hubState.NL80211Groups = []string{"mlme", "scan", "regulatory"}
		}
		hubState.HostapdInterfaces = append([]string(nil), hub.ifaceNames...)

		hub.onStaConnect = func(ev hostapd.StaEvent) {
			kmet.StaConnects.Add(1)
			fmt.Fprintf(os.Stderr, "sta-connect: %x iface=%s\n", ev.MAC, ev.Iface)
		}
		hub.onStaDisconnect = func(ev hostapd.StaEvent) {
			kmet.StaDisconnects.Add(1)
			fmt.Fprintf(os.Stderr, "sta-disconnect: %x iface=%s\n", ev.MAC, ev.Iface)
		}
		hub.onBTMResponse = kmet.observeBTM
		hub.onCSAFinished = func(ev hostapd.CSAEvent) {
			kmet.CSAEvents.Add(1)
			fmt.Fprintf(os.Stderr, "csa-finished: freq=%d chan=%d iface=%s\n", ev.Freq, ev.Channel, ev.Iface)
		}
		hub.onDFS = func(ev hostapd.DFSEvent) {
			kmet.DFSEvents.Add(1)
			fmt.Fprintf(os.Stderr, "dfs: freq=%d iface=%s\n", ev.Freq, ev.Iface)
		}
		hub.onNL80211Event = func(ev nl80211.Event) {
			kmet.NL80211Events.Add(1)
			switch ev.Cmd {
			case nl80211.CmdNewStation, nl80211.CmdDelStation:
				fmt.Fprintf(os.Stderr, "nl80211: cmd=%d ifindex=%d mac=%x\n", ev.Cmd, ev.Ifindex, ev.MAC)
			}
		}
		hub.addToLoop(loop)
	}

	// Inject vendor IE into AP beacons.
	var netID [8]byte
	copy(netID[:], network[:8])
	vendorIEPaths := make(map[string]bool)
	for _, path := range injectVendorIEPaths(hostapdSocketPaths(), vendorie.RoleController, netID, vendorie.Capabilities{}) {
		vendorIEPaths[path] = true
	}
	if n := len(vendorIEPaths); n > 0 {
		kmet.VendorIEInjected.Store(int64(n))
		hubState.VendorIECount = n
		hubState.VendorIERole = "controller"
		fmt.Fprintf(os.Stderr, "vendor-ie: injected on %d interfaces\n", n)
	}

	lastHostapdRefresh := time.Now()
	tick := func(now time.Time) {
		airtime.reconcile(now)
		if hub != nil && now.Sub(lastHostapdRefresh) >= hostapdRefreshInterval {
			lastHostapdRefresh = now
			changed := hub.refreshHostapd(loop)
			for _, path := range changed.retired {
				delete(vendorIEPaths, path)
			}
			var unmarked []string
			for _, path := range hub.ifacePath {
				if !vendorIEPaths[path] {
					unmarked = append(unmarked, path)
				}
			}
			for _, path := range injectVendorIEPaths(unmarked, vendorie.RoleController, netID, vendorie.Capabilities{}) {
				vendorIEPaths[path] = true
				kmet.VendorIEInjected.Add(1)
			}
			hubState.VendorIECount = len(vendorIEPaths)
			hubState.HostapdInterfaces = append([]string(nil), hub.ifaceNames...)
		}
		multicast.refresh(raw)
		ctrl.Maintain(now)
		// Log each node joining, going stale or coming back, once.
		if ctrl.Changes() != logChanges {
			logChanges = ctrl.Changes()
			for _, nd := range nodeBuf[:ctrl.Nodes(nodeBuf)] {
				was, known := wasStale[nd.ID]
				switch {
				case !known && !nd.Stale:
					fmt.Printf("controller: node %x joined\n", nd.ID)
				case nd.Stale && !was:
					fmt.Printf("controller: node %x stale after %ds of silence\n", nd.ID, int(now.Sub(nd.LastSeen).Seconds()))
				case known && was && !nd.Stale:
					fmt.Printf("controller: node %x back\n", nd.ID)
				}
				if nd.TelemetryStale != oldTelemetry[nd.ID] {
					oldTelemetry[nd.ID] = nd.TelemetryStale
					if nd.TelemetryStale {
						fmt.Printf("controller: node %x alive but no report accepted for %ds\n", nd.ID, int(now.Sub(nd.LastReport).Seconds()))
					}
				}
				wasStale[nd.ID] = nd.Stale
			}
		}
		if pathActor != nil && (now.Sub(pathTickAt) >= tickInterval || (pathReportArrived && now.Sub(pathTickAt) >= ctrlTick)) {
			pathTickAt, pathReportArrived = now, false
			n := ctrl.Nodes(nodeBuf)
			local := rootEvidence.snapshot()
			pathApplied = observedAppliedParents(self, local, nodeBuf[:n], pathApplied,
				now, pathActor.policy.MaxAge)
			before := pathActor.pending
			beforeChallenge := pathActor.remoteChallenge
			var previous controller.PathTrial
			if before != nil {
				previous, _ = ctrl.PendingPathTrial(before.Node)
			}
			status := pathActor.Tick(local, nodeBuf[:n], pathApplied, now)
			if ch := pathActor.remoteChallenge; before != nil && ch != nil && beforeChallenge != ch && ch.issuedAt.Sub(ch.outcomeAt) > remoteProofWindow {
				fmt.Fprintf(os.Stderr, "parent-trial: rechecking id=%d node=%x parent=%x after_ms=%d\n", before.Directive.ID, ch.child, ch.parent, ch.issuedAt.Sub(ch.outcomeAt).Milliseconds())
			}
			if before == nil && pathActor.pending != nil {
				// A new challenge obtains a second authenticated report while
				// the independently observed scan and readiness are still fresh.
				id := pathActor.pending.Node
				if addr, ok := target(id); ok && !ctrl.Unanswered(id) {
					query(id, addr, now)
				}
				fmt.Fprintf(os.Stderr, "parent-trial: queued id=%d node=%x target=%x\n",
					pathActor.pending.Directive.ID, pathActor.pending.Node,
					pathActor.pending.Directive.TargetNode)
				if d := pathActor.pending; d.Admission != "" {
					fmt.Fprintf(os.Stderr, "parent-trial: admission id=%d reason=%s current_rssi_dbm=%d current_noise_dbm=%d retry_permil=%d service_samples=%d min_connect_ms=%d budget_ms=%d oldest_ms=%d\n", d.Directive.ID, d.Admission, d.CurrentLink.RSSI, d.CurrentLink.NoiseDBm, d.CurrentLink.RetryPermil, d.SlowService.Samples, d.SlowService.MinConnectMS, d.SlowService.BudgetMS, d.SlowService.OldestAgeMS)
				}
			} else if before != nil && pathActor.pending == nil && status == coord.ScheduleReady {
				fmt.Fprintf(os.Stderr, "parent-trial: reconciled id=%d node=%x outcome=%d bssid=%x\n",
					before.Directive.ID, before.Node, previous.Outcome.Status, previous.Outcome.ObservedBSSID)
			}
		}
		nIDs := ctrl.Agents(agentIDs[:])
		for i := 0; i < nIDs; i++ {
			id := agentIDs[i]
			// Look the address up first: issuing a challenge that is never
			// sent would only age the ones the agent can still answer.
			if addr, ok := target(id); ok && ctrl.NeedsQuery(id, now) {
				query(id, addr, now)
			}
		}
		// Publish the view every tickInterval, and at once when a node joined,
		// restarted, went stale or came back.
		if (*statePath != "" || *statusPath != "") && (ctrl.Changes() != stateChanges || now.Sub(stateAt) >= tickInterval) {
			stateAt, stateChanges = now, ctrl.Changes()
			if *statePath != "" {
				writeState(ctrl, *statePath, now)
			}
			if *statusPath != "" {
				n := ctrl.Nodes(nodeBuf)
				writeStatusFile(*statusPath, controllerStatusJSON(self, network, nodeBuf[:n], agentCount(ctrl), rttUS, feat, now, started, met, nodeRTTs, kmet, hubState))
			}
		}
	}
	return loop.Run(time.Now, parseDeadline(*seconds), tick)
}

func resolveID(idHex string) (wmproto.NodeID, error) {
	if idHex != "" {
		var id wmproto.NodeID
		if err := parseHexInto(id[:], idHex, "-id"); err != nil {
			return id, err
		}
		return id, nil
	}
	return deriveNodeID()
}

func loadAgents(ctrl *controller.Controller, path string) error {
	data, err := readPrivateFile(path, 128*1024)
	if err != nil {
		return fmt.Errorf("read agents file: %w", err)
	}
	defer clear(data)
	seenKeys := make(map[string]bool)
	for ln, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) != 3 {
			return fmt.Errorf("agents file line %d: want 'nodeid keyid key'", ln+1)
		}
		var id wmproto.NodeID
		if err := parseHexInto(id[:], fields[0], "agent id"); err != nil {
			return err
		}
		keyID, err := strconv.ParseUint(fields[1], 10, 16)
		if err != nil {
			return fmt.Errorf("agents file line %d: bad keyid", ln+1)
		}
		key := make([]byte, wmproto.KeySize)
		if err := parseHexInto(key, fields[2], "agent key"); err != nil {
			return err
		}
		if seenKeys[string(key)] {
			return fmt.Errorf("agents file line %d: control key is reused", ln+1)
		}
		seenKeys[string(key)] = true
		if err := ctrl.AddAgent(id, uint16(keyID), key); err != nil {
			return fmt.Errorf("agents file line %d: %w", ln+1, err)
		}
	}
	return nil
}

func agentCount(ctrl *controller.Controller) int {
	var ids [controller.MaxAgents]wmproto.NodeID
	return ctrl.Agents(ids[:])
}

func writeState(ctrl *controller.Controller, path string, now time.Time) {
	var nodes [controller.MaxAgents]controller.Node
	n := ctrl.Nodes(nodes[:])
	var b strings.Builder
	fmt.Fprintf(&b, "wmeshd controller graph at %s nodes=%d\n", now.UTC().Format(time.RFC3339), n)
	for i := 0; i < n; i++ {
		nd := nodes[i]
		fmt.Fprintf(&b, "node %x boot=%x seq=%d radios=%d links=%d stale=%t age=%ds reports=%d report_age=%ds telemetry_stale=%t\n",
			nd.ID, nd.Boot, nd.Sequence, nd.NumRadios, nd.NumLinks, nd.Stale, int(now.Sub(nd.LastSeen).Seconds()), nd.Reports, int(now.Sub(nd.LastReport).Seconds()), nd.TelemetryStale)
		for j := 0; j < nd.NumRadios; j++ {
			r := nd.Radios[j]
			fmt.Fprintf(&b, "  radio idx=%d band=%d ch=%d width=%d util=%d backhaul=%t mlo=%t\n",
				r.Index, r.Band, r.Channel, r.Width, r.Utilization,
				r.Flags&wmproto.RadioBackhaul != 0, r.Flags&wmproto.RadioMLO != 0)
		}
		for j := 0; j < nd.NumLinks; j++ {
			l := nd.Links[j]
			fmt.Fprintf(&b, "  link peer=%x radio=%d rssi=%d age_ms=%d conf=%d flags=0x%02x\n",
				l.Peer, l.LocalRadio, l.RSSI, l.AgeMs, l.Confidence, l.Flags)
		}
		if nd.HasPosition {
			pr := nd.Position
			if pr.Valid() {
				fmt.Fprintf(&b, "  pos fix=true lat=%.6f lon=%.6f alt=%dm\n",
					pr.LatDeg(), pr.LonDeg(), int(pr.AltMeters()))
			} else {
				fmt.Fprintf(&b, "  pos fix=false (GPS present, no lock)\n")
			}
		} else {
			fmt.Fprintf(&b, "  pos none (GPS disabled)\n")
		}
	}
	// Inter-node great-circle distances, for nodes with a valid fix. This is the
	// distance-aware input the coordination layer will use (RSSI-vs-path-loss
	// sanity, nearest-backhaul ranking, moved-node detection); for now it is
	// surfaced in the state so a two-node deployment can be checked against the
	// real on-the-ground distance.
	type nodeFix struct {
		id  wmproto.NodeID
		fix gnss.Fix
	}
	var fixes []nodeFix
	for i := 0; i < n; i++ {
		nd := nodes[i]
		if nd.HasPosition && nd.Position.Valid() {
			fixes = append(fixes, nodeFix{nd.ID, gnss.Fix{
				Lat: nd.Position.LatDeg(), Lon: nd.Position.LonDeg(), Valid: true,
			}})
		}
	}
	for i := 0; i < len(fixes); i++ {
		for j := i + 1; j < len(fixes); j++ {
			d := gnss.Distance(fixes[i].fix, fixes[j].fix)
			fmt.Fprintf(&b, "dist %x<->%x = %.1fm\n", fixes[i].id, fixes[j].id, d)
		}
	}
	// Run the coordination + self-heal engine on the live graph and record its
	// plan: interference-reducing channel moves (backhaul radios left alone)
	// plus per-node heal actions (silent node, missing/weak backhaul).
	plan := planFor(nodes[:n])
	fmt.Fprintf(&b, "coordination: %d channel directives, %d heals\n", len(plan.Channels), len(plan.Heals))
	for _, d := range plan.Channels {
		fmt.Fprintf(&b, "  chan node=%x radio=%d band=%d %d->%d\n", d.Node, d.Index, d.Band, d.From, d.To)
	}
	for _, h := range plan.Heals {
		fmt.Fprintf(&b, "  heal node=%x kind=%s reason=%q\n", h.Node, h.Kind, h.Reason)
	}

	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, []byte(b.String()), 0o644); err != nil {
		return
	}
	_ = os.Rename(tmp, path)
}

// completeControllerExchange only counts an Ack while its started exchange
// is still pending. Repeated Reports can generate repeated Acks.
func completeControllerExchange(met *ctrlMetrics, starts map[wmproto.NodeID]int64, sender wmproto.NodeID, ackAt time.Time) bool {
	startNs, ok := starts[sender]
	if !ok {
		return false
	}
	met.ExchangesComplete++
	met.recordFullRTT(ackAt.UnixNano() - startNs)
	delete(starts, sender)
	return true
}

// completeReportExchange counts a matching Ack once. Duplicate Ack frames
// may still arrive on multiple observed interfaces, but they are not new
// completed exchanges or new RTT samples.
func completeReportExchange(met *ctrlMetrics, sentAt *time.Time, exchange [16]byte, ack []byte, receivedAt time.Time) (int64, bool) {
	if len(ack) < 56 || ack[5] != byte(wmproto.Ack) || sentAt.IsZero() || string(ack[40:56]) != string(exchange[:]) {
		return 0, false
	}
	rtt := receivedAt.Sub(*sentAt)
	met.ExchangesComplete++
	*sentAt = time.Time{}
	if rtt > 0 {
		return rtt.Microseconds(), true
	}
	return 0, true
}

// --- agent role ---

func runAgent(args []string) error {
	fs := flag.NewFlagSet("agent", flag.ContinueOnError)
	controlInterface := controlInterfaceFlag(fs)
	manageAPs := fs.Bool("manage-aps", true, "discover AP sockets, update mesh beacon elements, and run configured client steering")
	netHex := fs.String("net", "", "network id, 16 hex chars (8 bytes)")
	idHex := fs.String("id", "", "this agent's node id, 32 hex chars; derived from a MAC if empty")
	ctrlHex := fs.String("controller-id", "", "controller node id, 32 hex chars (16 bytes)")
	keyFile := fs.String("key-file", "", "file holding this agent's 32-byte key (hex or raw); or set WMESH_KEY")
	keyID := fs.Int("key-id", 1, "key id matching the controller's keystore entry")
	servicePathPlan := fs.String("service-path-proof", "", "report fresh wired-service post-move TCP proofs for this 32-hex plan (requires v3)")
	protocolV3 := fs.Bool("protocol-v3-experimental", false, "opt in to authenticated v3 capability exchange (no path directives)")
	parentTrial := fs.Bool("parent-trial-experimental", false, "allow authenticated v3 parent trials within an explicit hardware qualification envelope")
	parentDiscovered := fs.Bool("parent-trial-discovered-target-experimental", false, "advertise one fresh compatible scan candidate for controller-verified parent trials")
	parentTargetNode := fs.String("parent-trial-target-node", "", "independently verified target node ID for parent trials")
	parentTargetBSSID := fs.String("parent-trial-target-bssid", "", "independently verified exact target AP BSSID")
	parentRootIP := fs.String("parent-trial-root-ip", "", "reachable root probe IP on the backhaul path")
	parentDiscoverSource := fs.Bool("parent-trial-discover-source", false, "resolve the source from the owned station route to the configured IPv4 root")
	parentSourceIP := fs.String("parent-trial-source-ip", "", "retained backhaul source IP for root probe")
	parentOwnerMarker := fs.String("parent-trial-owner-marker", "", "optional short-lived root-owned proof for adopted STA profile")
	parentMeasure := fs.Bool("parent-trial-measure-experimental", false, "require measured source-bound service improvement before committing a parent trial")
	parentMeasureIP := fs.String("parent-trial-measure-ip", "", "explicit LAN measurement endpoint IP")
	parentMeasurePort := fs.Int("parent-trial-measure-port", 0, "explicit LAN measurement endpoint TCP port")
	parentMeasurePath := fs.String("parent-trial-measure-path", "", "immutable HTTP range resource on measurement endpoint")
	parentServiceBudget := fs.Int("parent-trial-service-budget-ms", 0, "explore measured parent alternatives after repeated TCP connects over this budget (1–998 ms; 0 disables)")
	parentMeasureBytes := fs.Uint("parent-trial-measure-bytes", 0, "response bytes for each baseline and candidate measurement (1–64 MiB)")
	statusPath := fs.String("status", "", "optional file to write the machine-readable status (JSON) for a management agent")
	seconds := fs.Int("duration", 0, "stop after this many seconds (0 runs until terminated)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	controlIndex, err := controlIfindex(*controlInterface)
	if err != nil {
		return err
	}
	airtime, err := newTDMAManagerFromEnv()
	if err != nil {
		return err
	}
	defer airtime.close()
	if !*parentMeasure && (*parentMeasureIP != "" || *parentMeasurePort != 0 ||
		*parentMeasurePath != "" || *parentMeasureBytes != 0 || *parentServiceBudget != 0) {
		return errors.New("parent trial measurement endpoint requires -parent-trial-measure-experimental")
	}
	if *parentDiscoverSource && (!*parentTrial || *parentSourceIP != "") {
		return errors.New("parent source discovery requires a parent trial and no fixed source IP")
	}
	if *parentDiscovered && (!*parentTrial || *parentTargetNode != "" || *parentTargetBSSID != "") {
		return errors.New("discovered parent targets require a guarded trial and no fixed target flags")
	}
	if *parentMeasure && (!*parentTrial || *parentMeasurePort < 1 || *parentMeasurePort > 65535 ||
		*parentMeasureBytes > uint(backhaul.MaxParentSampleBytes)) {
		return errors.New("parent trial measurement requires guarded trial, valid TCP port and bounded byte count")
	}
	if os.Geteuid() != 0 {
		return errors.New("need root or CAP_NET_RAW for the packet observer")
	}
	var network wmproto.NetworkID
	if err := parseHexInto(network[:], *netHex, "-net"); err != nil {
		return err
	}
	self, err := resolveID(*idHex)
	if err != nil {
		return err
	}
	var ctrlID wmproto.NodeID
	if err := parseHexInto(ctrlID[:], *ctrlHex, "-controller-id"); err != nil {
		return err
	}
	key, err := loadKey(*keyFile)
	if err != nil {
		return err
	}
	// Build the backhaul manager from the network key before the key is wiped
	// below; it derives the SAE password once and keeps no key material after.
	bhMgr, err := newBackhaulManagerFromEnv()
	if err != nil {
		return err
	}
	uplinkMgr, err := newUplinkManagerFromEnv(bhMgr)
	if err != nil {
		return err
	}
	routeMgr, err := newBackhaulRouteManagerFromEnv(bhMgr)
	if err != nil {
		return err
	}
	defer routeMgr.Close()
	routeService, err := backhaulRouteServiceFromEnv(routeMgr)
	if err != nil {
		return err
	}
	var recorder *serviceProofRecorder
	var proofSnapshot func(time.Time) pathtelemetry.ServicePath
	if *servicePathPlan != "" {
		if !*protocolV3 || routeService == nil || !routeService.WiredPrimary {
			return errors.New("service-path proof requires authenticated v3 and wired-primary service routing")
		}
		plan, e := servicePlan(*servicePathPlan)
		if e != nil {
			return e
		}
		recorder, e = newServiceProofRecorder(plan)
		if e != nil {
			return e
		}
		defer recorder.close()
		routeMgr.SetPostMoveProof(recorder.begin)
		proofSnapshot = recorder.snapshot
	}
	if routeService != nil {
		if *parentTrial || uplinkMgr != nil {
			return errors.New("service route is incompatible with parent trials and bridged uplink failover")
		}
		owner, err := routeMgr.InspectOwner()
		if err != nil || owner == "" {
			return fmt.Errorf("service route needs an exclusively owned existing dedicated address and route: %w", errors.Join(errors.New("startup ownership failed"), err))
		}
		serviceCtx, cancel := context.WithCancel(context.Background())
		serviceDone := make(chan struct{})
		go func() {
			defer close(serviceDone)
			if recorder != nil {
				defer recorder.clear()
			}
			if err := routeMgr.RunService(serviceCtx, *routeService, os.Stderr); err != nil && serviceCtx.Err() == nil {
				fmt.Fprintln(os.Stderr, "agent backhaul service route stopped:", err)
			}
		}()
		defer func() {
			cancel()
			select {
			case <-serviceDone:
			case <-time.After(30 * time.Second):
				fmt.Fprintln(os.Stderr, "agent backhaul service route: bounded shutdown exceeded")
			}
		}()
	}
	if uplinkMgr != nil {
		defer func() {
			if err := uplinkMgr.Restore(); err != nil {
				fmt.Fprintln(os.Stderr, "agent uplink restore:", err)
			}
		}()
	}
	gpsSrc := newGPSPositionSource()
	neigh := &observedNeighbors{}
	// Radio telemetry is best-effort: on a device the prober reads real radios
	// over nl80211/sysfs, but a host without wifi or without permission simply
	// reports zero radios rather than failing the agent.
	radioSrc := radio.NewSource(radio.Capabilities{})
	prober, perr := radio.NewLinuxProber("/")
	if perr != nil {
		fmt.Fprintln(os.Stderr, "agent: radio telemetry unavailable:", perr)
		prober = nil
	} else {
		defer prober.Close()
		if caps, e := prober.Probe(); e == nil {
			applyBackhaul(&caps)
			bhMgr.markRadio(&caps)
			radioSrc.Set(caps)
		} else {
			fmt.Fprintln(os.Stderr, "agent: radio probe:", e)
		}
	}
	var health linkHealthTracker
	if os.Getenv("WMESH_PREDICT_V2_SHADOW") == "1" {
		health.shadowTrace = os.Stderr
	}
	var actions *backhaul.ParentActionJournal
	evidenceEnabled := os.Getenv("WMESH_PREDICT_V2_EVIDENCE") == "1"
	if evidenceEnabled || os.Getenv("WMESH_PARENT_ACTION_JOURNAL") == "1" {
		boot, err := os.ReadFile("/proc/sys/kernel/random/boot_id")
		if err != nil || strings.TrimSpace(string(boot)) == "" {
			return errors.New("agent shadow evidence: kernel boot ID unavailable")
		}
		health.kernelBoot = strings.TrimSpace(string(boot))
		actions = backhaul.NewParentActionJournal(health.kernelBoot, journalUptime)
		stopJournal := publishParentActions(actions, os.Stderr)
		defer stopJournal()
	}
	if evidenceEnabled {
		health.parentActions = actions
		health.evidenceTrace = os.Stderr
		health.evidenceBinding = shadowEvidenceBinding{source: os.Getenv("WMESH_PREDICT_V2_SOURCE"), target: os.Getenv("WMESH_PREDICT_V2_TARGET")}
	}
	if path := os.Getenv("WMESH_PREDICT_WEIGHTS"); path != "" {
		bundle, loadErr := predict.LoadModelBundle(path)
		if loadErr != nil {
			return fmt.Errorf("agent prediction model: %w", loadErr)
		}
		if bundle == nil {
			return fmt.Errorf("agent prediction model: %s does not exist", path)
		}
		// V2 scores are trace-only; no V2 output enters live link flags.
		if bundle.Version == 1 {
			health.model = bundle.V1
		} else {
			health.shadow = bundle
			shadowModel, err := predict.DecodeV2Shadow(bundle)
			if err != nil {
				return fmt.Errorf("agent shadow model: %w", err)
			}
			health.shadowModel = shadowModel
			health.serviceScope = loadServiceScope(path, bundle, shadowModel)
		}
	}
	if envEnabled("WMESH_PREDICT_RULE_STUDENT") {
		if health.serviceScope == nil {
			health.ruleBase = health.shadowModel
		}
		path := os.Getenv("WMESH_PREDICT_RULE_MODEL")
		if path != "" || health.ruleBase == nil {
			bundle, err := ruleStudentBundle(path)
			if err != nil {
				return fmt.Errorf("current-rule shadow model: %w", err)
			}
			if bundle != nil && bundle.ServiceAdvisory {
				return errors.New("current-rule base weights must have RF model purpose")
			}
			health.ruleBase, err = predict.DecodeV2Shadow(bundle)
			if err != nil {
				return fmt.Errorf("current-rule shadow model: %w", err)
			}
		}
		health.learnCurrentRules = true
	}
	neighbors := &combinedNeighbors{measured: &measuredNeighbors{src: radioSrc, peers: bhMgr, health: &health}, observed: neigh}
	var reportRadios agent.RadioSource = radioSrc
	var pathCache *pathTelemetryCache
	var pathSource agent.PathTelemetrySource
	if *protocolV3 {
		pathCache = newRuntimePathTelemetryCache(bhMgr)
		pathSource = pathCache
		reportRadios = relayRadioSource{base: radioSrc, cache: pathCache}
	}
	var targetNode wmproto.NodeID
	if *parentTrial && !*parentDiscovered {
		if err := parseHexInto(targetNode[:], *parentTargetNode, "-parent-trial-target-node"); err != nil {
			return err
		}
	}
	parentRuntimeCfg := parentTrialRuntimeConfig{
		Journal: actions,
		Enabled: *parentTrial, ProtocolV3: *protocolV3,
		DynamicTargets: *parentDiscovered,
		TargetNode:     targetNode, TargetBSSID: parseMAC(*parentTargetBSSID),
		RootIP: *parentRootIP, SourceIP: *parentSourceIP, DiscoverSource: *parentDiscoverSource,
		OwnerMarker: *parentOwnerMarker,
		Measure: parentTrialMeasureConfig{Enabled: *parentMeasure, BudgetMS: *parentServiceBudget,
			Destination: *parentMeasureIP, Port: uint16(*parentMeasurePort),
			Resource: *parentMeasurePath, Bytes: uint32(*parentMeasureBytes)},
	}
	pathTrial, err := newRuntimeParentTrialWorker(parentRuntimeCfg, bhMgr)
	if err != nil {
		return err
	}
	ag, err := agent.New(agent.Config{
		Network:       network,
		Self:          self,
		Controller:    ctrlID,
		KeyID:         uint16(*keyID),
		Key:           key,
		Neighbors:     neighbors,
		Radios:        reportRadios,
		Position:      positionSourceOrNil(gpsSrc),
		ProtocolV3:    *protocolV3,
		PathTelemetry: pathSource, ServiceProof: proofSnapshot,
		PathTrial: pathTrial,
	})
	for i := range key { // wipe the key copy from this frame; the codec holds its own HMAC state
		key[i] = 0
	}
	if err != nil {
		return err
	}
	if pathCache != nil {
		stopPathTelemetry := startPathTelemetryWorker(pathCache)
		defer stopPathTelemetry()
	}
	if pathTrial != nil {
		stopParentReadiness := startParentReadinessWorker(pathTrial, parentRuntimeCfg, bhMgr, pathCache)
		defer stopParentReadiness()
	}

	rawOpts := transport.RawOptions{BusyPollUS: busyPollUS(), IfIndex: controlIndex}
	raw, rawWarnings, err := transport.ListenRawOpts(transport.EtherType, rawOpts)
	if err != nil {
		return err
	}
	defer raw.Close()
	for _, w := range rawWarnings {
		fmt.Fprintln(os.Stderr, "agent transport:", w)
	}
	var multicast multicastInterfaces
	ifindexes := multicast.refresh(raw)
	pktFd, joined, err := openPacketObserver(controlIndex)
	if err != nil {
		return err
	}
	defer syscall.Close(pktFd)
	feat := raw.Features()
	fmt.Printf("wmeshd agent started ether=0x%04x observer-joins=%d boot=%x rx_timestamp=%v wmm_vo=%v busy_poll=%dµs\n",
		transport.EtherType, joined, ag.Boot(), feat.RxTimestamp, feat.Priority, feat.BusyPollUS)

	var frame [maxFrame]byte
	var rawBuf [wmproto.MaxDatagram]byte
	var outBuf [wmproto.MaxDatagram]byte
	var annBuf [wmproto.MaxDatagram]byte
	var ctrlAddr transport.Addr

	// Agent-side RTT: when the agent sends a Report, it records the TX
	// timestamp; when the matching Ack arrives (same Exchange), the RTT is
	// rx_time(Ack) - tx_time(Report). The last measurement is surfaced in the
	// status JSON as rtt_us and the timestamp source as rx_ts_source.
	var agentRTTUS int64       // most recent RTT in microseconds, 0 = no measurement
	var reportSentAt time.Time // time.Now() just before sending the Report
	var reportExchange [16]byte
	rxTsSrc := "user" // "kernel_sw" when SO_TIMESTAMPNS is active
	if feat.RxTimestamp {
		rxTsSrc = "kernel_sw"
	}

	agentMet := &ctrlMetrics{StartedAt: time.Now()}

	var lastAnnounce time.Time
	var lastReadiness pathtelemetry.TrialReadiness
	var announce func(now time.Time)
	loop := transport.NewLoop(ctrlTick)
	if recorder != nil {
		loop.Add(recorder.pipe[0], func() {
			var b [256]byte
			if n, _ := syscall.Read(recorder.pipe[0], b[:]); n > 0 && announce != nil {
				ag.MarkUrgent(wmproto.Urgent)
				announce(time.Now())
			}
		})
	}
	if routeService != nil && routeService.WiredPrimary {
		stop, err := uplink.ListenWiredServiceLoss(loop, routeMgr.Config().MLO, routeService.Endpoint.Addr(), routeMgr.NotifyWiredLoss)
		if err != nil {
			fmt.Fprintln(os.Stderr, "agent service carrier events unavailable, continuing with polling:", err)
		} else {
			defer stop()
		}
	}
	loop.Add(pktFd, func() {
		for {
			n, trunc, e := recvPacket(pktFd, frame[:])
			if e != 0 {
				return
			}
			if trunc {
				continue
			}
			if msg, perr := ieee1905.ParseEthernet(frame[:n]); perr == nil && !msg.Fragmented && validTopology(msg) {
				neigh.note(msg.ALMAC, time.Now())
			}
		}
	})
	loop.Add(raw.Fd(), func() {
		for {
			n, from, rxTime, trunc, e := raw.Recv(rawBuf[:])
			if e != 0 {
				return
			}
			agentMet.RxFrames++
			agentMet.RxBytes += uint64(n)
			if trunc {
				agentMet.Truncated++
				continue
			}
			// Per-type recv counter.
			if n >= 6 {
				switch wmproto.MessageType(rawBuf[5]) {
				case wmproto.Query:
					agentMet.QueriesRecv++
				case wmproto.Ack:
					agentMet.AcksRecv++
				}
			}
			agentMet.LastRxAt = time.Now()
			rxNs := rxTime.UnixNano()
			out, herr := ag.HandleInbound(rawBuf[:n], outBuf[:], time.Now())
			if herr != nil {
				if herr == wmproto.ErrAuth {
					agentMet.AuthFailures++
				} else {
					agentMet.DecodeErrors++
				}
				continue
			}
			ctrlAddr = from
			if out != nil {
				// out[5] == Report (3): record TX time and Exchange for RTT matching.
				if len(out) >= 56 && out[5] == byte(wmproto.Report) {
					reportSentAt = time.Now()
					copy(reportExchange[:], out[40:56])
					agentMet.ReportsSent++
					// Query→Report latency: kernel RX of the query to now.
					agentMet.recordQueryToReport(reportSentAt.UnixNano() - rxNs)
				}
				_ = raw.SendTo(from, out)
				agentMet.TxFrames++
				agentMet.TxBytes += uint64(len(out))
				agentMet.LastTxAt = time.Now()
			}
			// Inbound Ack (type 4): match Exchange to compute RTT.
			if herr == nil {
				if rttUS, matched := completeReportExchange(agentMet, &reportSentAt, reportExchange, rawBuf[:n], rxTime); matched && rttUS > 0 {
					agentRTTUS = rttUS
				}
			}
			if now := time.Now(); ag.AnnounceDue(now) {
				lastAnnounce = now
				announce(now)
			}
		}
	})
	// Open event listeners for nl80211 multicast and hostapd events.
	agentKmet := &kstackMetrics{}
	agentHubState := &eventHubState{}
	var agentHub *eventHub
	if *manageAPs {
		stopClientRoaming, err := startClientRoaming(agentKmet, agentHubState)
		if err != nil {
			return err
		}
		defer stopClientRoaming()
		var hubErr error
		agentHub, hubErr = openEventHub()
		if hubErr != nil {
			fmt.Fprintf(os.Stderr, "events: %v (continuing without)\n", hubErr)
		}
	}
	if agentHub != nil {
		defer agentHub.close()
		agentHubState.NL80211Open = agentHub.nl != nil
		if agentHub.nl != nil {
			agentHubState.NL80211Groups = []string{"mlme", "scan", "regulatory"}
		}
		agentHubState.HostapdInterfaces = append([]string(nil), agentHub.ifaceNames...)
		agentHub.onStaConnect = func(ev hostapd.StaEvent) {
			agentKmet.StaConnects.Add(1)
			fmt.Fprintf(os.Stderr, "sta-connect: %x iface=%s\n", ev.MAC, ev.Iface)
		}
		agentHub.onStaDisconnect = func(ev hostapd.StaEvent) {
			agentKmet.StaDisconnects.Add(1)
			fmt.Fprintf(os.Stderr, "sta-disconnect: %x iface=%s\n", ev.MAC, ev.Iface)
		}
		agentHub.onBTMResponse = agentKmet.observeBTM
		agentHub.onCSAFinished = func(ev hostapd.CSAEvent) {
			agentKmet.CSAEvents.Add(1)
			fmt.Fprintf(os.Stderr, "csa-finished: freq=%d chan=%d iface=%s\n", ev.Freq, ev.Channel, ev.Iface)
		}
		agentHub.onDFS = func(ev hostapd.DFSEvent) {
			agentKmet.DFSEvents.Add(1)
			fmt.Fprintf(os.Stderr, "dfs: freq=%d iface=%s\n", ev.Freq, ev.Iface)
		}
		agentHub.onNL80211Event = func(ev nl80211.Event) {
			agentKmet.NL80211Events.Add(1)
			switch ev.Cmd {
			case nl80211.CmdNewStation, nl80211.CmdDelStation:
				fmt.Fprintf(os.Stderr, "nl80211: cmd=%d ifindex=%d mac=%x\n", ev.Cmd, ev.Ifindex, ev.MAC)
			}
		}
		agentHub.addToLoop(loop)
	}

	// Inject vendor IE into AP beacons.
	var netID [8]byte
	copy(netID[:], network[:8])
	vendorIEPaths := make(map[string]bool)
	if *manageAPs {
		for _, path := range injectVendorIEPaths(hostapdSocketPaths(), vendorie.RoleAgent, netID, vendorie.Capabilities{}) {
			vendorIEPaths[path] = true
		}
	}
	if n := len(vendorIEPaths); n > 0 {
		agentKmet.VendorIEInjected.Store(int64(n))
		agentHubState.VendorIECount = n
		agentHubState.VendorIERole = "agent"
		fmt.Fprintf(os.Stderr, "vendor-ie: injected on %d interfaces\n", n)
	}

	if bhMgr.wanted() {
		fmt.Printf("agent: backhaul formation enabled (radio phy%d if=%s ssid=%q)\n",
			bhMgr.cfg.Phy, bhMgr.cfg.IfName, bhMgr.cfg.SSID)
		bhMgr.reconcile(time.Now())
	}
	lastProbe := time.Now()
	lastGen := bhMgr.generation()
	announce = func(now time.Time) {
		ifindexes = multicast.refresh(raw)
		n, aerr := ag.Announce(annBuf[:], now)
		if aerr != nil {
			return
		}
		sends := 0
		for _, idx := range ifindexes {
			_ = raw.SendTo(transport.Addr{MAC: meshGroup, Ifindex: int32(idx)}, annBuf[:n])
			sends++
		}
		if !ctrlAddr.IsZero() {
			_ = raw.SendTo(ctrlAddr, annBuf[:n])
			sends++
		}
		agentMet.AnnouncesSent += uint64(sends)
		agentMet.TxFrames += uint64(sends)
		agentMet.TxBytes += uint64(sends) * uint64(n)
		agentMet.ExchangesStarted++
		agentMet.LastTxAt = now
	}
	started := time.Now()
	// Coalesce detection: read once at startup; NIC interrupt coalescing
	// parameters do not change at runtime.
	var cachedCoalesce []ifaceCoalesce
	for _, ifc := range usableIfaces() {
		c, cerr := raw.GetCoalesce(ifc.Name)
		if cerr != nil {
			fmt.Fprintf(os.Stderr, "agent: coalesce %s: %v\n", ifc.Name, cerr)
			continue
		}
		cachedCoalesce = append(cachedCoalesce, ifaceCoalesce{Name: ifc.Name, Coalesce: c})
	}
	var statusAt time.Time
	var lastUplinkError time.Time
	reconcileUplink := func(now time.Time, carrierLoss bool) {
		if uplinkMgr == nil || bhMgr.parentTrialInProgress() {
			return
		}
		reconcile := uplinkMgr.Reconcile
		if carrierLoss {
			reconcile = uplinkMgr.CarrierLoss
		}
		selected, changed, err := reconcile(bhMgr.up())
		if err != nil {
			if lastUplinkError.IsZero() || now.Sub(lastUplinkError) >= 10*time.Second {
				lastUplinkError = now
				fmt.Fprintln(os.Stderr, "agent uplink:", err)
			}
		} else if changed {
			fmt.Printf("agent uplink: bridge %s now forwards via %s\n", uplinkMgr.Config().Bridge, selected)
		}
	}
	if uplinkMgr != nil {
		closeEvents, err := uplink.ListenWiredLoss(loop, uplinkMgr.Config().Wired, func() { reconcileUplink(time.Now(), true) })
		if err != nil {
			fmt.Fprintln(os.Stderr, "agent uplink carrier events unavailable, continuing with polling:", err)
		} else {
			defer closeEvents()
		}
	}
	var lastRouteError time.Time
	var statusRadios [wmproto.MaxRadios]wmproto.RadioRecord
	var statusLinks [wmproto.MaxLinks]wmproto.LinkRecord
	lastHostapdRefresh := time.Now()
	tick := func(now time.Time) {
		airtime.reconcile(now)
		if agentHub != nil && now.Sub(lastHostapdRefresh) >= hostapdRefreshInterval {
			lastHostapdRefresh = now
			changed := agentHub.refreshHostapd(loop)
			for _, path := range changed.retired {
				delete(vendorIEPaths, path)
			}
			var unmarked []string
			for _, path := range agentHub.ifacePath {
				if !vendorIEPaths[path] {
					unmarked = append(unmarked, path)
				}
			}
			for _, path := range injectVendorIEPaths(unmarked, vendorie.RoleAgent, netID, vendorie.Capabilities{}) {
				vendorIEPaths[path] = true
				agentKmet.VendorIEInjected.Add(1)
			}
			agentHubState.VendorIECount = len(vendorIEPaths)
			agentHubState.HostapdInterfaces = append([]string(nil), agentHub.ifaceNames...)
		}
		bhMgr.reconcile(now)
		if routeMgr != nil && routeService == nil && !bhMgr.parentTrialInProgress() {
			target := bhMgr.activeIface()
			if target != "" {
				changed, err := routeMgr.Reconcile(target)
				if err != nil {
					if lastRouteError.IsZero() || now.Sub(lastRouteError) >= 10*time.Second {
						lastRouteError = now
						fmt.Fprintln(os.Stderr, "agent backhaul route:", err)
					}
				} else if changed {
					fmt.Printf("agent backhaul route: address and default route now use %s\n", routeMgr.Selected())
				}
			}
		}
		reconcileUplink(now, false)
		// Re-probe on the slow cadence, and at once when the backhaul link
		// changed: the radio's channel and width follow the link.
		gen := bhMgr.generation()
		genChanged := gen != lastGen
		if genChanged {
			ag.MarkUrgent(wmproto.Urgent)
		}
		if prober != nil && (now.Sub(lastProbe) >= radioRefreshInterval || genChanged) {
			lastProbe, lastGen = now, gen
			if caps, e := prober.Probe(); e == nil {
				applyBackhaul(&caps)
				bhMgr.markRadio(&caps)
				radioSrc.Set(caps)
			}
		}
		// Announce on the regular cadence, and once early when a Report has
		// gone unacknowledged: its echo is the proof the lost Report carried.
		if pathTrial != nil {
			ready := pathTrial.Snapshot().Readiness
			if ready.Present && ready != lastReadiness {
				ag.MarkUrgent(wmproto.Urgent)
			}
			lastReadiness = ready
		}
		if now.Sub(lastAnnounce) >= tickInterval-ctrlTick/2 || ag.AnnounceDue(now) {
			lastAnnounce = now
			announce(now)
		}
		if *statusPath != "" && now.Sub(statusAt) >= tickInterval {
			statusAt = now
			bh := bhMgr.statusSnapshot()
			st := agentStatus{
				Self: self, Network: network, Controller: ctrlID, Boot: ag.Boot(),
				ControllerAlive:   ag.ControllerAlive(),
				CurrentRuleShadow: health.currentRuleStatus(now),
				BackhaulWanted:    bh.wanted, BackhaulUp: bh.up,
				BackhaulSSID: bh.ssid, BackhaulIface: bh.iface, BackhaulPath: bh.path,
				MLOConfigured: bh.mloConfigured, MLOLinks: bh.configuredLinks,
				MLOPrimary: bh.primary, MLOActive: bh.activeInterfaces,
				MLOStandbyConfigured: bh.standbyConfigured, MLOStandbyReady: bh.standbyReady,
				MLOStandbyAgeMs: bh.standbyAgeMs,
			}
			if uplinkMgr != nil {
				cfg := uplinkMgr.Config()
				st.UplinkManaged, st.UplinkBridge = true, cfg.Bridge
				st.UplinkWired, st.UplinkMesh = cfg.Wired, cfg.Mesh
				st.UplinkSelected = uplinkMgr.Selected()
			}
			if routeMgr != nil {
				cfg := routeMgr.Config()
				st.RouteManaged, st.RouteAddress, st.RouteGateway = true, cfg.Address, cfg.Gateway
				st.RouteMLO, st.RouteSingle, st.RouteSelected = cfg.MLO, cfg.Single, routeMgr.Selected()
			}
			st.Radios = statusRadios[:radioSrc.Radios(statusRadios[:], now)]
			caps := radioSrc.Snapshot()
			st.RadioIdents = radioIdentsFor("/", st.Radios, caps.Radios)
			st.Links = statusLinks[:neighbors.Links(statusLinks[:], now)]
			st.LinkTelemetry = neighbors.measured.Telemetry()
			// Survey: one entry per radio's operating channel (SurveyInUse).
			var surveys []surveyInfo
			for _, r := range caps.Radios {
				if r.Netdev == "" {
					continue
				}
				idx, serr := nlwifi.IfIndex(r.Netdev)
				if serr != nil {
					continue
				}
				sv, ok, serr := nlwifi.SurveyInUse(idx)
				if serr != nil || !ok || !sv.CompleteForModel() {
					continue
				}
				surveys = append(surveys, surveyInfo{
					FreqMHz: sv.FreqMHz, NoiseDBm: sv.NoiseDBm,
					ActiveMs: sv.ActiveMs, BusyMs: sv.BusyMs,
				})
			}
			st.Surveys = surveys
			st.TransportIfaces = len(ifindexes)
			st.RTTUS = agentRTTUS
			st.RxTsSource = rxTsSrc
			st.TxTsSource = "user"
			st.TransportFeat = feat
			st.Coalesce = cachedCoalesce
			if gpsSrc != nil {
				st.Position, st.HasPosition = gpsSrc.Position(now)
			}
			writeStatusFile(*statusPath, agentStatusJSON(st, now, started, agentMet, agentKmet, agentHubState))
		}
	}
	lastAnnounce = time.Now()
	announce(lastAnnounce) // do not wait a tick to be discovered after a restart
	return loop.Run(time.Now, parseDeadline(*seconds), tick)
}

// --- status role ---

func runStatus(args []string) error {
	fs := flag.NewFlagSet("status", flag.ContinueOnError)
	native := fs.Bool("native-demand", false, "read the fresh native service-congestion advisory from the procd companion")
	statePath := fs.String("state", "", "graph file written by a controller's -state")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *native {
		if *statePath != "" || fs.NArg() != 0 {
			return errors.New("use status -native-demand on its own")
		}
		return readNativeStatus(nativeStatusPath, os.Stdout)
	}
	if *statePath == "" {
		return errors.New("-state path is required")
	}
	data, err := os.ReadFile(*statePath)
	if err != nil {
		return fmt.Errorf("read state: %w", err)
	}
	os.Stdout.Write(data)
	return nil
}
