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

// Separately recorded even when the optional seven-feature advisory abstains.
// Warm is the same native-window predicate passed to Observe.
type nativeSampleContext struct {
	AP        bool   `json:"ap"`
	Frequency uint32 `json:"frequency_mhz"`
	Width     uint16 `json:"width_mhz"`
	Warm      bool   `json:"window_ready"`
}

type predictSampleRow struct {
	NativeContext  *nativeSampleContext            `json:"native_context,omitempty"`
	Boot           string                          `json:"kernel_boot_id"`
	Interface      string                          `json:"interface"`
	Ifindex        int                             `json:"ifindex"`
	Index          int                             `json:"sample_index,omitempty"`
	Uptime         float64                         `json:"uptime_ms"`
	ErrorMS        float64                         `json:"uptime_error_ms"`
	RF             json.RawMessage                 `json:"rf"`
	Rules          *predict.RuleResult             `json:"local_rules,omitempty"`
	Version        int                             `json:"rule_student_version,omitempty"`
	LearnRules     bool                            `json:"learn_rules,omitempty"`
	Student        *predict.RuleStudentStats       `json:"current_rule_student,omitempty"`
	Advisory       *missingCounterAdvisory         `json:"advisory_missing_counter_fallback,omitempty"`
	Traffic        *predict.StationTrafficInterval `json:"station_traffic,omitempty"`
	Demand         *demandAdvice                   `json:"service_congestion_advisory,omitempty"`
	NativeDemand   *predict.NativeDemandAdvice     `json:"native_service_congestion_advisory,omitempty"`
	NativeLoadRule *predict.NativeLoadRuleAdvice   `json:"native_total_rate_rule,omitempty"`
	InactiveMs     *uint32                         `json:"inactive_ms,omitempty"`
	RXBytes        uint64                          `json:"rx_bytes"`
	RXWidth        uint8                           `json:"rx_bytes_bits"`
}

