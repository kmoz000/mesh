package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"time"

	"wantasticmesh/internal/nlwifi"
	"wantasticmesh/internal/qsdk/peerstats"
)

// radioPeerRate reads only the explicitly named station. It preserves the two
// data sources so a consumer can compare like-for-like directions and times.
func radioPeerRate(args []string) error {
	if len(args) != 2 {
		return errors.New("usage: cameshd radio peer-rate INTERFACE PEER_MAC\nCompare local TX and RX PHY reads in kbit/s. Reads over 2s apart are uncomparable. Reads or station inactivity over 10s are stale. Timestamps record local reads; packet times are unavailable.")
	}
	mac, err := net.ParseMAC(args[1])
	if err != nil || len(mac) != 6 || mac[0]&1 != 0 || [6]byte(mac) == [6]byte{} {
		return errors.New("unicast peer MAC required")
	}
	iface, err := net.InterfaceByName(args[0])
	if err != nil {
		return err
	}
	peer := [6]byte(mac)
	st, found, stationErr := nlwifi.GetStation(iface.Index, peer)
	o := peerRateReport{LastRead: time.Now().UTC(), Interface: iface.Name, Ifindex: iface.Index, Peer: mac.String()}
	if stationErr == nil && !found {
		stationErr = fmt.Errorf("station absent on %s", iface.Name)
	}
	identityMismatch := stationErr == nil && st.MAC != peer
	if identityMismatch {
		stationErr = errors.New("nl80211 station identity mismatch")
	}
	if stationErr == nil {
		o.TXPHY, o.RXPHY = st.TXPHY, st.RXPHY
		if st.HaveInactive {
			o.InactiveMs = &st.InactiveMs
		}
		if st.HaveTx {
			o.TX = &st.TxBitrate100kbps
		}
		if st.HaveRx {
			o.RX = &st.RxBitrate100kbps
		}
	}
	if stationErr != nil {
		o.NetlinkError = stationErr.Error()
	}
	r, nativeErr := peerstats.Read(context.Background(), iface.Name, iface.Index, peer)
	o.NativeRead = time.Now().UTC()
	if nativeErr == nil {
		o.Native = &r
	} else {
		o.NativeError = nativeErr.Error()
	}
	o.compare(o.NativeRead, identityMismatch || errors.Is(nativeErr, peerstats.ErrIdentity))
	if err := json.NewEncoder(os.Stdout).Encode(o); err != nil {
		return err
	}
	return stationErr
}
