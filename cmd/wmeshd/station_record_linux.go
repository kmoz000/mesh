//go:build linux

package main

import (
	"time"

	"wantasticmesh/internal/nlwifi"
	"wantasticmesh/internal/wmproto"
)

type stationCounterKey struct {
	ifindex int
	peer    [6]byte
}

const maxRetryWindow = 3 * time.Second

type stationRetryWindow struct {
	at               time.Time
	packets, retries uint32
	permil           uint8
}

func measuredInUseSurvey(ifindex int) *nlwifi.Survey {
	survey, found, err := nlwifi.SurveyInUse(ifindex)
	if err != nil || !found {
		return nil
	}
	return &survey
}

func (m *measuredNeighbors) stationRecord(ifindex int, radio uint8, s nlwifi.Station, survey *nlwifi.Survey, flags uint8, now time.Time) wmproto.LinkRecord {
	// The link record has no age presence bit. Saturate missing observations
	// just as we saturate old ones so existing receivers exclude both.
	ageMs := uint16(65535)
	if s.HaveInactive {
		ageMs = uint16(min(s.InactiveMs, 65535))
	}
	record := wmproto.LinkRecord{LocalRadio: radio, Peer: s.MAC, AgeMs: ageMs, Confidence: 200, Flags: flags}
	if s.HaveSignal {
		record.RSSI = s.SignalDBm
	}
	if survey != nil && survey.HaveNoise && survey.NoiseDBm < 0 {
		record.NoiseDBm = survey.NoiseDBm
	}
	if s.HaveTx {
		record.TXRate = uint16(min(s.TxBitrate100kbps, 65535))
	}
	key := stationCounterKey{ifindex, s.MAC}
	if !s.HaveTxPackets || !s.HaveTxRetries {
		delete(m.retries, key)
		return record
	}
	if m.retries == nil {
		m.retries = make(map[stationCounterKey]stationRetryWindow)
	}
	prev, exists := m.retries[key]
	if !exists && len(m.retries) >= wmproto.MaxLinks {
		return record
	}
	age := now.Sub(prev.at)
	if exists && age >= 0 && age <= maxRetryWindow && s.TxPackets >= prev.packets && s.TxRetries >= prev.retries {
		if age < time.Second {
			// Status and authenticated reports can sample the same interval.
			record.RetryPermil = prev.permil
			return record
		}
		packets := s.TxPackets - prev.packets
		if packets >= 8 {
			// A single retry on an idle link cannot justify a parent trial.
			record.RetryPermil = uint8(min(uint64(s.TxRetries-prev.retries)*1000/uint64(packets), 255))
		}
	}
	m.retries[key] = stationRetryWindow{at: now, packets: s.TxPackets, retries: s.TxRetries, permil: record.RetryPermil}
	return record
}
