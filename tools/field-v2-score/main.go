// Replay native observations or verify archived model inputs with the production integer scorer.
// Start one process per independent endpoint and never pass outcome labels to the scorer.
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
	if len(os.Args) != 2 {
		return errors.New("usage: field-v2-score MODEL < rows.jsonl")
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
