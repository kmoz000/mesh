package main

import (
	"os"
	"strings"
	"sync/atomic"
)

// kstackMetrics tracks counters for the kernel-stack subsystems.
// Fields are accessed atomically from event callbacks (ppoll goroutines)
// and read from the status-write path.
type kstackMetrics struct {
	NL80211Events            atomic.Int64
	StaConnects              atomic.Int64
	StaDisconnects           atomic.Int64
	CSAEvents                atomic.Int64
	DFSEvents                atomic.Int64
	VendorIEInjected         atomic.Int64
	SteeringSent             atomic.Int64
	SteeringEvaluations      atomic.Int64
	SteeringEvaluationErrors atomic.Int64
	BTMResponses             atomic.Int64
	BTMAccepts               atomic.Int64
	BTMRejects               atomic.Int64
	CmdFramesSent            atomic.Int64
	VendorCmdsSent           atomic.Int64
}

// eventHubState captures which kernel-stack subsystems were successfully
// opened at startup. It is populated once during initialisation and read
// (without mutation) on the status-write path.
type eventHubState struct {
	NL80211Open        bool
	NL80211Groups      []string
	HostapdInterfaces  []string
	VendorIECount      int
	VendorIERole       string
	SteeringRequested  bool
	SteeringInterfaces []string
	ChardevAvailable   bool
	WmeshGenlAvailable bool
}

// steeringEnabled reports the explicit steering opt-in request. A verified
// target and comparable client measurements are required before dispatch.
func steeringEnabled() bool {
	switch v := strings.TrimSpace(os.Getenv("WMESH_STEERING")); {
	case v == "1", strings.EqualFold(v, "true"), strings.EqualFold(v, "on"):
		return true
	}
	return false
}
