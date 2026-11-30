// Command nn-figure-check verifies the public replay against the Go v1 classifier.
// From the repository root run: go run ./tools/nn-figure-check docs/index.html
package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"wantasticmesh/internal/predict"
)

const bundleDigest = "1a37ba116ba99b513205e35757b7a74d22a7386338bd1080dd7aff500c95c561"

type example struct {
	Row    int
	Input  [predict.InputSize]int16
	H1     [predict.Hidden1Size]int16
	H2     [predict.Hidden2Size]int16
	Scores [predict.OutputSize]int32
}

func verify(path string) error {
	page, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	_, after, found := bytes.Cut(page, []byte(`<script id="nn-fixture" type="application/json">`))
	payload, _, closed := bytes.Cut(after, []byte("</script>"))
	if !found || !closed {
		return fmt.Errorf("missing embedded nn-fixture")
	}
	var fixture struct {
		Bundle  []byte
		Samples []example
	}
	if err := json.Unmarshal(payload, &fixture); err != nil {
		return err
	}
	if fmt.Sprintf("%x", sha256.Sum256(fixture.Bundle)) != bundleDigest || len(fixture.Samples) != 3 {
		return fmt.Errorf("unexpected model digest or sample count")
	}
	dir, err := os.MkdirTemp("", "verify-v1-figure-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	modelPath := filepath.Join(dir, "model.wmesh")
	if err := os.WriteFile(modelPath, fixture.Bundle, 0600); err != nil {
		return err
	}
	model, err := predict.LoadVerifiedWeights(modelPath)
	if err != nil {
		return err
	}
	for i, sample := range fixture.Samples {
		scores := model.Forward(sample.Input)
		if scores != sample.Scores || int(predict.Argmax(scores)) != i || sample.Row != i+1 {
			return fmt.Errorf("row %d class or score mismatch", sample.Row)
		}
		// Project individual nonnegative hidden outputs to logit 0 through a
		// Q8.8 identity coefficient. This runs the actual Go hidden-layer code.
		probe := *model
		probe.W3 = [predict.OutputSize][predict.Hidden2Size]int16{}
		probe.B3 = [predict.OutputSize]int16{}
		for j, expected := range sample.H2 {
			probe.W3[0][j] = 256
			if probe.Forward(sample.Input)[0] != int32(expected) {
				return fmt.Errorf("row %d H2[%d] mismatch", sample.Row, j)
			}
			probe.W3[0][j] = 0
		}
		probe.W3[0][0] = 256
		probe.W2 = [predict.Hidden2Size][predict.Hidden1Size]int16{}
		probe.B2 = [predict.Hidden2Size]int16{}
		for j, expected := range sample.H1 {
			probe.W2[0][j] = 256
			if probe.Forward(sample.Input)[0] != int32(expected) {
				return fmt.Errorf("row %d H1[%d] mismatch", sample.Row, j)
			}
			probe.W2[0][j] = 0
		}
		fmt.Printf("row %d: 24 hidden activations verified, scores %v, class %d\n", sample.Row, scores, predict.Argmax(scores))
	}
	return nil
}

func main() {
	if len(os.Args) != 2 {
		fmt.Fprintln(os.Stderr, "usage: nn-figure-check docs/index.html")
		os.Exit(2)
	}
	if err := verify(os.Args[1]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
