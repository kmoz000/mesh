// qsdk-tdma-sample records bounded, read-only QSDK TDMA driver counter deltas.
// Run it beside a separately logged throughput/latency trial; it does not
// generate traffic or change the radio scheduler.
package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"time"

	"wantasticmesh/internal/qsdk/tdma"
)

type options struct {
	root     string
	radio    string
	interval time.Duration
	duration time.Duration
}

func parseOptions(args []string) (options, error) {
	var o options
	fs := flag.NewFlagSet("qsdk-tdma-sample", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	fs.StringVar(&o.root, "root", tdma.DefaultRoot, "QSDK TDMA debugfs root")
	fs.StringVar(&o.radio, "radio", "wifi2", "QSDK radio name")
	fs.DurationVar(&o.interval, "interval", 500*time.Millisecond, "sample interval (100 ms to 5 s)")
	fs.DurationVar(&o.duration, "duration", 15*time.Second, "total duration (at most 60 s)")
	if err := fs.Parse(args); err != nil {
		return o, err
	}
	if fs.NArg() != 0 {
		return o, errors.New("unexpected positional arguments")
	}
	if o.interval < 100*time.Millisecond || o.interval > 5*time.Second || o.duration < o.interval || o.duration > 60*time.Second || o.duration/o.interval > 600 {
		return o, errors.New("interval must be 100ms..5s and duration must be interval..60s with at most 600 windows")
	}
	return o, nil
}

func run(args []string, out io.Writer) error {
	o, err := parseOptions(args)
	if err != nil {
		return err
	}
	first, err := tdma.ReadRadio(o.root, o.radio)
	if err != nil {
		return err
	}
	enc := json.NewEncoder(out)
	start := time.Now()
	if err := enc.Encode(struct {
		Kind   string      `json:"kind"`
		At     time.Time   `json:"at"`
		Radio  string      `json:"radio"`
		Config tdma.Config `json:"config"`
	}{"config", start.UTC(), first.Radio, first.Config}); err != nil {
		return err
	}
	previous, previousAt := first, start
	for n := 1; n <= int(o.duration/o.interval); n++ {
		if wait := time.Until(start.Add(time.Duration(n) * o.interval)); wait > 0 {
			time.Sleep(wait)
		}
		currentAt := time.Now()
		current, err := tdma.ReadRadio(o.root, o.radio)
		if err != nil {
			return err
		}
		window, err := tdma.Diff(previous, current, currentAt.Sub(previousAt))
		if err != nil {
			return err
		}
		if err := enc.Encode(struct {
			Kind   string      `json:"kind"`
			At     time.Time   `json:"at"`
			Window tdma.Window `json:"window"`
		}{"delta", currentAt.UTC(), window}); err != nil {
			return err
		}
		previous, previousAt = current, currentAt
	}
	return nil
}

func main() {
	if err := run(os.Args[1:], os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "qsdk-tdma-sample:", err)
		os.Exit(1)
	}
}
