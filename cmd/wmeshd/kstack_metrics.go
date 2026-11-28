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
	NL80211Events    atomic.Int64
	StaConnects      atomic.Int64
	StaDisconnects   atomic.Int64
	CSAEvents        atomic.Int64
	DFSEvents        atomic.Int64
	VendorIEInjected atomic.Int64
	SteeringSent     atomic.Int64
	BTMResponses     atomic.Int64
	BTMAccepts       atomic.Int64
	BTMRejects       atomic.Int64
	CmdFramesSent    atomic.Int64
	VendorCmdsSent   atomic.Int64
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
	SteeringEnabled    bool // steering dispatch is wired (controller, WMESH_STEERING not 0)
	ChardevAvailable   bool
	WmeshGenlAvailable bool
}

// steeringEnabled reports whether the controller may send BSS-transition
// requests. It is on unless WMESH_STEERING is "0", "false" or "off" (UCI
// wmesh.global.steering).
func steeringEnabled() bool {
	switch v := strings.TrimSpace(os.Getenv("WMESH_STEERING")); {
	case v == "0", strings.EqualFold(v, "false"), strings.EqualFold(v, "off"):
		return false
	}
	return true
}
