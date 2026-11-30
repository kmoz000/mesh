package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"time"
	"wantasticmesh/internal/nl80211"
	"wantasticmesh/internal/nlwifi"
	"wantasticmesh/internal/qsdk/peerstats"
)

// radioPeerRate reads only the explicitly named station. It preserves the two
// data sources so a consumer can compare like-for-like directions and times.
func radioPeerRate(args []string) error {
	if len(args) != 2 {
		return errors.New("usage: cameshd radio peer-rate INTERFACE PEER_MAC")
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
	st, found, err := nlwifi.GetStation(iface.Index, peer)
	if err != nil {
		return err
	}
	if !found {
		return fmt.Errorf("station absent on %s", iface.Name)
	}
	type observation struct {
		LastRead  time.Time           `json:"nl80211_sampled_at"`
		TXPHY     nl80211.RateDetails `json:"tx_phy,omitzero"`
		RXPHY     nl80211.RateDetails `json:"rx_phy,omitzero"`
		Interface string              `json:"interface"`
		Ifindex   int                 `json:"ifindex"`
		Peer      string              `json:"peer_mac"`
		TX        *uint32             `json:"nl80211_tx_100kbps,omitempty"`
		RX        *uint32             `json:"nl80211_rx_100kbps,omitempty"`
		Native    *peerstats.Rates    `json:"qsdk_data_rate,omitempty"`
	}
	o := observation{LastRead: time.Now().UTC(), TXPHY: st.TXPHY, RXPHY: st.RXPHY, Interface: iface.Name, Ifindex: iface.Index, Peer: mac.String()}
	if st.HaveTx {
		o.TX = &st.TxBitrate100kbps
	}
	if st.HaveRx {
		o.RX = &st.RxBitrate100kbps
	}
	if r, err := peerstats.Read(context.Background(), iface.Name, iface.Index, peer); err == nil {
		o.Native = &r
	}
	return json.NewEncoder(os.Stdout).Encode(o)
}
