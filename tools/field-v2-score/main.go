// Replay native observations or verify archived model inputs with the production integer scorer.
// Start one process per independent endpoint and supply current-rule labels only in explicit imitation mode.
package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"

	"wantasticmesh/internal/predict"
)

type input struct {
	Observation *predict.ObservationV2 `json:"observation"`
	Features    []int16                `json:"features"`
	Reset       bool                   `json:"reset"`
}

func run() error {
	imitate := len(os.Args) == 3 && os.Args[2] == "current-rules"
	rows := len(os.Args) == 3 && os.Args[2] == "current-rules-rows"
	compare := len(os.Args) == 3 && os.Args[2] == "compare-rule-priors"
	if len(os.Args) != 2 && !imitate && !rows && !compare {
		return errors.New("usage: field-v2-score MODEL [current-rules|current-rules-rows|compare-rule-priors] < rows.jsonl")
	}
	bundle, err := predict.LoadModelBundle(os.Args[1])
	if err != nil {
		return err
	}
	model, err := predict.DecodeV2Shadow(bundle)
	if err != nil {
		return err
	}
	var ring []predict.ObservationV2
	if imitate || rows || compare {
		var report *predict.RuleStudentReplay
		if compare {
			report, err = predict.CompareRuleStudentPriors(model, os.Stdin)
		} else if rows {
			report, err = predict.ReplayRuleStudentRows(model, os.Stdin)
		} else {
			report, err = predict.ReplayRuleStudent(model, os.Stdin)
		}
		if err != nil {
			return err
		}
		return json.NewEncoder(os.Stdout).Encode(report)
	}
	decoder := json.NewDecoder(os.Stdin)
	out := bufio.NewWriter(os.Stdout)
	for {
		var row input
		if err := decoder.Decode(&row); err != nil {
			if err == io.EOF {
				return out.Flush()
			}
			return err
		}
		var features predict.FeaturesV2
		if (row.Observation == nil) == (row.Features == nil) {
			return errors.New("supply exactly one observation or feature vector")
		}
		if row.Observation != nil {
			if row.Reset {
				ring = nil
			}
			ring = append(ring, *row.Observation)
			if len(ring) > 8 {
				ring = ring[1:]
			}
			if !predict.V2WindowReady(ring) {
				fmt.Fprintln(out, "null")
				continue
			}
			features = predict.ExtractV2(ring)
		} else {
			if len(row.Features) != len(features) {
				return errors.New("feature count mismatch")
			}
			copy(features[:], row.Features)
		}
		fmt.Fprintln(out, predict.Argmax(model.Forward(features)))
	}
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
