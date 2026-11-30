package main

import (
	"time"

	"wantasticmesh/internal/nl80211"
	"wantasticmesh/internal/qsdk/peerstats"
)

// Times are local read completion times. Neither driver identifies the packet
// that last updated its rate. A match is agreement between reported values.
type peerRateReport struct {
	LastRead     time.Time           `json:"nl80211_sampled_at"`
	TXPHY        nl80211.RateDetails `json:"tx_phy,omitzero"`
	RXPHY        nl80211.RateDetails `json:"rx_phy,omitzero"`
	Interface    string              `json:"interface"`
	Ifindex      int                 `json:"ifindex"`
	Peer         string              `json:"peer_mac"`
	TX           *uint32             `json:"nl80211_tx_100kbps,omitempty"`
	RX           *uint32             `json:"nl80211_rx_100kbps,omitempty"`
	InactiveMs   *uint32             `json:"station_inactive_ms,omitempty"`
	Native       *peerstats.Rates    `json:"qsdk_data_rate,omitempty"`
	NativeRead   time.Time           `json:"qsdk_read_finished_at"`
	NativeError  string              `json:"qsdk_read_error,omitempty"`
	NetlinkError string              `json:"nl80211_read_error,omitempty"`
	Comparison   struct {
		TX rateComparison `json:"tx"`
		RX rateComparison `json:"rx"`
	} `json:"local_rate_comparison"`
}

type rateComparison struct {
	Status      string  `json:"status"`
	Reason      string  `json:"reason,omitempty"`
	NetlinkKbps *uint64 `json:"nl80211_kbps,omitempty"`
	NativeKbps  *uint32 `json:"qsdk_kbps,omitempty"`
}

func (r *peerRateReport) compare(now time.Time, identityMismatch bool) {
	native := r.Native
	var tx, rx *uint32
	var status, reason string
	switch {
	case identityMismatch || (native != nil && (r.Interface != native.Interface || r.Peer != native.Peer)):
		status, reason = "uncomparable", "identity_changed"
	case native != nil:
		tx, rx = &native.LastTXKbps, &native.LastRXKbps
		nl, qs := r.LastRead, native.SampledAt
		switch {
		case nl.IsZero() || qs.IsZero() || nl.After(now) || qs.After(now):
			status, reason = "uncomparable", "invalid_read_time"
		case now.Sub(nl) > 10*time.Second || now.Sub(qs) > 10*time.Second:
			status, reason = "stale", "read_older_than_10s"
		case r.InactiveMs != nil && *r.InactiveMs > 10_000:
			status, reason = "stale", "station_idle_over_10s"
		case nl.Sub(qs).Abs() > 2*time.Second:
			status, reason = "uncomparable", "read_times_over_2s_apart"
		case r.InactiveMs == nil:
			status, reason = "uncomparable", "station_age_unreported"
		}
	}
	r.Comparison.TX = compareDirection(r.TX, tx, status, reason)
	r.Comparison.RX = compareDirection(r.RX, rx, status, reason)
}

func compareDirection(nl, native *uint32, status, reason string) rateComparison {
	c := rateComparison{Status: status, Reason: reason}
	if nl != nil && *nl > 0 {
		kbps := uint64(*nl) * 100
		c.NetlinkKbps = &kbps
	}
	if native != nil && *native > 0 {
		c.NativeKbps = native
	}
	// A missing age only obscures freshness when both rate readings exist.
	if c.Status != "" && (c.Reason != "station_age_unreported" || c.NetlinkKbps != nil && c.NativeKbps != nil) {
		return c
	}
	if c.NetlinkKbps != nil && c.NativeKbps != nil {
		delta := int64(*c.NetlinkKbps) - int64(*c.NativeKbps)
		switch {
		case delta == 0:
			c.Status = "match"
		case delta > -100 && delta < 100:
			c.Status = "within_resolution"
		default:
			c.Status = "conflict"
		}
		return c
	}
	c.Status = "missing"
	switch {
	case c.NetlinkKbps == nil && c.NativeKbps == nil:
		c.Reason = "both_rates"
	case c.NetlinkKbps == nil:
		c.Reason = "nl80211_rate"
	default:
		c.Reason = "qsdk_rate"
	}
	return c
}
