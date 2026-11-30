//go:build linux

package backhaul

import (
	"errors"
	"time"

	"wantasticmesh/internal/hostapd"
	"wantasticmesh/internal/nl80211"
)

// Undo only this fresh formation. Check the creation receipt again after any
// supplicant operation. A failed/ambiguous ADD never grants deregistration.
func (l *Link) rollbackCreatedWDS(created nl80211.Interface, added bool) error {
	defer l.Detach()
	if _, err := nl80211.ReadCreatedStation(created); err != nil {
		return err
	}
	// A timed-out request on the original socket may still receive its reply.
	g, err := hostapd.Open(l.cfg.GlobalCtrl)
	if err != nil {
		return err
	}
	defer g.Close()
	registered, err := mloRegistered(g.Request, created.Name)
	if err != nil {
		return err
	}
	if registered {
		if !added {
			return errors.New("backhaul: retaining WDS station with unconfirmed supplicant ownership")
		}
		status, err := g.Request("IFNAME="+created.Name+" STATUS", 2*time.Second)
		if err != nil {
			return err
		}
		mac, ok := parseMAC(statusField(status, "address"))
		if !ok || mac != created.MAC {
			return errors.New("backhaul: retaining WDS station after supplicant identity changed")
		}
		if _, err := nl80211.ReadCreatedStation(created); err != nil {
			return err
		}
		if err := g.RequestOK("INTERFACE_REMOVE "+created.Name, 3*time.Second); err != nil {
			return err
		}
		registered, err = mloRegistered(g.Request, created.Name)
		if err != nil || registered {
			return errors.New("backhaul: WDS station deregistration unconfirmed")
		}
	}
	return nl80211.RemoveIdleCreatedStation(created, false)
}
