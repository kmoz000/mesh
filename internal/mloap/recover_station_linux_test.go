//go:build linux

package mloap

import (
	"strings"
	"testing"
)

func TestRecoveryKernelStationMustConfirmKnownProtectedPeer(t *testing.T) {
	const leaf = "02:00:00:00:01:00"
	const full = "Station " + leaf + " (on mld0)\n\tauthorized:\tyes\n\tassociated:\tyes\n\tMFP:\t\tyes\n"
	for _, tc := range []struct {
		name, dump string
		protected  bool
		foreign    int
	}{
		{"hwsim peer", full, true, 0},
		{"empty despite hostapd authorization", "", false, 0},
		{"association missing", strings.Replace(full, "associated:", "unknown:", 1), false, 0},
		{"station unauthorized", strings.Replace(full, "authorized:\tyes", "authorized:\tno", 1), false, 0},
		{"unprotected", strings.Replace(full, "MFP:\t\tyes", "MFP:\t\tno", 1), false, 0},
		{"foreign only", strings.Replace(full, leaf, "02:00:00:00:02:00", 1), false, 1},
		{"foreign shares AP", full + strings.Replace(full, leaf, "02:00:00:00:02:00", 1), false, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := RecoveryState{MemberEnabled: [2]bool{true, true}, ProtectedLeaf: [2]bool{true, true}}
			s.countKernelStations([]byte(tc.dump), leaf)
			if s.KernelProtectedLeaf != tc.protected || s.ForeignClients != tc.foreign || (protectedAssociation(s) != "") != tc.protected {
				t.Fatalf("unexpected state %+v", s)
			}
		})
	}
}
