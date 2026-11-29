//go:build linux

package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"strings"
	"time"

	"wantasticmesh/internal/nl80211"
	"wantasticmesh/internal/nlwifi"
	"wantasticmesh/internal/predict"
)

// Sample the local radio at either end of a link without starting an agent,
// opening a control socket, or feeding a classification back into the network.
func runPredictSample(args []string, out io.Writer) error {
	fs := flag.NewFlagSet("predict-sample", flag.ContinueOnError)
	name := fs.String("interface", "", "associated station or AP interface")
	address := fs.String("peer", "", "exact peer MAC")
	model := fs.String("model", "", "verified V2 model bundle")
	samples := fs.Int("samples", 30, "number of two-second samples (8 to 1800)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	mac, err := net.ParseMAC(*address)
	if fs.NArg() != 0 || *name == "" || *model == "" || *samples < 8 || *samples > 1800 ||
		err != nil || len(mac) != 6 || mac[0]&1 != 0 || [6]byte(mac) == [6]byte{} {
		return errors.New("need an interface, unicast peer MAC, V2 model and 8 to 1800 samples")
	}
	bundle, err := predict.LoadModelBundle(*model)
	if err != nil {
		return err
	}
	network, err := predict.DecodeV2Shadow(bundle)
	if err != nil {
		return err
	}
	boot, err := os.ReadFile("/proc/sys/kernel/random/boot_id")
	if err != nil {
		return err
	}
	var trace bytes.Buffer
	tracker := linkHealthTracker{shadow: bundle, shadowModel: network, shadowTrace: &trace}
	var original nl80211.Interface
	encoder := json.NewEncoder(out)
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	var previous time.Time
	for i := 0; i < *samples; i++ {
		if i > 0 {
			<-ticker.C
		}
		interfaces, err := nl80211.Interfaces()
		if err != nil {
			return err
		}
		var current nl80211.Interface
		for _, iface := range interfaces {
			if iface.Name == *name {
				current = iface
				break
			}
		}
		if current.Ifindex <= 0 || current.Wiphy < 0 || current.Wiphy > 255 ||
			(current.Type != nl80211.InterfaceTypeAP && current.Type != nl80211.InterfaceTypeStation) ||
			(i > 0 && current != original) {
			return errors.New("AP/station interface unavailable or changed during sampling")
		}
		original = current
		start := time.Now()
		station, found, err := nlwifi.GetStation(current.Ifindex, [6]byte(mac))
		if err != nil {
			return err
		}
		if !found || station.MAC != [6]byte(mac) || !station.HaveSignal {
			return errors.New("exact peer RSSI unavailable")
		}
		survey, haveSurvey, err := nlwifi.SurveyInUse(current.Ifindex)
		if err != nil {
			return err
		}
		var sv *nlwifi.Survey
		if haveSurvey && survey.CompleteForModel() && current.HaveFreq && survey.FreqMHz == current.FreqMHz {
			sv = &survey
		}
		now := time.Now()
		if !previous.IsZero() && (now.Sub(previous) < 1500*time.Millisecond || now.Sub(previous) > 2500*time.Millisecond) {
			return errors.New("sampling interval outside 1.5 to 2.5 seconds")
		}
		uptime, uncertainty, err := kernelUptimeAt(start)
		if err != nil {
			return err
		}
		previous = now
		trace.Reset()
		tracker.observeOnInterface(uint8(current.Wiphy), station, sv, now, *name)
		if !json.Valid(trace.Bytes()) {
			return fmt.Errorf("missing RF trace at sample %d", i+1)
		}
		err = encoder.Encode(struct {
			Boot      string          `json:"kernel_boot_id"`
			Interface string          `json:"interface"`
			Ifindex   int             `json:"ifindex"`
			Uptime    float64         `json:"uptime_ms"`
			ErrorMS   float64         `json:"uptime_error_ms"`
			RF        json.RawMessage `json:"rf"`
		}{strings.TrimSpace(string(boot)), *name, current.Ifindex, uptime, uncertainty, trace.Bytes()})
		if err != nil {
			return err
		}
	}
	return nil
}
