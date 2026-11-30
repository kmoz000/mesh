package main

import (
	"encoding/json"
	"errors"
	"testing"
	"time"

	"wantasticmesh/internal/qsdk/peerstats"
)

func TestNativeRateCacheBindsObservationAndRetiresPeer(t *testing.T) {
	now := time.Now().UTC()
	a := linkTelemetry{Interface: "wlan0", Ifindex: 9, Peer: [6]byte{2, 3, 4, 5, 6, 7}}
	rows := []linkTelemetry{a}
	var c nativeRates
	started := make(chan nativePeer, 1)
	resume := make(chan struct{})
	read := func(p nativePeer) (peerstats.Rates, error) {
		started <- p
		<-resume
		return peerstats.Rates{SampledAt: now, LastTXKbps: 4323600, LastRXKbps: 4804000}, nil
	}
	c.update(rows, now, read)
	select {
	case p := <-started:
		if p.name != "wlan0" || p.index != 9 || p.mac != a.Peer {
			t.Fatal(p)
		}
	case <-time.After(time.Second):
		t.Fatal("read did not start")
	}
	if rows[0].NativeRate != nil {
		t.Fatal("published a pending result")
	}
	c.update(nil, now, read)
	close(resume)
	until := time.Now().Add(time.Second)
	for {
		c.mu.Lock()
		done := !c.busy
		c.mu.Unlock()
		if done {
			break
		}
		if time.Now().After(until) {
			t.Fatal("native read did not finish")
		}
		time.Sleep(time.Millisecond)
	}
	if len(c.entries) != 0 {
		t.Fatal("published departed peer")
	}
	cacheKey := nativePeer{a.Interface, a.Ifindex, a.Peer}
	c.entries[cacheKey] = &nativeRateEntry{attempt: now, rates: &peerstats.Rates{SampledAt: now, LastTXKbps: 4323600, LastRXKbps: 4804000}}
	c.update(rows, now.Add(time.Second), func(nativePeer) (peerstats.Rates, error) { return peerstats.Rates{}, errors.New("unexpected read") })
	var w jsonWriter
	w.open("", '{')
	writeLinkTelemetry(&w, rows)
	w.close('}')
	var doc struct {
		Rows []struct {
			Native peerstats.Rates `json:"qsdk_data_rate"`
		} `json:"link_telemetry"`
	}
	if err := json.Unmarshal(w.b, &doc); err != nil || len(doc.Rows) != 1 || doc.Rows[0].Native.LastTXKbps != 4323600 || doc.Rows[0].Native.LastRXKbps != 4804000 {
		t.Fatalf("status %s err %v", w.b, err)
	}
}
