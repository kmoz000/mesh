package main

import "math/rand"

// A directional link serves saturated 100-byte quanta of a given byte mix.
// Each direction consumes time at its own effective PHY rate. One rate unit
// needs 80 microseconds per byte at 100% efficiency. Both directions share
// the same allocated time budget.
func (p peer) serve(us uint64) (txBytes, rxBytes, txUS, rxUS uint64) {
	if p.rxPHY == 0 {
		// Original TX-only scenario and its original integer rounding.
		return us * uint64(p.phy) * uint64(p.efficiency) / 8000, 0, us, 0
	}
	txCost := float64(p.txPercent) * 8000 / (float64(p.phy) * float64(p.efficiency))
	rxCost := float64(100-p.txPercent) * 8000 / (float64(p.rxPHY) * float64(p.efficiency))
	quanta := uint64(float64(us) / (txCost + rxCost))
	return quanta * uint64(p.txPercent), quanta * uint64(100-p.txPercent),
		uint64(float64(quanta) * txCost), uint64(float64(quanta) * rxCost)
}

func directionalGame(seed int64, episodes int) map[string]*comparison {
	rng := rand.New(rand.NewSource(seed))
	rates := [...]uint32{2165, 6005, 12010, 24020, 28824, 57648, 115296}
	mixes := [...]int{5, 25, 50, 75, 95}
	results := make(map[string]*comparison)
	for episode := 0; episode < episodes; episode++ {
		n := 2 + rng.Intn(5)
		var profiles [2][]peer
		for half := range profiles {
			profiles[half] = make([]peer, n)
			for i := range profiles[half] {
				profiles[half][i] = peer{phy: rates[rng.Intn(len(rates))], rxPHY: rates[rng.Intn(len(rates))],
					efficiency: 35 + rng.Intn(51), txPercent: mixes[rng.Intn(len(mixes))]}
			}
		}
		// Mixed runs first, preserving generator-selected fractions before
		// applying uniform one-direction demand on the same radio scenario.
		for _, traffic := range []string{"mixed", "ap_tx_only", "ap_rx_only"} {
			for half := range profiles {
				for i := range profiles[half] {
					switch traffic {
					case "ap_tx_only":
						profiles[half][i].txPercent = 100
					case "ap_rx_only":
						profiles[half][i].txPercent = 0
					}
				}
			}
			for _, telemetry := range []string{"phy_only", "airtime_available"} {
				key := traffic + "_" + telemetry
				if results[key] == nil {
					results[key] = &comparison{}
				}
				r := results[key]
				play(profiles, telemetry == "airtime_available", false, &r.Equal)
				play(profiles, telemetry == "airtime_available", true, &r.Planner)
			}
		}
	}
	return results
}