// Sample the local radio at either end of a link without starting an agent,
// opening a control socket, or feeding a classification back into the network.
func runPredictSample(args []string, out io.Writer) error {
	fs := flag.NewFlagSet("predict-sample", flag.ContinueOnError)
	name := fs.String("interface", "", "associated station or AP interface")
	address := fs.String("peer", "", "exact peer MAC")
	model := fs.String("model", "", "verified V2 model bundle")
	serviceDemand := fs.Bool("service-demand", false, "emit station-counter traffic rates and the bundled v1 congestion advisory on compatible AP telemetry")
	nativeDemand := fs.Bool("native-service-demand", false, "emit native directional traffic and the opt-in congestion shadow forecast on APs (evaluated on T2 at 5745/80, 30 Mbit/s)")
	publishNative := fs.Bool("publish-native-status", false, "publish the native AP advisory to the daemon runtime status file (0 samples runs continuously)")
	learnRules := fs.Bool("learn-rules", false, "report pre-update local rule learning and advisory estimates for up to 3 missing TX-failure samples within 6 seconds")
	samples := fs.Int("samples", 30, "number of two-second samples (8 to 1800)")
	continueMissing := fs.Bool("continue-on-missing", false, "record missing peer intervals and resume with a cold history")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *publishNative && (!*nativeDemand || *learnRules || *serviceDemand || *model != "") {
		return errors.New("-publish-native-status requires -native-service-demand alone")
	}
	continuous := *publishNative && *samples == 0
	mac, err := net.ParseMAC(*address)
	if fs.NArg() != 0 || *name == "" || (*model == "" && !*learnRules && !*serviceDemand && !*nativeDemand) || (!continuous && *samples < 8) || *samples > 1800 ||
		err != nil || len(mac) != 6 || mac[0]&1 != 0 || [6]byte(mac) == [6]byte{} {
		return errors.New("need an interface, unicast peer MAC, -model, -learn-rules, -service-demand or -native-service-demand, and 8 to 1800 samples")
	}
	bundle, err := ruleStudentBundle(*model)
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
	tracker := linkHealthTracker{shadow: bundle, shadowModel: network, shadowTrace: &trace, learnCurrentRules: *learnRules, ruleBase: network}
	tracker.serviceScope = loadServiceScope(*model, bundle, network)
	version := 0
	if *learnRules {
		if tracker.serviceScope != nil {
			return errors.New("service-congestion sampling uses independent service outcomes; use an RF model for -learn-rules")
		}
		version = predict.RuleStudentVersion
	}
	var demand *demandForecaster
	if *serviceDemand {
		demand, err = loadDemandForecaster()
		if err != nil {
			return err
		}
	}
	if *nativeDemand && demand == nil {
		demand = &demandForecaster{}
	}
	var native *predict.NativeDemandForecaster
	if *nativeDemand {
		native, err = predict.NewNativeDemandForecaster()
		if err != nil {
			return err
		}
	}
	var original nl80211.Interface
	haveOriginal := false
	var encoder interface{ Encode(any) error } = json.NewEncoder(out)
	if *publishNative {
		publisher, err := openNativeStatus(nativeStatusPath, mac.String())
		if err != nil {
			return err
		}
		defer publisher.close()
		encoder = publisher
		// No rolling evidence log in service mode. Keep the same bounded V2
		// observation window and native model, including peer scope checks.
		tracker.shadowTrace = nil
	}
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	var previous time.Time
	for i := 0; continuous || i < *samples; i++ {
		if i > 0 {
			<-ticker.C
		}
		start := time.Now()
		if !previous.IsZero() && (start.Sub(previous) < 1500*time.Millisecond || start.Sub(previous) > 2500*time.Millisecond) {
			return errors.New("sampling interval outside 1.5 to 2.5 seconds")
		}
		previous = start
		uptime, uncertainty, err := kernelUptimeAt(start)
		if err != nil {
			return err
		}
		interfaces, err := nl80211.Interfaces()
		if err != nil {
			if !*continueMissing {
				return err
			}
			resetPredictSampleHistory(&tracker)
			if err := emitPredictSampleGap(encoder, strings.TrimSpace(string(boot)), *name, mac.String(), original.Ifindex, i+1, uptime, uncertainty, "interface_read_error"); err != nil {
				return err
			}
			continue
		}
		var current nl80211.Interface
		for _, iface := range interfaces {
			if iface.Name == *name {
				current = iface
				break
			}
		}
		// Channel and four-address mode are snapshots, not interface identity.
		// Hostapd DISABLE can also temporarily flip AP to managed on the
		// same ifindex and PHY. Such a mode gap cannot produce a forecast.
		if haveOriginal && current.Ifindex > 0 && !samePredictSampleInterface(current, original) {
			if *continueMissing && samePredictSampleDevice(current, original) && current.Type != original.Type {
				resetPredictSampleHistory(&tracker)
				if err := emitPredictSampleGap(encoder, strings.TrimSpace(string(boot)), *name, mac.String(), current.Ifindex, i+1, uptime, uncertainty, "interface_mode_unavailable"); err != nil {
					return err
				}
				continue
			}
			return errors.New("AP/station interface changed during sampling")
		}
		if current.Ifindex <= 0 || current.Wiphy < 0 || current.Wiphy > 255 ||
			(current.Type != nl80211.InterfaceTypeAP && current.Type != nl80211.InterfaceTypeStation) {
			if !*continueMissing {
				return errors.New("AP/station interface unavailable or changed during sampling")
			}
			resetPredictSampleHistory(&tracker)
			if err := emitPredictSampleGap(encoder, strings.TrimSpace(string(boot)), *name, mac.String(), original.Ifindex, i+1, uptime, uncertainty, "interface_unavailable"); err != nil {
				return err
			}
			continue
		}
		original = current
		haveOriginal = true
		station, found, err := nlwifi.GetStation(current.Ifindex, [6]byte(mac))
		if err != nil {
			if !*continueMissing {
				return err
			}
			resetPredictSampleHistory(&tracker)
			if err := emitPredictSampleGap(encoder, strings.TrimSpace(string(boot)), *name, mac.String(), current.Ifindex, i+1, uptime, uncertainty, "station_read_error"); err != nil {
				return err
			}
			continue
		}
		if !found || station.MAC != [6]byte(mac) || !station.HaveSignal {
			if !*continueMissing {
				return errors.New("exact peer RSSI unavailable")
			}
			resetPredictSampleHistory(&tracker)
			if err := emitPredictSampleGap(encoder, strings.TrimSpace(string(boot)), *name, mac.String(), current.Ifindex, i+1, uptime, uncertainty, "peer_rssi_unavailable"); err != nil {
				return err
			}
			continue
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
		rfUptime, rfUncertainty, err := kernelUptimeAt(now)
		if err != nil {
			return err
		}
		trace.Reset()
		tracker.observeStationOnChannel(uint8(current.Wiphy), station, sv, now, *name, current.Ifindex, current)
		if !*publishNative && !json.Valid(trace.Bytes()) {
			return fmt.Errorf("missing RF trace at sample %d", i+1)
		}
		var teacher *predict.RuleResult
		state := tracker.links[linkHealthKey{radio: uint8(current.Wiphy), peer: station.MAC}]
		if station.HaveInactive && state != nil && len(state.samples) == linkHealthWindow && (!*learnRules || state.student != nil) {
			// The daemon has already assessed this complete rule window and
			// selected its measured rate baseline. Use the same deterministic
			// result; it remains distinct from a future traffic-outage label.
			rules := state.lastRules
			teacher = &rules
		}
		var advisory *missingCounterAdvisory
		if state != nil {
			advisory = state.advisory.result
		}
		var student *predict.RuleStudentStats
		if state != nil && state.student != nil {
			student = &state.student.Stats
		}
		var serviceAdvice *demandAdvice
		var nativeAdvice *predict.NativeDemandAdvice
		var nativeLoadRule *predict.NativeLoadRuleAdvice
		var traffic *predict.StationTrafficInterval
		var nativeContext *nativeSampleContext
		if demand != nil && state != nil {
			warm := predict.V2WindowReady(state.v2Samples)
			nativeContext = &nativeSampleContext{AP: current.Type == nl80211.InterfaceTypeAP, Width: current.WidthMHz, Warm: warm}
			if current.HaveFreq {
				nativeContext.Frequency = current.FreqMHz
			}
			association := associationStamp{station.AssocBootNS, station.ConnectedSeconds}
			if *serviceDemand {
				serviceAdvice = demand.observe(current, station.MAC, i+1, now, state.v2Features, warm, association, state.v2Samples)
			} else {
				demand.observeTraffic(current, station.MAC, i+1, now, association, state.v2Samples)
			}
			traffic = demand.traffic
			if native != nil && current.Type == nl80211.InterfaceTypeAP && current.HaveFreq {
				link := predict.NativeDemandLink{Interface: current.Name, Ifindex: current.Ifindex, Radio: current.Wiphy,
					Peer: station.MAC, Frequency: current.FreqMHz, Width: current.WidthMHz}
				nativeAdvice = native.Observe(link, i+1, warm, traffic)
				if nativeAdvice != nil {
					limit, matched := nativeDemandAllocation("/", current, station.MAC)
					nativeAdvice.SchedulerLimitMbps = limit
					if matched {
						nativeAdvice.Profile = "matched_local_scheduler_profile_shadow"
						nativeLoadRule = native.NativeLoadRule(traffic, matched)
					}
				}
			}
		}
		var inactiveMs *uint32
		if station.HaveInactive {
			inactiveMs = &station.InactiveMs
		}
		err = encoder.Encode(predictSampleRow{
			Boot: strings.TrimSpace(string(boot)), Interface: *name, Ifindex: current.Ifindex,
			Index: i + 1, Uptime: rfUptime, ErrorMS: rfUncertainty, RF: trace.Bytes(), Rules: teacher,
			Version: version, LearnRules: *learnRules, Student: student, Advisory: advisory, Demand: serviceAdvice, Traffic: traffic, NativeContext: nativeContext, NativeDemand: nativeAdvice, NativeLoadRule: nativeLoadRule,
			InactiveMs: inactiveMs, RXBytes: station.RxBytes, RXWidth: station.RxBytesBits,
		})
		if err != nil {
			return err
		}
	}
	return nil
}

// Only an omitted path selects the built-in base. Invalid operator-supplied
// weights remain an error and never silently change the comparison model.
func ruleStudentBundle(path string) (*predict.ModelBundle, error) {
	if path == "" {
		return predict.BuiltinRuleStudentBundle()
	}
	return predict.LoadModelBundle(path)
}

func samePredictSampleInterface(current, original nl80211.Interface) bool {
	return samePredictSampleDevice(current, original) && current.Type == original.Type
}

func samePredictSampleDevice(current, original nl80211.Interface) bool {
	return current.Ifindex == original.Ifindex && current.Name == original.Name && current.Wiphy == original.Wiphy
}

// Missing telemetry is a censored interval, never an RF observation or a
// forecast. The next valid peer sample starts a new eight-sample window.
func resetPredictSampleHistory(tracker *linkHealthTracker) {
	tracker.links = nil
	tracker.shadowRows = 0
}

func emitPredictSampleGap(encoder interface{ Encode(any) error }, boot, iface, peer string, ifindex, index int, uptime, uncertainty float64, reason string) error {
	return encoder.Encode(predict.SampleGap{
		Kind: "missing_peer", Boot: boot, Interface: iface, Peer: peer, Ifindex: ifindex,
		Index: index, Uptime: uptime, ErrorMS: uncertainty, Reason: reason,
	})
}
