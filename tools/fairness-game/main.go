// fairness-game is a deterministic synthetic adversary for the default-off
// bidirectional backhaul planner. It does not model QSDK or qualify hardware.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"

	"wantasticmesh/internal/fairness"
)

type result struct {
	Synthetic            bool   `json:"synthetic"`
	Model                string `json:"model"`
	Epochs               int    `json:"epochs"`
	CapacityUpBps        uint64 `json:"capacity_up_bps"`
	CapacityDownBps      uint64 `json:"capacity_down_bps"`
	SharedBps            uint64 `json:"shared_bps"`
	UncappedBiasPct      uint64 `json:"uncapped_bias_pct"`
	TrialCapEpochs       int    `json:"trial_cap_epochs"`
	BidirWeakUncappedBps uint64 `json:"bidir_weak_uncapped_bps_sum"`
	BidirWeakPlannedBps  uint64 `json:"bidir_weak_planned_bps_sum"`
	BidirTotalUncapped   uint64 `json:"bidir_total_uncapped_bps_sum"`
	BidirTotalPlanned    uint64 `json:"bidir_total_planned_bps_sum"`
	OneWayCapEpochs      int    `json:"one_way_cap_epochs"`
}

type row struct {
	Epoch        int             `json:"epoch"`
	Phase        string          `json:"phase"`
	Demand       [2]uint64       `json:"demand_bps"`
	Goodput      [2]uint64       `json:"goodput_bps"`
	NextAction   fairness.Action `json:"next_action"`
	CurrentLimit uint64          `json:"current_limit_bps"`
}

func main() {
	up := flag.Uint64("up-capacity", 1_000_000_000, "measured separate-direction uplink capacity, bits/s")
	down := flag.Uint64("down-capacity", 1_000_000_000, "measured separate-direction downlink capacity, bits/s")
	shared := flag.Uint64("shared-capacity", 1_200_000_000, "synthetic aggregate contention capacity, bits/s")
	bias := flag.Uint64("bias-pct", 85, "synthetic dominant-direction unpaced share, 51-95")
	epochs := flag.Int("epochs", 100, "synthetic epochs, 20-100000")
	trace := flag.Bool("trace", false, "write one JSON line per epoch before summary")
	flag.Parse()
	if *up == 0 || *down == 0 || *up > 1_000_000_000_000 || *down > 1_000_000_000_000 ||
		*shared == 0 || *shared > *up+*down || *bias < 51 || *bias > 95 || *epochs < 20 || *epochs > 100_000 {
		fmt.Fprintln(os.Stderr, "invalid synthetic scenario")
		os.Exit(2)
	}
	r := result{Synthetic: true, Model: "deterministic shared-capacity game with configurable unpaced bias; no RF, driver, client or field accuracy", Epochs: *epochs,
		CapacityUpBps: *up, CapacityDownBps: *down, SharedBps: *shared, UncappedBiasPct: *bias}
	var c fairness.Controller
	action := fairness.Action{Direction: fairness.NoDirection}
	enc := json.NewEncoder(os.Stdout)
	for epoch := 1; epoch <= *epochs; epoch++ {
		phase := "bidir"
		demand := [2]uint64{*up * 3 / 2, *down * 3 / 2}
		if epoch <= *epochs/5 {
			phase, demand[1] = "uplink_only", *down/50
		} else if epoch > *epochs*4/5 {
			phase, demand[0] = "downlink_only", *up/50
		}
		current := action
		good := medium(demand, [2]uint64{*up, *down}, *shared, *bias, current)
		rtt := [2]uint64{5_000, 5_000}
		if phase != "bidir" {
			rtt = [2]uint64{2_000, 2_000}
		} else if current.LimitBps > 0 {
			rtt = [2]uint64{3_200, 3_200}
		}
		obs := fairness.Observation{Epoch: uint64(epoch), PathID: "synthetic-parent", SourceBound: true, Fresh: true,
			Capacity: [2]uint64{*up, *down}, Demand: demand, Goodput: good,
			BaseRTTUS: [2]uint64{2_000, 2_000}, RTTUS: rtt}
		action = c.Step(obs)
		if current.LimitBps > 0 {
			r.TrialCapEpochs++
			if phase != "bidir" {
				r.OneWayCapEpochs++
			}
		}
		if phase == "bidir" {
			base := medium(demand, obs.Capacity, *shared, *bias, fairness.Action{Direction: fairness.NoDirection})
			r.BidirWeakUncappedBps += min(base[0], base[1])
			r.BidirWeakPlannedBps += min(good[0], good[1])
			r.BidirTotalUncapped += base[0] + base[1]
			r.BidirTotalPlanned += good[0] + good[1]
		}
		if *trace {
			if err := enc.Encode(row{epoch, phase, demand, good, action, current.LimitBps}); err != nil {
				fmt.Fprintln(os.Stderr, err)
				os.Exit(1)
			}
		}
	}
	if err := enc.Encode(r); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func medium(demand, capacity [2]uint64, shared, bias uint64, action fairness.Action) [2]uint64 {
	want := [2]uint64{min(demand[0], capacity[0]), min(demand[1], capacity[1])}
	if want[0]+want[1] <= shared {
		return want
	}
	if action.LimitBps > 0 && action.Direction <= fairness.Downlink {
		d := int(action.Direction)
		other := 1 - d
		out := [2]uint64{}
		out[d] = min(want[d], action.LimitBps)
		out[other] = min(want[other], shared-out[d])
		return out
	}
	out := [2]uint64{min(want[0], shared*bias/100), 0}
	out[1] = min(want[1], shared-out[0])
	// Reuse any capacity left by a low-demand reverse direction.
	out[0] = min(want[0], shared-out[1])
	return out
}
