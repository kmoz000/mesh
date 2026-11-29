// roam-game runs explicit virtual-time roaming and link-loss scenarios.
// Its output is synthetic and cannot qualify a real client or MLO radio.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"

	"wantasticmesh/internal/sim"
)

func main() {
	input := flag.String("input", "", "JSON array of explicit roam-game scenarios")
	output := flag.String("output", "", "write results to file instead of stdout")
	packets := flag.Bool("packets", false, "include per-packet virtual-time trace")
	flag.Parse()
	if *input == "" || flag.NArg() != 0 {
		fmt.Fprintln(os.Stderr, "usage: roam-game -input scenarios.json [-output results.json] [-packets]")
		os.Exit(2)
	}
	b, err := os.ReadFile(*input)
	if err != nil {
		fatal(err)
	}
	var scenarios []sim.RoamGame
	if err := json.Unmarshal(b, &scenarios); err != nil {
		fatal(err)
	}
	if len(scenarios) == 0 || len(scenarios) > 1000 {
		fatal(fmt.Errorf("scenario count must be 1..1000"))
	}
	results := make([]sim.RoamGameResult, 0, len(scenarios))
	seen := make(map[string]bool, len(scenarios))
	for _, scenario := range scenarios {
		if seen[scenario.Name] {
			fatal(fmt.Errorf("duplicate scenario name %q", scenario.Name))
		}
		seen[scenario.Name] = true
		r, err := sim.RunRoamGame(scenario)
		if err != nil {
			fatal(fmt.Errorf("%s: %w", scenario.Name, err))
		}
		if !*packets {
			r.Packets = nil
		}
		results = append(results, r)
	}
	sim.SortRoamGameResults(results)
	b, err = json.MarshalIndent(results, "", "  ")
	if err != nil {
		fatal(err)
	}
	b = append(b, '\n')
	if *output == "" {
		_, err = os.Stdout.Write(b)
	} else {
		err = os.WriteFile(*output, b, 0644)
	}
	if err != nil {
		fatal(err)
	}
}

func fatal(err error) { fmt.Fprintln(os.Stderr, err); os.Exit(1) }
