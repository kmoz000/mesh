package calibration

import (
	"fmt"
	"testing"
)

// Exercise the same decision loop as the radio CLI against a shared-airtime
// model with an independently known optimum. The RF model is deliberately
// simple. A numeric path rate here describes one isolated direction.
func TestBalancedSearchFindsSharedAirtimeBoundary(t *testing.T) {
	const resolution = uint64(1e6)
	for _, rates := range [][2]uint64{{48e6, 24e6}, {240e6, 720e6}, {900e6, 900e6}, {4e9, 2e9}, {3e9, 6e9}} {
		t.Run(fmt.Sprintf("%d-%d", rates[0], rates[1]), func(t *testing.T) {
			// For equal simultaneous offers, time spent sending both legs
			// adds. Sustaining q per direction costs q/up + q/down.
			capacity := 1 / (1/float64(rates[0]) + 1/float64(rates[1]))
			initial := max(rates[0], rates[1]) / 2
			zero := 0.0
			c := Campaign{
				Condition: "synthetic-shared-airtime",
				Limits:    Limits{P95: 10, Loss: &zero, Samples: 100, Repeats: 2},
				Search: &Search{Profile: "trial", Min: resolution, Max: max(rates[0], rates[1]), Start: &initial,
					Resolution: resolution, MaxRuns: 48},
				Directions: map[string]Direction{"balanced": {Baseline: Point{Profile: "stock", Unpaced: true}}},
			}
			probes := 100
			for {
				r := evaluate(t, c)["balanced"]
				if r.Next.Action == "stop" {
					if r.Fastest == nil || float64(r.Fastest.MinGoodput) > capacity ||
						capacity-float64(r.Fastest.MinGoodput) > float64(resolution) {
						t.Fatalf("selected %+v, expected slower-leg goodput within %d bit/s of %.0f", r.Fastest, resolution, capacity)
					}
					break
				}
				offer := r.Next.OfferedBPS
				// Loaded RTT hits the 10 ms service limit at full airtime.
				rtt := 2 + 8*float64(offer)/capacity
				received := min(offer, uint64(capacity))
				d := c.Directions["balanced"]
				d.Runs = append(d.Runs, Window{ID: fmt.Sprint(len(d.Runs) + 1), Condition: c.Condition,
					Point: Point{Profile: c.Search.Profile, OfferedBPS: &offer}, Receiver: &received,
					Counterflow: &Counterflow{Receiver: &received}, P95: &rtt, Sent: probes, Received: &probes})
				c.Directions["balanced"] = d
			}
		})
	}
}
