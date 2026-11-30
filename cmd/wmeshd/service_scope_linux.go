package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"

	"wantasticmesh/internal/nl80211"
	"wantasticmesh/internal/predict"
)

// The manifest describes one operator-measured profile for a frozen service
// head. A matching profile permits an advisory score, never actuation.
type serviceProfile struct {
	InterfaceName string  `json:"interface_name,omitempty"`
	Purpose       string  `json:"purpose"`
	Weights       string  `json:"weights_sha256"`
	Role          string  `json:"interface_role"`
	Peer          string  `json:"peer_mac"`
	Frequency     uint32  `json:"frequency_mhz"`
	Width         uint16  `json:"width_mhz"`
	Presence      *uint16 `json:"feature_presence_mask"`
}

type serviceScope struct {
	profile     serviceProfile
	unavailable string
	peer        [6]byte
	iftype      uint32
}

func loadServiceScope(path string, bundle *predict.ModelBundle, model *predict.MLPV2) *serviceScope {
	if !bundle.ServiceAdvisory {
		return nil
	}
	f, err := os.Open(path + ".scope.json")
	if err != nil {
		return &serviceScope{unavailable: "service_profile_unavailable"}
	}
	defer f.Close()
	invalid := &serviceScope{unavailable: "service_profile_invalid"}
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0022 != 0 || info.Size() > 4096 {
		return invalid
	}
	raw, err := io.ReadAll(io.LimitReader(f, 4097))
	if err != nil || len(raw) > 4096 {
		return invalid
	}
	return decodeServiceScope(raw, fmt.Sprintf("%x", model.WeightsSHA256))
}

func decodeServiceScope(raw []byte, weights string) *serviceScope {
	invalid := &serviceScope{unavailable: "service_profile_invalid"}
	scope := &serviceScope{}
	p := &scope.profile
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if dec.Decode(p) != nil || dec.Decode(new(any)) != io.EOF || p.Purpose != "service_congestion_advisory" ||
		p.Weights != weights || p.Frequency == 0 || p.Width == 0 ||
		p.Presence == nil || *p.Presence > 1023 {
		return invalid
	}
	mac, err := net.ParseMAC(p.Peer)
	if err != nil || len(mac) != 6 || mac[0]&1 != 0 || [6]byte(mac) == [6]byte{} {
		return invalid
	}
	scope.peer = [6]byte(mac)
	switch p.Role {
	case "station":
		scope.iftype = nl80211.InterfaceTypeStation
	case "ap":
		scope.iftype = nl80211.InterfaceTypeAP
	default:
		return invalid
	}
	return scope
}

func (s *serviceScope) reason(ch nl80211.Interface, phy uint8, ifindex int, name string, peer [6]byte, mask uint16) string {
	if s.unavailable != "" {
		return s.unavailable
	}
	if peer != s.peer || (s.profile.InterfaceName != "" && name != s.profile.InterfaceName) {
		return "service_profile_mismatch"
	}
	if ifindex <= 0 || ch.Ifindex != ifindex || ch.Name != name || ch.Wiphy != int(phy) || !ch.HaveFreq || ch.WidthMHz == 0 {
		return "service_profile_telemetry_unavailable"
	}
	if ch.FreqMHz != s.profile.Frequency || ch.WidthMHz != s.profile.Width || ch.Type != s.iftype ||
		mask != *s.profile.Presence {
		return "service_profile_mismatch"
	}
	return ""
}
