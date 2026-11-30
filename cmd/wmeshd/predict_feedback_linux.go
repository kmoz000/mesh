//go:build linux

package main

import (
	"encoding/json"
	"errors"
	"flag"
	"io"
	"os"

	"wantasticmesh/internal/predict"
)

func runPredictFeedback(args []string, out io.Writer) error {
	fs := flag.NewFlagSet("predict-feedback", flag.ContinueOnError)
	model := fs.String("model", "", "frozen V2 model bundle")
	trace := fs.String("rf", "", "complete predict-sample JSON lines including optional missing-peer observations")
	probe := fs.String("probe", "", "strict independent t2-probe report")
	peer := fs.String("peer", "", "expected radio peer MAC")
	iface := fs.String("interface", "", "expected radio and probe interface")
	source := fs.String("source", "", "expected probe source IPv4")
	target := fs.String("target", "", "expected probe target IPv4")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 || *model == "" || *trace == "" || *probe == "" {
		return errors.New("need -model, -rf, -probe, -peer, -interface, -source and -target")
	}
	bundle, err := predict.LoadModelBundle(*model)
	if err != nil {
		return err
	}
	network, err := predict.DecodeV2Shadow(bundle)
	if err != nil {
		return err
	}
	probeFile, err := os.Open(*probe)
	if err != nil {
		return err
	}
	defer probeFile.Close()
	raw, err := io.ReadAll(io.LimitReader(probeFile, (16<<20)+1))
	if err != nil {
		return err
	}
	stream, err := os.Open(*trace)
	if err != nil {
		return err
	}
	defer stream.Close()
	report, err := predict.AuditFeedback(network, stream, raw, *peer, *iface, *source, *target)
	if err != nil {
		return err
	}
	return json.NewEncoder(out).Encode(report)
}
