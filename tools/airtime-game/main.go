// Compare the production per-station airtime plan with equal airtime under
// identical, saturated synthetic traffic. No radio or kernel device is used.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"math"
	"math/rand"
	"os"

	"wantasticmesh/internal/ptmp"
)

const epochs = 40

type totals struct {
	Episodes  int     `json:"episodes"`
	Aggregate float64 `json:"mean_aggregate_mbps"`
	Weakest   float64 `json:"mean_slowest_client_mbps"`
	MinShare  float64 `json:"minimum_client_airtime_fraction"`
}

type comparison struct {
	Equal   totals `json:"equal_airtime"`
	Planner totals `json:"production_planner"`
}

func (t *totals) record(delivered []uint64, minShare float64) {
	var sum uint64
	weakest := delivered[0]
	for _, bytes := range delivered {
		sum += bytes
		weakest = min(weakest, bytes)
	}
	// Each epoch represents one second in both treatments.
	t.Aggregate += float64(sum) * 8 / (epochs * 1e6)
	t.Weakest += float64(weakest) * 8 / (epochs * 1e6)
	if t.Episodes == 0 || minShare < t.MinShare {
		t.MinShare = minShare
	}
	t.Episodes++
}

type peer struct {
	phy        uint32 // 100 kbit/s
	efficiency int    // percent of PHY delivered while scheduled
	rxPHY      uint32 // set only in the directional game
	txPercent  int    // TX fraction of the offered bytes, from the AP
}

func play(profiles [2][]peer, airtimeCounters, adaptive bool, t *totals) {
	n := len(profiles[0])
	samples := make([]ptmp.Sample, n)
	before := make([]ptmp.Sample, n)
	delivered := make([]uint64, n)
	for i := range samples {
		samples[i] = ptmp.Sample{Interface: "sim-ap", IfIndex: 1, MAC: [6]byte{2, 0, 0, 0, 0, byte(i + 1)},
			SignalDBm: -60, CurrentWeight: 256, HaveWeight: true, HaveBytes: true, HaveTXPackets: true, HaveDuration: airtimeCounters}
	}
	minShare := 1.0
	for tick := 0; tick < epochs; tick++ {
		copy(before, samples)
		sum := 0
		for _, s := range samples {
			sum += int(s.CurrentWeight)
		}
		for i, link := range profiles[tick/(epochs/2)] {
			s := &samples[i]
			share := float64(s.CurrentWeight) / float64(sum)
			minShare = min(minShare, share)
			us := uint64(share * 1e6)
			txBytes, rxBytes, txUS, rxUS := link.serve(us)
			delivered[i] += txBytes + rxBytes
			s.TXRate100Kbps, s.RXRate100Kbps = link.phy, link.rxPHY
			s.TXBytes += txBytes
			s.RXBytes += rxBytes
			s.TXPackets += uint32(txBytes / 1500)
			if airtimeCounters {
				s.TXDurationUS += txUS
				s.RXDurationUS += rxUS
			}
		}
		if adaptive {
			// Each decision affects the next epoch. The second-half
			// change is invisible until its first completed observation.
			for _, a := range ptmp.Plan(before, samples, ptmp.Config{}) {
				samples[int(a.MAC[5])-1].CurrentWeight = a.Weight
			}
		}
	}
	t.record(delivered, minShare)
}

func main() {
	seed := flag.Int64("seed", 261201, "synthetic radio scenario seed")
	directional := flag.Bool("directional", false, "include independent TX/RX rates and TX-only, RX-only or mixed byte demand")
	episodes := flag.Int("episodes", 1200, "independent episodes per counter profile")
	flag.Parse()
	if flag.NArg() != 0 || *episodes < 1 || *episodes > 10000 {
		fmt.Fprintln(os.Stderr, "expected 1 to 10000 episodes")
		os.Exit(2)
	}
	var results map[string]*comparison
	if *directional {
		results = directionalGame(*seed, *episodes)
	} else {
		results = originalGame(*seed, *episodes)
	}
	for _, r := range results {
		for _, t := range []*totals{&r.Equal, &r.Planner} {
			t.Aggregate = math.Round(t.Aggregate/float64(t.Episodes)*100) / 100
			t.Weakest = math.Round(t.Weakest/float64(t.Episodes)*100) / 100
		}
	}
	out := json.NewEncoder(os.Stdout)
	out.SetIndent("", "  ")
	if err := out.Encode(struct {
		Seed     int64                  `json:"seed"`
		Epochs   int                    `json:"epochs_per_episode"`
		Profiles map[string]*comparison `json:"profiles"`
	}{*seed, epochs, results}); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func originalGame(seed int64, episodes int) map[string]*comparison {
	rng := rand.New(rand.NewSource(seed))
	rates := [...]uint32{2165, 6005, 12010, 24020, 28824, 57648, 115296}
	results := map[string]*comparison{"phy_only": {}, "airtime_available": {}}
	for episode := 0; episode < episodes; episode++ {
		n := 2 + rng.Intn(5)
		var profiles [2][]peer
		for half := range profiles {
			profiles[half] = make([]peer, n)
			for i := range profiles[half] {
				profiles[half][i] = peer{phy: rates[rng.Intn(len(rates))], efficiency: 35 + rng.Intn(51)}
			}
		}
		for name, r := range results {
			play(profiles, name == "airtime_available", false, &r.Equal)
			play(profiles, name == "airtime_available", true, &r.Planner)
		}
	}
	return results
}
