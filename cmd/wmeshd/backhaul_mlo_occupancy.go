package main

import (
	"wantasticmesh/internal/backhaul"
	"wantasticmesh/internal/nl80211"
)

// A configured fallback on a different radio does not imply the MLO radios
// are free. For example, the platform may still own an older 6 GHz station
// after the fallback is moved to 5 GHz. QSDK cannot form an MLO link on that
// occupied radio. Only the manager's own current single station may be
// exempted, immediately before the shared-radio teardown path.
func foreignMLOStation(interfaces []nl80211.Interface, links []backhaul.MLOLinkConfig, ownedSingle string) string {
	radios := make(map[int]struct{}, len(links))
	linkNames := make(map[string]struct{}, len(links))
	for _, l := range links {
		radios[l.Phy] = struct{}{}
		linkNames[l.IfName] = struct{}{}
	}
	for _, iface := range interfaces {
		if iface.Type != nl80211.InterfaceTypeStation {
			continue
		}
		if _, ok := radios[iface.Wiphy]; !ok {
			continue
		}
		if _, ok := linkNames[iface.Name]; ok || iface.Name == ownedSingle {
			continue
		}
		return iface.Name
	}
	return ""
}
